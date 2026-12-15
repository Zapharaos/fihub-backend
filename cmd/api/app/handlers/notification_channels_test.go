package handlers_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestNotificationChannelHandlers tests the catalog, channels and rules endpoints
func TestNotificationChannelHandlers(t *testing.T) {
	userID, id := uuid.New().String(), uuid.New()
	ctrl := gomock.NewController(t)
	client := mocks.NewMockNotificationServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithNotificationClient(client)))

	// Catalog
	rec := serveAs(t, http.MethodGet, "/catalog", "/catalog", handlers.GetNotificationCatalog, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	var catalog models.NotificationCatalog
	assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &catalog))
	assert.Len(t, catalog.Categories, 6)
	assert.Equal(t, "alerts", catalog.Categories[0].Key)

	// Create: the url is forwarded, only the masked one comes back
	channel := &notificationpb.NotificationChannel{Id: id.String(), Type: "discord", Name: "Alerts", UrlMasked: "https://discord.com/****abcd",
		Enabled: true, CreatedAt: timestamppb.New(time.Now())}
	client.EXPECT().CreateChannel(gomock.Any(), &notificationpb.SaveChannelRequest{UserId: userID, Type: "discord", Name: "Alerts",
		Url: "https://discord.com/api/webhooks/1/abcd", Enabled: true}).Return(channel, nil)
	body := []byte(`{"type":"discord","name":"Alerts","url":"https://discord.com/api/webhooks/1/abcd","enabled":true}`)
	rec = serveAs(t, http.MethodPost, "/channels", "/channels", handlers.CreateNotificationChannel, body, "application/json", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "webhooks/1")
	assert.Contains(t, rec.Body.String(), `"url_masked":"https://discord.com/****abcd"`)

	// Invalid body, invalid channel
	rec = serveAs(t, http.MethodPost, "/channels", "/channels", handlers.CreateNotificationChannel, []byte(`{`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	client.EXPECT().CreateChannel(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "notification-channel-invalid"))
	rec = serveAs(t, http.MethodPost, "/channels", "/channels", handlers.CreateNotificationChannel, []byte(`{"type":"x"}`), "application/json", userID, "")
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// List, update, test, delete
	client.EXPECT().ListChannels(gomock.Any(), &notificationpb.ListChannelsRequest{UserId: userID}).
		Return(&notificationpb.ListChannelsResponse{Channels: []*notificationpb.NotificationChannel{channel}}, nil)
	rec = serveAs(t, http.MethodGet, "/channels", "/channels", handlers.ListNotificationChannels, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	var channels []models.NotificationChannel
	assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &channels))
	assert.Len(t, channels, 1)

	client.EXPECT().UpdateChannel(gomock.Any(), &notificationpb.SaveChannelRequest{UserId: userID, Id: id.String(), Name: "New"}).Return(channel, nil)
	rec = serveAs(t, http.MethodPut, "/channels/{id}", "/channels/"+id.String(), handlers.UpdateNotificationChannel, []byte(`{"name":"New"}`), "application/json", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)

	client.EXPECT().TestChannel(gomock.Any(), &notificationpb.ChannelRequest{UserId: userID, Id: id.String()}).Return(&notificationpb.DeleteNotificationResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodPost, "/channels/{id}/test", "/channels/"+id.String()+"/test", handlers.TestNotificationChannel, nil, "", userID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)

	client.EXPECT().DeleteChannel(gomock.Any(), &notificationpb.ChannelRequest{UserId: userID, Id: id.String()}).Return(nil, status.Error(codes.NotFound, "notification-not-found"))
	rec = serveAs(t, http.MethodDelete, "/channels/{id}", "/channels/"+id.String(), handlers.DeleteNotificationChannel, nil, "", userID, "")
	assert.Equal(t, http.StatusNotFound, rec.Code)

	// Rules: the whole list is replaced
	rule := &notificationpb.NotificationRule{ScopeKind: "category", ScopeKey: "sync", ChannelId: id.String(), Enabled: true, Frequency: "daily"}
	client.EXPECT().ReplaceRules(gomock.Any(), &notificationpb.ReplaceRulesRequest{UserId: userID, Rules: []*notificationpb.NotificationRule{rule}}).
		Return(&notificationpb.RulesResponse{Rules: []*notificationpb.NotificationRule{rule}}, nil)
	body = []byte(`[{"scope_kind":"category","scope_key":"sync","channel_id":"` + id.String() + `","enabled":true,"frequency":"daily"}]`)
	rec = serveAs(t, http.MethodPut, "/rules", "/rules", handlers.ReplaceNotificationRules, body, "application/json", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	client.EXPECT().ListRules(gomock.Any(), &notificationpb.ListChannelsRequest{UserId: userID}).Return(&notificationpb.RulesResponse{}, nil)
	rec = serveAs(t, http.MethodGet, "/rules", "/rules", handlers.ListNotificationRules, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `[]`, rec.Body.String())

	// Unauthenticated
	rec = serveAs(t, http.MethodGet, "/channels", "/channels", handlers.ListNotificationChannels, nil, "", "", "")
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

// TestEmailSettingsHandlers tests the admin email settings endpoints
func TestEmailSettingsHandlers(t *testing.T) {
	userID := uuid.New().String()
	ctrl := gomock.NewController(t)
	client := mocks.NewMockNotificationServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithNotificationClient(client)))

	settings := &notificationpb.EmailSettings{EmailsEnabled: true, Provider: "brevo", ApiKeySet: true, EffectiveProvider: "brevo", Source: "db", AppEnv: "development"}
	client.EXPECT().GetEmailSettings(gomock.Any(), &notificationpb.EmailSettingsRequest{UserId: userID}).Return(settings, nil)
	rec := serveAs(t, http.MethodGet, "/email", "/email", handlers.GetEmailSettings, nil, "", userID, "")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"api_key_set":true`)
	assert.NotContains(t, rec.Body.String(), `"api_key"`)

	// Missing permission
	client.EXPECT().UpdateEmailSettings(gomock.Any(), &notificationpb.UpdateEmailSettingsRequest{UserId: userID, Provider: "brevo", ApiKey: "k"}).
		Return(nil, status.Error(codes.PermissionDenied, "forbidden"))
	rec = serveAs(t, http.MethodPut, "/email", "/email", handlers.UpdateEmailSettings, []byte(`{"provider":"brevo","api_key":"k"}`), "application/json", userID, "")
	assert.NotEqual(t, http.StatusOK, rec.Code)

	client.EXPECT().SendTestEmail(gomock.Any(), &notificationpb.EmailSettingsRequest{UserId: userID}).Return(&notificationpb.DeleteNotificationResponse{Success: true}, nil)
	rec = serveAs(t, http.MethodPost, "/email/test", "/email/test", handlers.SendTestEmail, nil, "", userID, "")
	assert.Equal(t, http.StatusNoContent, rec.Code)
}
