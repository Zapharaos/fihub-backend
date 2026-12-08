package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/server"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
)

// TestAuthMiddleware_SessionAndPersonalAccessToken tests the session ID in the context and the personal access token restrictions
func TestAuthMiddleware_SessionAndPersonalAccessToken(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		response   *authpb.ValidateTokenResponse
		expectCode int
		expectSess string
	}{
		{"session id is exposed", "/api/v1/transaction", &authpb.ValidateTokenResponse{UserId: "u", SessionId: "s1"}, http.StatusOK, "s1"},
		{"token without session", "/api/v1/transaction", &authpb.ValidateTokenResponse{UserId: "u"}, http.StatusOK, ""},
		{"personal access token reads data", "/api/v1/transaction", &authpb.ValidateTokenResponse{UserId: "u", PersonalAccessToken: true}, http.StatusOK, ""},
		{"personal access token cannot list sessions", "/api/v1/user/me/sessions", &authpb.ValidateTokenResponse{UserId: "u", PersonalAccessToken: true}, http.StatusForbidden, ""},
		{"personal access token cannot manage tokens", "/api/v1/user/me/mcp/tokens", &authpb.ValidateTokenResponse{UserId: "u", PersonalAccessToken: true}, http.StatusForbidden, ""},
		{"personal access token cannot change the password", "/api/v1/user/me/password", &authpb.ValidateTokenResponse{UserId: "u", PersonalAccessToken: true}, http.StatusForbidden, ""},
		{"a session token manages its sessions", "/api/v1/user/me/sessions", &authpb.ValidateTokenResponse{UserId: "u", SessionId: "s1"}, http.StatusOK, "s1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			authClient := mocks.NewMockAuthServiceClient(ctrl)
			authClient.EXPECT().ValidateToken(gomock.Any(), gomock.Any()).Return(tt.response, nil)
			clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(authClient)))

			var session any
			handler := AuthMiddleware(server.Config{Security: true})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				session = r.Context().Value(app.ContextKeySessionID)
			}))
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			req.Header.Set("Authorization", "Bearer some-token")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assert.Equal(t, tt.expectCode, rec.Code)
			if tt.expectCode == http.StatusOK {
				assert.Equal(t, tt.expectSess, session)
			}
		})
	}
}
