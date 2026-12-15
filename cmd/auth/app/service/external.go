package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"strings"

	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// GenerateExternalToken opens a session for an identity verified by an external provider (SSO).
// The API verified the provider's ID token: this RPC trusts the email, so it must never be exposed directly.
// The second factor is left to the provider. Unknown emails create an account when signups are enabled.
func (s *AuthService) GenerateExternalToken(ctx context.Context, req *authpb.GenerateExternalTokenRequest) (*authpb.GenerateExternalTokenResponse, error) {
	email := strings.TrimSpace(req.GetEmail())
	if email == "" {
		return nil, status.Error(codes.InvalidArgument, "email-required")
	}

	found, err := s.userClient.GetByEmail(ctx, &userpb.GetByEmailRequest{Email: email})
	if status.Code(err) == codes.NotFound {
		found, err = s.createExternalUser(ctx, req, email)
	}
	if err != nil {
		return nil, err
	}

	user := mappers.UserFromProto(found.GetUser())
	token, err := s.startSession(ctx, user, req.GetUserAgent(), req.GetIpAddress())
	if err != nil {
		zap.L().Error("failed to create token", zap.Error(err))
		return nil, err
	}
	return &authpb.GenerateExternalTokenResponse{Token: token, UserId: user.ID.String()}, nil
}

// createExternalUser creates the account of an SSO user, with a random password nobody knows
// (the user can still set one through the forgotten password flow)
func (s *AuthService) createExternalUser(ctx context.Context, req *authpb.GenerateExternalTokenRequest, email string) (*userpb.GetByEmailResponse, error) {
	if err := requireSignupEnabled(); err != nil {
		return nil, err
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, status.Error(codes.Internal, "random-unavailable")
	}
	password := base64.RawURLEncoding.EncodeToString(raw)

	created, err := s.userClient.CreateUser(ctx, &userpb.CreateUserRequest{
		Email:        email,
		Password:     password,
		Confirmation: password,
		Checkbox:     true, // terms accepted through the identity provider login
		FirstName:    req.GetFirstName(),
		LastName:     req.GetLastName(),
	})
	if err != nil {
		zap.L().Error("failed to create external user", zap.Error(err))
		return nil, err
	}
	return &userpb.GetByEmailResponse{User: created.GetUser()}, nil
}
