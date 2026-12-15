package handlers

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

func TestMapRoles(t *testing.T) {
	viper.Set("OIDC_ROLE_MAPPING", "lldap_admin:superadmin, fihub_users:user,broken")
	t.Cleanup(func() { viper.Set("OIDC_ROLE_MAPPING", "") })

	managed, granted := mapRoles(map[string]any{"groups": []any{"fihub_users", "other"}})
	assert.Equal(t, []string{"superadmin", "user"}, managed)
	assert.Equal(t, []string{"user"}, granted)

	// Comma separated string claim
	_, granted = mapRoles(map[string]any{"groups": "lldap_admin,fihub_users"})
	assert.Equal(t, []string{"superadmin", "user"}, granted)

	// No groups: every managed role is removed
	_, granted = mapRoles(map[string]any{})
	assert.Empty(t, granted)
}

func TestOIDCUIRedirect(t *testing.T) {
	viper.Set("OIDC_UI_REDIRECT_URL", "https://fihub.example/dashboard")
	t.Cleanup(func() { viper.Set("OIDC_UI_REDIRECT_URL", "") })
	assert.Equal(t, "https://fihub.example/dashboard", oidcUIRedirect(""))
	assert.Equal(t, "https://fihub.example/auth?sso_error=signup-disabled", oidcUIRedirect("signup-disabled"))
}
