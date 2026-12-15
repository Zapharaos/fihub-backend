package service

import (
	"context"
	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/mail"
	"github.com/google/uuid"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"golang.org/x/text/language"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"time"
)

func (s *AuthService) findUserIdentifiers(ctx context.Context, req *authpb.GenerateOTPRequest) (string, string, error) {

	switch req.Purpose {
	case authpb.OtpPurpose_PASSWORD_RESET:
		// Must include email in request and find userID from db with email

		// Verify if the user exists
		response, err := s.userClient.GetByEmail(ctx, &userpb.GetByEmailRequest{
			Email: req.GetIdentifier(),
		})
		if err != nil {
			zap.L().Error("userClient.GetByEmail", zap.Error(err))
			return "", "", err
		}
		if response.GetUser() == nil || response.GetUser().GetEmail() == "" || response.GetUser().GetId() == "" {
			return "", "", status.Error(codes.NotFound, otp.ErrSilentPrivate.Error())
		}

		// Return the identifiers as user email and user ID
		return response.GetUser().GetEmail(), response.GetUser().GetId(), nil

	case authpb.OtpPurpose_PASSWORD_CHANGE, authpb.OtpPurpose_EMAIL_CHANGE:
		// Must retrieve user email using his ID, should be provided by API service context as identifier here

		// Propagate metadata from the incoming context to the outgoing context
		ctx = grpcutil.PropagateContextMetadata(ctx)

		// Retrieve the user
		response, err := s.userClient.GetUser(ctx, &userpb.GetUserRequest{
			Id: req.GetIdentifier(),
		})
		if err != nil {
			zap.L().Error("userClient.GetUser", zap.Error(err))
			return "", "", err
		}
		if response.GetUser() == nil || response.GetUser().GetEmail() == "" || response.GetUser().GetId() == "" {
			return "", "", status.Error(codes.NotFound, otp.ErrSilentPrivate.Error())
		}

		// Return the identifiers as user email and user ID
		return response.GetUser().GetEmail(), response.GetUser().GetId(), nil

	case authpb.OtpPurpose_USER_SIGNUP:
		if err := requireSignupEnabled(); err != nil {
			return "", "", err
		}

		// Must assure that the provided email is not already associated with a user

		// Verify if the user exists
		response, err := s.userClient.GetByEmail(ctx, &userpb.GetByEmailRequest{
			Email: req.GetIdentifier(),
		})
		if err != nil {
			st, ok := status.FromError(err)
			if ok && (st.Code() == codes.NotFound) {
				// If the user does not exist, return the identifiers as email for both fields
				// It is valid for signup and user misses an id yet
				return req.GetIdentifier(), req.GetIdentifier(), nil
			}

			zap.L().Error("userClient.GetByEmail", zap.Error(err))
			return "", "", err
		}

		// If the user exists, return an error
		if response.GetUser() != nil {
			return "", "", status.Error(codes.AlreadyExists, otp.ErrSilentPrivate.Error())
		}

		// Return the identifiers as user email in both fields
		// It is valid for signup and user misses an id yet
		return req.GetIdentifier(), req.GetIdentifier(), nil

	default:
		return "", "", status.Error(codes.InvalidArgument, otp.ErrArgumentInvalid.Error())
	}
}

func (s *AuthService) setupForFinalRequest(ctx context.Context, purpose authpb.OtpPurpose, identifier string) (*authpb.ValidateOTPResponse, error) {
	// Prepare next step data
	requestID := uuid.New().String()
	requestTimeLimit := otp.GetFinalRequestTimeLimit()
	requestKey := otp.BuildOtpRequestKey(identifier, purpose)

	// Prepare pipeline to store request ID and delete OTP
	pipe := database.DB().Redis().Client.TxPipeline()
	pipe.Del(ctx, otp.BuildOtpKey(identifier, purpose))
	pipe.SetEx(ctx, requestKey, requestID, requestTimeLimit)

	// Execute pipeline
	if _, err := pipe.Exec(ctx); err != nil {
		zap.L().Error("failed to store request ID", zap.Error(err))
		return nil, status.Error(codes.Internal, "failed to store request ID")
	}

	return &authpb.ValidateOTPResponse{
		RequestId: requestID,
		ExpiresAt: timestamppb.New(time.Now().Add(requestTimeLimit)),
	}, nil
}

// usesAuthenticator reports whether the verification code of a purpose comes from the authenticator app instead of an email.
// It applies to the operations of an authenticated user (identifier = user ID) having two-factor authentication enabled.
// Purposes where the user cannot prove a session (signup, forgotten password) keep the email code
// (the forgotten password asks for the authenticator code afterwards, see VerifyPasswordResetTwoFactor).
func (s *AuthService) usesAuthenticator(purpose authpb.OtpPurpose, identifier string) bool {
	if purpose != authpb.OtpPurpose_PASSWORD_CHANGE && purpose != authpb.OtpPurpose_EMAIL_CHANGE {
		return false
	}
	userID, err := uuid.Parse(identifier)
	if err != nil {
		return false
	}
	enabled, err := IsTwoFactorEnabled(userID)
	if err != nil {
		zap.L().Warn("failed to check two-factor authentication, falling back to the email code", zap.Error(err))
		return false
	}
	return enabled
}

