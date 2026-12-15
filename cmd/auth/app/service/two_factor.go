package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/database"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/totp"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	// TwoFactorChallengeLifetime is how long the user has to type the code after a successful password check
	TwoFactorChallengeLifetime = 5 * time.Minute
	// twoFactorChallengeAttempts is the number of codes accepted for one challenge before it is burnt
	twoFactorChallengeAttempts = 5
	// twoFactorUserFailures is the number of wrong codes accepted per user and window (all challenges together)
	twoFactorUserFailures      = 10
	twoFactorUserFailureWindow = 15 * time.Minute

	// TwoFactorIssuer is the default issuer displayed by authenticator apps (TOTP_ISSUER overrides it)
	TwoFactorIssuer = "Fihub"

	// Method values of GenerateOTPResponse
	OTPMethodEmail = "email"
	OTPMethodTOTP  = "totp"
)

var (
	ErrTwoFactorCodeInvalid      = errors.New("two-factor-code-invalid")
	ErrTwoFactorChallengeExpired = errors.New("two-factor-challenge-expired")
	ErrTwoFactorNotEnabled       = errors.New("two-factor-not-enabled")
	ErrTwoFactorTooManyAttempts  = errors.New("two-factor-too-many-attempts")
)

// twoFactorAAD binds an encrypted TOTP secret to its owner: a secret copied to another user does not decrypt
func twoFactorAAD(userID uuid.UUID) []byte {
	return []byte("totp:" + userID.String())
}

func twoFactorIssuer() string {
	if issuer := viper.GetString("TOTP_ISSUER"); issuer != "" {
		return issuer
	}
	return TwoFactorIssuer
}

// hashRecoveryCode returns the keyed hash of a recovery code (normalized first).
// Recovery codes carry ~49 bits of entropy: a keyed HMAC makes a database leak alone useless to brute force them.
func (s *AuthService) hashRecoveryCode(code string) string {
	mac := hmac.New(sha256.New, append([]byte("fihub-recovery-code:"), s.signingKey...))
	mac.Write([]byte(totp.NormalizeRecoveryCode(code)))
	return hex.EncodeToString(mac.Sum(nil))
}

func twoFactorRepository() (repositories.Repository, error) {
	repository := repositories.R()
	if repository == nil {
		return nil, status.Error(codes.Unavailable, "two-factor unavailable")
	}
	return repository, nil
}

func parseUserID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, status.Error(codes.InvalidArgument, "invalid user id")
	}
	return id, nil
}

// loadTwoFactor returns the configuration of a user and its decrypted secret
func loadTwoFactor(userID uuid.UUID) (models.TwoFactor, string, bool, error) {
	repository, err := twoFactorRepository()
	if err != nil {
		return models.TwoFactor{}, "", false, err
	}
	tf, found, err := repository.GetTwoFactor(userID)
	if err != nil {
		return models.TwoFactor{}, "", false, status.Error(codes.Internal, err.Error())
	}
	if !found {
		return models.TwoFactor{}, "", false, nil
	}
	keyring := crypto.K()
	if keyring == nil {
		return models.TwoFactor{}, "", false, status.Error(codes.Unavailable, "encryption keyring unavailable")
	}
	secret, err := keyring.Decrypt(tf.Envelope(), twoFactorAAD(userID))
	if err != nil {
		zap.L().Error("failed to decrypt the TOTP secret", zap.String("user_id", userID.String()), zap.Error(err))
		return models.TwoFactor{}, "", false, status.Error(codes.Internal, "failed to decrypt the two-factor secret")
	}
	return tf, string(secret), true, nil
}

// IsTwoFactorEnabled reports whether a user has confirmed a TOTP configuration
func IsTwoFactorEnabled(userID uuid.UUID) (bool, error) {
	repository, err := twoFactorRepository()
	if err != nil {
		return false, err
	}
	tf, found, err := repository.GetTwoFactor(userID)
	if err != nil {
		return false, status.Error(codes.Internal, err.Error())
	}
	return found && tf.Enabled(), nil
}

// verifyTOTP checks an authenticator code against the user's enabled configuration and consumes its time step
func verifyTOTP(userID uuid.UUID, code string) error {
	tf, secret, found, err := loadTwoFactor(userID)
	if err != nil {
		return err
	}
	if !found || !tf.Enabled() {
		return status.Error(codes.FailedPrecondition, ErrTwoFactorNotEnabled.Error())
	}
	step, ok := totp.Validate(secret, code, time.Now(), tf.LastUsedStep)
	if !ok {
		return status.Error(codes.InvalidArgument, ErrTwoFactorCodeInvalid.Error())
	}
	consumed, err := repositories.R().ConsumeTwoFactorStep(userID, step)
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}
	if !consumed {
		// Same code replayed concurrently
		return status.Error(codes.InvalidArgument, ErrTwoFactorCodeInvalid.Error())
	}
	return nil
}

