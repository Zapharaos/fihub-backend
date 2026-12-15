package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/geoip"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func newTestService() *AuthService {
	return &AuthService{signingKey: []byte("test-signing-key")}
}

// TestValidateToken_Session tests that the session of a token is checked
func TestValidateToken_Session(t *testing.T) {
	userID := uuid.New()
	sessionID := uuid.New()
	service := newTestService()
	token, err := service.createToken(models.User{ID: userID}, sessionID)
	assert.NoError(t, err)

	active := models.Session{ID: sessionID, UserID: userID, ExpiresAt: time.Now().Add(time.Hour)}
	revokedAt := time.Now()
	revoked := active
	revoked.RevokedAt = &revokedAt
	expired := active
	expired.ExpiresAt = time.Now().Add(-time.Minute)
	other := active
	other.UserID = uuid.New()

	tests := []struct {
		name     string
		setup    func(repository *mocks.AuthRepository)
		noRepo   bool
		wantCode codes.Code
	}{
		{"active session", func(r *mocks.AuthRepository) {
			r.EXPECT().GetSession(sessionID).Return(active, true, nil)
			r.EXPECT().TouchSession(sessionID).Return(nil)
		}, false, codes.OK},
		{"revoked session", func(r *mocks.AuthRepository) {
			r.EXPECT().GetSession(sessionID).Return(revoked, true, nil)
		}, false, codes.Unauthenticated},
		{"expired session", func(r *mocks.AuthRepository) {
			r.EXPECT().GetSession(sessionID).Return(expired, true, nil)
		}, false, codes.Unauthenticated},
		{"unknown session", func(r *mocks.AuthRepository) {
			r.EXPECT().GetSession(sessionID).Return(models.Session{}, false, nil)
		}, false, codes.Unauthenticated},
		{"session of another user", func(r *mocks.AuthRepository) {
			r.EXPECT().GetSession(sessionID).Return(other, true, nil)
		}, false, codes.Unauthenticated},
		{"repository error", func(r *mocks.AuthRepository) {
			r.EXPECT().GetSession(sessionID).Return(models.Session{}, false, errors.New("boom"))
		}, false, codes.Internal},
		{"repository unavailable", nil, true, codes.Unavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			if tt.noRepo {
				t.Cleanup(repositories.ReplaceGlobals(nil))
			} else {
				repository := mocks.NewAuthRepository(ctrl)
				tt.setup(repository)
				t.Cleanup(repositories.ReplaceGlobals(repository))
			}

			response, err := service.ValidateToken(context.Background(), &authpb.ValidateTokenRequest{Token: token})
			if tt.wantCode == codes.OK {
				assert.NoError(t, err)
				assert.Equal(t, userID.String(), response.GetUserId())
				assert.Equal(t, sessionID.String(), response.GetSessionId())
				return
			}
			assert.Error(t, err)
			assert.Equal(t, tt.wantCode, status.Code(err))
		})
	}
}

// TestValidateToken_LegacyToken tests that a token without session keeps working
func TestValidateToken_LegacyToken(t *testing.T) {
	service := newTestService()
	userID := uuid.New()
	token, _ := service.createToken(models.User{ID: userID}, uuid.Nil)

	response, err := service.ValidateToken(context.Background(), &authpb.ValidateTokenRequest{Token: token})
	assert.NoError(t, err)
	assert.Equal(t, userID.String(), response.GetUserId())
	assert.Empty(t, response.GetSessionId())
}

// fakeGeoIP resolves every address to the same country
type fakeGeoIP string

func (f fakeGeoIP) CountryForIP(string) string { return string(f) }

