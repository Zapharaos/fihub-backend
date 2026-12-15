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
	// Periodic portfolio recaps (data: period, from, to, value, change, change_percent, flows, currency, best, worst, summary)
	NotificationRecapDaily   = "portfolio_recap_daily"
	NotificationRecapWeekly  = "portfolio_recap_weekly"
	NotificationRecapMonthly = "portfolio_recap_monthly"
	NotificationRecapYearly  = "portfolio_recap_yearly"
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

// Notification categories (routing rules can target a whole category)
const (
	NotificationCategorySecurity = "security"
	NotificationCategorySync     = "sync"
	NotificationCategoryAlerts   = "alerts"
	NotificationCategoryBank     = "bank"
	NotificationCategoryAnalysis = "analysis"
	NotificationCategoryRecaps   = "recaps"
)

// NotificationCategories maps every category to its event types (the catalog exposed to the client)
var NotificationCategories = map[string][]string{
	NotificationCategorySecurity: {NotificationLoginNewDevice, NotificationPasswordChange, NotificationMCPTokenNew,
		NotificationTwoFactorEnabled, NotificationTwoFactorDisabled, NotificationTwoFactorRecoveryUsed, NotificationEmailChanged},
	NotificationCategorySync:     {NotificationSyncCompleted, NotificationSyncFailed, NotificationBrokerLinked, NotificationAlertSyncBroken},
	NotificationCategoryAlerts:   {NotificationAlertStrongMove, NotificationAlertMissingPrice, NotificationAlertConsentExpiring},
	NotificationCategoryBank:     {NotificationBankConsentExpiring, NotificationBankConsentExpired},
	NotificationCategoryAnalysis: {NotificationAnalysisCritical},
	NotificationCategoryRecaps:   {NotificationRecapDaily, NotificationRecapWeekly, NotificationRecapMonthly, NotificationRecapYearly},
}

// NotificationCategory returns the category of an event type ("" when unknown)
func NotificationCategory(eventType string) string {
	for category, types := range NotificationCategories {
		for _, t := range types {
			if t == eventType {
				return category
			}
		}
	}
	return ""
}

// NotificationCatalogCategory is a category and its event types
type NotificationCatalogCategory struct {
	Key    string   `json:"key"`
	Events []string `json:"events"`
}

// NotificationCatalog lists the categories, channel types and frequencies available to the routing rules
type NotificationCatalog struct {
	Categories   []NotificationCatalogCategory `json:"categories"`
	ChannelTypes []string                      `json:"channel_types"`
	Frequencies  []string                      `json:"frequencies"`
}

// Notification channel types, rule scopes and frequencies
const (
	ChannelEmail   = "email"
	ChannelDiscord = "discord"
	ChannelSlack   = "slack"
	ChannelWebhook = "webhook"

	ScopeGlobal   = "global"
	ScopeCategory = "category"
	ScopeEvent    = "event"

	FrequencyInstant = "instant"
	FrequencyDaily   = "daily"
	FrequencyWeekly  = "weekly"
)

// ErrNotificationChannelInvalid is returned when a channel or a rule is invalid
var ErrNotificationChannelInvalid = errors.New("notification-channel-invalid")

// NotificationChannel is an external delivery channel of a user. URL is the decrypted webhook url
// (never returned to the client: URLMasked is).
type NotificationChannel struct {
	ID        uuid.UUID `json:"id"`
	UserID    uuid.UUID `json:"-"`
	Type      string    `json:"type"`
	Name      string    `json:"name"`
	URL       string    `json:"url,omitempty"`
	URLMasked string    `json:"url_masked"`
	Username  string    `json:"username"`
	AvatarURL string    `json:"avatar_url"`
	IconURL   string    `json:"icon_url"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
}

// NotificationRule routes the notifications of a scope to a channel
type NotificationRule struct {
	ScopeKind string    `json:"scope_kind" db:"scope_kind"`
	ScopeKey  string    `json:"scope_key" db:"scope_key"`
	ChannelID uuid.UUID `json:"channel_id" db:"channel_id"`
	Enabled   bool      `json:"enabled" db:"enabled"`
	Frequency string    `json:"frequency" db:"frequency"`
}

// Validate checks the scope and the frequency of a rule
func (r NotificationRule) Validate() error {
	switch {
	case r.ScopeKind == ScopeGlobal && r.ScopeKey == "":
	case r.ScopeKind == ScopeCategory && NotificationCategories[r.ScopeKey] != nil:
	case r.ScopeKind == ScopeEvent && NotificationCategory(r.ScopeKey) != "":
	default:
		return ErrNotificationChannelInvalid
	}
	if r.Frequency != FrequencyInstant && r.Frequency != FrequencyDaily && r.Frequency != FrequencyWeekly {
		return ErrNotificationChannelInvalid
	}
	return nil
}

// EmailSettings is the admin view of the email configuration (the api key is never returned)
type EmailSettings struct {
	EmailsEnabled     bool   `json:"emails_enabled"`
	Provider          string `json:"provider"`
	SenderName        string `json:"sender_name"`
	SenderEmail       string `json:"sender_email"`
	APIKeySet         bool   `json:"api_key_set"`
	EffectiveProvider string `json:"effective_provider"`
	Source            string `json:"source"` // db or env
	AppEnv            string `json:"app_env"`
	SendingEnabled    bool   `json:"sending_enabled"` // emails really sent (production only)
}

// EmailSettingsInput updates the email configuration (an empty APIKey keeps the current one)
type EmailSettingsInput struct {
	EmailsEnabled bool   `json:"emails_enabled"`
	Provider      string `json:"provider"`
	SenderName    string `json:"sender_name"`
	SenderEmail   string `json:"sender_email"`
	APIKey        string `json:"api_key"`
}
