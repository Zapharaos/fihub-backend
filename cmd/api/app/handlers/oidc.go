package handlers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/authcookie"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// oidcStateCookie carries state, nonce and PKCE verifier between the login redirect and the callback
const oidcStateCookie = "fihub_oidc"

var (
	oidcMu       sync.Mutex
	oidcProvider *oidc.Provider
)

// oidcEnabled reports whether an OpenID Connect provider is configured
func oidcEnabled() bool {
	return viper.GetString("OIDC_ISSUER_URL") != "" && viper.GetString("OIDC_CLIENT_ID") != ""
}

// oidcSetup returns the provider (discovered once, retried after a failure) and the OAuth2 configuration
func oidcSetup(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	oidcMu.Lock()
	defer oidcMu.Unlock()
	if oidcProvider == nil {
		// Discovery must outlive the request: the provider keeps the context to refresh its keys
		provider, err := oidc.NewProvider(context.WithoutCancel(ctx), viper.GetString("OIDC_ISSUER_URL"))
		if err != nil {
			return nil, nil, err
		}
		oidcProvider = provider
	}
	scopes := strings.Fields(strings.ReplaceAll(viper.GetString("OIDC_SCOPES"), ",", " "))
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "email", "profile", "groups"}
	}
	return oidcProvider, &oauth2.Config{
		ClientID:     viper.GetString("OIDC_CLIENT_ID"),
		ClientSecret: viper.GetString("OIDC_CLIENT_SECRET"),
		RedirectURL:  viper.GetString("OIDC_REDIRECT_URL"),
		Endpoint:     oidcProvider.Endpoint(),
		Scopes:       scopes,
	}, nil
}

// AuthConfig godoc
//
//	@Id				AuthConfig
//
//	@Summary		Public authentication settings
//	@Description	Tells the login page whether signups are open and whether single sign-on is available.
//	@Tags			Auth
//	@Produce		json
//	@Success		200	{object}	models.AuthConfig
//	@Router			/api/v1/auth/config [get]
func AuthConfig(w http.ResponseWriter, r *http.Request) {
	settings, err := clients.C().Auth().GetSignupSettings(r.Context(), &authpb.GetSignupSettingsRequest{})
	if err != nil {
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, models.AuthConfig{
		SignupEnabled:    settings.GetEnabled(),
		SignupLocked:     settings.GetLocked(),
		OIDCEnabled:      oidcEnabled(),
		OIDCProviderName: viper.GetString("OIDC_PROVIDER_NAME"),
	})
}

// SetSignupEnabled godoc
//
//	@Id				SetSignupEnabled
//
//	@Summary		Enable or disable signups
//	@Description	Admin setting, without effect when SIGNUP_ENABLED = "false" in the auth service configuration.
//	@Tags			Admin
//	@Accept			json
//	@Produce		json
//	@Param			settings	body	models.SignupSettingsInput	true	"signup settings"
//	@Security		Bearer
//	@Success		200	{object}	models.AuthConfig
//	@Failure		403	{string}	string	"Permission denied"
//	@Failure		409	{object}	render.ErrorResponse	"Locked by the configuration"
//	@Router			/api/v1/admin/settings/signup [put]
func SetSignupEnabled(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	userUUID, err := uuid.Parse(userID)
	if err != nil || security.Facade().CheckPermission(r.Context(), "admin.settings.update", userUUID) != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	var input models.SignupSettingsInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Enabled == nil {
		render.BadRequest(w, r, errors.New("enabled-required"))
		return
	}

	if _, err := clients.C().Auth().SetSignupEnabled(r.Context(), &authpb.SetSignupEnabledRequest{Enabled: *input.Enabled}); err != nil {
		if status.Code(err) == codes.FailedPrecondition {
			render.Conflict(w, r, errors.New("signup-locked-by-config"))
			return
		}
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	AuthConfig(w, r)
}

// OIDCLogin godoc
//
//	@Id				OIDCLogin
//
//	@Summary		Start a single sign-on login
//	@Description	Redirects the browser to the OpenID Connect provider.
//	@Tags			Auth
//	@Success		302	"Redirect to the identity provider"
//	@Router			/api/v1/auth/oidc/login [get]
func OIDCLogin(w http.ResponseWriter, r *http.Request) {
	if !oidcEnabled() {
		http.NotFound(w, r)
		return
	}
	_, config, err := oidcSetup(r.Context())
	if err != nil {
		zap.L().Error("OIDC discovery", zap.Error(err))
		http.Redirect(w, r, oidcUIRedirect("provider-unavailable"), http.StatusFound)
		return
	}

	state, nonce, verifier := randomToken(), randomToken(), oauth2.GenerateVerifier()
	http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookie,
		Value:    state + "." + nonce + "." + verifier,
		Path:     "/",
		MaxAge:   int((10 * time.Minute).Seconds()),
		HttpOnly: true,
		Secure:   r.TLS != nil || viper.GetString("APP_ENV") == "production",
		// Lax: the provider sends the browser back with a cross-site top-level GET
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, config.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), http.StatusFound)
}

