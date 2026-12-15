package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/notificationpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestNotificationService tests the notification RPCs
func TestNotificationService(t *testing.T) {
	userID, id := uuid.New(), uuid.New()
	ctrl := gomock.NewController(t)
	repository := mocks.NewNotificationRepository(ctrl)
	repository.EXPECT().ListRules(gomock.Any()).Return(nil, nil).AnyTimes()
	t.Cleanup(notifications.ReplaceGlobals(repository))
	service := &NotificationService{}
	ctx := context.Background()

	// List : defaults, clamping and unread counter
	readAt := time.Now()
	repository.EXPECT().List(userID, true, models.MaxPageSize, 0).Return([]models.Notification{
		{ID: id, Type: "broker_linked", Data: []byte(`{"broker_name":"X"}`), CreatedAt: time.Now()},
		{ID: uuid.New(), Type: "password_changed", Data: []byte(`not json`), ReadAt: &readAt, CreatedAt: time.Now()},
	}, int64(2), nil)
	repository.EXPECT().CountUnread(userID).Return(int64(1), nil)
	list, err := service.ListNotifications(ctx, &notificationpb.ListNotificationsRequest{UserId: userID.String(), OnlyUnread: true, PageSize: 10000})
	assert.NoError(t, err)
	assert.Len(t, list.GetNotifications(), 2)
	assert.Equal(t, int64(1), list.GetUnread())
	assert.Equal(t, int32(1), list.GetPage())
	assert.Nil(t, list.GetNotifications()[0].GetReadAt())
	assert.NotNil(t, list.GetNotifications()[1].GetReadAt())
	assert.Equal(t, "{}", list.GetNotifications()[1].GetData(), "invalid json is replaced by an empty object")

	// Second page
	repository.EXPECT().List(userID, false, 10, 10).Return(nil, int64(0), nil)
	repository.EXPECT().CountUnread(userID).Return(int64(0), nil)
	_, err = service.ListNotifications(ctx, &notificationpb.ListNotificationsRequest{UserId: userID.String(), Page: 2, PageSize: 10})
	assert.NoError(t, err)

	// Count, mark, mark all, delete
	repository.EXPECT().CountUnread(userID).Return(int64(4), nil)
	count, err := service.CountUnreadNotifications(ctx, &notificationpb.CountUnreadNotificationsRequest{UserId: userID.String()})
	assert.NoError(t, err)
	assert.Equal(t, int64(4), count.GetUnread())

	repository.EXPECT().MarkRead(userID, id).Return(nil)
	_, err = service.MarkNotificationRead(ctx, &notificationpb.MarkNotificationReadRequest{UserId: userID.String(), Id: id.String()})
	assert.NoError(t, err)

	repository.EXPECT().MarkRead(userID, id).Return(models.ErrNotificationNotFound)
	_, err = service.MarkNotificationRead(ctx, &notificationpb.MarkNotificationReadRequest{UserId: userID.String(), Id: id.String()})
	assert.Equal(t, codes.NotFound, status.Code(err))

	repository.EXPECT().MarkAllRead(userID).Return(int64(3), nil)
	all, err := service.MarkAllNotificationsRead(ctx, &notificationpb.MarkAllNotificationsReadRequest{UserId: userID.String()})
	assert.NoError(t, err)
	assert.Equal(t, int64(3), all.GetUpdated())

	repository.EXPECT().Delete(userID, id).Return(nil)
	_, err = service.DeleteNotification(ctx, &notificationpb.DeleteNotificationRequest{UserId: userID.String(), Id: id.String()})
	assert.NoError(t, err)

	repository.EXPECT().Delete(userID, id).Return(errors.New("boom"))
	_, err = service.DeleteNotification(ctx, &notificationpb.DeleteNotificationRequest{UserId: userID.String(), Id: id.String()})
	assert.Equal(t, codes.Internal, status.Code(err))

	// Invalid identifiers
	_, err = service.ListNotifications(ctx, &notificationpb.ListNotificationsRequest{UserId: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = service.DeleteNotification(ctx, &notificationpb.DeleteNotificationRequest{UserId: userID.String(), Id: "x"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

// TestNotificationService_Unavailable tests the behaviour without repository
func TestNotificationService_Unavailable(t *testing.T) {
	t.Cleanup(notifications.ReplaceGlobals(nil))
	_, err := (&NotificationService{}).CountUnreadNotifications(context.Background(), &notificationpb.CountUnreadNotificationsRequest{UserId: uuid.New().String()})
	assert.Equal(t, codes.Unavailable, status.Code(err))
}
