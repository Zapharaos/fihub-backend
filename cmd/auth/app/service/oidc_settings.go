package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const oidcSettingKey = "oidc"

// oidcSecretAAD binds the encrypted client secret to its setting
var oidcSecretAAD = []byte("app_settings:oidc:client_secret")

// storedOIDCSettings is the app_settings value: the settings without the secret, and the encrypted secret
type storedOIDCSettings struct {
	Settings json.RawMessage `json:"settings"`
	Secret   *crypto.Envelope `json:"secret,omitempty"`
}

// oidcSettingsFromEnv are the settings used until the admin saves them (OIDC_* configuration keys)
func oidcSettingsFromEnv() *authpb.OIDCSettings {
	viper.SetDefault("OIDC_REQUIRE_VERIFIED_EMAIL", true)
	viper.SetDefault("OIDC_SCOPES", "groups")
	return &authpb.OIDCSettings{
		Enabled:           viper.GetString("OIDC_ISSUER_URL") != "" && viper.GetString("OIDC_CLIENT_ID") != "",
		ProviderName:      viper.GetString("OIDC_PROVIDER_NAME"),
		IconUrl:           viper.GetString("OIDC_ICON_URL"),
		IssuerUrl:         viper.GetString("OIDC_ISSUER_URL"),
		ClientId:          viper.GetString("OIDC_CLIENT_ID"),
		ClientSecret:      viper.GetString("OIDC_CLIENT_SECRET"),
		RedirectUrl:       viper.GetString("OIDC_REDIRECT_URL"),
		AdditionalScopes:  splitList(viper.GetString("OIDC_SCOPES")),
		RoleClaim:         viper.GetString("OIDC_ROLES_CLAIM"),
		RoleMapping:       splitList(viper.GetString("OIDC_ROLE_MAPPING")),
		SkipEmailVerified: !viper.GetBool("OIDC_REQUIRE_VERIFIED_EMAIL"),
	}
}

// loadOIDCSettings returns the effective settings, secret included
func loadOIDCSettings() (*authpb.OIDCSettings, error) {
	value, found, err := repositories.R().GetSetting(oidcSettingKey)
	if err != nil {
		zap.L().Error("GetSetting", zap.String("key", oidcSettingKey), zap.Error(err))
		return nil, status.Error(codes.Internal, "settings-unavailable")
	}
	if !found {
		settings := oidcSettingsFromEnv()
		settings.ClientSecretSet = settings.GetClientSecret() != ""
		return settings, nil
	}

	var stored storedOIDCSettings
	settings := &authpb.OIDCSettings{}
	if err := json.Unmarshal([]byte(value), &stored); err != nil || json.Unmarshal(stored.Settings, settings) != nil {
		zap.L().Error("invalid stored OIDC settings", zap.Error(err))
		return nil, status.Error(codes.Internal, "settings-invalid")
	}
	if stored.Secret != nil {
		secret, err := crypto.K().Decrypt(*stored.Secret, oidcSecretAAD)
		if err != nil {
			zap.L().Error("decrypt OIDC client secret", zap.Error(err))
			return nil, status.Error(codes.Internal, "settings-invalid")
		}
		settings.ClientSecret = string(secret)
	}
	settings.ClientSecretSet = settings.GetClientSecret() != ""
	return settings, nil
}

// GetOIDCSettings returns the settings with the client secret. Internal: used by the API login flow only.
func (s *AuthService) GetOIDCSettings(_ context.Context, _ *authpb.GetOIDCSettingsRequest) (*authpb.OIDCSettings, error) {
	return loadOIDCSettings()
}

// GetOIDCAdminSettings returns the settings for the admin panel, without the client secret
func (s *AuthService) GetOIDCAdminSettings(ctx context.Context, _ *authpb.GetOIDCSettingsRequest) (*authpb.OIDCSettings, error) {
	if err := security.Facade().CheckPermission(ctx, "admin.settings.update"); err != nil {
		return nil, err
	}
	settings, err := loadOIDCSettings()
	if err != nil {
		return nil, err
	}
	settings.ClientSecret = ""
	return settings, nil
}

// SetOIDCSettings saves the settings. An empty client secret keeps the stored one.
func (s *AuthService) SetOIDCSettings(ctx context.Context, req *authpb.OIDCSettings) (*authpb.OIDCSettings, error) {
	if err := security.Facade().CheckPermission(ctx, "admin.settings.update"); err != nil {
		return nil, err
	}

	settings := proto.Clone(req).(*authpb.OIDCSettings)
	settings.IssuerUrl = strings.TrimRight(strings.TrimSpace(settings.GetIssuerUrl()), "/")
	settings.ClientId = strings.TrimSpace(settings.GetClientId())
	settings.RedirectUrl = strings.TrimSpace(settings.GetRedirectUrl())
	settings.IconUrl = strings.TrimSpace(settings.GetIconUrl())
	if icon := strings.ToLower(settings.GetIconUrl()); icon != "" && !strings.HasPrefix(icon, "https://") &&
		!strings.HasPrefix(icon, "http://") && !strings.HasPrefix(icon, "data:image/") {
		return nil, status.Error(codes.InvalidArgument, "oidc-icon-url-invalid")
	}
	settings.AdditionalScopes = cleanList(settings.GetAdditionalScopes())
	settings.AllowedRoles = cleanList(settings.GetAllowedRoles())
	settings.AdminRoles = cleanList(settings.GetAdminRoles())
	settings.RoleMapping = cleanList(settings.GetRoleMapping())
	if settings.GetEnabled() && (settings.GetIssuerUrl() == "" || settings.GetClientId() == "" || settings.GetRedirectUrl() == "") {
		return nil, status.Error(codes.InvalidArgument, "oidc-settings-incomplete")
	}
	for _, line := range settings.GetRoleMapping() {
		if from, to, ok := strings.Cut(line, ":"); !ok || strings.TrimSpace(from) == "" || strings.TrimSpace(to) == "" {
			return nil, status.Error(codes.InvalidArgument, "oidc-role-mapping-invalid")
		}
	}

	// Keep the stored secret when none is sent
	secret := settings.GetClientSecret()
	if secret == "" {
		current, err := loadOIDCSettings()
		if err != nil {
			return nil, err
		}
		secret = current.GetClientSecret()
	}
	settings.ClientSecret, settings.ClientSecretSet = "", false

	stored := storedOIDCSettings{}
	var err error
	if stored.Settings, err = json.Marshal(settings); err != nil {
		return nil, status.Error(codes.Internal, "settings-invalid")
	}
	if secret != "" {
		envelope, err := crypto.K().Encrypt([]byte(secret), oidcSecretAAD)
		if err != nil {
			zap.L().Error("encrypt OIDC client secret", zap.Error(err))
			return nil, status.Error(codes.Internal, "settings-unavailable")
		}
		stored.Secret = &envelope
	}
	value, _ := json.Marshal(stored)
	if err := repositories.R().SetSetting(oidcSettingKey, string(value)); err != nil {
		zap.L().Error("SetSetting", zap.String("key", oidcSettingKey), zap.Error(err))
		return nil, status.Error(codes.Internal, "settings-unavailable")
	}
	return s.GetOIDCAdminSettings(ctx, nil)
}

// splitList splits a comma or newline separated configuration value
func splitList(value string) []string {
	return cleanList(strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '\n' }))
}

// cleanList trims the entries and drops the empty ones
func cleanList(values []string) []string {
	out := []string{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
