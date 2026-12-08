// Package audit records and reads the audit trail (authentication events and meaningful actions).
// Every service owning a Postgres connection can record events through Log.
package audit

import (
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Repository is a storage interface for the audit events
type Repository interface {
	// Create stores an event (ID and OccurredAt are generated when empty)
	Create(event models.AuditEvent) error
	// List returns a page of events (newest first) and the total matching the filter
	List(filter models.AuditEventFilter) ([]models.AuditEvent, int64, error)
	// ListSuspiciousLogins returns a page of the login_suspicious events (newest first)
	ListSuspiciousLogins(from, to *time.Time, page, pageSize int) ([]models.AuditEvent, int64, error)
	// CountLoginsByCountry counts the successful logins per country (every user, or the given one)
	CountLoginsByCountry(userID *uuid.UUID) ([]models.LoginCountryStats, error)
	// DeleteOlderThan removes the events older than the given date and returns how many were removed
	DeleteOlderThan(before time.Time) (int64, error)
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

// Log records an event. It is best effort: a failure is logged and never returned,
// so that auditing an action can never fail it.
func Log(event models.AuditEvent) {
	repository := R()
	if repository == nil {
		zap.L().Warn("Audit repository not available", zap.String("type", event.EventType))
		return
	}
	if err := repository.Create(event); err != nil {
		zap.L().Error("Cannot record audit event", zap.String("type", event.EventType), zap.Error(err))
	}
}

// DefaultRetentionDays is the number of days the audit events are kept when AUDIT_RETENTION_DAYS is not configured
const DefaultRetentionDays = 365

// StartRetention periodically removes the audit events older than the retention (AUDIT_RETENTION_DAYS).
// It stops when the returned function is called.
func StartRetention(retentionDays int, interval time.Duration) func() {
	if retentionDays <= 0 {
		retentionDays = DefaultRetentionDays
	}
	done := make(chan struct{})
	purge := func() {
		repository := R()
		if repository == nil {
			return
		}
		removed, err := repository.DeleteOlderThan(time.Now().AddDate(0, 0, -retentionDays))
		if err != nil {
			zap.L().Error("Cannot purge the audit events", zap.Error(err))
		} else if removed > 0 {
			zap.L().Info("Audit events purged", zap.Int64("removed", removed))
		}
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		purge()
		for {
			select {
			case <-ticker.C:
				purge()
			case <-done:
				return
			}
		}
	}()
	return func() { close(done) }
}
