package handlers

import (
	"testing"

	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

func TestClaimRoles(t *testing.T) {
	claims := map[string]any{
		"groups":       []any{"fihub_users", "lldap_admin", 3},
		"realm_access": map[string]any{"roles": []any{"admin"}},
		"a.b":          "x, y",
	}
	assert.Equal(t, []string{"fihub_users", "lldap_admin"}, claimRoles(claims, ""))
	assert.Equal(t, []string{"admin"}, claimRoles(claims, "realm_access.roles"))
	assert.Equal(t, []string{"x", "y"}, claimRoles(claims, `a\.b`))
	assert.Empty(t, claimRoles(claims, "missing.path"))
}

func TestMapRoles(t *testing.T) {
	settings := &authpb.OIDCSettings{
		AdminRoles:  []string{"lldap_admin"},
		RoleMapping: []string{"fihub_users:user", "broken"},
	}

	managed, granted := mapRoles([]string{"fihub_users"}, settings)
	assert.Equal(t, []string{"superadmin", "user"}, managed)
	assert.Equal(t, []string{"user"}, granted)

	_, granted = mapRoles([]string{"lldap_admin", "fihub_users"}, settings)
	assert.Equal(t, []string{"superadmin", "user"}, granted)

	// No admin roles: superadmin is not managed (kept as assigned by hand)
	managed, _ = mapRoles(nil, &authpb.OIDCSettings{})
	assert.Empty(t, managed)

	assert.True(t, hasAny([]string{"a", "b"}, []string{"c", "b"}))
	assert.False(t, hasAny([]string{"a"}, nil))
}

func TestOIDCUIRedirect(t *testing.T) {
	viper.Set("OIDC_UI_REDIRECT_URL", "https://fihub.example/dashboard")
	t.Cleanup(func() { viper.Set("OIDC_UI_REDIRECT_URL", "") })
	assert.Equal(t, "https://fihub.example/dashboard", oidcUIRedirect(""))
	assert.Equal(t, "https://fihub.example/auth?sso_error=signup-disabled", oidcUIRedirect("signup-disabled"))
}
