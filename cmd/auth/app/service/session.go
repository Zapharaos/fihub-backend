package service

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/alerts"
	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/geoip"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	maxUserAgentLength = 512
	maxIPLength        = 64
)

// truncate limits a client supplied string
func truncate(value string, max int) string {
	runes := []rune(value)
	if len(runes) > max {
		return string(runes[:max])
	}
	return value
}

// startSession records a new session for the user and returns the JWT bound to it.
// A notification is emitted when the user logs in from a device never seen before.
func (s *AuthService) startSession(ctx context.Context, user models.User, userAgent, ip string) (string, error) {
	userAgent, ip = truncate(userAgent, maxUserAgentLength), truncate(ip, maxIPLength)

	// Sign first: no session is stored when the key is missing
	sessionID := uuid.New()
	token, err := s.createToken(user, sessionID)
	if err != nil {
		return "", err
	}

	repository := repositories.R()
	if repository == nil {
		return "", status.Error(codes.Unavailable, "sessions unavailable")
	}

	hasSessions, known, err := repository.DeviceKnown(user.ID, userAgent)
	if err != nil {
		zap.L().Warn("failed to check the device", zap.Error(err))
	}

	// Locate the session: a country different from the one of the previous session is suspicious
	country := geoip.R().CountryForIP(ip)
	previousCountry, err := repository.LastSessionCountry(user.ID)
	if err != nil {
		zap.L().Warn("failed to read the previous session country", zap.Error(err))
	}
	suspicious := country != "" && previousCountry != "" && country != previousCountry

	now := time.Now().UTC()
	err = repository.CreateSession(models.Session{
		ID:          sessionID,
		UserID:      user.ID,
		UserAgent:   userAgent,
		IPAddress:   ip,
		CountryCode: country,
		CreatedAt:   now,
		LastSeenAt:  now,
		ExpiresAt:   now.Add(TokenLifetime),
	})
	if err != nil {
		return "", status.Error(codes.Internal, err.Error())
	}

	logLogin(user, userAgent, ip, country, suspicious)
	if suspicious {
		alertsWG.Go(func() { sendSuspiciousLoginAlert(user, userAgent, country) })
	}

	if hasSessions && !known {
		notifications.Notify(user.ID, models.NotificationLoginNewDevice, map[string]string{
			"user_agent": userAgent, "ip_address": ip, "country_code": country,
		})
	}
	return token, nil
}

// checkSession verifies the session of a JWT and returns its ID (empty for legacy tokens without session)
func (s *AuthService) checkSession(userID string, claims map[string]interface{}) (string, error) {
	rawID, ok := claims["jti"].(string)
	if !ok || rawID == "" {
		return "", nil
	}
	sessionID, err := uuid.Parse(rawID)
	if err != nil {
		return "", status.Error(codes.InvalidArgument, "invalid token claims")
	}

	repository := repositories.R()
	if repository == nil {
		return "", status.Error(codes.Unavailable, "sessions unavailable")
	}
	session, found, err := repository.GetSession(sessionID)
	if err != nil {
		return "", status.Error(codes.Internal, err.Error())
	}
	if !found || session.UserID.String() != userID || !session.IsActive(time.Now()) {
		return "", status.Error(codes.Unauthenticated, "session revoked or expired")
	}

	if err = repository.TouchSession(sessionID); err != nil {
		zap.L().Warn("failed to update the session activity", zap.Error(err))
	}
	return sessionID.String(), nil
}

func sessionToProto(session models.Session, currentID string) *authpb.Session {
	return &authpb.Session{
		Id:          session.ID.String(),
		UserAgent:   session.UserAgent,
		IpAddress:   session.IPAddress,
		CreatedAt:   timestamppb.New(session.CreatedAt),
		LastSeenAt:  timestamppb.New(session.LastSeenAt),
		ExpiresAt:   timestamppb.New(session.ExpiresAt),
		Current:     currentID != "" && session.ID.String() == currentID,
		CountryCode: session.CountryCode,
	}
}

