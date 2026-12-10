// Package repositories holds the storage of the portfolio service: the inputs of the engine (accounts, assets,
// transactions, closes), the daily snapshots and the dirty marks.
package repositories

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Inputs are the data replayed by the engine for a user
type Inputs struct {
	Accounts []portfolio.Account
	Assets   []portfolio.Asset
	Txs      []portfolio.Tx
}

// Close is a cached close of an asset
type Close struct {
	AssetID  uuid.UUID       `db:"asset_id"`
	Date     time.Time       `db:"price_date"`
	Close    decimal.Decimal `db:"close"`
	Currency string          `db:"currency"`
}

// DirtyMark is an account whose snapshots must be recomputed from FromDate
type DirtyMark struct {
	AccountID uuid.UUID `db:"account_id"`
	UserID    uuid.UUID `db:"user_id"`
	FromDate  time.Time `db:"from_date"`
	Version   int64     `db:"version"`
}

// Claim is the set of dirty marks of a user claimed by a worker
type Claim struct {
	UserID uuid.UUID
	Marks  []DirtyMark
}

// From returns the earliest day to recompute
func (c Claim) From() time.Time {
	var from time.Time
	for i, m := range c.Marks {
		if i == 0 || m.FromDate.Before(from) {
			from = m.FromDate
		}
	}
	return portfolio.Day(from)
}

// SnapshotFilter selects snapshots of a user
type SnapshotFilter struct {
	UserID     uuid.UUID
	AccountIDs []uuid.UUID
	AssetID    uuid.UUID // uuid.Nil: every asset
	From       time.Time // zero: no lower bound
	To         time.Time // zero: no upper bound
}

// Repository is the storage of the portfolio service
type Repository interface {
	// BaseCurrency returns the analysis currency of a user
	BaseCurrency(ctx context.Context, userID uuid.UUID) (string, error)
	// Inputs returns the accounts, assets and transactions of a user
	Inputs(ctx context.Context, userID uuid.UUID) (Inputs, error)
	// Catalog returns the accounts of a user and the assets of its transactions (Inputs without transactions)
	Catalog(ctx context.Context, userID uuid.UUID) (Inputs, error)
	// Closes returns the cached closes of assets from a day
	Closes(ctx context.Context, assetIDs []uuid.UUID, from time.Time) ([]Close, error)
	// Asset returns an asset (found false when unknown)
	Asset(ctx context.Context, assetID uuid.UUID) (portfolio.Asset, bool, error)

	// ClaimDirty claims the dirty marks of the user with the oldest pending mark (nil when none). A claim older
	// than lease is considered abandoned and can be claimed again.
	ClaimDirty(ctx context.Context, lease time.Duration) (*Claim, error)
	// ReleaseDirty clears the marks of a claim which were not changed since, and releases the others
	ReleaseDirty(ctx context.Context, claim Claim) error
	// MarkUserDirty marks every account of a user with transactions, from its first transaction
	MarkUserDirty(ctx context.Context, userID uuid.UUID) error
	// RollForward marks the accounts whose snapshots stop before day, from the day after their last snapshot
	RollForward(ctx context.Context, day time.Time) (int64, error)
	// Pending indicates whether the user has dirty marks
	Pending(ctx context.Context, userID uuid.UUID) (bool, error)
	// ComputedAt returns when the snapshots of the user were last computed (nil: none)
	ComputedAt(ctx context.Context, userID uuid.UUID) (*time.Time, error)

	// SaveSnapshots replaces the snapshots of a user from a day (inclusive) in a single transaction
	SaveSnapshots(ctx context.Context, userID uuid.UUID, from time.Time, base string, result portfolio.Result) error
	// LastSnapshotDate returns the last day of the snapshots of a user (nil when none)
	LastSnapshotDate(ctx context.Context, userID uuid.UUID) (*time.Time, error)
	// FirstSnapshotDate returns the first day of the snapshots of a user (nil when none)
	FirstSnapshotDate(ctx context.Context, userID uuid.UUID) (*time.Time, error)
	// AccountSnapshots returns the account snapshots, ordered by day then account
	AccountSnapshots(ctx context.Context, filter SnapshotFilter) ([]portfolio.AccountSnapshot, error)
	// PositionSnapshots returns the position snapshots, ordered by day, account then asset
	PositionSnapshots(ctx context.Context, filter SnapshotFilter) ([]portfolio.PositionSnapshot, error)
	// LatestPositions returns, for each position, its last snapshot on or before filter.To
	LatestPositions(ctx context.Context, filter SnapshotFilter) ([]portfolio.PositionSnapshot, error)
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
