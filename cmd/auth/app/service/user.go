package service

import (
	"context"
	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp"
	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// ResetForgottenPassword resets the forgotten password for a user
func (s *AuthService) ResetForgottenPassword(ctx context.Context, req *authpb.ResetForgottenPasswordRequest) (*authpb.ResetForgottenPasswordResponse, error) {
	purpose := authpb.OtpPurpose_PASSWORD_RESET

	// Validate the request
	err := otp.IsFinalRequestValid(ctx, purpose, req.GetUserId(), req.GetRequestId())
	if err != nil {
		return nil, err
	}

	// Setup metadata for gRPC clients as context
	// We can trust the userID here because it has been validated in the OTP process
	userClientCtx := grpcutil.AddUserIDToContextMetadata(ctx, req.GetUserId())

	// Update the user password
	_, err = s.userClient.UpdateUserPassword(userClientCtx, &userpb.UpdateUserPasswordRequest{
		Id:           req.GetUserId(),
		Password:     req.GetPassword(),
		Confirmation: req.GetConfirmation(),
	})
	if err != nil {
		zap.L().Error("failed to update user password", zap.Error(err))
		return nil, err
	}

	// Delete the key from Redis
	otp.CleanupRedisKey(ctx, otp.BuildOtpRequestKey(req.GetUserId(), purpose))

	// Every session is closed : whoever knew the previous password is logged out
	s.afterPasswordChange(req.GetUserId(), uuid.Nil)

	return &authpb.ResetForgottenPasswordResponse{
		Success: true,
	}, nil
}

// UpdatePassword updates the current user password
func (s *AuthService) UpdatePassword(ctx context.Context, req *authpb.UpdatePasswordRequest) (*authpb.UpdatePasswordResponse, error) {
	purpose := authpb.OtpPurpose_PASSWORD_CHANGE

	ctx = grpcutil.PropagateContextMetadata(ctx)

	// Validate the request
	err := otp.IsFinalRequestValid(ctx, authpb.OtpPurpose_PASSWORD_CHANGE, req.GetUserId(), req.GetRequestId())
	if err != nil {
		return nil, err
	}

	// Update the user password
	_, err = s.userClient.UpdateUserPassword(ctx, &userpb.UpdateUserPasswordRequest{
		Id:           req.GetUserId(),
		Password:     req.GetPassword(),
		Confirmation: req.GetConfirmation(),
	})
	if err != nil {
		zap.L().Error("failed to update user password", zap.Error(err))
		return nil, err
	}

	// Delete the key from Redis
	otp.CleanupRedisKey(ctx, otp.BuildOtpRequestKey(req.GetUserId(), purpose))

	s.notifyPasswordChanged(req.GetUserId())

	return &authpb.UpdatePasswordResponse{
		Success: true,
	}, nil
}

// CreateUser creates a new user account
func (s *AuthService) CreateUser(ctx context.Context, req *authpb.CreateUserRequest) (*authpb.CreateUserResponse, error) {
	purpose := authpb.OtpPurpose_USER_SIGNUP

	// Checked again here: signups may have been disabled after the code was sent
	if err := requireSignupEnabled(); err != nil {
		return nil, err
	}

	// Validate the request
	err := otp.IsFinalRequestValid(ctx, purpose, req.GetEmail(), req.GetRequestId())
	if err != nil {
		return nil, err
	}

	// Update the user password
	_, err = s.userClient.CreateUser(ctx, &userpb.CreateUserRequest{
		Email:        req.GetEmail(),
		Password:     req.GetPassword(),
		Confirmation: req.GetConfirmation(),
		Checkbox:     req.GetCheckbox(),
		FirstName:    req.GetFirstName(),
		LastName:     req.GetLastName(),
	})
	if err != nil {
		zap.L().Error("failed to create user", zap.Error(err))
		return nil, err
	}

	// Delete the key from Redis
	otp.CleanupRedisKey(ctx, otp.BuildOtpRequestKey(req.GetEmail(), purpose))

	return &authpb.CreateUserResponse{
		Success: true,
	}, nil
}

// notifyPasswordChanged notifies the user that its password changed
func (s *AuthService) notifyPasswordChanged(userID string) {
	if id, err := uuid.Parse(userID); err == nil {
		notifications.Notify(id, models.NotificationPasswordChange, nil)
	}
}

// afterPasswordChange notifies the user and closes its sessions (but keepID)
func (s *AuthService) afterPasswordChange(userID string, keepID uuid.UUID) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return
	}
	if repository := repositories.R(); repository != nil {
		if _, err = repository.RevokeOtherSessions(id, keepID); err != nil {
			zap.L().Warn("failed to revoke the sessions", zap.Error(err))
		}
	}
	notifications.Notify(id, models.NotificationPasswordChange, nil)
}