// GenerateOTP generates a one-time password (OTP) for the user
func (s *AuthService) GenerateOTP(ctx context.Context, req *authpb.GenerateOTPRequest) (*authpb.GenerateOTPResponse, error) {
	// Retrieve the user identifiers based on the request purpose
	userEmail, identifier, err := s.findUserIdentifiers(ctx, req)
	if err != nil {
		st, ok := status.FromError(err)
		if ok && (st.Code() == codes.AlreadyExists || st.Code() == codes.NotFound) {
			// Return a generic response to avoid leaking info regarding the user existence
			return &authpb.GenerateOTPResponse{}, nil
		}
		return nil, err
	}

	// Two-factor authentication replaces the email code for an authenticated user: the code comes from the authenticator app
	if s.usesAuthenticator(req.GetPurpose(), identifier) {
		return &authpb.GenerateOTPResponse{Identifier: identifier, Method: OTPMethodTOTP}, nil
	}

	// Check for existing OTP with identifier and purpose
	otpKey := otp.BuildOtpKey(identifier, req.GetPurpose())
	ttl, err := otp.GetTtlForRedisKey(ctx, otpKey)
	if err != nil {
		zap.L().Error("failed to get OTP expiration", zap.Error(err))
		return nil, err
	}
	if ttl > 0 {
		// If an OTP already exists, return the existing OTP expiration time
		return &authpb.GenerateOTPResponse{
			Identifier: identifier,
			ExpiresAt:  timestamppb.New(time.Now().Add(ttl)),
			Error:      proto.String(otp.ErrRequestActive),
			Method:     OTPMethodEmail,
		}, nil
	}

	// Prepare OTP data
	otpTimeLimit := otp.GetOtpTimeLimit()
	expiresAt := timestamppb.New(time.Now().Add(otpTimeLimit))
	otpValue, otpHash := otp.Generate()

	// Store OTP in Redis
	err = database.DB().Redis().Client.Set(ctx, otpKey, otpHash, otpTimeLimit).Err()
	if err != nil {
		zap.L().Error("failed to store OTP", zap.Error(err))
		return nil, status.Error(codes.Internal, "failed to store OTP")
	}

	// Prepare otp email content
	userLanguage := language.MustParse(req.GetLanguage())
	subject, plainTextContent, htmlContent, err := otp.BuildOtpEmailContents(userLanguage, otpValue, otpTimeLimit)
	if err != nil {
		// Delete the request since the email could not be sent
		otp.CleanupRedisKey(ctx, otpKey)

		zap.L().Error("failed to build OTP email content", zap.Error(err))
		return nil, status.Error(codes.Internal, "failed to build OTP email content")
	}

	// If debug mode is on, log the OTP value and skip sending email
	if viper.GetString("APP_ENV") != "production" {
		zap.L().Info("OTP generated (debug mode)", zap.String("identifier", identifier), zap.String("otp", otpValue), zap.String("limit", otpTimeLimit.String()))
		return &authpb.GenerateOTPResponse{
			Identifier: identifier,
			ExpiresAt:  expiresAt,
			Method:     OTPMethodEmail,
		}, nil
	}

	// Send email
	err = mail.Send(userEmail, subject, plainTextContent, htmlContent)
	if err != nil {
		// Delete the request since the email could not be sent
		otp.CleanupRedisKey(ctx, otpKey)

		zap.L().Error("Failed to send OTP email", zap.Error(err))
		return nil, status.Error(codes.Internal, "failed to send OTP email")
	}

	return &authpb.GenerateOTPResponse{
		Identifier: identifier,
		ExpiresAt:  expiresAt,
		Method:     OTPMethodEmail,
	}, nil
}

// ValidateOTP validates the one-time password (OTP) for the user
func (s *AuthService) ValidateOTP(ctx context.Context, req *authpb.ValidateOTPRequest) (*authpb.ValidateOTPResponse, error) {
	var identifier string
	switch req.Purpose {
	case authpb.OtpPurpose_PASSWORD_CHANGE, authpb.OtpPurpose_PASSWORD_RESET, authpb.OtpPurpose_USER_SIGNUP, authpb.OtpPurpose_EMAIL_CHANGE:
		// User must include his identifier in request
		identifier = req.GetIdentifier()
	default:
		return nil, status.Error(codes.InvalidArgument, otp.ErrArgumentInvalid.Error())
	}

	// Validate the code: from the authenticator app when two-factor authentication replaces the email code
	if s.usesAuthenticator(req.GetPurpose(), identifier) {
		userID, _ := uuid.Parse(identifier)
		if err := verifyTOTP(userID, req.GetOtp()); err != nil {
			if status.Code(err) == codes.InvalidArgument {
				return nil, status.Error(codes.InvalidArgument, otp.ErrOtpInvalid.Error())
			}
			return nil, err
		}
	} else if err := otp.IsOtpValid(ctx, req.GetPurpose(), identifier, req.GetOtp()); err != nil {
		return nil, err
	}

	// Forgotten password: the email code alone is not enough when two-factor authentication is enabled
	if req.GetPurpose() == authpb.OtpPurpose_PASSWORD_RESET {
		if userID, err := uuid.Parse(identifier); err == nil {
			enabled, err := IsTwoFactorEnabled(userID)
			if err != nil {
				return nil, err
			}
			if enabled {
				return startPasswordResetTwoFactor(ctx, identifier)
			}
		}
	}

	// Setup for the final request
	return s.setupForFinalRequest(ctx, req.GetPurpose(), identifier)
}
