package service

import (
	"context"
	"strconv"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const signupSettingKey = "signup_enabled"

// ErrSignupDisabled is returned when a new account is refused because signups are disabled
var ErrSignupDisabled = status.Error(codes.PermissionDenied, "signup-disabled")

// signupLockedByConfig reports whether SIGNUP_ENABLED = "false" disables signups regardless of the admin setting
func signupLockedByConfig() bool {
	viper.SetDefault("SIGNUP_ENABLED", true)
	return !viper.GetBool("SIGNUP_ENABLED")
}

// signupSettings returns the effective signup settings
func signupSettings() (*authpb.SignupSettings, error) {
	if signupLockedByConfig() {
		return &authpb.SignupSettings{Enabled: false, Locked: true}, nil
	}
	value, found, err := repositories.R().GetSetting(signupSettingKey)
	if err != nil {
		zap.L().Error("GetSetting", zap.String("key", signupSettingKey), zap.Error(err))
		return nil, status.Error(codes.Internal, "settings-unavailable")
	}
	enabled, parseErr := strconv.ParseBool(value)
	return &authpb.SignupSettings{Enabled: !found || parseErr != nil || enabled}, nil
}

// requireSignupEnabled returns ErrSignupDisabled when no account may be created
func requireSignupEnabled() error {
	settings, err := signupSettings()
	if err != nil {
		return err
	}
	if !settings.GetEnabled() {
		return ErrSignupDisabled
	}
	return nil
}

// GetSignupSettings returns whether signups are enabled (public: the UI hides the signup links)
func (s *AuthService) GetSignupSettings(_ context.Context, _ *authpb.GetSignupSettingsRequest) (*authpb.SignupSettings, error) {
	return signupSettings()
}

// SetSignupEnabled stores the admin setting (permission admin.settings.update)
func (s *AuthService) SetSignupEnabled(ctx context.Context, req *authpb.SetSignupEnabledRequest) (*authpb.SignupSettings, error) {
	if err := security.Facade().CheckPermission(ctx, "admin.settings.update"); err != nil {
		return nil, err
	}
	if signupLockedByConfig() {
		return nil, status.Error(codes.FailedPrecondition, "signup-locked-by-config")
	}
	if err := repositories.R().SetSetting(signupSettingKey, strconv.FormatBool(req.GetEnabled())); err != nil {
		zap.L().Error("SetSetting", zap.String("key", signupSettingKey), zap.Error(err))
		return nil, status.Error(codes.Internal, "settings-unavailable")
	}
	return signupSettings()
}
