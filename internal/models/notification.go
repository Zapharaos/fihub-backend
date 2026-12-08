package models

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Notification types (the client translates them, data carries their parameters)
const (
	NotificationLoginNewDevice = "login_new_device"
	NotificationPasswordChange = "password_changed"
	NotificationBrokerLinked   = "broker_linked"
	NotificationMCPTokenNew    = "mcp_token_created"
	NotificationSyncCompleted  = "sync_completed" // data: account_name, imported
	NotificationSyncFailed     = "sync_failed"    // data: account_name, error_code
)

// ErrNotificationNotFound is returned when a notification does not exist (for the user)
var ErrNotificationNotFound = errors.New("notification-not-found")

// Notification is an in-app notification of a user
type Notification struct {
	ID        uuid.UUID       `json:"id" db:"id"`
	UserID    uuid.UUID       `json:"-" db:"user_id"`
	Type      string          `json:"type" db:"type"`
	Data      json.RawMessage `json:"data" db:"data" swaggertype:"object"`
	ReadAt    *time.Time      `json:"read_at" db:"read_at"`
	CreatedAt time.Time       `json:"created_at" db:"created_at"`
}

// NotificationPage is a page of notifications with the unread counter
type NotificationPage struct {
	Page[Notification]
	Unread int64 `json:"unread"`
}