// OIDCCallback godoc
//
//	@Id				OIDCCallback
//
//	@Summary		Single sign-on callback
//	@Description	Verifies the provider's answer, opens a session (creating the user when signups are enabled),
//	@Description	syncs the roles mapped from the provider's groups, then redirects to the UI.
//	@Tags			Auth
//	@Success		302	"Redirect to the UI"
//	@Router			/api/v1/auth/oidc/callback [get]
func OIDCCallback(w http.ResponseWriter, r *http.Request) {
	if !oidcEnabled() {
		http.NotFound(w, r)
		return
	}
	fail := func(reason string, err error) {
		zap.L().Warn("OIDC callback", zap.String("reason", reason), zap.Error(err))
		http.Redirect(w, r, oidcUIRedirect(reason), http.StatusFound)
	}

	// Single use state cookie
	cookie, err := r.Cookie(oidcStateCookie)
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookie, Path: "/", MaxAge: -1})
	if err != nil {
		fail("state-invalid", err)
		return
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 3 || r.URL.Query().Get("state") != parts[0] {
		fail("state-invalid", nil)
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		fail("provider-denied", errors.New(e))
		return
	}

	provider, config, err := oidcSetup(r.Context())
	if err != nil {
		fail("provider-unavailable", err)
		return
	}
	oauthToken, err := config.Exchange(r.Context(), r.URL.Query().Get("code"), oauth2.VerifierOption(parts[2]))
	if err != nil {
		fail("exchange-failed", err)
		return
	}
	rawIDToken, _ := oauthToken.Extra("id_token").(string)
	idToken, err := provider.Verifier(&oidc.Config{ClientID: config.ClientID}).Verify(r.Context(), rawIDToken)
	if err != nil || idToken.Nonce != parts[1] {
		fail("token-invalid", err)
		return
	}

	claims := map[string]any{}
	if err := idToken.Claims(&claims); err != nil {
		fail("token-invalid", err)
		return
	}
	// Some providers only put email / groups in the userinfo answer: it fills the missing claims
	if info, err := provider.UserInfo(r.Context(), oauth2.StaticTokenSource(oauthToken)); err == nil {
		extra := map[string]any{}
		if info.Claims(&extra) == nil && (extra["sub"] == nil || extra["sub"] == claims["sub"]) {
			for k, v := range extra {
				if _, ok := claims[k]; !ok {
					claims[k] = v
				}
			}
		}
	}

	email, _ := claims["email"].(string)
	if email == "" {
		fail("email-missing", nil)
		return
	}
	// An unverified email could take over the local account using it
	viper.SetDefault("OIDC_REQUIRE_VERIFIED_EMAIL", true)
	if verified, _ := claims["email_verified"].(bool); !verified && viper.GetBool("OIDC_REQUIRE_VERIFIED_EMAIL") {
		fail("email-unverified", nil)
		return
	}

	firstName, _ := claims["given_name"].(string)
	lastName, _ := claims["family_name"].(string)
	if firstName == "" && lastName == "" {
		firstName, _ = claims["name"].(string)
	}
	response, err := clients.C().Auth().GenerateExternalToken(r.Context(), &authpb.GenerateExternalTokenRequest{
		Email:     email,
		FirstName: truncateRunes(firstName, models.NameMaxLength),
		LastName:  truncateRunes(lastName, models.NameMaxLength),
		UserAgent: r.UserAgent(),
		IpAddress: clientIP(r),
	})
	if err != nil {
		if status.Code(err) == codes.PermissionDenied {
			fail("signup-disabled", err)
			return
		}
		fail("login-failed", err)
		return
	}

	// Role sync: the provider is the source of truth for the mapped roles
	if managed, granted := mapRoles(claims); len(managed) > 0 {
		_, err := clients.C().Security().SyncUserRoles(r.Context(), &securitypb.SyncUserRolesRequest{
			UserId: response.GetUserId(), ManagedRoles: managed, GrantedRoles: granted,
		})
		if err != nil {
			fail("role-sync-failed", err)
			return
		}
	}

	authcookie.Set(w, response.GetToken())
	http.Redirect(w, r, oidcUIRedirect(""), http.StatusFound)
}

// mapRoles reads OIDC_ROLE_MAPPING ("group:role,group:role") and returns every mapped role and those granted
// by the groups claim (OIDC_ROLES_CLAIM, default "groups": a list or a comma separated string)
func mapRoles(claims map[string]any) (managed, granted []string) {
	claimName := viper.GetString("OIDC_ROLES_CLAIM")
	if claimName == "" {
		claimName = "groups"
	}
	groups := map[string]bool{}
	switch v := claims[claimName].(type) {
	case []any:
		for _, g := range v {
			if s, ok := g.(string); ok {
				groups[s] = true
			}
		}
	case string:
		for _, g := range strings.Split(v, ",") {
			groups[strings.TrimSpace(g)] = true
		}
	}

	for _, pair := range strings.Split(viper.GetString("OIDC_ROLE_MAPPING"), ",") {
		group, role, ok := strings.Cut(strings.TrimSpace(pair), ":")
		if !ok || group == "" || role == "" {
			continue
		}
		managed = append(managed, role)
		if groups[group] {
			granted = append(granted, role)
		}
	}
	return managed, granted
}

// oidcUIRedirect builds the UI page the callback redirects to (with ?sso_error=<reason> on failure)
func oidcUIRedirect(reason string) string {
	target := viper.GetString("OIDC_UI_REDIRECT_URL")
	if target == "" {
		target = "http://localhost:4200/dashboard"
	}
	if reason == "" {
		return target
	}
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	// Failures land on the login page of the same UI
	u.Path = "/auth"
	q := url.Values{"sso_error": {reason}}
	u.RawQuery = q.Encode()
	return u.String()
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func truncateRunes(s string, n int) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > n {
		return string(r[:n])
	}
	return strings.TrimSpace(s)
}
