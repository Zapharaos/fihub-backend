package models

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Bank connection statuses
const (
	BankStatusPending  = "pending"
	BankStatusActive   = "active"
	BankStatusExpiring = "expiring"
	BankStatusExpired  = "expired"
	BankStatusRevoked  = "revoked"
	BankStatusError    = "error"
)

// Bank providers and environments
const (
	BankProviderEnableBanking = "enablebanking"
	BankEnvSandbox            = "sandbox"
	BankEnvProduction         = "production"
)

const bankApplicationIDMaxLength = 100

var (
	ErrBankCredentialsInvalid  = errors.New("bank-credentials-invalid")
	ErrBankCredentialsMissing  = errors.New("bank-credentials-missing")
	ErrBankPrivateKeyInvalid   = errors.New("bank-private-key-invalid")
	ErrBankEnvironmentInvalid  = errors.New("bank-environment-invalid")
	ErrBankConnectionNotFound  = errors.New("bank-connection-not-found")
	ErrBankStateInvalid        = errors.New("bank-state-invalid")
	ErrBankAuthorizationDenied = errors.New("bank-authorization-denied")
	ErrBankSessionExpired      = errors.New("bank-session-expired")
	ErrBankCountryInvalid      = errors.New("bank-country-invalid")
	ErrBankASPSPInvalid        = errors.New("bank-aspsp-invalid")
	ErrBankProviderUnavailable = errors.New("bank-provider-unavailable")
)

// BankCredentialsInput is the bring-your-own-key application of the user (PUT /bank/credentials).
// The private key is never returned.
type BankCredentialsInput struct {
	ApplicationID string `json:"application_id" example:"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"`
	// PrivateKey is the PEM RSA private key of the application
	PrivateKey  string `json:"private_key"`
	Environment string `json:"environment" enums:"sandbox,production" example:"sandbox"`
}

// Normalize trims the input (production by default)
func (b *BankCredentialsInput) Normalize() {
	b.ApplicationID = strings.TrimSpace(b.ApplicationID)
	b.PrivateKey = strings.TrimSpace(b.PrivateKey)
	b.Environment = strings.ToLower(strings.TrimSpace(b.Environment))
	if b.Environment == "" {
		b.Environment = BankEnvProduction
	}
}

// IsValid checks the input (call Normalize first)
func (b *BankCredentialsInput) IsValid() (bool, error) {
	if n := utf8.RuneCountInString(b.ApplicationID); n < 1 || n > bankApplicationIDMaxLength {
		return false, ErrBankCredentialsInvalid
	}
	if b.PrivateKey == "" {
		return false, ErrBankPrivateKeyInvalid
	}
	if b.Environment != BankEnvSandbox && b.Environment != BankEnvProduction {
		return false, ErrBankEnvironmentInvalid
	}
	return true, nil
}

// BankCredentialsStatus describes the stored credentials (never the private key)
type BankCredentialsStatus struct {
	HasCredentials bool       `json:"has_credentials"`
	ApplicationID  string     `json:"application_id,omitempty"`
	Environment    string     `json:"environment,omitempty" enums:"sandbox,production"`
	Hint           string     `json:"hint,omitempty" example:"••••a1b2"`
	UpdatedAt      *time.Time `json:"updated_at,omitempty"`
}

// BankASPSP is a bank available through the aggregator
type BankASPSP struct {
	Name    string `json:"name" example:"Mock ASPSP"`
	Country string `json:"country" example:"FR"`
	Logo    string `json:"logo"`
	BIC     string `json:"bic"`
	Beta    bool   `json:"beta"`
	// MaximumConsentValidityDays is the longest consent accepted by the bank
	MaximumConsentValidityDays int      `json:"maximum_consent_validity_days" example:"180"`
	PSUTypes                   []string `json:"psu_types"`
}

// BankConnectionInput starts a bank connection (POST /bank/connections)
type BankConnectionInput struct {
	ASPSPName    string `json:"aspsp_name" example:"Mock ASPSP"`
	ASPSPCountry string `json:"aspsp_country" example:"FR"`
}

// BankAuthURL is the URL of the bank where the user authorizes the access
type BankAuthURL struct {
	URL          string    `json:"url"`
	ConnectionID uuid.UUID `json:"connection_id"`
}

// BankConnection is a consent given to fihub to read the accounts of a bank
type BankConnection struct {
	ID            uuid.UUID  `json:"id"`
	ASPSPName     string     `json:"aspsp_name"`
	ASPSPCountry  string     `json:"aspsp_country"`
	Status        string     `json:"status" enums:"pending,active,expiring,expired,revoked,error"`
	ValidUntil    *time.Time `json:"valid_until"`
	LastSyncedAt  *time.Time `json:"last_synced_at"`
	LastError     *string    `json:"last_error"`
	CreatedAt     time.Time  `json:"created_at"`
	AccountsCount int        `json:"accounts_count"`
}

// BankSyncResult is the result of a manual synchronization
type BankSyncResult struct {
	Imported   int            `json:"imported"`
	Duplicates int            `json:"duplicates"`
	Connection BankConnection `json:"connection"`
}