// verifySecondFactor accepts an authenticator code or, when allowRecovery, an unused recovery code (consumed)
func (s *AuthService) verifySecondFactor(userID uuid.UUID, code string, allowRecovery bool) (usedRecovery bool, err error) {
	if allowRecovery && totp.LooksLikeRecoveryCode(code) {
		enabled, err := IsTwoFactorEnabled(userID)
		if err != nil {
			return false, err
		}
		if !enabled {
			return false, status.Error(codes.FailedPrecondition, ErrTwoFactorNotEnabled.Error())
		}
		consumed, err := repositories.R().ConsumeRecoveryCode(userID, s.hashRecoveryCode(code))
		if err != nil {
			return false, status.Error(codes.Internal, err.Error())
		}
		if !consumed {
			return false, status.Error(codes.InvalidArgument, ErrTwoFactorCodeInvalid.Error())
		}
		return true, nil
	}
	return false, verifyTOTP(userID, code)
}

// newRecoveryCodes generates recovery codes and their hashes
func (s *AuthService) newRecoveryCodes() ([]string, []string, error) {
	plain, err := totp.GenerateRecoveryCodes(totp.RecoveryCodeCount)
	if err != nil {
		return nil, nil, status.Error(codes.Internal, "failed to generate recovery codes")
	}
	hashes := make([]string, len(plain))
	for i, code := range plain {
		hashes[i] = s.hashRecoveryCode(code)
	}
	return plain, hashes, nil
}

/* ---------- Login challenge ---------- */

func twoFactorChallengeKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return "2fa:challenge:" + hex.EncodeToString(sum[:])
}

func twoFactorFailuresKey(userID string) string {
	return "2fa:failures:" + userID
}

// startTwoFactorChallenge stores a short-lived challenge proving the password step succeeded.
// Only the hash of the challenge token is used as key: a Redis dump does not reveal usable tokens.
// The email is kept with it: the second step has no session yet to look the user up with.
func startTwoFactorChallenge(ctx context.Context, userID uuid.UUID, email string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", status.Error(codes.Internal, "failed to create the challenge")
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	key := twoFactorChallengeKey(token)

	pipe := database.DB().Redis().Client.TxPipeline()
	pipe.HSet(ctx, key, "user_id", userID.String(), "email", email, "attempts", 0)
	pipe.Expire(ctx, key, TwoFactorChallengeLifetime)
	if _, err := pipe.Exec(ctx); err != nil {
		zap.L().Error("failed to store the two-factor challenge", zap.Error(err))
		return "", status.Error(codes.Internal, "failed to create the challenge")
	}
	return token, nil
}

// VerifyTwoFactorLogin completes a login started by GenerateToken for a user having two-factor authentication enabled
func (s *AuthService) VerifyTwoFactorLogin(ctx context.Context, req *authpb.VerifyTwoFactorLoginRequest) (*authpb.GenerateTokenResponse, error) {
	if req.GetChallengeToken() == "" || req.GetCode() == "" {
		return nil, status.Error(codes.InvalidArgument, ErrTwoFactorCodeInvalid.Error())
	}
	client := database.DB().Redis().Client
	key := twoFactorChallengeKey(req.GetChallengeToken())

	challenge, err := client.HGetAll(ctx, key).Result()
	if err == nil && challenge["user_id"] == "" {
		err = redis.Nil
	}
	if errors.Is(err, redis.Nil) {
		return nil, status.Error(codes.Unauthenticated, ErrTwoFactorChallengeExpired.Error())
	}
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to read the challenge")
	}
	rawUserID, email := challenge["user_id"], challenge["email"]
	userID, err := parseUserID(rawUserID)
	if err != nil {
		return nil, err
	}

	// Per user brute force protection, across challenges (the per IP rate limit of the API applies too)
	failuresKey := twoFactorFailuresKey(rawUserID)
	if failures, _ := client.Get(ctx, failuresKey).Int(); failures >= twoFactorUserFailures {
		client.Del(ctx, key)
		return nil, status.Error(codes.ResourceExhausted, ErrTwoFactorTooManyAttempts.Error())
	}

	// Count the attempt before checking it: concurrent guesses cannot exceed the limit
	attempts, err := client.HIncrBy(ctx, key, "attempts", 1).Result()
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to update the challenge")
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
			logLoginFailure(email, req.GetUserAgent(), req.GetIpAddress())
		}
		return nil, err
	}

	// The challenge is single use
	client.Del(ctx, key, failuresKey)

	token, err := s.startSession(ctx, models.User{ID: userID, Email: email}, req.GetUserAgent(), req.GetIpAddress())
	if err != nil {
		return nil, err
	}

	if usedRecovery {
		notifications.Notify(userID, models.NotificationTwoFactorRecoveryUsed, nil)
	}
	return &authpb.GenerateTokenResponse{Token: token}, nil
}

/* ---------- Settings ---------- */

