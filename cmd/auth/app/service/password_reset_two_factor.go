package service

import (
	"context"
	"crypto/subtle"
	"errors"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
	"time"
)

/*
Forgotten password of a user having two-factor authentication enabled.

The email code proves access to the mailbox only. Without a second step, whoever controls the mailbox
could take over the account despite two-factor authentication. So once the email code is valid,
ValidateOTP returns a pending request (two_factor_required) instead of the final one, and
VerifyPasswordResetTwoFactor exchanges it, with an authenticator or recovery code, for the request that
allows ResetForgottenPassword.
*/

func passwordResetTwoFactorKey(userID string) string {
	return "otp-reset-2fa:" + userID
}

// startPasswordResetTwoFactor consumes the email code and stores the pending request
func startPasswordResetTwoFactor(ctx context.Context, userID string) (*authpb.ValidateOTPResponse, error) {
	requestID := uuid.New().String()
	lifetime := otp.GetFinalRequestTimeLimit()
	key := passwordResetTwoFactorKey(userID)

	pipe := database.DB().Redis().Client.TxPipeline()
	pipe.Del(ctx, otp.BuildOtpKey(userID, authpb.OtpPurpose_PASSWORD_RESET), key)
	pipe.HSet(ctx, key, "request_id", requestID, "attempts", 0)
	pipe.Expire(ctx, key, lifetime)
	if _, err := pipe.Exec(ctx); err != nil {
		zap.L().Error("failed to store the password reset two-factor request", zap.Error(err))
		return nil, status.Error(codes.Internal, "failed to store request ID")
	}

	return &authpb.ValidateOTPResponse{
		RequestId:         requestID,
		ExpiresAt:         timestamppb.New(time.Now().Add(lifetime)),
		TwoFactorRequired: true,
	}, nil
}

// VerifyPasswordResetTwoFactor checks the second factor of a forgotten password and returns the final request
func (s *AuthService) VerifyPasswordResetTwoFactor(ctx context.Context, req *authpb.VerifyPasswordResetTwoFactorRequest) (*authpb.ValidateOTPResponse, error) {
	userID, err := parseUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if req.GetCode() == "" {
		return nil, status.Error(codes.InvalidArgument, ErrTwoFactorCodeInvalid.Error())
	}

	client := database.DB().Redis().Client
	key := passwordResetTwoFactorKey(req.GetUserId())
	pending, err := client.HGetAll(ctx, key).Result()
	if err == nil && pending["request_id"] == "" {
		err = redis.Nil
	}
	if errors.Is(err, redis.Nil) {
		return nil, status.Error(codes.Unauthenticated, ErrTwoFactorChallengeExpired.Error())
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to read the request")
	}
	if subtle.ConstantTimeCompare([]byte(pending["request_id"]), []byte(req.GetRequestId())) != 1 {
		return nil, status.Error(codes.InvalidArgument, otp.ErrArgumentInvalid.Error())
	}

	// Same brute force protections as the login second step
	failuresKey := twoFactorFailuresKey(req.GetUserId())
	if failures, _ := client.Get(ctx, failuresKey).Int(); failures >= twoFactorUserFailures {
		client.Del(ctx, key)
		return nil, status.Error(codes.ResourceExhausted, ErrTwoFactorTooManyAttempts.Error())
	}
	attempts, err := client.HIncrBy(ctx, key, "attempts", 1).Result()
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to update the request")
	}
	if attempts > twoFactorChallengeAttempts {
		client.Del(ctx, key)
		return nil, status.Error(codes.Unauthenticated, ErrTwoFactorChallengeExpired.Error())
	}

	usedRecovery, err := s.verifySecondFactor(userID, req.GetCode(), true)
	if err != nil {
		if status.Code(err) == codes.InvalidArgument {
			pipe := client.TxPipeline()
			pipe.Incr(ctx, failuresKey)
			pipe.Expire(ctx, failuresKey, twoFactorUserFailureWindow)
			_, _ = pipe.Exec(ctx)
		}
		return nil, err
	}

	client.Del(ctx, key, failuresKey)
	if usedRecovery {
		notifications.Notify(userID, models.NotificationTwoFactorRecoveryUsed, nil)
	}
	return s.setupForFinalRequest(ctx, authpb.OtpPurpose_PASSWORD_RESET, req.GetUserId())
}
