package handlers

import (
	"net/http"
	"net/http/httptest"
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
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil)
	assert.Equal(t, "https://fihub.example/dashboard", oidcUIRedirect(r, ""))
	assert.Equal(t, "https://fihub.example/auth?sso_error=signup-disabled", oidcUIRedirect(r, "signup-disabled"))
}

func TestOIDCMultipleURLs(t *testing.T) {
	callbacks := "http://localhost:8080/api/v1/auth/oidc/callback, https://fihub.local.example/api/v1/auth/oidc/callback"
	assert.Equal(t, "https://fihub.local.example/api/v1/auth/oidc/callback", pickURL(callbacks, "fihub.local.example"))
	assert.Equal(t, "http://localhost:8080/api/v1/auth/oidc/callback", pickURL(callbacks, "unknown.example"))
	assert.Equal(t, "", pickURL("", "x"))

	viper.Set("CORS_ALLOWED_ORIGIN", "http://localhost:4200,https://fihub.local.example")
	t.Cleanup(func() { viper.Set("CORS_ALLOWED_ORIGIN", "") })
	r := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil)
	r.Host = "internal:8080"
	r.Header.Set("X-Forwarded-Host", "fihub.local.example")
	// no UI configured: the CORS origin of the same host
	assert.Equal(t, "https://fihub.local.example/dashboard", oidcUIRedirect(r, ""))

	r.Header.Del("X-Forwarded-Host")
	r.Host = "localhost:8080"
	assert.Equal(t, "http://localhost:4200/dashboard", oidcUIRedirect(r, ""))

	viper.Set("OIDC_UI_REDIRECT_URL", "http://localhost:4200/dashboard,https://other.example/dashboard")
	t.Cleanup(func() { viper.Set("OIDC_UI_REDIRECT_URL", "") })
	r.Host = "other.example"
	assert.Equal(t, "https://other.example/dashboard", oidcUIRedirect(r, ""))
}
