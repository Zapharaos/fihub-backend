package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"github.com/Zapharaos/fihub-backend/internal/app"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// serveAs runs a request through a router mounting the handler, as the authenticated user (and session)
func serveAs(t *testing.T, method, pattern, target string, handler http.HandlerFunc, body []byte, contentType, userID, sessionID string) *httptest.ResponseRecorder {
	t.Helper()
	handlers.ReplaceGlobals(handlers.NewUtils())
	router := chi.NewRouter()
	router.MethodFunc(method, pattern, handler)

	req := httptest.NewRequest(method, target, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	ctx := req.Context()
	if userID != "" {
		ctx = context.WithValue(ctx, app.ContextKeyUserID, userID)
	}
	ctx = context.WithValue(ctx, app.ContextKeySessionID, sessionID)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// TestSessionHandlers tests the sessions endpoints
func TestSessionHandlers(t *testing.T) {
	userID, current, other := uuid.New().String(), uuid.New().String(), uuid.New().String()
	ctrl := gomock.NewController(t)
	auth := mocks.NewMockAuthServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))

	// List : the current session of the token is forwarded
	auth.EXPECT().ListSessions(gomock.Any(), &authpb.ListSessionsRequest{UserId: userID, CurrentSessionId: current}).Return(&authpb.ListSessionsResponse{
		Sessions: []*authpb.Session{{Id: current, UserAgent: "Firefox", IpAddress: "1.2.3.4", Current: true,
			CreatedAt: timestamppb.New(time.Now()), LastSeenAt: timestamppb.New(time.Now()), ExpiresAt: timestamppb.New(time.Now())}},
	}, nil)
	rec := serveAs(t, http.MethodGet, "/sessions", "/sessions", handlers.ListSessions, nil, "", userID, current)
	assert.Equal(t, http.StatusOK, rec.Code)
	var sessions []models.Session
	assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &sessions))
	assert.Len(t, sessions, 1)
	assert.True(t, sessions[0].Current)
	assert.Equal(t, "Firefox", sessions[0].UserAgent)

	// Unauthenticated
	rec = serveAs(t, http.MethodGet, "/sessions", "/sessions", handlers.ListSessions, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// The current session cannot be revoked
	rec = serveAs(t, http.MethodDelete, "/sessions/{id}", "/sessions/"+current, handlers.RevokeSession, nil, "", userID, current)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Revoke another one, then an unknown one
	auth.EXPECT().RevokeSession(gomock.Any(), &authpb.RevokeSessionRequest{UserId: userID, SessionId: other}).Return(&authpb.RevokeSessionResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodDelete, "/sessions/{id}", "/sessions/"+other, handlers.RevokeSession, nil, "", userID, current)
	assert.Equal(t, http.StatusNoContent, rec.Code)
	auth.EXPECT().RevokeSession(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "session-not-found"))
	rec = serveAs(t, http.MethodDelete, "/sessions/{id}", "/sessions/"+other, handlers.RevokeSession, nil, "", userID, current)
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Revoke the others
	auth.EXPECT().RevokeOtherSessions(gomock.Any(), &authpb.RevokeOtherSessionsRequest{UserId: userID, CurrentSessionId: current}).Return(&authpb.RevokeOtherSessionsResponse{Revoked: 2}, nil)
	rec = serveAs(t, http.MethodDelete, "/sessions", "/sessions", handlers.RevokeOtherSessions, nil, "", userID, current)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"count":2}`, rec.Body.String())
}

// TestMCPTokenHandlers tests the MCP tokens endpoints
func TestMCPTokenHandlers(t *testing.T) {
	userID := uuid.New().String()
	tokenID := uuid.New()
	ctrl := gomock.NewController(t)
	auth := mocks.NewMockAuthServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithAuthClient(auth)))

	// Create : the plaintext is returned in the response
	auth.EXPECT().CreateMCPToken(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *authpb.CreateMCPTokenRequest, _ ...any) (*authpb.CreateMCPTokenResponse, error) {
		assert.Equal(t, userID, req.GetUserId())
		assert.Equal(t, "Claude", req.GetName())
		assert.Equal(t, int32(30), req.GetExpiresDays())
		return &authpb.CreateMCPTokenResponse{
			Token:     &authpb.MCPToken{Id: tokenID.String(), Name: "Claude", CreatedAt: timestamppb.New(time.Now())},
			Plaintext: "fihub_mcp_secret",
		}, nil
	})
	rec := serveAs(t, http.MethodPost, "/tokens", "/tokens", handlers.CreateMCPToken, []byte(`{"name":"Claude","expires_days":30}`), "application/json", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	var created map[string]any
	assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.Equal(t, "fihub_mcp_secret", created["token"])
	assert.Equal(t, tokenID.String(), created["id"])
	assert.NotContains(t, created, "token_hash")

	// Create with an invalid body
	rec = serveAs(t, http.MethodPost, "/tokens", "/tokens", handlers.CreateMCPToken, []byte(`{`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// List : never exposes the token
	auth.EXPECT().ListMCPTokens(gomock.Any(), gomock.Any()).Return(&authpb.ListMCPTokensResponse{
		Tokens: []*authpb.MCPToken{{Id: tokenID.String(), Name: "Claude", CreatedAt: timestamppb.New(time.Now())}},
	}, nil)
	rec = serveAs(t, http.MethodGet, "/tokens", "/tokens", handlers.ListMCPTokens, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "fihub_mcp_")

	// Revoke
	auth.EXPECT().RevokeMCPToken(gomock.Any(), &authpb.RevokeMCPTokenRequest{UserId: userID, Id: tokenID.String()}).Return(&authpb.RevokeMCPTokenResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodDelete, "/tokens/{id}", "/tokens/"+tokenID.String(), handlers.RevokeMCPToken, nil, "", userID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)
}

// TestNotificationHandlers tests the notifications endpoints
func TestNotificationHandlers(t *testing.T) {
	userID := uuid.New().String()
	id := uuid.New()
	ctrl := gomock.NewController(t)
	client := mocks.NewMockNotificationServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithNotificationClient(client)))

	// List with pagination
	client.EXPECT().ListNotifications(gomock.Any(), &notificationpb.ListNotificationsRequest{UserId: userID, OnlyUnread: true, Page: 2, PageSize: 5}).
		Return(&notificationpb.ListNotificationsResponse{
			Notifications: []*notificationpb.Notification{{Id: id.String(), Type: "broker_linked", Data: `{"broker_name":"X"}`, CreatedAt: timestamppb.New(time.Now())}},
			Total:         6, Unread: 3, Page: 2, PageSize: 5,
		}, nil)
	rec := serveAs(t, http.MethodGet, "/n", "/n?unread=true&page=2&page_size=5", handlers.ListNotifications, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	var page models.NotificationPage
	assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	assert.Equal(t, int64(6), page.Total)
	assert.Equal(t, int64(3), page.Unread)
	assert.Len(t, page.Items, 1)
	assert.JSONEq(t, `{"broker_name":"X"}`, string(page.Items[0].Data))

	// Invalid pagination
	rec = serveAs(t, http.MethodGet, "/n", "/n?page=abc", handlers.ListNotifications, nil, "", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Unread counter
	client.EXPECT().CountUnreadNotifications(gomock.Any(), gomock.Any()).Return(&notificationpb.CountUnreadNotificationsResponse{Unread: 7}, nil)
	rec = serveAs(t, http.MethodGet, "/n", "/n", handlers.CountUnreadNotifications, nil, "", userID, "")
	assert.JSONEq(t, `{"unread":7}`, rec.Body.String())

	// Mark read, mark all, delete (not found)
	client.EXPECT().MarkNotificationRead(gomock.Any(), &notificationpb.MarkNotificationReadRequest{UserId: userID, Id: id.String()}).Return(&notificationpb.MarkNotificationReadResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodPut, "/n/{id}/read", "/n/"+id.String()+"/read", handlers.MarkNotificationRead, nil, "", userID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	client.EXPECT().MarkAllNotificationsRead(gomock.Any(), gomock.Any()).Return(&notificationpb.MarkAllNotificationsReadResponse{Updated: 3}, nil)
	rec = serveAs(t, http.MethodPut, "/n/read-all", "/n/read-all", handlers.MarkAllNotificationsRead, nil, "", userID, "")
	assert.JSONEq(t, `{"count":3}`, rec.Body.String())

	client.EXPECT().DeleteNotification(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "notification-not-found"))
	rec = serveAs(t, http.MethodDelete, "/n/{id}", "/n/"+id.String(), handlers.DeleteNotification, nil, "", userID, "")
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func multipartFile(t *testing.T, name string, data []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile(name, "a.png")
	assert.NoError(t, err)
	_, _ = part.Write(data)
	assert.NoError(t, writer.Close())
	return buf.Bytes(), writer.FormDataContentType()
}

// TestAvatarAndPreferencesHandlers tests the avatar and the preferences endpoints
func TestAvatarAndPreferencesHandlers(t *testing.T) {
	userID := uuid.New().String()
	ctrl := gomock.NewController(t)
	client := mocks.NewMockUserServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithUserClient(client)))
	png := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 16)...)

	// Upload
	client.EXPECT().SetUserAvatar(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *userpb.SetUserAvatarRequest, _ ...any) (*userpb.SetUserAvatarResponse, error) {
		assert.Equal(t, userID, req.GetId())
		assert.Equal(t, png, req.GetData())
		return &userpb.SetUserAvatarResponse{User: &userpb.User{Id: userID, HasAvatar: true}}, nil
	})
	body, contentType := multipartFile(t, "file", png)
	rec := serveAs(t, http.MethodPost, "/avatar", "/avatar", handlers.UploadUserAvatar, body, contentType, userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"has_avatar":true`)

	// Missing file field
	body, contentType = multipartFile(t, "other", png)
	rec = serveAs(t, http.MethodPost, "/avatar", "/avatar", handlers.UploadUserAvatar, body, contentType, userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Too large (5 MB max)
	body, contentType = multipartFile(t, "file", bytes.Repeat([]byte{1}, models.AvatarMaxBytes+1))
	rec = serveAs(t, http.MethodPost, "/avatar", "/avatar", handlers.UploadUserAvatar, body, contentType, userID, "")
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)

	// Invalid type reported by the service
	client.EXPECT().SetUserAvatar(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "avatar-invalid-type"))
	body, contentType = multipartFile(t, "file", []byte("text"))
	rec = serveAs(t, http.MethodPost, "/avatar", "/avatar", handlers.UploadUserAvatar, body, contentType, userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Download : headers and bytes
	client.EXPECT().GetUserAvatar(gomock.Any(), gomock.Any()).Return(&userpb.GetUserAvatarResponse{MimeType: "image/png", Data: png}, nil)
	rec = serveAs(t, http.MethodGet, "/avatar", "/avatar", handlers.GetUserAvatar, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image/png", rec.Header().Get("Content-Type"))
	assert.Equal(t, "private, max-age=300", rec.Header().Get("Cache-Control"))
	assert.Equal(t, png, rec.Body.Bytes())

	client.EXPECT().GetUserAvatar(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "Avatar not found"))
	rec = serveAs(t, http.MethodGet, "/avatar", "/avatar", handlers.GetUserAvatar, nil, "", userID, "")
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Delete
	client.EXPECT().DeleteUserAvatar(gomock.Any(), gomock.Any()).Return(&userpb.DeleteUserAvatarResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodDelete, "/avatar", "/avatar", handlers.DeleteUserAvatar, nil, "", userID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	// Preferences : omitted fields stay nil
	client.EXPECT().UpdateUserPreferences(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, req *userpb.UpdateUserPreferencesRequest, _ ...any) (*userpb.UpdateUserPreferencesResponse, error) {
		assert.Equal(t, "USD", req.GetAnalysisCurrency())
		assert.Nil(t, req.HideAmounts)
		return &userpb.UpdateUserPreferencesResponse{User: &userpb.User{Id: userID, AnalysisCurrency: "USD"}}, nil
	})
	rec = serveAs(t, http.MethodPut, "/p", "/p", handlers.UpdateUserPreferences, []byte(`{"analysis_currency":"USD"}`), "application/json", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"analysis_currency":"USD"`)

	client.EXPECT().UpdateUserPreferences(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "currency-invalid"))
	rec = serveAs(t, http.MethodPut, "/p", "/p", handlers.UpdateUserPreferences, []byte(`{"analysis_currency":"€"}`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}
