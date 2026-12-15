package service

import (
	"context"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/totp"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// twoFactorFixture wires an in-memory Redis, a keyring and a mocked repository
type twoFactorFixture struct {
	repository *mocks.AuthRepository
	userClient *mocks.MockUserServiceClient
	service    *AuthService
	redis      *miniredis.Miniredis
	userID     uuid.UUID
	secret     string
	stored     models.TwoFactor
}

func newTwoFactorFixture(t *testing.T, enabled bool) *twoFactorFixture {
	ctrl := gomock.NewController(t)
	f := &twoFactorFixture{
		repository: mocks.NewAuthRepository(ctrl),
		userClient: mocks.NewMockUserServiceClient(ctrl),
		userID:     uuid.New(),
	}
	f.service = NewAuthService(f.userClient)
	t.Cleanup(repositories.ReplaceGlobals(f.repository))

	key, _ := crypto.GenerateKey()
	keyring, err := crypto.NewKeyring(1, map[int][]byte{1: key})
	require.NoError(t, err)
	t.Cleanup(crypto.ReplaceGlobals(keyring))

	f.redis = miniredis.RunT(t)
	t.Cleanup(database.ReplaceGlobals(database.Databases{}))
	database.DB().SetRedis(database.RedisDB{Client: redis.NewClient(&redis.Options{Addr: f.redis.Addr()})})

	notificationRepository := mocks.NewNotificationRepository(ctrl)
	notificationRepository.EXPECT().Create(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	t.Cleanup(notifications.ReplaceGlobals(notificationRepository))
	auditRepository := mocks.NewAuditRepository(ctrl)
	auditRepository.EXPECT().Create(gomock.Any()).Return(nil).AnyTimes()
	t.Cleanup(audit.ReplaceGlobals(auditRepository))

	f.secret, _ = totp.GenerateSecret()
	env, err := keyring.Encrypt([]byte(f.secret), twoFactorAAD(f.userID))
	require.NoError(t, err)
	f.stored = models.TwoFactor{UserID: f.userID}
	f.stored.SetEnvelope(env)
	if enabled {
		now := time.Now()
		f.stored.EnabledAt = &now
	}
	return f
}

func (f *twoFactorFixture) code(t *testing.T) string {
	code, err := totp.CodeAt(f.secret, time.Now())
	require.NoError(t, err)
	return code
}

func TestGenerateToken_TwoFactorRequired(t *testing.T) {
	f := newTwoFactorFixture(t, true)
	f.userClient.EXPECT().AuthenticateUser(gomock.Any(), gomock.Any()).Return(&userpb.AuthenticateUserResponse{
		User: &userpb.User{Id: f.userID.String()},
	}, nil)
	f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)

	response, err := f.service.GenerateToken(context.Background(), &authpb.GenerateTokenRequest{Email: "e", Password: "p"})
	require.NoError(t, err)
	assert.Empty(t, response.GetToken(), "no session before the second factor")
	assert.True(t, response.GetTwoFactorRequired())
	assert.NotEmpty(t, response.GetChallengeToken())
	assert.Len(t, f.redis.Keys(), 1)
}

func TestVerifyTwoFactorLogin(t *testing.T) {
	ctx := context.Background()

	t.Run("unknown challenge", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		_, err := f.service.VerifyTwoFactorLogin(ctx, &authpb.VerifyTwoFactorLoginRequest{ChallengeToken: "nope", Code: "123456"})
		assert.Equal(t, codes.Unauthenticated, status.Code(err))
	})

	t.Run("valid code opens a session and burns the challenge", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		challenge, err := startTwoFactorChallenge(ctx, f.userID)
		require.NoError(t, err)
		f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(&userpb.GetUserResponse{User: &userpb.User{Id: f.userID.String(), Email: "e"}}, nil)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		f.repository.EXPECT().ConsumeTwoFactorStep(f.userID, gomock.Any()).Return(true, nil)
		f.repository.EXPECT().DeviceKnown(gomock.Any(), gomock.Any()).Return(false, false, nil)
		f.repository.EXPECT().LastSessionCountry(gomock.Any()).Return("", nil)
		f.repository.EXPECT().CreateSession(gomock.Any()).Return(nil)

		response, err := f.service.VerifyTwoFactorLogin(ctx, &authpb.VerifyTwoFactorLoginRequest{ChallengeToken: challenge, Code: f.code(t)})
		require.NoError(t, err)
		assert.NotEmpty(t, response.GetToken())
		assert.Empty(t, f.redis.Keys(), "challenge must be single use")
	})

	t.Run("wrong codes burn the challenge after the attempt limit", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		challenge, err := startTwoFactorChallenge(ctx, f.userID)
		require.NoError(t, err)
		f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(&userpb.GetUserResponse{User: &userpb.User{Email: "e"}}, nil).AnyTimes()
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil).AnyTimes()

		for i := 0; i < twoFactorChallengeAttempts; i++ {
			_, err = f.service.VerifyTwoFactorLogin(ctx, &authpb.VerifyTwoFactorLoginRequest{ChallengeToken: challenge, Code: "000000"})
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
		}
		// Even a valid code is refused now
		_, err = f.service.VerifyTwoFactorLogin(ctx, &authpb.VerifyTwoFactorLoginRequest{ChallengeToken: challenge, Code: f.code(t)})
		assert.Equal(t, codes.Unauthenticated, status.Code(err))
	})

	t.Run("recovery code", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		challenge, err := startTwoFactorChallenge(ctx, f.userID)
		require.NoError(t, err)
		f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(&userpb.GetUserResponse{User: &userpb.User{Email: "e"}}, nil)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		f.repository.EXPECT().ConsumeRecoveryCode(f.userID, f.service.hashRecoveryCode("abcde-fghjk")).Return(true, nil)
		f.repository.EXPECT().DeviceKnown(gomock.Any(), gomock.Any()).Return(true, true, nil)
		f.repository.EXPECT().LastSessionCountry(gomock.Any()).Return("", nil)
		f.repository.EXPECT().CreateSession(gomock.Any()).Return(nil)

		response, err := f.service.VerifyTwoFactorLogin(ctx, &authpb.VerifyTwoFactorLoginRequest{ChallengeToken: challenge, Code: "ABCDE FGHJK"})
		require.NoError(t, err)
		assert.NotEmpty(t, response.GetToken())
	})
}

