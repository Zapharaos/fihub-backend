package service

import (
	"context"
	"crypto/sha256"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// storeOtp stores an email code as GenerateOTP does
func storeOtp(t *testing.T, identifier string, purpose authpb.OtpPurpose, code string) {
	require.NoError(t, database.DB().Redis().Client.Set(context.Background(), otp.BuildOtpKey(identifier, purpose), sha256Hash(code), 0).Err())
}

// sha256Hash hashes a code like the otp package does
func sha256Hash(code string) []byte {
	sum := sha256.Sum256([]byte(code))
	return sum[:]
}

func TestPasswordResetTwoFactor(t *testing.T) {
	ctx := context.Background()

	t.Run("without two-factor authentication the email code is enough", func(t *testing.T) {
		f := newTwoFactorFixture(t, false)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		storeOtp(t, f.userID.String(), authpb.OtpPurpose_PASSWORD_RESET, "123456")

		response, err := f.service.ValidateOTP(ctx, &authpb.ValidateOTPRequest{
			Identifier: f.userID.String(), Purpose: authpb.OtpPurpose_PASSWORD_RESET, Otp: "123456",
		})
		require.NoError(t, err)
		assert.False(t, response.GetTwoFactorRequired())
		assert.NoError(t, otp.IsFinalRequestValid(ctx, authpb.OtpPurpose_PASSWORD_RESET, f.userID.String(), response.GetRequestId()))
	})

	t.Run("with two-factor authentication the email code only opens the second step", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil).AnyTimes()
		storeOtp(t, f.userID.String(), authpb.OtpPurpose_PASSWORD_RESET, "123456")

		pending, err := f.service.ValidateOTP(ctx, &authpb.ValidateOTPRequest{
			Identifier: f.userID.String(), Purpose: authpb.OtpPurpose_PASSWORD_RESET, Otp: "123456",
		})
		require.NoError(t, err)
		assert.True(t, pending.GetTwoFactorRequired())
		// The pending request does not allow the reset
		assert.Error(t, otp.IsFinalRequestValid(ctx, authpb.OtpPurpose_PASSWORD_RESET, f.userID.String(), pending.GetRequestId()))

		// Wrong request ID
		_, err = f.service.VerifyPasswordResetTwoFactor(ctx, &authpb.VerifyPasswordResetTwoFactorRequest{
			UserId: f.userID.String(), RequestId: "other", Code: f.code(t),
		})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))

		// Wrong code
		_, err = f.service.VerifyPasswordResetTwoFactor(ctx, &authpb.VerifyPasswordResetTwoFactorRequest{
			UserId: f.userID.String(), RequestId: pending.GetRequestId(), Code: "000000",
		})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))

		f.repository.EXPECT().ConsumeTwoFactorStep(f.userID, gomock.Any()).Return(true, nil)
		final, err := f.service.VerifyPasswordResetTwoFactor(ctx, &authpb.VerifyPasswordResetTwoFactorRequest{
			UserId: f.userID.String(), RequestId: pending.GetRequestId(), Code: f.code(t),
		})
		require.NoError(t, err)
		assert.NoError(t, otp.IsFinalRequestValid(ctx, authpb.OtpPurpose_PASSWORD_RESET, f.userID.String(), final.GetRequestId()))

		// Single use
		_, err = f.service.VerifyPasswordResetTwoFactor(ctx, &authpb.VerifyPasswordResetTwoFactorRequest{
			UserId: f.userID.String(), RequestId: pending.GetRequestId(), Code: f.code(t),
		})
		assert.Equal(t, codes.Unauthenticated, status.Code(err))
	})

	t.Run("too many wrong codes burn the request", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil).AnyTimes()
		pending, err := startPasswordResetTwoFactor(ctx, f.userID.String())
		require.NoError(t, err)
		for i := 0; i < twoFactorChallengeAttempts; i++ {
			_, _ = f.service.VerifyPasswordResetTwoFactor(ctx, &authpb.VerifyPasswordResetTwoFactorRequest{
				UserId: f.userID.String(), RequestId: pending.GetRequestId(), Code: "000000",
			})
		}
		_, err = f.service.VerifyPasswordResetTwoFactor(ctx, &authpb.VerifyPasswordResetTwoFactorRequest{
			UserId: f.userID.String(), RequestId: pending.GetRequestId(), Code: f.code(t),
		})
		assert.Equal(t, codes.Unauthenticated, status.Code(err))
	})
}

