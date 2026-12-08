package service

import (
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"time"
)

type AuthService struct {
	authpb.UnimplementedAuthServiceServer
	signingKey []byte
	userClient userpb.UserServiceClient
}

const (
	JwtUserIDKey = "id"

	// TokenLifetime is the lifetime of a JWT (and of its session)
	TokenLifetime = 12 * time.Hour

	// minSigningKeyLength is the minimum accepted length (in bytes) of the JWT signing key (256 bits for HS256).
	minSigningKeyLength = 32
	devSigningKey       = "dev-signing-key-do-not-use-in-production"
)

// loadSigningKey reads the JWT signing key from the configuration (JWT_SIGNING_KEY).
// In production, a missing or too short key is a fatal error: tokens must be signed with a strong,
// stable secret shared by every instance. Outside production, a development key is used as fallback.
func loadSigningKey() []byte {
	key := viper.GetString("JWT_SIGNING_KEY")
	if len(key) >= minSigningKeyLength {
		return []byte(key)
	}
	if viper.GetString("APP_ENV") == "production" {
		zap.L().Fatal("JWT_SIGNING_KEY must be set to a secret of at least 32 bytes in production")
	}
	if key != "" {
		zap.L().Warn("JWT_SIGNING_KEY is too short, falling back to the development key")
	}
	return []byte(devSigningKey)
}

// NewAuthService creates a new AuthService instance
func NewAuthService(userClient userpb.UserServiceClient) *AuthService {
	return &AuthService{
		signingKey: loadSigningKey(),
		userClient: userClient,
	}
}
