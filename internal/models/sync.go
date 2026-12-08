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
	Trigger     SyncTrigger   `json:"trigger" db:"trigger" enums:"manual,schedule"`
	StartedAt   *time.Time    `json:"started_at" db:"started_at"`
	FinishedAt  *time.Time    `json:"finished_at" db:"finished_at"`
	Imported    int           `json:"imported" db:"imported"`
	Duplicates  int           `json:"duplicates" db:"duplicates"`
	ErrorCode   *string       `json:"error_code" db:"error_code"`
	Attempt     int           `json:"attempt" db:"attempt"`
	CreatedAt   time.Time     `json:"created_at" db:"created_at"`
	ErrorDetail *string       `json:"-" db:"error_detail"`
	NextAttempt time.Time     `json:"-" db:"next_attempt_at"`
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