func TestEmailChange(t *testing.T) {
	ctx := context.Background()
	viper.Set("OTP_LENGTH", 6)
	t.Cleanup(func() { viper.Set("OTP_LENGTH", nil) })

	// openRequest runs the identity check (authenticator code) and returns its request ID
	openRequest := func(t *testing.T, f *twoFactorFixture) string {
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil).AnyTimes()
		f.repository.EXPECT().ConsumeTwoFactorStep(f.userID, gomock.Any()).Return(true, nil)
		response, err := f.service.ValidateOTP(ctx, &authpb.ValidateOTPRequest{
			Identifier: f.userID.String(), Purpose: authpb.OtpPurpose_EMAIL_CHANGE, Otp: f.code(t),
		})
		require.NoError(t, err)
		return response.GetRequestId()
	}
	current := func(f *twoFactorFixture) *userpb.GetUserResponse {
		return &userpb.GetUserResponse{User: &userpb.User{Id: f.userID.String(), Email: "old@test.ut", FirstName: "A", LastName: "B"}}
	}

	t.Run("requires the identity check", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		_, err := f.service.RequestEmailChange(ctx, &authpb.RequestEmailChangeRequest{
			UserId: f.userID.String(), RequestId: "nope", Email: "new@test.ut",
		})
		assert.Error(t, err)
	})

	t.Run("refuses a used or unchanged address", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		requestID := openRequest(t, f)
		f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(current(f), nil).Times(2)

		_, err := f.service.RequestEmailChange(ctx, &authpb.RequestEmailChangeRequest{UserId: f.userID.String(), RequestId: requestID, Email: "OLD@test.ut"})
		assert.Equal(t, ErrEmailUnchanged.Error(), status.Convert(err).Message())

		f.userClient.EXPECT().GetByEmail(gomock.Any(), gomock.Any()).Return(&userpb.GetByEmailResponse{User: &userpb.User{}}, nil)
		_, err = f.service.RequestEmailChange(ctx, &authpb.RequestEmailChangeRequest{UserId: f.userID.String(), RequestId: requestID, Email: "used@test.ut"})
		assert.Equal(t, ErrEmailUsed.Error(), status.Convert(err).Message())
	})

	t.Run("changes the email with the code sent to the new address", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		requestID := openRequest(t, f)
		f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(current(f), nil).Times(2)
		f.userClient.EXPECT().GetByEmail(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "not found"))

		_, err := f.service.RequestEmailChange(ctx, &authpb.RequestEmailChangeRequest{UserId: f.userID.String(), RequestId: requestID, Email: " New@Test.ut "})
		require.NoError(t, err)

		// Replace the stored code with a known one
		key := emailChangeKey(f.userID.String())
		f.redis.HSet(key, "code", string(sha256Hash("654321")))

		_, err = f.service.ConfirmEmailChange(ctx, &authpb.ConfirmEmailChangeRequest{UserId: f.userID.String(), Code: "111111"})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))

		f.userClient.EXPECT().UpdateUser(gomock.Any(), gomock.Cond(func(x any) bool {
			r := x.(*userpb.UpdateUserRequest)
			return r.GetEmail() == "new@test.ut" && r.GetFirstName() == "A" && r.GetLastName() == "B"
		})).Return(&userpb.UpdateUserResponse{}, nil)
		response, err := f.service.ConfirmEmailChange(ctx, &authpb.ConfirmEmailChangeRequest{UserId: f.userID.String(), Code: "654321"})
		require.NoError(t, err)
		assert.Equal(t, "new@test.ut", response.GetEmail())
		assert.False(t, f.redis.Exists(key), "the change is single use")
		assert.Error(t, otp.IsFinalRequestValid(ctx, authpb.OtpPurpose_EMAIL_CHANGE, f.userID.String(), requestID))
	})

	t.Run("too many wrong codes cancel the change", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		key := emailChangeKey(f.userID.String())
		f.redis.HSet(key, "email", "new@test.ut", "code", string(sha256Hash("654321")), "attempts", "0")
		for i := 0; i < emailChangeAttempts; i++ {
			_, _ = f.service.ConfirmEmailChange(ctx, &authpb.ConfirmEmailChangeRequest{UserId: f.userID.String(), Code: "000000"})
		}
		_, err := f.service.ConfirmEmailChange(ctx, &authpb.ConfirmEmailChangeRequest{UserId: f.userID.String(), Code: "654321"})
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})
}
