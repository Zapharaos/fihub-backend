package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/redis/go-redis/v9"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"golang.org/x/text/language"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

/*
Email change of an authenticated user, in three steps:
 1. identity check: EMAIL_CHANGE OTP (authenticator code when two-factor authentication is enabled, else an email
    code sent to the current address), which gives a request ID;
 2. RequestEmailChange: with that request ID, sends a code to the new address (proves it exists and is the user's);
 3. ConfirmEmailChange: with that code, replaces the email.
*/

const emailChangeAttempts = 5

var (
	ErrEmailUsed          = errors.New("email-used")
	ErrEmailUnchanged     = errors.New("email-unchanged")
	ErrEmailChangeExpired = errors.New("email-change-expired")
)

func emailChangeKey(userID string) string {
	return "email-change:" + userID
}

// RequestEmailChange sends a confirmation code to the new address of a user whose identity was just checked
func (s *AuthService) RequestEmailChange(ctx context.Context, req *authpb.RequestEmailChangeRequest) (*authpb.RequestEmailChangeResponse, error) {
	if _, err := parseUserID(req.GetUserId()); err != nil {
		return nil, err
	}
	if err := otp.IsFinalRequestValid(ctx, authpb.OtpPurpose_EMAIL_CHANGE, req.GetUserId(), req.GetRequestId()); err != nil {
		return nil, err
	}

	newEmail := strings.ToLower(strings.TrimSpace(req.GetEmail()))
	if ok, err := (models.User{Email: newEmail}).IsValid(); !ok {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	ctx = grpcutil.PropagateContextMetadata(ctx)
	current, err := s.userClient.GetUser(ctx, &userpb.GetUserRequest{Id: req.GetUserId()})
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(current.GetUser().GetEmail(), newEmail) {
		return nil, status.Error(codes.InvalidArgument, ErrEmailUnchanged.Error())
	}
	// The user proved their identity: telling them the address is taken does not leak it to a stranger
	if _, err := s.userClient.GetByEmail(ctx, &userpb.GetByEmailRequest{Email: newEmail}); err == nil {
		return nil, status.Error(codes.InvalidArgument, ErrEmailUsed.Error())
	} else if status.Code(err) != codes.NotFound {
		return nil, err
	}

	code, codeHash := otp.Generate()
	lifetime := otp.GetOtpTimeLimit()
	key := emailChangeKey(req.GetUserId())
	pipe := database.DB().Redis().Client.TxPipeline()
	pipe.Del(ctx, key)
	pipe.HSet(ctx, key, "email", newEmail, "code", string(codeHash), "attempts", 0)
	pipe.Expire(ctx, key, lifetime)
	if _, err := pipe.Exec(ctx); err != nil {
		zap.L().Error("failed to store the email change", zap.Error(err))
		return nil, status.Error(codes.Internal, "failed to store the email change")
	}

	expiresAt := timestamppb.New(time.Now().Add(lifetime))
	if viper.GetString("APP_ENV") != "production" {
		zap.L().Info("Email change code generated (debug mode)", zap.String("user_id", req.GetUserId()), zap.String("otp", code))
		return &authpb.RequestEmailChangeResponse{ExpiresAt: expiresAt}, nil
	}

	userLanguage, err := language.Parse(req.GetLanguage())
	if err != nil {
		userLanguage = language.English
	}
	subject, plain, html, err := otp.BuildOtpEmailContents(userLanguage, code, lifetime)
	if err == nil {
		err = mail.Send(newEmail, subject, plain, html)
	}
	if err != nil {
		otp.CleanupRedisKey(ctx, key)
		zap.L().Error("failed to send the email change code", zap.Error(err))
		return nil, status.Error(codes.Internal, "failed to send the email change code")
	}
	return &authpb.RequestEmailChangeResponse{ExpiresAt: expiresAt}, nil
}

// ConfirmEmailChange replaces the email once the code sent to the new address is typed
func (s *AuthService) ConfirmEmailChange(ctx context.Context, req *authpb.ConfirmEmailChangeRequest) (*authpb.ConfirmEmailChangeResponse, error) {
	userID, err := parseUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}

	client := database.DB().Redis().Client
	key := emailChangeKey(req.GetUserId())
	pending, err := client.HGetAll(ctx, key).Result()
	if err == nil && pending["email"] == "" {
		err = redis.Nil
	}
	if errors.Is(err, redis.Nil) {
		return nil, status.Error(codes.FailedPrecondition, ErrEmailChangeExpired.Error())
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to read the email change")
	}

	// Count the attempt before checking it: concurrent guesses cannot exceed the limit
	attempts, err := client.HIncrBy(ctx, key, "attempts", 1).Result()
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to update the email change")
	}
	if attempts > emailChangeAttempts {
		client.Del(ctx, key)
		return nil, status.Error(codes.FailedPrecondition, ErrEmailChangeExpired.Error())
	}
	if !otp.MatchesHash(req.GetCode(), pending["code"]) {
		return nil, status.Error(codes.InvalidArgument, otp.ErrOtpInvalid.Error())
	}

	ctx = grpcutil.PropagateContextMetadata(ctx)
	current, err := s.userClient.GetUser(ctx, &userpb.GetUserRequest{Id: req.GetUserId()})
	if err != nil {
		return nil, err
	}
	oldEmail := current.GetUser().GetEmail()
	if _, err := s.userClient.UpdateUser(ctx, &userpb.UpdateUserRequest{
		Id:        req.GetUserId(),
		Email:     pending["email"],
		FirstName: current.GetUser().GetFirstName(),
		LastName:  current.GetUser().GetLastName(),
	}); err != nil {
		zap.L().Error("failed to update the email", zap.Error(err))
		return nil, err
	}

	client.Del(ctx, key, otp.BuildOtpRequestKey(req.GetUserId(), authpb.OtpPurpose_EMAIL_CHANGE))
	notifications.Notify(userID, models.NotificationEmailChanged, map[string]string{"old_email": oldEmail, "new_email": pending["email"]})
	return &authpb.ConfirmEmailChangeResponse{Email: pending["email"]}, nil
}
