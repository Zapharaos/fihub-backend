package handlers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/authcookie"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestGetImportTemplate tests the import template download
func TestGetImportTemplate(t *testing.T) {
	userID := uuid.New().String()

	t.Run("csv by default", func(t *testing.T) {
		rec := serveAs(t, http.MethodGet, "/t", "/t", handlers.GetImportTemplate, nil, "", userID, "")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Header().Get("Content-Type"), "csv")
		assert.Contains(t, rec.Header().Get("Content-Disposition"), "attachment")
		assert.Contains(t, rec.Body.String(), "AAPL")
	})

	t.Run("csv in french", func(t *testing.T) {
		rec := serveAs(t, http.MethodGet, "/t", "/t?lang=fr", handlers.GetImportTemplate, nil, "", userID, "")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.NotEmpty(t, rec.Body.String())
	})

	t.Run("xlsx", func(t *testing.T) {
		rec := serveAs(t, http.MethodGet, "/t", "/t?format=xlsx", handlers.GetImportTemplate, nil, "", userID, "")
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Header().Get("Content-Type"), "spreadsheetml")
		assert.True(t, len(rec.Body.Bytes()) > 4 && string(rec.Body.Bytes()[:2]) == "PK")
	})

	t.Run("invalid format", func(t *testing.T) {
		rec := serveAs(t, http.MethodGet, "/t", "/t?format=pdf", handlers.GetImportTemplate, nil, "", userID, "")
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})

	t.Run("unauthenticated", func(t *testing.T) {
		rec := serveAs(t, http.MethodGet, "/t", "/t", handlers.GetImportTemplate, nil, "", "", "")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}

// TestImportHandlersExtra tests the presets and the import list/delete error paths
func TestImportHandlersExtra(t *testing.T) {
	userID := uuid.New().String()
	id := uuid.New().String()
	ctrl := gomock.NewController(t)
	tc := mocks.NewMockTransactionServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc)))

	rec := serveAs(t, http.MethodGet, "/p", "/p", handlers.ListImportPresets, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	rec = serveAs(t, http.MethodGet, "/p", "/p", handlers.ListImportPresets, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	rec = serveAs(t, http.MethodGet, "/i", "/i", handlers.ListImports, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = serveAs(t, http.MethodGet, "/i", "/i?page=-1", handlers.ListImports, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveAs(t, http.MethodGet, "/i", "/i?page_size=x", handlers.ListImports, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	tc.EXPECT().ListImports(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "boom"))
	rec = serveAs(t, http.MethodGet, "/i", "/i", handlers.ListImports, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	tc.EXPECT().ListImports(gomock.Any(), gomock.Any()).Return(&transactionpb.ListImportsResponse{
		Imports: []*transactionpb.ImportRecord{{Id: id}}, Total: 1, Page: 1, PageSize: 25}, nil)
	rec = serveAs(t, http.MethodGet, "/i", "/i", handlers.ListImports, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)

	rec = serveAs(t, http.MethodDelete, "/i/{id}", "/i/x", handlers.DeleteImport, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveAs(t, http.MethodDelete, "/i/{id}", "/i/"+id, handlers.DeleteImport, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	tc.EXPECT().DeleteImport(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "import-not-found"))
	rec = serveAs(t, http.MethodDelete, "/i/{id}", "/i/"+id, handlers.DeleteImport, nil, "", userID, "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
	tc.EXPECT().DeleteImport(gomock.Any(), gomock.Any()).Return(&transactionpb.DeleteImportResponse{Deleted: 2}, nil)
	rec = serveAs(t, http.MethodDelete, "/i/{id}", "/i/"+id, handlers.DeleteImport, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "2", rec.Header().Get("X-Deleted-Transactions"))
}

// TestSessionAndTokenHandlersErrors tests the unauthenticated and error paths of the sessions and tokens endpoints
func TestSessionAndTokenHandlersErrors(t *testing.T) {
	userID, sid := uuid.New().String(), uuid.New().String()
	ctrl := gomock.NewController(t)
	auth := mocks.NewMockAuthServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))
	boom := status.Error(codes.Internal, "boom")

	// Unauthenticated
	for _, c := range []struct {
		method, pattern, target string
		h                       http.HandlerFunc
	}{
		{http.MethodDelete, "/s/{id}", "/s/" + sid, handlers.RevokeSession},
		{http.MethodDelete, "/s", "/s", handlers.RevokeOtherSessions},
		{http.MethodGet, "/t", "/t", handlers.ListMCPTokens},
		{http.MethodPost, "/t", "/t", handlers.CreateMCPToken},
		{http.MethodDelete, "/t/{id}", "/t/" + sid, handlers.RevokeMCPToken},
	} {
		rec := serveAs(t, c.method, c.pattern, c.target, c.h, nil, "", "", "")
		assert.Equal(t, http.StatusUnauthorized, rec.Code, c.target)
	}

	// Invalid ids
	rec := serveAs(t, http.MethodDelete, "/s/{id}", "/s/x", handlers.RevokeSession, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveAs(t, http.MethodDelete, "/t/{id}", "/t/x", handlers.RevokeMCPToken, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Service errors
	auth.EXPECT().ListSessions(gomock.Any(), gomock.Any()).Return(nil, boom)
	rec = serveAs(t, http.MethodGet, "/s", "/s", handlers.ListSessions, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	auth.EXPECT().RevokeOtherSessions(gomock.Any(), gomock.Any()).Return(nil, boom)
	rec = serveAs(t, http.MethodDelete, "/s", "/s", handlers.RevokeOtherSessions, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	auth.EXPECT().ListMCPTokens(gomock.Any(), gomock.Any()).Return(nil, boom)
	rec = serveAs(t, http.MethodGet, "/t", "/t", handlers.ListMCPTokens, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	auth.EXPECT().CreateMCPToken(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "mcp-token-name-invalid"))
	rec = serveAs(t, http.MethodPost, "/t", "/t", handlers.CreateMCPToken, []byte(`{"name":""}`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	auth.EXPECT().RevokeMCPToken(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "token-not-found"))
	rec = serveAs(t, http.MethodDelete, "/t/{id}", "/t/"+sid, handlers.RevokeMCPToken, nil, "", userID, "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

// TestLogout tests that logging out closes the session of the cookie (best effort)
func TestLogout(t *testing.T) {
	handlers.ReplaceGlobals(handlers.NewUtils())
	ctrl := gomock.NewController(t)
	auth := mocks.NewMockAuthServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))
	userID, sid := uuid.New().String(), uuid.New().String()

	logout := func(withCookie bool) int {
		req := httptest.NewRequest(http.MethodPost, "/logout", nil)
		if withCookie {
			req.AddCookie(&http.Cookie{Name: authcookie.Name, Value: "tok"})
		}
		rec := httptest.NewRecorder()
		handlers.Logout(rec, req.WithContext(context.Background()))
		return rec.Code
	}

	// No cookie : nothing to revoke
	assert.Equal(t, http.StatusNoContent, logout(false))

	// Token invalid
	auth.EXPECT().ValidateToken(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Unauthenticated, "x"))
	assert.Equal(t, http.StatusNoContent, logout(true))

	// Token without session (legacy)
	auth.EXPECT().ValidateToken(gomock.Any(), gomock.Any()).Return(&authpb.ValidateTokenResponse{UserId: userID}, nil)
	assert.Equal(t, http.StatusNoContent, logout(true))

	// Session revoked
	auth.EXPECT().ValidateToken(gomock.Any(), gomock.Any()).Return(&authpb.ValidateTokenResponse{UserId: userID, SessionId: sid}, nil)
	auth.EXPECT().RevokeSession(gomock.Any(), &authpb.RevokeSessionRequest{UserId: userID, SessionId: sid}).Return(&authpb.RevokeSessionResponse{Success: true}, nil)
	assert.Equal(t, http.StatusNoContent, logout(true))

	// Revocation failure is tolerated
	auth.EXPECT().ValidateToken(gomock.Any(), gomock.Any()).Return(&authpb.ValidateTokenResponse{UserId: userID, SessionId: sid}, nil)
	auth.EXPECT().RevokeSession(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "boom"))
	assert.Equal(t, http.StatusNoContent, logout(true))
}

// TestNotificationHandlersErrors tests the unauthenticated and error paths of the notifications endpoints
func TestNotificationHandlersErrors(t *testing.T) {
	userID, id := uuid.New().String(), uuid.New().String()
	ctrl := gomock.NewController(t)
	client := mocks.NewMockNotificationServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithNotificationClient(client)))
	boom := status.Error(codes.Internal, "boom")

	for _, c := range []struct {
		method, pattern, target string
		h                       http.HandlerFunc
	}{
		{http.MethodGet, "/n", "/n", handlers.ListNotifications},
		{http.MethodGet, "/n", "/n", handlers.CountUnreadNotifications},
		{http.MethodPut, "/n/{id}/read", "/n/" + id + "/read", handlers.MarkNotificationRead},
		{http.MethodPut, "/n", "/n", handlers.MarkAllNotificationsRead},
		{http.MethodDelete, "/n/{id}", "/n/" + id, handlers.DeleteNotification},
	} {
		rec := serveAs(t, c.method, c.pattern, c.target, c.h, nil, "", "", "")
		assert.Equal(t, http.StatusUnauthorized, rec.Code, c.target)
	}

	rec := serveAs(t, http.MethodGet, "/n", "/n?page_size=0", handlers.ListNotifications, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveAs(t, http.MethodPut, "/n/{id}/read", "/n/x/read", handlers.MarkNotificationRead, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveAs(t, http.MethodDelete, "/n/{id}", "/n/x", handlers.DeleteNotification, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	client.EXPECT().ListNotifications(gomock.Any(), gomock.Any()).Return(nil, boom)
	rec = serveAs(t, http.MethodGet, "/n", "/n", handlers.ListNotifications, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	client.EXPECT().CountUnreadNotifications(gomock.Any(), gomock.Any()).Return(nil, boom)
	rec = serveAs(t, http.MethodGet, "/n", "/n", handlers.CountUnreadNotifications, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	client.EXPECT().MarkNotificationRead(gomock.Any(), gomock.Any()).Return(nil, boom)
	rec = serveAs(t, http.MethodPut, "/n/{id}/read", "/n/"+id+"/read", handlers.MarkNotificationRead, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	client.EXPECT().MarkAllNotificationsRead(gomock.Any(), gomock.Any()).Return(nil, boom)
	rec = serveAs(t, http.MethodPut, "/n", "/n", handlers.MarkAllNotificationsRead, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	client.EXPECT().DeleteNotification(gomock.Any(), gomock.Any()).Return(&notificationpb.DeleteNotificationResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodDelete, "/n/{id}", "/n/"+id, handlers.DeleteNotification, nil, "", userID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

// TestUserPreferencesAndAvatarErrors tests the unauthenticated and error paths of the avatar and preferences endpoints
func TestUserPreferencesAndAvatarErrors(t *testing.T) {
	userID := uuid.New().String()
	ctrl := gomock.NewController(t)
	client := mocks.NewMockUserServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithUserClient(client)))

	rec := serveAs(t, http.MethodPut, "/p", "/p", handlers.UpdateUserPreferences, []byte(`{}`), "application/json", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = serveAs(t, http.MethodPut, "/p", "/p", handlers.UpdateUserPreferences, []byte(`{`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	rec = serveAs(t, http.MethodDelete, "/a", "/a", handlers.DeleteUserAvatar, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	client.EXPECT().DeleteUserAvatar(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "boom"))
	rec = serveAs(t, http.MethodDelete, "/a", "/a", handlers.DeleteUserAvatar, nil, "", userID, "")
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	rec = serveAs(t, http.MethodPost, "/a", "/a", handlers.UploadUserAvatar, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	client.EXPECT().SetUserAvatar(gomock.Any(), gomock.Any()).Return(&userpb.SetUserAvatarResponse{User: &userpb.User{Id: userID}}, nil).AnyTimes()
}
