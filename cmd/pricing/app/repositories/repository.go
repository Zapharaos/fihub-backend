// Package repositories holds the storage of the pricing service: assets, held assets and the currencies used by
// the users (the closes themselves are cached by internal/pricing).
package repositories

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/google/uuid"
)

// HeldAsset is an asset used by transactions, with the date of its first transaction
type HeldAsset struct {
	pricing.Asset
	FirstDate time.Time `db:"first_date"`
}

// CurrencyPair is a currency used by the users (transactions and quotes) and a base currency it is converted into
type CurrencyPair struct {
	From      string    `db:"from_currency"`
	To        string    `db:"to_currency"`
	FirstDate time.Time `db:"first_date"`
}

// Repository is the storage of the pricing service
type Repository interface {
	// GetAsset returns an asset
	GetAsset(ctx context.Context, assetID uuid.UUID) (models.Asset, bool, error)
	// SearchAssets returns the assets whose symbol, name or isin matches the query
	SearchAssets(ctx context.Context, query string, limit int) ([]models.Asset, error)
	// HeldAssets returns the assets priced by a provider which are used by transactions
	HeldAssets(ctx context.Context) ([]HeldAsset, error)
	// FirstTransactionDate returns the date of the first transaction of an asset (nil when unused)
	FirstTransactionDate(ctx context.Context, assetID uuid.UUID) (*time.Time, error)
	// HoldsAsset indicates whether a user has transactions of an asset
	HoldsAsset(ctx context.Context, userID, assetID uuid.UUID) (bool, error)
	// CurrencyPairs returns the currencies used by the users, paired with their base (analysis) currency
	CurrencyPairs(ctx context.Context) ([]CurrencyPair, error)
	// AssetsWithoutLogo returns the assets of a price source mapped to a provider id but without logo
	AssetsWithoutLogo(ctx context.Context, source models.PriceSource, limit int) ([]models.Asset, error)
	// SetLogo sets the logo of an asset which has none (an administrator may have set one meanwhile)
	SetLogo(ctx context.Context, assetID uuid.UUID, logoURL string) error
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
