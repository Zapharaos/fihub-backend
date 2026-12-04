package models

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// AccountType is the kind of an account
type AccountType string

// Declare constants of type AccountType
const (
	AccountTypeBank      AccountType = "bank"
	AccountTypeBrokerage AccountType = "brokerage"
	AccountTypeExchange  AccountType = "exchange"
	AccountTypeWallet    AccountType = "wallet"
	AccountTypeOther     AccountType = "other"
)

// AccountTypes lists every valid AccountType
var AccountTypes = []AccountType{AccountTypeBank, AccountTypeBrokerage, AccountTypeExchange, AccountTypeWallet, AccountTypeOther}

const (
	// AccountNameMaxLength is the maximum length of an account name
	AccountNameMaxLength = 100
	// AccountExternalRefMaxLength is the maximum length of an account external reference
	AccountExternalRefMaxLength = 200
)

var (
	ErrAccountRequired        = errors.New("account-required")
	ErrAccountNotFound        = errors.New("account-not-found")
	ErrAccountInvalid         = errors.New("account-invalid")
	ErrAccountExists          = errors.New("account-name-used")
	ErrAccountNotEmpty        = errors.New("account-not-empty")
	ErrAccountNameInvalid     = errors.New("account-name-invalid")
	ErrAccountTypeInvalid     = errors.New("account-type-invalid")
	ErrAccountExternalRefLong = errors.New("external-ref-invalid")
	ErrBrokerInvalid          = errors.New("broker-invalid")
)

// IsValid checks if an AccountType is valid
func (t AccountType) IsValid() bool {
	for _, v := range AccountTypes {
		if t == v {
			return true
		}
	}
	return false
}

// AccountSummary is the account embedded in a transaction
type AccountSummary struct {
	ID   uuid.UUID   `json:"id" db:"id"`
	Name string      `json:"name" db:"name"`
	Type AccountType `json:"type" db:"type" enums:"bank,brokerage,exchange,wallet,other"`
}

// Account is a user account held at a provider (broker)
type Account struct {
	ID                uuid.UUID   `json:"id" db:"id"`
	UserID            uuid.UUID   `json:"user_id" db:"user_id"`
	BrokerID          uuid.UUID   `json:"broker_id" db:"broker_id"`
	Broker            Broker      `json:"broker" db:"broker"`
	Name              string      `json:"name" db:"name"`
	Type              AccountType `json:"type" db:"type" enums:"bank,brokerage,exchange,wallet,other"`
	Currency          string      `json:"currency" db:"currency" example:"EUR"`
	ExternalRef       *string     `json:"external_ref" db:"external_ref"`
	Archived          bool        `json:"archived" db:"archived"`
	HasCredentials    bool        `json:"has_credentials" db:"has_credentials"`
	TransactionsCount int64       `json:"transactions_count" db:"transactions_count"`
	SyncProvider      *string     `json:"sync_provider" db:"sync_provider" example:"binance"`
	AutoSync          bool        `json:"auto_sync" db:"auto_sync"`
	LastSyncAt        *time.Time  `json:"last_sync_at" db:"last_sync_at"`
	LastSyncStatus    *string     `json:"last_sync_status" db:"last_sync_status" enums:"queued,running,success,error"`
	CreatedAt         time.Time   `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time   `json:"updated_at" db:"updated_at"`
}

// AccountInput holds the writable fields of an account (POST and PUT /account)
type AccountInput struct {
	BrokerID    uuid.UUID   `json:"broker_id"`
	Name        string      `json:"name"`
	Type        AccountType `json:"type" enums:"bank,brokerage,exchange,wallet,other"`
	Currency    string      `json:"currency" example:"EUR"`
	ExternalRef *string     `json:"external_ref"`
	Archived    bool        `json:"archived"`
}

// AccountFilter holds the list parameters for accounts
type AccountFilter struct {
	UserID   uuid.UUID
	Archived *bool
	BrokerID uuid.UUID
}

// Normalize trims the input and applies defaults (currency EUR)
func (a *AccountInput) Normalize() {
	a.Name = strings.TrimSpace(a.Name)
	a.Type = AccountType(strings.ToLower(strings.TrimSpace(string(a.Type))))
	a.Currency = NormalizeCurrency(a.Currency)
	if a.Currency == "" {
		a.Currency = DefaultCurrency
	}
	if a.ExternalRef != nil {
		ref := strings.TrimSpace(*a.ExternalRef)
		if ref == "" {
			a.ExternalRef = nil
		} else {
			a.ExternalRef = &ref
		}
	}
}

// IsValid checks an AccountInput (call Normalize first). checkBroker is false on update (broker is immutable).
func (a *AccountInput) IsValid(checkBroker bool) (bool, error) {
	if checkBroker && a.BrokerID == uuid.Nil {
		return false, ErrBrokerInvalid
	}
	if n := utf8.RuneCountInString(a.Name); n < 1 || n > AccountNameMaxLength {
		return false, ErrAccountNameInvalid
	}
	if !a.Type.IsValid() {
		return false, ErrAccountTypeInvalid
	}
	if !IsValidCurrency(a.Currency) {
		return false, errCurrencyInvalid
	}
	if a.ExternalRef != nil && utf8.RuneCountInString(*a.ExternalRef) > AccountExternalRefMaxLength {
		return false, ErrAccountExternalRefLong
	}
	return true, nil
}