// ListSessions lists the active sessions of a user
func (s *AuthService) ListSessions(ctx context.Context, req *authpb.ListSessionsRequest) (*authpb.ListSessionsResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	repository := repositories.R()
	if repository == nil {
		return nil, status.Error(codes.Unavailable, "sessions unavailable")
	}

	sessions, err := repository.ListSessions(userID)
	if err != nil {
		zap.L().Error("failed to list sessions", zap.Error(err))
		return nil, status.Error(codes.Internal, err.Error())
	}

	response := &authpb.ListSessionsResponse{Sessions: make([]*authpb.Session, len(sessions))}
	for i, session := range sessions {
		response.Sessions[i] = sessionToProto(session, req.GetCurrentSessionId())
	}
	return response, nil
}

// RevokeSession revokes a session of a user
func (s *AuthService) RevokeSession(ctx context.Context, req *authpb.RevokeSessionRequest) (*authpb.RevokeSessionResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	sessionID, err := uuid.Parse(req.GetSessionId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "Invalid session ID")
	}
	repository := repositories.R()
	if repository == nil {
		return nil, status.Error(codes.Unavailable, "sessions unavailable")
	}

	if err = repository.RevokeSession(userID, sessionID); err != nil {
		if err == models.ErrSessionNotFound {
			return nil, status.Error(codes.NotFound, err.Error())
		}
		zap.L().Error("failed to revoke session", zap.Error(err))
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &authpb.RevokeSessionResponse{Success: true}, nil
}

// RevokeOtherSessions revokes every session of a user but the current one
func (s *AuthService) RevokeOtherSessions(ctx context.Context, req *authpb.RevokeOtherSessionsRequest) (*authpb.RevokeOtherSessionsResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	keepID := uuid.Nil
	if req.GetCurrentSessionId() != "" {
		if keepID, err = uuid.Parse(req.GetCurrentSessionId()); err != nil {
			return nil, status.Error(codes.InvalidArgument, "Invalid session ID")
		}
	}
	repository := repositories.R()
	if repository == nil {
		return nil, status.Error(codes.Unavailable, "sessions unavailable")
	}

	revoked, err := repository.RevokeOtherSessions(userID, keepID)
	if err != nil {
		zap.L().Error("failed to revoke sessions", zap.Error(err))
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &authpb.RevokeOtherSessionsResponse{Revoked: revoked}, nil
}

// logLogin records a successful login in the audit trail (suspicious when the country changed)
func logLogin(user models.User, userAgent, ip, country string, suspicious bool) {
	eventType := models.AuditLoginSuccess
	if suspicious {
		eventType = models.AuditLoginSuspicious
	}
	audit.Log(models.AuditEvent{
		UserID:       &user.ID,
		EmailHash:    audit.HashEmail(user.Email),
		EventType:    eventType,
		ResourceType: "session",
		Status:       models.AuditStatusSuccess,
		IPAddress:    ip,
		UserAgent:    userAgent,
		CountryCode:  country,
	})
}

// logLoginFailure records a failed login in the audit trail (the account may not exist)
func logLoginFailure(email, userAgent, ip string) {
	userAgent, ip = truncate(userAgent, maxUserAgentLength), truncate(ip, maxIPLength)
	audit.Log(models.AuditEvent{
		EmailHash:    audit.HashEmail(email),
		EventType:    models.AuditLoginFailure,
		ResourceType: "session",
		Status:       models.AuditStatusFailure,
		IPAddress:    ip,
		UserAgent:    userAgent,
		CountryCode:  geoip.R().CountryForIP(ip),
	})
}

// alertsWG tracks the alert goroutines so tests can wait for them
var alertsWG sync.WaitGroup

// sendSuspiciousLoginAlert emails the user that a login came from a new country (best effort)
func sendSuspiciousLoginAlert(user models.User, userAgent, country string) {
	subject, plainText, html, err := alerts.BuildSuspiciousLoginEmail(i18n.DefaultLanguage(), alerts.SuspiciousLoginData{
		Country: country, Device: userAgent,
	})
	if err != nil {
		zap.L().Warn("failed to render the suspicious login email", zap.Error(err))
	}
	if err = mail.Send(user.Email, subject, plainText, html); err != nil {
		zap.L().Warn("failed to send the suspicious login email", zap.Error(err))
	}
}
