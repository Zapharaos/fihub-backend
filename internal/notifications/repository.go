// Package notifications creates and reads the in-app notifications.
// Every service owning a Postgres connection can emit notifications through Notify.
package notifications

import (
	"sync"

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
}
