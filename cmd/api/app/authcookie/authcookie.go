// Package authcookie manages the HttpOnly cookie carrying the user's JWT for browser clients.
package authcookie

import (
	"net/http"
	"strings"
	"time"

	"github.com/spf13/viper"
)

const (
	// Name is the name of the cookie holding the JWT.
	Name = "fihub_token"
	// CSRFHeader is the custom header browser clients must send on state-changing requests
	// authenticated by cookie. Custom headers force a CORS preflight, which only allowed origins pass.
	CSRFHeader = "X-Requested-With"
	// CSRFHeaderValue is the expected value of CSRFHeader.
	CSRFHeaderValue = "fihub"
	// maxAge matches the JWT lifetime.
	maxAge = 12 * time.Hour
)

// secure reports whether the cookie must only be sent over HTTPS (AUTH_COOKIE_SECURE, default: true in production).
func secure() bool {
	if viper.IsSet("AUTH_COOKIE_SECURE") && viper.GetString("AUTH_COOKIE_SECURE") != "" {
		return viper.GetBool("AUTH_COOKIE_SECURE")
	}
	return viper.GetString("APP_ENV") == "production"
}

// sameSite reads AUTH_COOKIE_SAMESITE (strict, lax, none). Default: strict.
func sameSite() http.SameSite {
	switch strings.ToLower(viper.GetString("AUTH_COOKIE_SAMESITE")) {
	case "lax":
		return http.SameSiteLaxMode
	case "none":
		return http.SameSiteNoneMode
	default:
		return http.SameSiteStrictMode
	}
}

func build(value string, age int) *http.Cookie {
	return &http.Cookie{
		Name:     Name,
		Value:    value,
		Path:     "/",
		Domain:   viper.GetString("AUTH_COOKIE_DOMAIN"),
		MaxAge:   age,
		HttpOnly: true,
		Secure:   secure(),
		SameSite: sameSite(),
	}
}

// Set writes the authentication cookie.
func Set(w http.ResponseWriter, token string) {
	http.SetCookie(w, build(token, int(maxAge.Seconds())))
}

// Clear removes the authentication cookie.
func Clear(w http.ResponseWriter) {
	http.SetCookie(w, build("", -1))
}

// Get returns the token stored in the authentication cookie, if any.
func Get(r *http.Request) string {
	c, err := r.Cookie(Name)
	if err != nil {
		return ""
	}
	return c.Value
}

// IsSafeMethod reports whether the HTTP method does not change state (no CSRF check needed).
func IsSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

// HasCSRFHeader reports whether the request carries the expected anti-CSRF header.
func HasCSRFHeader(r *http.Request) bool {
	return r.Header.Get(CSRFHeader) == CSRFHeaderValue
}
