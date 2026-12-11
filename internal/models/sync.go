package models

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// SyncRunStatus is the status of a synchronization run
type SyncRunStatus string

// Declare constants of type SyncRunStatus
const (
	SyncRunQueued  SyncRunStatus = "queued"
	SyncRunRunning SyncRunStatus = "running"
	SyncRunSuccess SyncRunStatus = "success"
	SyncRunError   SyncRunStatus = "error"
)

// SyncTrigger is the origin of a synchronization run
type SyncTrigger string

// Declare constants of type SyncTrigger
const (
	SyncTriggerManual   SyncTrigger = "manual"
	SyncTriggerSchedule SyncTrigger = "schedule"
	// SyncTriggerInitial is the first synchronization of a bank connection, right after its authorization
	SyncTriggerInitial SyncTrigger = "initial"
)

// DefaultSyncRunPageSize is the default page size of the synchronization runs
const DefaultSyncRunPageSize = 20

// Synchronization error codes (REST messages and sync_runs.error_code)
var (
	ErrSyncProviderInvalid     = errors.New("provider-invalid")
	ErrSyncProviderUnavailable = errors.New("provider-unavailable")
	ErrSyncAddressInvalid      = errors.New("address-invalid")
	ErrSyncChainInvalid        = errors.New("chain-invalid")
	ErrSyncCredentialsRequired = errors.New("credentials-required")
	ErrSyncNotConfigured       = errors.New("sync-not-configured")
	ErrSyncAlreadyRunning      = errors.New("sync-already-running")
	ErrSyncRunInvalid          = errors.New("sync-run-invalid")
	ErrSyncRunNotFound         = errors.New("sync-run-not-found")
	ErrSyncStatusInvalid       = errors.New("sync-status-invalid")
	ErrSyncTriggerInvalid      = errors.New("sync-trigger-invalid")
)

// SyncProviderConfig describes what a provider needs
type SyncProviderConfig struct {
	NeedsCredentials bool `json:"needs_credentials"`
	NeedsAddresses   bool `json:"needs_addresses"`
}

// SyncProvider describes a synchronization provider (GET /sync/providers)
type SyncProvider struct {
	ID           string             `json:"id" example:"binance"`
	Name         string             `json:"name" example:"Binance"`
	AccountTypes []AccountType      `json:"account_types"`
	Config       SyncProviderConfig `json:"config"`
	Available    bool               `json:"available"`
}

// SyncConfig is the public configuration of the synchronization of an account (never a secret)
type SyncConfig struct {
	Addresses []string `json:"addresses,omitempty"`
	Chains    []string `json:"chains,omitempty"`
}

// SyncSettingsInput is the body of PUT /account/{id}/sync
type SyncSettingsInput struct {
	Provider string     `json:"provider" example:"bitcoin"`
	Config   SyncConfig `json:"config"`
	AutoSync bool       `json:"auto_sync"`
}

// SyncRun is a synchronization run of an account
type SyncRun struct {
	ID          uuid.UUID     `json:"id" db:"id"`
	AccountID   uuid.UUID     `json:"account_id" db:"account_id"`
	Status      SyncRunStatus `json:"status" db:"status" enums:"queued,running,success,error"`
	Trigger     SyncTrigger   `json:"trigger" db:"trigger" enums:"manual,schedule,initial"`
	StartedAt   *time.Time    `json:"started_at" db:"started_at"`
	FinishedAt  *time.Time    `json:"finished_at" db:"finished_at"`
	Imported    int           `json:"imported" db:"imported"`
	Duplicates  int           `json:"duplicates" db:"duplicates"`
	ErrorCode   *string       `json:"error_code" db:"error_code"`
	Attempt     int           `json:"attempt" db:"attempt"`
	CreatedAt   time.Time     `json:"created_at" db:"created_at"`
	ErrorDetail *string       `json:"-" db:"error_detail"`
	NextAttempt time.Time     `json:"-" db:"next_attempt_at"`
	// DurationMs is finished_at − started_at in milliseconds (null while not finished)
	DurationMs *int64 `json:"duration_ms" db:"-" example:"1250"`
	// Account context (lists): name, broker, owner and the provider currently configured (runs do not store it)
	AccountName string     `json:"account_name,omitempty" db:"account_name"`
	BrokerID    *uuid.UUID `json:"broker_id,omitempty" db:"broker_id"`
	UserID      *uuid.UUID `json:"user_id,omitempty" db:"user_id"`
	Provider    *string    `json:"provider,omitempty" db:"provider" example:"binance"`
	// UserEmail is only filled by the admin list
	UserEmail *string `json:"user_email,omitempty" db:"user_email"`
}

