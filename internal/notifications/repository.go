// Package notifications creates and reads the in-app notifications.
// Every service owning a Postgres connection can emit notifications through Notify.
package notifications

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Repository is a storage interface for the notifications
type Repository interface {
	Create(userID uuid.UUID, notificationType string, data any) error
	List(userID uuid.UUID, onlyUnread bool, limit, offset int) ([]models.Notification, int64, error)
	CountUnread(userID uuid.UUID) (int64, error)
	MarkRead(userID, id uuid.UUID) error
	MarkAllRead(userID uuid.UUID) (int64, error)
	Delete(userID, id uuid.UUID) error

	// External channels (the url is decrypted when the keyring is available, empty otherwise)
	ListChannels(userID uuid.UUID) ([]models.NotificationChannel, error)
	GetChannel(userID, id uuid.UUID) (models.NotificationChannel, error)
	CreateChannel(channel models.NotificationChannel) error
	UpdateChannel(channel models.NotificationChannel) error // an empty URL keeps the stored one
	DeleteChannel(userID, id uuid.UUID) error
	ListRules(userID uuid.UUID) ([]models.NotificationRule, error)
	ReplaceRules(userID uuid.UUID, rules []models.NotificationRule) error
	Enqueue(item QueuedNotification) error
	PopDue(now time.Time) ([]QueuedNotification, error) // removes and returns the due deliveries
	UserEmail(userID uuid.UUID) (string, error)
}

// QueuedNotification is a pending external delivery
type QueuedNotification struct {
	UserID    uuid.UUID       `db:"user_id"`
	ChannelID uuid.UUID       `db:"channel_id"`
	Type      string          `db:"type"`
	Data      json.RawMessage `db:"data"`
	Frequency string          `db:"frequency"`
	DueAt     time.Time       `db:"due_at"`
	CreatedAt time.Time       `db:"created_at"`
}

var (
	_globalRepositoryMu sync.RWMutex
	_globalRepository   Repository
)

// R is used to access the global repository singleton
func R() Repository {
	_globalRepositoryMu.RLock()
	defer _globalRepositoryMu.RUnlock()

	return _globalRepository
}

// ReplaceGlobals affect a new repository to the global repository singleton
func ReplaceGlobals(repository Repository) func() {
	_globalRepositoryMu.Lock()
	defer _globalRepositoryMu.Unlock()

	prev := _globalRepository
	_globalRepository = repository
	return func() { ReplaceGlobals(prev) }
}

// Notify creates a notification for a user. It is best effort: a failure is logged and never returned,
// so that emitting a notification can never fail the action that triggered it.
func Notify(userID uuid.UUID, notificationType string, data any) {
	repository := R()
	if repository == nil {
		zap.L().Warn("Notifications repository not available", zap.String("type", notificationType))
		return
	}
	if err := repository.Create(userID, notificationType, data); err != nil {
		zap.L().Error("Cannot create notification", zap.String("type", notificationType), zap.Error(err))
	}
	route(repository, userID, notificationType, data, time.Now().UTC())
}
