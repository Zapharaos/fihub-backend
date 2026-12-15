package notifications_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/test"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	sqlxmock "github.com/zhashkevych/go-sqlxmock"
	"go.uber.org/mock/gomock"
)

// TestNotify tests that Notify never fails the caller
func TestNotify(t *testing.T) {
	userID := uuid.New()

	// No repository : nothing happens
	t.Cleanup(notifications.ReplaceGlobals(nil))
	assert.NotPanics(t, func() { notifications.Notify(userID, "type", nil) })

	// Errors are swallowed
	ctrl := gomock.NewController(t)
	repository := mocks.NewNotificationRepository(ctrl)
	repository.EXPECT().ListRules(gomock.Any()).Return(nil, nil).AnyTimes()
	notifications.ReplaceGlobals(repository)
	repository.EXPECT().Create(userID, "type", map[string]string{"a": "b"}).Return(errors.New("boom"))
	assert.NotPanics(t, func() { notifications.Notify(userID, "type", map[string]string{"a": "b"}) })
}

// TestPostgresRepository tests the postgres implementation
func TestPostgresRepository(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := notifications.NewPostgresRepository(sqlxMock.DB)
	userID, id := uuid.New(), uuid.New()

	// Create
	sqlxMock.Mock.ExpectExec("INSERT INTO notifications").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.Create(userID, models.NotificationBrokerLinked, map[string]string{"broker_name": "X"}))
	sqlxMock.Mock.ExpectExec("INSERT INTO notifications").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.Create(userID, models.NotificationPasswordChange, nil))
	assert.Error(t, repository.Create(userID, "x", make(chan int)), "data must be serializable")

	// List
	sqlxMock.Mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(1))
	sqlxMock.Mock.ExpectQuery("FROM notifications").WillReturnRows(
		sqlxmock.NewRows([]string{"id", "user_id", "type", "data", "read_at", "created_at"}).
			AddRow(id, userID, "broker_linked", []byte(`{}`), nil, time.Now()))
	items, total, err := repository.List(userID, true, 10, 0)
	assert.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, items, 1)

	// Counters
	sqlxMock.Mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(5))
	unread, err := repository.CountUnread(userID)
	assert.NoError(t, err)
	assert.Equal(t, int64(5), unread)

	// Mark read / delete : a notification of another user is not found
	sqlxMock.Mock.ExpectExec("UPDATE notifications").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.MarkRead(userID, id))
	sqlxMock.Mock.ExpectExec("UPDATE notifications").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.ErrorIs(t, repository.MarkRead(userID, id), models.ErrNotificationNotFound)
	sqlxMock.Mock.ExpectExec("DELETE FROM notifications").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.ErrorIs(t, repository.Delete(userID, id), models.ErrNotificationNotFound)

	// Mark all
	sqlxMock.Mock.ExpectExec("UPDATE notifications").WillReturnResult(sqlxmock.NewResult(0, 4))
	updated, err := repository.MarkAllRead(userID)
	assert.NoError(t, err)
	assert.Equal(t, int64(4), updated)
}
