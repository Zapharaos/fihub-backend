package mappers

import (
	"encoding/json"

	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// NotificationFromProto converts a notificationpb.Notification to a models.Notification
func NotificationFromProto(n *notificationpb.Notification) models.Notification {
	id, _ := uuid.Parse(n.GetId())
	data := json.RawMessage(n.GetData())
	if !json.Valid(data) {
		data = json.RawMessage("{}")
	}
	return models.Notification{
		ID:        id,
		Type:      n.GetType(),
		Data:      data,
		ReadAt:    optionalTime(n.GetReadAt()),
		CreatedAt: n.GetCreatedAt().AsTime(),
	}
}

// NotificationPageFromProto converts a notificationpb.ListNotificationsResponse to a models.NotificationPage
func NotificationPageFromProto(r *notificationpb.ListNotificationsResponse) models.NotificationPage {
	items := make([]models.Notification, len(r.GetNotifications()))
	for i, n := range r.GetNotifications() {
		items[i] = NotificationFromProto(n)
	}
	return models.NotificationPage{
		Page:   models.NewPage(items, r.GetTotal(), int(r.GetPage()), int(r.GetPageSize())),
		Unread: r.GetUnread(),
	}
}