// GetTwoFactorStatus returns whether two-factor authentication is enabled and the number of unused recovery codes
func (s *AuthService) GetTwoFactorStatus(_ context.Context, req *authpb.GetTwoFactorStatusRequest) (*authpb.GetTwoFactorStatusResponse, error) {
	userID, err := parseUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	repository, err := twoFactorRepository()
	if err != nil {
		return nil, err
	}
	tf, found, err := repository.GetTwoFactor(userID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	response := &authpb.GetTwoFactorStatusResponse{}
	if !found || !tf.Enabled() {
		return response, nil
	}
	remaining, err := repository.CountRecoveryCodes(userID)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	response.Enabled = true
	response.EnabledAt = timestamppb.New(*tf.EnabledAt)
	response.RecoveryCodesRemaining = int32(remaining)
	return response, nil
}

// BeginTwoFactorSetup generates a new secret (pending until confirmed) and the QR code to scan it
func (s *AuthService) BeginTwoFactorSetup(ctx context.Context, req *authpb.BeginTwoFactorSetupRequest) (*authpb.BeginTwoFactorSetupResponse, error) {
	userID, err := parseUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	repository, err := twoFactorRepository()
	if err != nil {
		return nil, err
	}
	keyring := crypto.K()
	if keyring == nil {
		return nil, status.Error(codes.Unavailable, "encryption keyring unavailable")
	}

	// The account name displayed by the authenticator app
	user, err := s.userClient.GetUser(grpcutil.PropagateContextMetadata(ctx), &userpb.GetUserRequest{Id: req.GetUserId()})
	if err != nil {
		zap.L().Error("userClient.GetUser", zap.Error(err))
		return nil, err
	}

	secret, err := totp.GenerateSecret()
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to generate the secret")
	}
	envelope, err := keyring.Encrypt([]byte(secret), twoFactorAAD(userID))
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to encrypt the secret")
	}
	tf := models.TwoFactor{UserID: userID}
	tf.SetEnvelope(envelope)
	if err = repository.SavePendingTwoFactor(tf); err != nil {
		if errors.Is(err, repositories.ErrTwoFactorAlreadyEnabled) {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}
		return nil, status.Error(codes.Internal, err.Error())
	}

	uri := totp.URI(twoFactorIssuer(), user.GetUser().GetEmail(), secret)
	qr, err := totp.QRCodeDataURI(uri)
	if err != nil {
		return nil, status.Error(codes.Internal, fmt.Sprintf("failed to render the QR code: %v", err))
	}
	return &authpb.BeginTwoFactorSetupResponse{Secret: secret, OtpauthUri: uri, QrCode: qr}, nil
}

// ConfirmTwoFactorSetup enables two-factor authentication once the user typed a valid code, and returns the recovery codes
func (s *AuthService) ConfirmTwoFactorSetup(_ context.Context, req *authpb.ConfirmTwoFactorSetupRequest) (*authpb.RecoveryCodesResponse, error) {
	userID, err := parseUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	tf, secret, found, err := loadTwoFactor(userID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, status.Error(codes.FailedPrecondition, repositories.ErrTwoFactorNotFound.Error())
	}
	if tf.Enabled() {
		return nil, status.Error(codes.FailedPrecondition, repositories.ErrTwoFactorAlreadyEnabled.Error())
	}
	step, ok := totp.Validate(secret, req.GetCode(), time.Now(), tf.LastUsedStep)
	if !ok {
		return nil, status.Error(codes.InvalidArgument, ErrTwoFactorCodeInvalid.Error())
	}

	plain, hashes, err := s.newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	if err = repositories.R().EnableTwoFactor(userID, step, hashes); err != nil {
		if errors.Is(err, repositories.ErrTwoFactorNotFound) {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}
		return nil, status.Error(codes.Internal, err.Error())
	}

	notifications.Notify(userID, models.NotificationTwoFactorEnabled, nil)
	return &authpb.RecoveryCodesResponse{RecoveryCodes: plain}, nil
}

// DisableTwoFactor turns two-factor authentication off; it requires an authenticator code or a recovery code
func (s *AuthService) DisableTwoFactor(_ context.Context, req *authpb.DisableTwoFactorRequest) (*authpb.DisableTwoFactorResponse, error) {
	userID, err := parseUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if _, err = s.verifySecondFactor(userID, req.GetCode(), true); err != nil {
		return nil, err
	}
	if err = repositories.R().DeleteTwoFactor(userID); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	notifications.Notify(userID, models.NotificationTwoFactorDisabled, nil)
	return &authpb.DisableTwoFactorResponse{Success: true}, nil
}

// RegenerateRecoveryCodes invalidates the recovery codes and returns new ones; it requires an authenticator code
func (s *AuthService) RegenerateRecoveryCodes(_ context.Context, req *authpb.RegenerateRecoveryCodesRequest) (*authpb.RecoveryCodesResponse, error) {
	userID, err := parseUserID(req.GetUserId())
	if err != nil {
		return nil, err
	}
	if _, err = s.verifySecondFactor(userID, req.GetCode(), false); err != nil {
		return nil, err
	}
	plain, hashes, err := s.newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	if err = repositories.R().ReplaceRecoveryCodes(userID, hashes); err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &authpb.RecoveryCodesResponse{RecoveryCodes: plain}, nil
}