func TestTwoFactorSetup(t *testing.T) {
	ctx := context.Background()

	t.Run("begin stores an encrypted pending secret", func(t *testing.T) {
		f := newTwoFactorFixture(t, false)
		f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(&userpb.GetUserResponse{User: &userpb.User{Email: "jane@example.com"}}, nil)
		var saved models.TwoFactor
		f.repository.EXPECT().SavePendingTwoFactor(gomock.Any()).DoAndReturn(func(tf models.TwoFactor) error { saved = tf; return nil })

		response, err := f.service.BeginTwoFactorSetup(ctx, &authpb.BeginTwoFactorSetupRequest{UserId: f.userID.String()})
		require.NoError(t, err)
		assert.Contains(t, response.GetOtpauthUri(), "jane@example.com")
		assert.Contains(t, response.GetQrCode(), "data:image/png;base64,")
		assert.NotContains(t, string(saved.Ciphertext), response.GetSecret(), "secret must not be stored in clear")
		plain, err := crypto.K().Decrypt(saved.Envelope(), twoFactorAAD(f.userID))
		require.NoError(t, err)
		assert.Equal(t, response.GetSecret(), string(plain))
	})

	t.Run("begin refused when already enabled", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(&userpb.GetUserResponse{User: &userpb.User{Email: "e"}}, nil)
		f.repository.EXPECT().SavePendingTwoFactor(gomock.Any()).Return(repositories.ErrTwoFactorAlreadyEnabled)
		_, err := f.service.BeginTwoFactorSetup(ctx, &authpb.BeginTwoFactorSetupRequest{UserId: f.userID.String()})
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})

	t.Run("confirm with a wrong code", func(t *testing.T) {
		f := newTwoFactorFixture(t, false)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		_, err := f.service.ConfirmTwoFactorSetup(ctx, &authpb.ConfirmTwoFactorSetupRequest{UserId: f.userID.String(), Code: "000000"})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("confirm enables and returns recovery codes", func(t *testing.T) {
		f := newTwoFactorFixture(t, false)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		var hashes []string
		f.repository.EXPECT().EnableTwoFactor(f.userID, totp.Step(time.Now()), gomock.Any()).
			DoAndReturn(func(_ uuid.UUID, _ int64, h []string) error { hashes = h; return nil })

		response, err := f.service.ConfirmTwoFactorSetup(ctx, &authpb.ConfirmTwoFactorSetupRequest{UserId: f.userID.String(), Code: f.code(t)})
		require.NoError(t, err)
		require.Len(t, response.GetRecoveryCodes(), totp.RecoveryCodeCount)
		require.Len(t, hashes, totp.RecoveryCodeCount)
		assert.Equal(t, f.service.hashRecoveryCode(response.GetRecoveryCodes()[0]), hashes[0])
		assert.NotEqual(t, response.GetRecoveryCodes()[0], hashes[0])
	})
}

func TestDisableAndRegenerate(t *testing.T) {
	ctx := context.Background()

	t.Run("disable requires a valid code", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		_, err := f.service.DisableTwoFactor(ctx, &authpb.DisableTwoFactorRequest{UserId: f.userID.String(), Code: "000000"})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("disable with a code", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		f.repository.EXPECT().ConsumeTwoFactorStep(f.userID, gomock.Any()).Return(true, nil)
		f.repository.EXPECT().DeleteTwoFactor(f.userID).Return(nil)
		response, err := f.service.DisableTwoFactor(ctx, &authpb.DisableTwoFactorRequest{UserId: f.userID.String(), Code: f.code(t)})
		require.NoError(t, err)
		assert.True(t, response.GetSuccess())
	})

	t.Run("replayed code is refused", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		f.repository.EXPECT().ConsumeTwoFactorStep(f.userID, gomock.Any()).Return(false, nil)
		_, err := f.service.DisableTwoFactor(ctx, &authpb.DisableTwoFactorRequest{UserId: f.userID.String(), Code: f.code(t)})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("regenerate does not accept recovery codes", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		_, err := f.service.RegenerateRecoveryCodes(ctx, &authpb.RegenerateRecoveryCodesRequest{UserId: f.userID.String(), Code: "abcde-fghjk"})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("regenerate", func(t *testing.T) {
		f := newTwoFactorFixture(t, true)
		f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
		f.repository.EXPECT().ConsumeTwoFactorStep(f.userID, gomock.Any()).Return(true, nil)
		f.repository.EXPECT().ReplaceRecoveryCodes(f.userID, gomock.Len(totp.RecoveryCodeCount)).Return(nil)
		response, err := f.service.RegenerateRecoveryCodes(ctx, &authpb.RegenerateRecoveryCodesRequest{UserId: f.userID.String(), Code: f.code(t)})
		require.NoError(t, err)
		assert.Len(t, response.GetRecoveryCodes(), totp.RecoveryCodeCount)
	})
}

func TestGetTwoFactorStatus(t *testing.T) {
	f := newTwoFactorFixture(t, true)
	f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil)
	f.repository.EXPECT().CountRecoveryCodes(f.userID).Return(7, nil)
	response, err := f.service.GetTwoFactorStatus(context.Background(), &authpb.GetTwoFactorStatusRequest{UserId: f.userID.String()})
	require.NoError(t, err)
	assert.True(t, response.GetEnabled())
	assert.EqualValues(t, 7, response.GetRecoveryCodesRemaining())
}

func TestPasswordChangeUsesAuthenticator(t *testing.T) {
	f := newTwoFactorFixture(t, true)
	f.repository.EXPECT().GetTwoFactor(f.userID).Return(f.stored, true, nil).AnyTimes()
	f.userClient.EXPECT().GetUser(gomock.Any(), gomock.Any()).Return(&userpb.GetUserResponse{User: &userpb.User{Id: f.userID.String(), Email: "e"}}, nil)

	// No email is sent: the client is told to use the authenticator app
	generated, err := f.service.GenerateOTP(context.Background(), &authpb.GenerateOTPRequest{
		Identifier: f.userID.String(), Purpose: authpb.OtpPurpose_PASSWORD_CHANGE, Language: "en",
	})
	require.NoError(t, err)
	assert.Equal(t, OTPMethodTOTP, generated.GetMethod())
	assert.Empty(t, f.redis.Keys())

	f.repository.EXPECT().ConsumeTwoFactorStep(f.userID, gomock.Any()).Return(true, nil)
	validated, err := f.service.ValidateOTP(context.Background(), &authpb.ValidateOTPRequest{
		Identifier: f.userID.String(), Purpose: authpb.OtpPurpose_PASSWORD_CHANGE, Otp: f.code(t),
	})
	require.NoError(t, err)
	assert.NotEmpty(t, validated.GetRequestId())
}
