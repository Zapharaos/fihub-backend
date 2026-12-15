package handlers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/authcookie"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/securitypb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// oidcStateCookie carries state, nonce and PKCE verifier between the login redirect and the callback
const oidcStateCookie = "fihub_oidc"

var (
	oidcMu        sync.Mutex
	oidcProviders = map[string]*oidc.Provider{} // by issuer, discovered once (retried after a failure)
)

// oidcSettings returns the single sign-on settings (admin panel, environment as defaults), nil when disabled
func oidcSettings(ctx context.Context) (*authpb.OIDCSettings, error) {
	settings, err := clients.C().Auth().GetOIDCSettings(ctx, &authpb.GetOIDCSettingsRequest{})
	if err != nil {
		return nil, err
	}
	if !settings.GetEnabled() || settings.GetIssuerUrl() == "" || settings.GetClientId() == "" {
		return nil, nil
	}
	return settings, nil
}

// oidcSetup returns the provider and the OAuth2 configuration of the settings
func oidcSetup(ctx context.Context, settings *authpb.OIDCSettings, host string) (*oidc.Provider, *oauth2.Config, error) {
	issuer := settings.GetIssuerUrl()
	key := issuer
	if settings.GetSkipIssuerCheck() {
		key += "|skip-issuer"
	}

	oidcMu.Lock()
	provider := oidcProviders[key]
	oidcMu.Unlock()
	if provider == nil {
		// Discovery must outlive the request: the provider keeps the context to refresh its keys
		discoveryCtx := context.WithoutCancel(ctx)
		if settings.GetSkipIssuerCheck() {
			discoveryCtx = oidc.InsecureIssuerURLContext(discoveryCtx, issuer)
		}
		var err error
		if provider, err = oidc.NewProvider(discoveryCtx, issuer); err != nil {
			return nil, nil, err
		}
		oidcMu.Lock()
		oidcProviders[key] = provider
		oidcMu.Unlock()
	}

	scopes := []string{oidc.ScopeOpenID, "email", "profile"}
	for _, scope := range settings.GetAdditionalScopes() {
		if !slices.Contains(scopes, scope) {
			scopes = append(scopes, scope)
		}
	}
	return provider, &oauth2.Config{
		ClientID:     settings.GetClientId(),
		ClientSecret: settings.GetClientSecret(),
		RedirectURL:  pickURL(settings.GetRedirectUrl(), host),
		Endpoint:     provider.Endpoint(),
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
	config := models.AuthConfig{SignupEnabled: settings.GetEnabled(), SignupLocked: settings.GetLocked()}
	if sso, err := oidcSettings(r.Context()); err == nil && sso != nil {
		config.OIDCEnabled, config.OIDCProviderName, config.OIDCIconURL = true, sso.GetProviderName(), sso.GetIconUrl()
	}
	render.JSON(w, r, config)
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
	// Permission admin.settings.update: checked by the auth service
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
	settings, err := oidcSettings(r.Context())
	if err != nil || settings == nil {
		http.NotFound(w, r)
		return
	}
	_, config, err := oidcSetup(r.Context(), settings, requestHost(r))
	if err != nil {
		zap.L().Error("OIDC discovery", zap.Error(err))
		http.Redirect(w, r, oidcUIRedirect(r, "provider-unavailable"), http.StatusFound)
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
	settings, err := oidcSettings(r.Context())
	if err != nil || settings == nil {
		http.NotFound(w, r)
		return
	}
	fail := func(reason string, err error) {
		zap.L().Warn("OIDC callback", zap.String("reason", reason), zap.Error(err))
		http.Redirect(w, r, oidcUIRedirect(r, reason), http.StatusFound)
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

	provider, config, err := oidcSetup(r.Context(), settings, requestHost(r))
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
	idToken, err := provider.Verifier(&oidc.Config{ClientID: config.ClientID, SkipIssuerCheck: settings.GetSkipIssuerCheck()}).Verify(r.Context(), rawIDToken)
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
	if verified, _ := claims["email_verified"].(bool); !verified && !settings.GetSkipEmailVerified() {
		fail("email-unverified", nil)
		return
	}

	// Access restricted to some provider roles
	roles := claimRoles(claims, settings.GetRoleClaim())
	if len(settings.GetAllowedRoles()) > 0 && !hasAny(roles, settings.GetAllowedRoles()) {
		fail("role-denied", nil)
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
	if managed, granted := mapRoles(roles, settings); len(managed) > 0 {
		_, err := clients.C().Security().SyncUserRoles(r.Context(), &securitypb.SyncUserRolesRequest{
			UserId: response.GetUserId(), ManagedRoles: managed, GrantedRoles: granted,
		})
		if err != nil {
			fail("role-sync-failed", err)
			return
		}
	}

	authcookie.Set(w, response.GetToken())
	http.Redirect(w, r, oidcUIRedirect(r, ""), http.StatusFound)
}

// superadminRole is the fihub role granted by the admin roles of the provider
const superadminRole = "superadmin"

// claimRoles reads the roles at a claim path ("groups", "realm_access.roles", "\\." for a literal dot):
// a list of strings or a comma separated string
func claimRoles(claims map[string]any, path string) []string {
	if path == "" {
		path = "groups"
	}
	var value any = claims
	for _, key := range splitClaimPath(path) {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}

	roles := []string{}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if role, ok := item.(string); ok {
				roles = append(roles, role)
			}
		}
	case string:
		for _, role := range strings.Split(v, ",") {
			if role = strings.TrimSpace(role); role != "" {
				roles = append(roles, role)
			}
		}
	}
	return roles
}

// splitClaimPath splits a claim path on the dots not escaped by a backslash
func splitClaimPath(path string) []string {
	parts, current := []string{}, strings.Builder{}
	for i := 0; i < len(path); i++ {
		switch {
		case path[i] == '\\' && i+1 < len(path) && path[i+1] == '.':
			current.WriteByte('.')
			i++
		case path[i] == '.':
			parts = append(parts, current.String())
			current.Reset()
		default:
			current.WriteByte(path[i])
		}
	}
	return append(parts, current.String())
}

// mapRoles returns the fihub roles driven by the provider (managed) and those the user must have (granted):
// the admin roles grant superadmin, the role mapping lines ("provider role:fihub role") grant any role
func mapRoles(roles []string, settings *authpb.OIDCSettings) (managed, granted []string) {
	if len(settings.GetAdminRoles()) > 0 {
		managed = append(managed, superadminRole)
		if hasAny(roles, settings.GetAdminRoles()) {
			granted = append(granted, superadminRole)
		}
	}
	for _, line := range settings.GetRoleMapping() {
		from, to, ok := strings.Cut(line, ":")
		from, to = strings.TrimSpace(from), strings.TrimSpace(to)
		if !ok || from == "" || to == "" {
			continue
		}
		if !slices.Contains(managed, to) {
			managed = append(managed, to)
		}
		if slices.Contains(roles, from) && !slices.Contains(granted, to) {
			granted = append(granted, to)
		}
	}
	return managed, granted
}

// hasAny reports whether one of the values is in the list
func hasAny(list, values []string) bool {
	for _, v := range values {
		if slices.Contains(list, v) {
			return true
		}
	}
	return false
}

// requestHost is the host the browser used (a proxy may rewrite Host): it only selects among configured URLs
func requestHost(r *http.Request) string {
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		return strings.TrimSpace(strings.Split(h, ",")[0])
	}
	return r.Host
}

// pickURL returns the URL of a comma separated list whose host is host, else the first one
func pickURL(list, host string) string {
	var first string
	for _, raw := range strings.Split(list, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if first == "" {
			first = raw
		}
		if u, err := url.Parse(raw); err == nil && strings.EqualFold(u.Host, host) {
			return raw
		}
	}
	return first
}

// oidcUIRedirect builds the UI page the callback redirects to (with ?sso_error=<reason> on failure).
// OIDC_UI_REDIRECT_URL may list several UIs (comma separated, picked by host); when unset, the dashboard of the
// CORS origin of the same host (else the first one) is used.
func oidcUIRedirect(r *http.Request, reason string) string {
	host := requestHost(r)
	target := pickURL(viper.GetString("OIDC_UI_REDIRECT_URL"), host)
	if target == "" {
		target = "http://localhost:4200/dashboard"
		if origin := pickURL(viper.GetString("CORS_ALLOWED_ORIGIN"), host); origin != "" && !strings.Contains(origin, "*") {
			target = strings.TrimSuffix(origin, "/") + "/dashboard"
		}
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

func oidcSettingsToModel(s *authpb.OIDCSettings) models.OIDCSettings {
	return models.OIDCSettings{
		Enabled: s.GetEnabled(), ProviderName: s.GetProviderName(), IssuerURL: s.GetIssuerUrl(), ClientID: s.GetClientId(),
		ClientSecretSet: s.GetClientSecretSet(), RedirectURL: s.GetRedirectUrl(), AdditionalScopes: s.GetAdditionalScopes(),
		RoleClaim: s.GetRoleClaim(), AllowedRoles: s.GetAllowedRoles(), AdminRoles: s.GetAdminRoles(),
		RoleMapping: s.GetRoleMapping(), SkipEmailVerified: s.GetSkipEmailVerified(), SkipIssuerCheck: s.GetSkipIssuerCheck(),
		IconURL: s.GetIconUrl(),
	}
}

// GetOIDCSettings godoc
//
//	@Id				GetOIDCSettings
//
//	@Summary		Single sign-on settings
//	@Description	Settings of the OpenID Connect provider (the client secret is never returned).
//	@Tags			Admin
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	models.OIDCSettings
//	@Failure		403	{string}	string	"Permission denied"
//	@Router			/api/v1/admin/settings/oidc [get]
func GetOIDCSettings(w http.ResponseWriter, r *http.Request) {
	// Permission admin.settings.update: checked by the auth service
	settings, err := clients.C().Auth().GetOIDCAdminSettings(r.Context(), &authpb.GetOIDCSettingsRequest{})
	if err != nil {
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, oidcSettingsToModel(settings))
}

// SetOIDCSettings godoc
//
//	@Id				SetOIDCSettings
//
//	@Summary		Update the single sign-on settings
//	@Description	Replaces the settings. An empty client_secret keeps the stored one.
//	@Tags			Admin
//	@Accept			json
//	@Produce		json
//	@Param			settings	body	models.OIDCSettings	true	"single sign-on settings"
//	@Security		Bearer
//	@Success		200	{object}	models.OIDCSettings
//	@Failure		400	{object}	render.ErrorResponse	"oidc-settings-incomplete, oidc-role-mapping-invalid"
//	@Failure		403	{string}	string	"Permission denied"
//	@Router			/api/v1/admin/settings/oidc [put]
func SetOIDCSettings(w http.ResponseWriter, r *http.Request) {
	var in models.OIDCSettings
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		render.BadRequest(w, r, errors.New("oidc-settings-invalid"))
		return
	}
	settings, err := clients.C().Auth().SetOIDCSettings(r.Context(), &authpb.OIDCSettings{
		Enabled: in.Enabled, ProviderName: in.ProviderName, IssuerUrl: in.IssuerURL, ClientId: in.ClientID,
		ClientSecret: in.ClientSecret, RedirectUrl: in.RedirectURL, AdditionalScopes: in.AdditionalScopes,
		RoleClaim: in.RoleClaim, AllowedRoles: in.AllowedRoles, AdminRoles: in.AdminRoles, RoleMapping: in.RoleMapping,
		SkipEmailVerified: in.SkipEmailVerified, SkipIssuerCheck: in.SkipIssuerCheck, IconUrl: in.IconURL,
	})
	if err != nil {
		if status.Code(err) == codes.InvalidArgument {
			render.BadRequest(w, r, errors.New(status.Convert(err).Message()))
			return
		}
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, oidcSettingsToModel(settings))
}
