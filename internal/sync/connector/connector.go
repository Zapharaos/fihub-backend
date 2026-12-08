// Package connector defines the interface implemented by the synchronization providers (binance, bitcoin,
// ethereum...) and the normalized data they return.
package connector

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
)

// Connector fetches the transactions and balances of an account from a provider
type Connector interface {
	// Provider returns the provider id
	Provider() string
	// Validate checks the credentials / addresses with a light call
	Validate(ctx context.Context, cfg Config) error
	// Fetch returns the normalized transactions since `since` (zero: the whole history) and the balances
	Fetch(ctx context.Context, cfg Config, since time.Time) (Result, error)
}

// Credentials are the decrypted API credentials of an account. Never log them.
type Credentials struct {
	APIKey     string
	APISecret  string
	Passphrase string
}

// String hides the secrets when the credentials are printed by mistake
func (c Credentials) String() string { return "Credentials{[REDACTED]}" }

// GoString hides the secrets when the credentials are printed with %#v
func (c Credentials) GoString() string { return c.String() }

// Config is the configuration of a fetch
type Config struct {
	// Addresses are the public addresses of a wallet account
	Addresses []string
	// Chains are the chains of a wallet account (ethereum)
	Chains []string
	// Credentials of an exchange account (nil when none)
	Credentials *Credentials
	// Cursor returned by the previous successful fetch ("" for none)
	Cursor string
}

// NormalizedTx is a transaction returned by a provider. ExternalID is stable and mandatory.
// Currency is empty when the transaction has no price (transfers): the account currency is then used.
type NormalizedTx struct {
	ExternalID  string
	Date        time.Time
	Type        models.TransactionType
	AssetSymbol string
	AssetName   *string
	Quantity    decimal.Decimal
	Price       decimal.Decimal // total amount, in Currency
	PriceUnit   decimal.Decimal // unit price, in Currency
	Currency    string
	Fee         decimal.Decimal
	FeeCurrency string
	Notes       *string
}

// Balance is the quantity of an asset held at a date
type Balance struct {
	AssetSymbol string
	AssetName   *string
	Quantity    decimal.Decimal
	AsOf        time.Time
}

// Result is the result of a fetch
type Result struct {
	Transactions []NormalizedTx
	Balances     []Balance
	// Cursor is stored and given back to the next fetch
	Cursor string
}

// Error codes
const (
	CodeCredentialsInvalid  = "credentials-invalid"
	CodePermissionDenied    = "permission-denied"
	CodeKeyNotReadOnly      = "key-not-read-only"
	CodeAddressInvalid      = "address-invalid"
	CodeProviderUnavailable = "provider-unavailable"
	CodeRateLimited         = "rate-limited"
	CodeNetwork             = "network-error"
	CodeProviderError       = "provider-error"
	CodeInternal            = "internal-error"
)

// Error is a connector error. Detail must never contain a secret (keys, signatures, URLs with api keys).
type Error struct {
	Code      string
	Transient bool
	Detail    string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

// Permanent returns an error that must not be retried
func Permanent(code, format string, args ...any) *Error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, args...)}
}

// Transient returns an error that can be retried (network, rate limit, 5xx)
func Transient(code, format string, args ...any) *Error {
	return &Error{Code: code, Transient: true, Detail: fmt.Sprintf(format, args...)}
}

// AsError converts any error to a connector *Error: context cancellations and unknown errors are transient
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return Transient(CodeNetwork, "timeout")
	}
	return Transient(CodeInternal, "unexpected error")
}

// Provider ids
const (
	ProviderBinance  = "binance"
	ProviderBitcoin  = "bitcoin"
	ProviderEthereum = "ethereum"
	ProviderBank     = "bank"
)

// ProviderInfo describes a provider. Connector is nil when the provider is unavailable.
type ProviderInfo struct {
	models.SyncProvider
	Connector Connector
}

// Registry lists the providers, in display order
type Registry struct {
	providers []ProviderInfo
}

// NewRegistry builds a registry
func NewRegistry(providers ...ProviderInfo) *Registry {
	for i := range providers {
		providers[i].Available = providers[i].Connector != nil
	}
	return &Registry{providers: providers}
}

// List returns the public description of the providers
func (r *Registry) List() []models.SyncProvider {
	result := make([]models.SyncProvider, len(r.providers))
	for i, p := range r.providers {
		result[i] = p.SyncProvider
	}
	return result
}

// Get returns a provider by id
func (r *Registry) Get(id string) (ProviderInfo, bool) {
	for _, p := range r.providers {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderInfo{}, false
}

// SupportsAccountType reports whether a provider can synchronize an account type
func (p ProviderInfo) SupportsAccountType(t models.AccountType) bool {
	for _, at := range p.AccountTypes {
		if at == t {
			return true
		}
	}
	return false
}
