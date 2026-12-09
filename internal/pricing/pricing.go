// Package pricing resolves the daily closes of the assets.
//
// The closes come from price providers (Yahoo Finance for the stocks and ETFs, CoinGecko for the crypto-assets)
// or are entered by the users (manual prices). They are cached in the asset_prices table: like the exchange rates
// (internal/fx), the days without quotation (week-ends, holidays) hold the last known close, and a day is only
// requested once from a provider. Storing, changing or deleting closes marks the accounts holding the asset in
// portfolio_dirty from the earliest day changed (database triggers, migration 20261211100000_portfolio).
package pricing

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

var (
	// ErrPriceUnavailable is returned when a provider has no quote for an asset
	ErrPriceUnavailable = errors.New("price-unavailable")
	// ErrProviderUnavailable is returned when an asset is mapped to a provider which is not configured
	ErrProviderUnavailable = errors.New("price-provider-unavailable")
)

// DateLayout is the layout of the days (YYYY-MM-DD, UTC)
const DateLayout = fx.DateLayout

// Asset is the pricing view of an asset
type Asset struct {
	ID            uuid.UUID          `db:"id"`
	PriceSource   models.PriceSource `db:"price_source"`
	PriceSourceID *string            `db:"price_source_id"`
	QuoteCurrency *string            `db:"quote_currency"`
}

// Currency returns the quote currency of the asset (empty when unknown)
func (a Asset) Currency() string {
	if a.QuoteCurrency == nil {
		return ""
	}
	return *a.QuoteCurrency
}

// SourceID returns the identifier of the asset at its provider (empty when unknown)
func (a Asset) SourceID() string {
	if a.PriceSourceID == nil {
		return ""
	}
	return *a.PriceSourceID
}

// Price is the close of an asset on a day
type Price struct {
	AssetID  uuid.UUID
	Date     time.Time
	Close    decimal.Decimal
	Currency string
	Source   models.PriceSource
}

// Candidate is an asset proposed by a provider search
type Candidate = models.AssetCandidate

// PriceProvider fetches the daily closes of the assets from an external source
type PriceProvider interface {
	// Range returns the closes published between start and end (inclusive), keyed by day (YYYY-MM-DD), in the
	// quote currency. ErrPriceUnavailable when the provider does not know the asset.
	Range(ctx context.Context, sourceID, currency string, start, end time.Time) (map[string]decimal.Decimal, error)
	// Search returns the assets matching a query (ticker, name or ISIN)
	Search(ctx context.Context, query string) ([]Candidate, error)
}

// LogoProvider returns the logos of assets at a provider (CoinGecko), keyed by their provider id
type LogoProvider interface {
	Logos(ctx context.Context, sourceIDs []string) (map[string]string, error)
}

// Repository caches the daily closes
type Repository interface {
	// GetRange returns the cached closes of an asset between start and end (inclusive), keyed by day
	GetRange(ctx context.Context, assetID uuid.UUID, start, end time.Time) (map[string]decimal.Decimal, error)
	// LastBefore returns the last cached close strictly before day (found false when none)
	LastBefore(ctx context.Context, assetID uuid.UUID, day time.Time) (decimal.Decimal, bool, error)
	// Insert stores closes, a close already cached is kept; the last price date of the asset is updated
	Insert(ctx context.Context, prices []Price) error
	// Upsert stores a close, replacing the cached one; the last price date of the asset is updated
	Upsert(ctx context.Context, price Price) error
	// Delete removes the close of a day (false when none); the last price date of the asset is updated
	Delete(ctx context.Context, assetID uuid.UUID, day time.Time) (bool, error)
}

// Service resolves the daily closes of the assets (cache first, then provider)
type Service interface {
	// Closes returns the close of the asset for each day between start and end (inclusive), keyed by day.
	// Days without quote hold the last known close; days before the first known close are absent.
	Closes(ctx context.Context, asset Asset, start, end time.Time) (map[string]decimal.Decimal, error)
	// Search queries the providers (an ISIN is only searched on Yahoo Finance)
	Search(ctx context.Context, query string) ([]Candidate, error)
}

var (
	_globalServiceMu sync.RWMutex
	_globalService   Service
)

// S is used to access the global service singleton
func S() Service {
	_globalServiceMu.RLock()
	defer _globalServiceMu.RUnlock()
	return _globalService
}

// ReplaceGlobals affect a new service to the global service singleton
func ReplaceGlobals(service Service) func() {
	_globalServiceMu.Lock()
	defer _globalServiceMu.Unlock()
	prev := _globalService
	_globalService = service
	return func() { ReplaceGlobals(prev) }
}

// Day truncates a time to its UTC day
func Day(t time.Time) time.Time {
	return fx.Day(t)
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

// ReplaceRepositoryGlobals affect a new repository to the global repository singleton
func ReplaceRepositoryGlobals(repository Repository) func() {
	_globalRepositoryMu.Lock()
	defer _globalRepositoryMu.Unlock()
	prev := _globalRepository
	_globalRepository = repository
	return func() { ReplaceRepositoryGlobals(prev) }
}