// TestStartSession tests the creation of a session, its country, the new device notification and the audit trail
func TestStartSession(t *testing.T) {
	t.Cleanup(alertsWG.Wait)
	tests := []struct {
		name            string
		hasSessions     bool
		known           bool
		country         string
		previousCountry string
		wantNotified    bool
		wantEvent       string
	}{
		{"first login", false, false, "", "", false, models.AuditLoginSuccess},
		{"known device", true, true, "FR", "FR", false, models.AuditLoginSuccess},
		{"new device", true, false, "FR", "", true, models.AuditLoginSuccess},
		{"new country", true, true, "US", "FR", false, models.AuditLoginSuspicious},
		{"unknown country is never suspicious", true, true, "", "FR", false, models.AuditLoginSuccess},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			repository := mocks.NewAuthRepository(ctrl)
			notificationRepository := mocks.NewNotificationRepository(ctrl)
			notificationRepository.EXPECT().ListRules(gomock.Any()).Return(nil, nil).AnyTimes()
			auditRepository := mocks.NewAuditRepository(ctrl)
			t.Cleanup(repositories.ReplaceGlobals(repository))
			t.Cleanup(notifications.ReplaceGlobals(notificationRepository))
			t.Cleanup(audit.ReplaceGlobals(auditRepository))
			t.Cleanup(geoip.ReplaceGlobals(fakeGeoIP(tt.country)))

			user := models.User{ID: uuid.New(), Email: "john@example.com"}
			repository.EXPECT().DeviceKnown(user.ID, "agent").Return(tt.hasSessions, tt.known, nil)
			repository.EXPECT().LastSessionCountry(user.ID).Return(tt.previousCountry, nil)
			repository.EXPECT().CreateSession(gomock.Any()).DoAndReturn(func(s models.Session) error {
				assert.Equal(t, user.ID, s.UserID)
				assert.Equal(t, "agent", s.UserAgent)
				assert.Equal(t, "1.2.3.4", s.IPAddress)
				assert.Equal(t, tt.country, s.CountryCode)
				assert.True(t, s.ExpiresAt.After(time.Now().Add(11*time.Hour)))
				return nil
			})
			auditRepository.EXPECT().Create(gomock.Any()).DoAndReturn(func(e models.AuditEvent) error {
				assert.Equal(t, tt.wantEvent, e.EventType)
				assert.Equal(t, tt.country, e.CountryCode)
				assert.Equal(t, user.ID, *e.UserID)
				return nil
			})
			if tt.wantNotified {
				notificationRepository.EXPECT().Create(user.ID, models.NotificationLoginNewDevice, gomock.Any()).Return(nil)
			}

			token, err := newTestService().startSession(context.Background(), user, "agent", "1.2.3.4")
			assert.NoError(t, err)
			assert.NotEmpty(t, token)
		})
	}
}

// TestLogLoginFailure tests that a failed login is audited without storing the email
func TestLogLoginFailure(t *testing.T) {
	ctrl := gomock.NewController(t)
	auditRepository := mocks.NewAuditRepository(ctrl)
	t.Cleanup(audit.ReplaceGlobals(auditRepository))
	t.Cleanup(geoip.ReplaceGlobals(fakeGeoIP("DE")))

	auditRepository.EXPECT().Create(gomock.Any()).DoAndReturn(func(e models.AuditEvent) error {
		assert.Equal(t, models.AuditLoginFailure, e.EventType)
		assert.Equal(t, models.AuditStatusFailure, e.Status)
		assert.Equal(t, audit.HashEmail("Unknown@Example.com"), e.EmailHash)
		assert.Equal(t, "DE", e.CountryCode)
		assert.Nil(t, e.UserID)
		return nil
	})
	logLoginFailure("Unknown@Example.com", "agent", "1.2.3.4")
}

// TestSessionRPCs tests the listing and the revocation of the sessions
func TestSessionRPCs(t *testing.T) {
	userID := uuid.New()
	current := uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuthRepository(ctrl)
	t.Cleanup(repositories.ReplaceGlobals(repository))
	service := newTestService()
	ctx := context.Background()

	// List : the current session is flagged
	repository.EXPECT().ListSessions(userID).Return([]models.Session{
		{ID: current, UserID: userID, UserAgent: "a"}, {ID: uuid.New(), UserID: userID, UserAgent: "b"},
	}, nil)
	list, err := service.ListSessions(ctx, &authpb.ListSessionsRequest{UserId: userID.String(), CurrentSessionId: current.String()})
	assert.NoError(t, err)
	assert.Len(t, list.GetSessions(), 2)
	assert.True(t, list.GetSessions()[0].GetCurrent())
	assert.False(t, list.GetSessions()[1].GetCurrent())

	// Revoke one
	other := uuid.New()
	repository.EXPECT().RevokeSession(userID, other).Return(nil)
	_, err = service.RevokeSession(ctx, &authpb.RevokeSessionRequest{UserId: userID.String(), SessionId: other.String()})
	assert.NoError(t, err)

	// Revoke an unknown one
	repository.EXPECT().RevokeSession(userID, other).Return(models.ErrSessionNotFound)
	_, err = service.RevokeSession(ctx, &authpb.RevokeSessionRequest{UserId: userID.String(), SessionId: other.String()})
	assert.Equal(t, codes.NotFound, status.Code(err))

	// Revoke the others
	repository.EXPECT().RevokeOtherSessions(userID, current).Return(int64(3), nil)
	revoked, err := service.RevokeOtherSessions(ctx, &authpb.RevokeOtherSessionsRequest{UserId: userID.String(), CurrentSessionId: current.String()})
	assert.NoError(t, err)
	assert.Equal(t, int64(3), revoked.GetRevoked())

	// Invalid identifiers
	_, err = service.ListSessions(ctx, &authpb.ListSessionsRequest{UserId: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = service.RevokeSession(ctx, &authpb.RevokeSessionRequest{UserId: userID.String(), SessionId: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}
