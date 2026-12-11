package models

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Audit event types. Authentication events come first, then the meaningful actions
// (the client translates them, see admin.audit.types in the UI translations).
const (
	AuditLoginSuccess     = "login_success"
	AuditLoginFailure     = "login_failure"
	AuditLoginSuspicious  = "login_suspicious" // the country differs from the one of the previous session
	AuditLogout           = "logout"
	AuditPasswordReset    = "password_reset"
	AuditPasswordChange   = "password_change"
	AuditUserRegister     = "user_register"
	AuditUserUpdate       = "user_update"
	AuditUserDelete       = "user_delete"
	AuditUserPreferences  = "user_preferences_update"
	AuditAvatarUpdate     = "avatar_update"
	AuditAvatarDelete     = "avatar_delete"
	AuditSessionRevoke    = "session_revoke"
	AuditMCPTokenCreate   = "mcp_token_create"
	AuditMCPTokenRevoke   = "mcp_token_revoke"
	AuditPermissionChange = "permission_change"
	AuditRoleChange       = "role_change"
	AuditBrokerChange     = "broker_change"
	AuditUserBrokerChange = "user_broker_change"
	AuditAssetChange      = "asset_change"
	AuditAccountChange    = "account_change"
	AuditAccountSync      = "account_sync" // synchronization settings, credentials and manual runs of an account
	AuditBankChange       = "bank_change"  // bank credentials (BYOK) and bank connections (create, renew, sync, delete)
	AuditTransactionAdd   = "transaction_create"
	AuditTransactionEdit  = "transaction_update"
	AuditTransactionDel   = "transaction_delete"
	AuditTransactionImp   = "transaction_import"
	AuditTransactionExp   = "transaction_export"
	AuditNotification     = "notification_change"
	AuditOther            = "other"
)

// AuditEventTypes lists the event types of the audit trail
var AuditEventTypes = []string{
	AuditLoginSuccess, AuditLoginFailure, AuditLoginSuspicious, AuditLogout, AuditPasswordReset, AuditPasswordChange,
	AuditUserRegister, AuditUserUpdate, AuditUserDelete, AuditUserPreferences, AuditAvatarUpdate, AuditAvatarDelete,
	AuditSessionRevoke, AuditMCPTokenCreate, AuditMCPTokenRevoke,
	AuditPermissionChange, AuditRoleChange, AuditBrokerChange, AuditUserBrokerChange, AuditAssetChange, AuditAccountChange,
	AuditAccountSync, AuditBankChange,
	AuditTransactionAdd, AuditTransactionEdit, AuditTransactionDel, AuditTransactionImp, AuditTransactionExp,
	AuditNotification, AuditOther,
}

// Audit event statuses
const (
	AuditStatusSuccess = "success"
	AuditStatusFailure = "failure"
)

const (
	// DefaultAuditPageSize is the default page size of the audit events
	DefaultAuditPageSize = 25
	// AuditUserAgentMaxLength is the maximum length of the stored user agent
	AuditUserAgentMaxLength = 512
)

// ErrAuditEventInvalid is returned when an audit event is rejected
var ErrAuditEventInvalid = errors.New("audit-event-invalid")

// AuditEvent is one entry of the audit trail
type AuditEvent struct {
	ID           uuid.UUID       `json:"id" db:"id"`
	UserID       *uuid.UUID      `json:"user_id" db:"user_id"`
	UserEmail    *string         `json:"user_email" db:"user_email"`
	UserName     *string         `json:"user_name" db:"user_name"`
	EmailHash    string          `json:"-" db:"email_hash"`
	EventType    string          `json:"event_type" db:"event_type" example:"login_success"`
	ResourceType string          `json:"resource_type" db:"resource_type" example:"transaction"`
	ResourceID   string          `json:"resource_id" db:"resource_id"`
	Status       string          `json:"status" db:"status" example:"success"`
	IPAddress    string          `json:"ip_address" db:"ip_address"`
	UserAgent    string          `json:"user_agent" db:"user_agent"`
	CountryCode  string          `json:"country_code" db:"country_code" example:"FR"`
	Metadata     json.RawMessage `json:"metadata" db:"metadata" swaggertype:"object"`
	OccurredAt   time.Time       `json:"occurred_at" db:"occurred_at"`
}

// AuditEventFilter holds the list parameters of the audit events
type AuditEventFilter struct {
	UserID   *uuid.UUID
	Types    []string
	Status   string
	From     *time.Time
	To       *time.Time
	Search   string
	Page     int
	PageSize int
}

// AuditEventPage documents Page[AuditEvent] in the swagger specification
type AuditEventPage struct {
	Items    []AuditEvent `json:"items"`
	Total    int64        `json:"total"`
	Page     int          `json:"page"`
	PageSize int          `json:"page_size"`
}

// LoginCountryStats is the number of logins of a country (suspicious ones counted apart)
type LoginCountryStats struct {
	CountryCode     string `json:"country_code" db:"country_code" example:"FR"`
	Count           int64  `json:"count" db:"count"`
	SuspiciousCount int64  `json:"suspicious_count" db:"suspicious_count"`
}
