// Package repositories holds the storage of the sync service: synchronization settings, job queue
// (sync_runs), state, balances, and the insertion of the fetched transactions.
package repositories

import (
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/google/uuid"
)

// Account is the synchronization view of an account
type Account struct {
	ID           uuid.UUID          `db:"id"`
	UserID       uuid.UUID          `db:"user_id"`
	Name         string             `db:"name"`
	BrokerID     uuid.UUID          `db:"broker_id"`
	Type         models.AccountType `db:"type"`
	Currency     string             `db:"currency"`
	Archived     bool               `db:"archived"`
	SyncProvider *string            `db:"sync_provider"`
	SyncConfig   []byte             `db:"sync_config"`
	AutoSync     bool               `db:"auto_sync"`
}

// State is the synchronization state of an account
type State struct {
	LastSuccessAt *time.Time `db:"last_success_at"`
	Cursor        *string    `db:"cursor"`
	LastErrorCode *string    `db:"last_error_code"`
}

// StoredCredentials are the encrypted credentials of an account
type StoredCredentials struct {
	Kind     string
	Envelope crypto.Envelope
}

// Completion is the result of a successful run, stored in a single SQL transaction
type Completion struct {
	Run          models.SyncRun
	Account      Account
	Provider     string
	Transactions []connector.NormalizedTx
	Balances     []connector.Balance
	Cursor       string
	// StartedAt becomes the last success date (the next run fetches from it)
	StartedAt time.Time
}

// Repository is the storage of the sync service
type Repository interface {
	// GetAccount returns an account of a user
	GetAccount(userID, accountID uuid.UUID) (Account, bool, error)
	// GetAccountByID returns an account (worker)
	GetAccountByID(accountID uuid.UUID) (Account, bool, error)
	HasCredentials(accountID uuid.UUID) (bool, error)
	GetCredentials(accountID uuid.UUID) (StoredCredentials, bool, error)

	// SaveSettings stores the settings; the state (cursor, last success) is reset when the provider or config changes
	SaveSettings(accountID uuid.UUID, provider string, config []byte, autoSync bool) error
	// DisableSync clears the settings and deletes the queued runs (transactions are kept)
	DisableSync(accountID uuid.UUID) error
	GetState(accountID uuid.UUID) (State, error)
	LastRun(accountID uuid.UUID) (*models.SyncRun, error)
	ActiveRun(accountID uuid.UUID) (*models.SyncRun, error)
	ListRuns(accountID uuid.UUID, page, pageSize int) ([]models.SyncRun, int64, error)
	// SearchRuns returns a page of runs with their account context, latest first (scoped by filter.UserID when set)
	SearchRuns(filter models.SyncRunFilter) ([]models.SyncRun, int64, error)
	// GetRun returns a run with its account context (scoped by userID when not uuid.Nil)
	GetRun(userID, runID uuid.UUID) (models.SyncRun, bool, error)
	// Stats returns the statistics of the runs created between from and to (inclusive)
	Stats(from, to time.Time) (models.SyncStats, error)
	ListBalances(accountID uuid.UUID) ([]models.AccountBalance, error)

	// Enqueue creates a queued run (models.ErrSyncAlreadyRunning when the account has an active run)
	Enqueue(accountID uuid.UUID, trigger models.SyncTrigger) (models.SyncRun, error)
	// Expedite makes a queued run (waiting for a retry) runnable now
	Expedite(runID uuid.UUID) (models.SyncRun, error)
	// ClaimNext marks the next runnable run as running (FOR UPDATE SKIP LOCKED); nil when none
	ClaimNext() (*models.SyncRun, error)
	// Complete stores the transactions, balances, state and the run success in one SQL transaction
	Complete(c Completion) (imported, duplicates int, err error)
	// Retry puts a failed run back in the queue
	Retry(runID uuid.UUID, code, detail string, at time.Time) error
	// Fail marks a run as failed
	Fail(runID, accountID uuid.UUID, code, detail string) error
	// ScheduleDue enqueues a scheduled run for the auto_sync accounts without success nor run since interval
	ScheduleDue(interval time.Duration) (int64, error)
	// RecoverStale handles the runs left running longer than timeout (crashed worker): requeued, or
	// failed after maxAttempts
	RecoverStale(timeout time.Duration, maxAttempts int, retryAt time.Time) (int64, error)
}

var (
	_globalMu sync.RWMutex
	_global   Repository
)

// R is used to access the global repository singleton
func R() Repository {
	_globalMu.RLock()
	defer _globalMu.RUnlock()
	return _global
}

// ReplaceGlobals affect a new repository to the global repository singleton
func ReplaceGlobals(r Repository) func() {
	_globalMu.Lock()
	defer _globalMu.Unlock()
	prev := _global
	_global = r
	return func() { ReplaceGlobals(prev) }
}
