package middleware

import (
	"context"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/authcookie"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/server"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/grpcutil"
	"go.uber.org/zap"
	"net/http"
	"strings"
)

// extractToken extracts the token from the Authorization header.
// Both "Bearer <token>" and raw "<token>" values are accepted.
// Tokens passed in the query string are intentionally not supported: URLs leak into logs, history and Referer headers.
func extractToken(r *http.Request) string {
	token := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(token) > 7 && strings.EqualFold(token[:7], "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	return token
}

// credentialRoutes are the routes managing the credentials of the account (never reachable with a personal access token)
var credentialRoutes = []string{"/user/me/sessions", "/user/me/mcp", "/user/me/password"}

// isCredentialRoute reports whether the path targets one of the credentialRoutes
func isCredentialRoute(path string) bool {
	for _, route := range credentialRoutes {
		if strings.Contains(path, route) {
			return true
		}
	}
	return false
}

// AuthMiddleware is a middleware for authenticating requests.
func AuthMiddleware(config server.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// No auth in insecure mode
			if !config.Security {
				next.ServeHTTP(w, r)
				return
			}

			// Authorization header first (API clients), then HttpOnly cookie (browser clients)
			token := extractToken(r)
			if token == "" {
				token = authcookie.Get(r)
				// Cookie-based auth is exposed to CSRF: state-changing requests must carry a custom header,
				// which cross-origin pages cannot send without passing the CORS preflight.
				if token != "" && !authcookie.IsSafeMethod(r.Method) && !authcookie.HasCSRFHeader(r) {
					w.WriteHeader(http.StatusForbidden)
					return
				}
			}
			if token == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			userID := ""
			sessionID := ""
			personalAccessToken := false

			// Gateway mode: skip validation
			// WARNING: this is a security risk, don't use unless you know what you're doing.
			if config.GatewayMode {
				// Extract user ID from token
				response, err := clients.C().Auth().ExtractUserIDFromToken(r.Context(), &authpb.ExtractUserIDFromTokenRequest{
					Token: token,
				})
				if err != nil {
					zap.L().Error("ExtractUserID", zap.Error(err))
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				userID = response.GetUserId()
			} else {
				// Validate token
				response, err := clients.C().Auth().ValidateToken(r.Context(), &authpb.ValidateTokenRequest{
					Token: token,
				})
				if err != nil {
					zap.L().Error("ValidateToken", zap.Error(err))
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				userID = response.GetUserId()
				sessionID = response.GetSessionId()
				personalAccessToken = response.GetPersonalAccessToken()
			}

			// A personal access token (MCP client) must not be able to manage the credentials of the account
			if personalAccessToken && isCredentialRoute(r.URL.Path) {
				w.WriteHeader(http.StatusForbidden)
				return
			}

			// Setup metadata for gRPC clients as context
			ctx := grpcutil.AddUserIDToContextMetadata(r.Context(), userID)
			r = r.WithContext(ctx)

			// Set user ID in context
			ctx = context.WithValue(r.Context(), app.ContextKeyUserID, userID)
			ctx = context.WithValue(ctx, app.ContextKeySessionID, sessionID)
			ctx = context.WithValue(ctx, app.ContextKeyPersonalAccessToken, personalAccessToken)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
