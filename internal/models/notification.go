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
	// Two-factor authentication (TOTP)
	NotificationTwoFactorEnabled      = "two_factor_enabled"
	NotificationTwoFactorDisabled     = "two_factor_disabled"
	NotificationTwoFactorRecoveryUsed = "two_factor_recovery_used" // a recovery code was used to log in
	NotificationEmailChanged          = "email_changed"            // data: old_email, new_email
	NotificationSyncCompleted         = "sync_completed"           // data: account_name, imported
	NotificationSyncFailed            = "sync_failed"              // data: account_name, error_code
	// Alerts (evaluated by the portfolio service, at most one per kind, target and day; data always carries "date")
	NotificationAlertStrongMove      = "alert_strong_move"      // data: target (portfolio|asset), change_percent, threshold, value|price, currency, asset_id, symbol, name
	NotificationAlertSyncBroken      = "alert_sync_broken"      // data: account_id, account_name, failures, last_success_at, error_code
	NotificationAlertMissingPrice    = "alert_missing_price"    // data: asset_id, symbol, name, price_source, last_close
	NotificationAlertConsentExpiring = "alert_consent_expiring" // data: account_id, account_name, expires_at (phase 4)
	// Bank connections (Enable Banking consent): data: connectionId, bankName, validUntil (RFC 3339)
	NotificationBankConsentExpiring = "bank_consent_expiring" // also data.daysLeft and data.threshold (14, 7, 1)
	NotificationBankConsentExpired  = "bank_consent_expired"
	// Portfolio analysis: a new critical signal (data: rule, severity, title_key, params, date, signal_id, asset_id)
	NotificationAnalysisCritical = "analysis_signal_critical"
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
