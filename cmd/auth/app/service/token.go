package service

import (
	"context"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"time"
)

// GenerateToken authenticates a user and generates a JWT token for them
func (s *AuthService) GenerateToken(ctx context.Context, req *authpb.GenerateTokenRequest) (*authpb.GenerateTokenResponse, error) {
	// Try to authenticate the user
	response, err := s.userClient.AuthenticateUser(ctx, &userpb.AuthenticateUserRequest{
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		zap.L().Error("failed to authenticate user", zap.Error(err))
		logLoginFailure(req.GetEmail(), req.GetUserAgent(), req.GetIpAddress())
		return nil, err
	}

	user := mappers.UserFromProto(response.GetUser())

	// Two-factor authentication: the password alone does not open a session, the client must send a code
	// with the challenge token (VerifyTwoFactorLogin)
	enabled, err := IsTwoFactorEnabled(user.ID)
	if err != nil {
		zap.L().Error("failed to check two-factor authentication", zap.Error(err))
		return nil, err
	}
	if enabled {
		challenge, err := startTwoFactorChallenge(ctx, user.ID, user.Email)
		if err != nil {
			return nil, err
		}
		return &authpb.GenerateTokenResponse{TwoFactorRequired: true, ChallengeToken: challenge}, nil
	}

	// Create the session (one per issued token) then the token carrying its ID
	token, err := s.startSession(ctx, user, req.GetUserAgent(), req.GetIpAddress())
	if err != nil {
		zap.L().Error("failed to create token", zap.Error(err))
		return nil, err
	}

	return &authpb.GenerateTokenResponse{Token: token}, nil
}

// ValidateToken validates the JWT token (or personal access token) and extracts the user ID.
// A JWT carrying a session ID is only valid while its session is active (not revoked, not expired).
func (s *AuthService) ValidateToken(ctx context.Context, req *authpb.ValidateTokenRequest) (*authpb.ValidateTokenResponse, error) {
	if isPersonalAccessToken(req.Token) {
		token, err := s.validatePersonalAccessToken(req.Token)
		if err != nil {
			return nil, err
		}
		return &authpb.ValidateTokenResponse{UserId: token.UserID.String(), PersonalAccessToken: true}, nil
	}

	claims, err := s.parseToken(req.Token)
	if err != nil {
		return nil, err
	}

	userID, ok := claims[JwtUserIDKey].(string)
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "invalid token claims")
	}

	// Tokens issued before sessions existed carry no session ID: they stay valid until they expire
	sessionID, err := s.checkSession(userID, claims)
	if err != nil {
		return nil, err
	}

	return &authpb.ValidateTokenResponse{UserId: userID, SessionId: sessionID}, nil
}

// ExtractUserIDFromToken extracts the user ID from the JWT token without verifying the signature
func (s *AuthService) ExtractUserIDFromToken(ctx context.Context, req *authpb.ExtractUserIDFromTokenRequest) (*authpb.ExtractUserIDFromTokenResponse, error) {
	// Personal access tokens are opaque: they are looked up instead of decoded
	if isPersonalAccessToken(req.GetToken()) {
		token, err := s.validatePersonalAccessToken(req.GetToken())
		if err != nil {
			return nil, err
		}
		return &authpb.ExtractUserIDFromTokenResponse{UserId: token.UserID.String()}, nil
	}

	// Decode token without verifying signature
	token, _, err := jwt.NewParser().ParseUnverified(req.GetToken(), jwt.MapClaims{})
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid parse token unverified")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "invalid token")
	}

	userID, ok := claims[JwtUserIDKey].(string)
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "invalid token claims")
	}

	return &authpb.ExtractUserIDFromTokenResponse{UserId: userID}, nil
}

// createToken signs a token for a user. A non nil sessionID is carried by the jti claim.
func (s *AuthService) createToken(user models.User, sessionID uuid.UUID) (string, error) {
	if s.signingKey == nil {
		return "", status.Error(codes.FailedPrecondition, "signing key is nil")
	}

	claims := jwt.MapClaims{
		"exp":        jwt.NewNumericDate(time.Now().Add(TokenLifetime)),
		"iat":        jwt.NewNumericDate(time.Now()),
		"nbf":        jwt.NewNumericDate(time.Now()),
		JwtUserIDKey: user.ID.String(),
	}
	if sessionID != uuid.Nil {
		claims["jti"] = sessionID.String()
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(s.signingKey)
}

func (s *AuthService) parseToken(tokenStr string) (jwt.MapClaims, error) {
	token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (interface{}, error) {
		return s.signingKey, nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		return nil, status.Error(codes.InvalidArgument, "invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, status.Error(codes.InvalidArgument, "invalid token claims")
	}

	return claims, nil
}