// ComputeDuration fills DurationMs from the start and end dates
func (r *SyncRun) ComputeDuration() {
	r.DurationMs = nil
	if r.StartedAt != nil && r.FinishedAt != nil && !r.FinishedAt.Before(*r.StartedAt) {
		d := r.FinishedAt.Sub(*r.StartedAt).Milliseconds()
		r.DurationMs = &d
	}
}

// SyncRunStatuses lists every valid SyncRunStatus
var SyncRunStatuses = []SyncRunStatus{SyncRunQueued, SyncRunRunning, SyncRunSuccess, SyncRunError}

// IsValid checks if a SyncRunStatus is valid
func (s SyncRunStatus) IsValid() bool {
	for _, v := range SyncRunStatuses {
		if s == v {
			return true
		}
	}
	return false
}

// IsValid checks if a SyncTrigger is valid
func (t SyncTrigger) IsValid() bool {
	return t == SyncTriggerManual || t == SyncTriggerSchedule || t == SyncTriggerInitial
}

// SyncRunFilter holds the list parameters of the synchronization runs. From / To bound created_at (inclusive).
type SyncRunFilter struct {
	// UserID scopes the runs to the accounts of a user (uuid.Nil: every user, admin)
	UserID     uuid.UUID
	UserIDs    []uuid.UUID
	AccountIDs []uuid.UUID
	Statuses   []SyncRunStatus
	Triggers   []SyncTrigger
	Providers  []string
	ErrorCodes []string
	From       *time.Time
	To         *time.Time
	// Search on the user email and the account name (admin)
	Search   string
	Page     int
	PageSize int
	// WithEmail joins the email of the owner (admin)
	WithEmail bool
}

// SyncRunDetail is a run with its error detail and the transactions it created (GET /sync/runs/{id})
type SyncRunDetail struct {
	SyncRun
	ErrorDetail *string `json:"error_detail" example:"binance: HTTP 401"`
	// Transactions created by the run (first 200, most recent first; runs before the traceability migration have none)
	Transactions      []Transaction `json:"transactions"`
	TransactionsTotal int64         `json:"transactions_total"`
}

// AdminSyncRun is a run of the admin list, with its error detail
type AdminSyncRun struct {
	SyncRun
	ErrorDetail *string `json:"error_detail" example:"binance: HTTP 401"`
}

// AdminSyncRunPage documents Page[AdminSyncRun] in the swagger specification
type AdminSyncRunPage struct {
	Items    []AdminSyncRun `json:"items"`
	Total    int64          `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}

// SyncStatsCount counts runs per key (provider, error code or day YYYY-MM-DD)
type SyncStatsCount struct {
	Key     string `json:"key" db:"key" example:"binance"`
	Total   int64  `json:"total" db:"total"`
	Success int64  `json:"success" db:"success"`
	Error   int64  `json:"error" db:"error"`
}

// SyncStats are the statistics of the runs created over a period (GET /admin/sync/stats)
type SyncStats struct {
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Total   int64     `json:"total"`
	Success int64     `json:"success"`
	Error   int64     `json:"error"`
	// Active runs (queued or running)
	Active int64 `json:"active"`
	// SuccessRate is success / (success + error), 0 when no run finished
	SuccessRate       float64          `json:"success_rate" example:"0.95"`
	AverageDurationMs int64            `json:"average_duration_ms"`
	Imported          int64            `json:"imported"`
	ByProvider        []SyncStatsCount `json:"by_provider"`
	// ByErrorCode counts the failed runs per error code (total = error)
	ByErrorCode []SyncStatsCount `json:"by_error_code"`
	ByDay       []SyncStatsCount `json:"by_day"`
}

// SyncSettings is the synchronization state of an account (GET /account/{id}/sync)
type SyncSettings struct {
	Provider      *string    `json:"provider" example:"binance"`
	Config        SyncConfig `json:"config"`
	AutoSync      bool       `json:"auto_sync"`
	LastSuccessAt *time.Time `json:"last_success_at"`
	LastRun       *SyncRun   `json:"last_run"`
	Running       bool       `json:"running"`
}

// SyncRunPage documents Page[SyncRun] in the swagger specification
type SyncRunPage struct {
	Items    []SyncRun `json:"items"`
	Total    int64     `json:"total"`
	Page     int       `json:"page"`
	PageSize int       `json:"page_size"`
}

// AccountBalance is the latest balance of an asset in an account, reported by its provider
type AccountBalance struct {
	Asset    Asset           `json:"asset"`
	Quantity decimal.Decimal `json:"quantity" swaggertype:"string" example:"0.5"`
	AsOf     time.Time       `json:"as_of"`
	Source   string          `json:"source" example:"binance"`
}

// SyncTestResult is the response of POST /account/{id}/sync/test
type SyncTestResult struct {
	OK bool `json:"ok"`
}
