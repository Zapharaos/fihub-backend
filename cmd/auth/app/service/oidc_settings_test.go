package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// memorySettings is an in-memory app_settings for the OIDC settings tests
func memorySettings(t *testing.T) map[string]string {
	ctrl := gomock.NewController(t)
	store := map[string]string{}
	repository := mocks.NewAuthRepository(ctrl)
	repository.EXPECT().GetSetting(gomock.Any()).DoAndReturn(func(key string) (string, bool, error) {
		v, ok := store[key]
		return v, ok, nil
	}).AnyTimes()
	repository.EXPECT().SetSetting(gomock.Any(), gomock.Any()).DoAndReturn(func(key, value string) error {
		store[key] = value
		return nil
	}).AnyTimes()
	t.Cleanup(repositories.ReplaceGlobals(repository))

	checker := mocks.NewMockPublicSecurityServiceClient(ctrl)
	checker.EXPECT().CheckPermission(gomock.Any(), gomock.Any()).Return(&securitypb.CheckPermissionResponse{HasPermission: true}, nil).AnyTimes()
	security.ReplaceGlobals(security.NewPublicSecurityFacadeWithGrpcClient(checker))

	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	keyring, err := crypto.NewKeyring(1, map[int][]byte{1: key})
	require.NoError(t, err)
	t.Cleanup(crypto.ReplaceGlobals(keyring))
	return store
}

func TestOIDCSettings_EnvDefaults(t *testing.T) {
	memorySettings(t)
	viper.Set("OIDC_ISSUER_URL", "https://auth.example")
	viper.Set("OIDC_CLIENT_ID", "fihub")
	viper.Set("OIDC_CLIENT_SECRET", "env-secret")
	t.Cleanup(func() {
		viper.Set("OIDC_ISSUER_URL", "")
		viper.Set("OIDC_CLIENT_ID", "")
		viper.Set("OIDC_CLIENT_SECRET", "")
	})

	got, err := NewAuthService(nil).GetOIDCSettings(context.Background(), nil)
	require.NoError(t, err)
	assert.True(t, got.GetEnabled())
	assert.Equal(t, "env-secret", got.GetClientSecret())
	assert.Equal(t, []string{"groups"}, got.GetAdditionalScopes())
}

func TestOIDCSettings_SaveEncryptsAndKeepsSecret(t *testing.T) {
	store := memorySettings(t)
	s := NewAuthService(nil)
	ctx := context.Background()

	saved, err := s.SetOIDCSettings(ctx, &authpb.OIDCSettings{
		Enabled: true, IssuerUrl: "https://auth.example/", ClientId: "fihub", ClientSecret: "s3cret",
		RedirectUrl: "http://localhost:8080/api/v1/auth/oidc/callback", AdminRoles: []string{" lldap_admin ", ""},
	})
	require.NoError(t, err)
	assert.Empty(t, saved.GetClientSecret(), "never returned to the admin panel")
	assert.True(t, saved.GetClientSecretSet())
	assert.Equal(t, "https://auth.example", saved.GetIssuerUrl())
	assert.Equal(t, []string{"lldap_admin"}, saved.GetAdminRoles())
	assert.False(t, strings.Contains(store[oidcSettingKey], "s3cret"), "secret stored encrypted")

	// Saved again without a secret: the stored one is kept
	_, err = s.SetOIDCSettings(ctx, &authpb.OIDCSettings{Enabled: true, IssuerUrl: "https://auth.example", ClientId: "fihub",
		RedirectUrl: "http://localhost:8080/api/v1/auth/oidc/callback", ProviderName: "Tinyauth"})
	require.NoError(t, err)
	internal, err := s.GetOIDCSettings(ctx, nil)
	require.NoError(t, err)
	assert.Equal(t, "s3cret", internal.GetClientSecret())
	assert.Equal(t, "Tinyauth", internal.GetProviderName())
}

func TestOIDCSettings_Validation(t *testing.T) {
	memorySettings(t)
	s := NewAuthService(nil)
	_, err := s.SetOIDCSettings(context.Background(), &authpb.OIDCSettings{Enabled: true})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = s.SetOIDCSettings(context.Background(), &authpb.OIDCSettings{RoleMapping: []string{"no-colon"}})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = s.SetOIDCSettings(context.Background(), &authpb.OIDCSettings{IconUrl: "javascript:alert(1)"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = s.SetOIDCSettings(context.Background(), &authpb.OIDCSettings{IconUrl: "https://auth.example/logo.svg"})
	assert.NoError(t, err)
}
