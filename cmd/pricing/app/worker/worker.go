// Package worker keeps the price history up to date: it backfills the missing closes of every held asset from its
// first transaction, refreshes them daily at a configurable hour or on demand, and backfills the exchange rates
// of the currencies used by the users towards their base currency.
//
// Prompt backfill: database triggers (migration 20261215100000_pricing_pending) mark in pricing_pending the
// provider priced assets which get a transaction not covered by their closes (first or backdated transaction, from
// any write path: manual entry, import, synchronization) and the assets created or remapped to a provider. The
// worker polls these marks every PendingEvery, in the same goroutine as the other refreshes (one fetch at a time,
// providers rate limits respected), and clears a mark only when it was not bumped meanwhile. The new closes then
// mark the portfolios dirty through the asset_prices triggers.
//
// Catch-up: the time of the last daily refresh is persisted (pricing_runs); when it is older than the last
// scheduled slot (or unknown), the daily refresh runs StartupDelay after the start.
package worker

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Config is the configuration of the worker
type Config struct {
	// RefreshHour is the hour (UTC, 0-23) after which the daily refresh runs
	RefreshHour int
	// CheckEvery is the period of the scheduler checking whether the daily refresh is due
	CheckEvery time.Duration
	// RunTimeout bounds the duration of a refresh
	RunTimeout time.Duration
	// OnDemandHistoryDays is the history refreshed for an asset without transactions (on demand)
	OnDemandHistoryDays int
	// PendingEvery is the period of the poll of the assets marked for a prompt backfill
	PendingEvery time.Duration
	// PendingBatch is the number of marked assets claimed per poll
	PendingBatch int
	// PendingLease is the delay after which a claimed but not cleared asset (failed backfill) is retried
	PendingLease time.Duration
	// StartupDelay is the delay before the catch-up of a missed daily refresh and the first poll
	StartupDelay time.Duration
}

// DailyJob is the name of the daily refresh in pricing_runs
const DailyJob = "daily_refresh"

// DefaultConfig returns the default configuration (refresh after 22:00 UTC, once the markets are closed)
func DefaultConfig() Config {
	return Config{RefreshHour: 22, CheckEvery: 5 * time.Minute, RunTimeout: 2 * time.Hour, OnDemandHistoryDays: 365,
		PendingEvery: 30 * time.Second, PendingBatch: 20, PendingLease: 15 * time.Minute, StartupDelay: 10 * time.Second}
}

// Engine runs the refreshes (one at a time)
type Engine struct {
	Config Config
	// Prices resolves and caches the closes
	Prices func() pricing.Service
	// FX resolves and caches the exchange rates (nil: no rates backfill)
	FX func() fx.Service
	// Logos fetches the logos of the CoinGecko assets (nil: no logos backfill)
	Logos pricing.LogoProvider
	// Now returns the current time (replaced in tests)
	Now func() time.Time

	trigger   chan uuid.UUID
	mu        sync.Mutex
	lastDaily time.Time
}

// New returns an engine
func New(cfg Config) *Engine {
	def := DefaultConfig()
	if cfg.RefreshHour < 0 || cfg.RefreshHour > 23 {
		cfg.RefreshHour = def.RefreshHour
	}
	if cfg.CheckEvery <= 0 {
		cfg.CheckEvery = def.CheckEvery
	}
	if cfg.RunTimeout <= 0 {
		cfg.RunTimeout = def.RunTimeout
	}
	if cfg.OnDemandHistoryDays <= 0 {
		cfg.OnDemandHistoryDays = def.OnDemandHistoryDays
	}
	if cfg.PendingEvery <= 0 {
		cfg.PendingEvery = def.PendingEvery
	}
	if cfg.PendingBatch <= 0 {
		cfg.PendingBatch = def.PendingBatch
	}
	if cfg.PendingLease <= 0 {
		cfg.PendingLease = def.PendingLease
	}
	if cfg.StartupDelay < 0 {
		cfg.StartupDelay = def.StartupDelay
	}
	return &Engine{
		Config:  cfg,
		Prices:  pricing.S,
		FX:      fx.S,
		Now:     time.Now,
		trigger: make(chan uuid.UUID, 16),
	}
}

// Trigger requests a refresh: of an asset, or of every held asset (uuid.Nil). It returns false when too many
// refreshes are already queued.
func (e *Engine) Trigger(assetID uuid.UUID) bool {
	select {
	case e.trigger <- assetID:
		return true
	default:
		return false
	}
}

// LastSlot returns the last scheduled time of the daily refresh at or before now (RefreshHour UTC)
func (e *Engine) LastSlot(now time.Time) time.Time {
	now = now.UTC()
	slot := time.Date(now.Year(), now.Month(), now.Day(), e.Config.RefreshHour, 0, 0, 0, time.UTC)
	if now.Before(slot) {
		slot = slot.AddDate(0, 0, -1)
	}
	return slot
}

// lastDailyRun returns the last daily refresh: persisted, else known by this process (zero when unknown)
func (e *Engine) lastDailyRun(ctx context.Context) time.Time {
	e.mu.Lock()
	last := e.lastDaily
	e.mu.Unlock()
	if repo := repositories.R(); repo != nil {
		persisted, err := repo.LastRun(ctx, DailyJob)
		if err != nil {
			zap.L().Warn("pricing: read the last daily refresh", zap.Error(err))
		} else if persisted != nil && persisted.After(last) {
			last = *persisted
		}
	}
	return last
}

// DailyDue indicates whether the daily refresh is due at now: the last one is older than the last scheduled slot
// (or unknown, e.g. never run or missed while stopped)
func (e *Engine) DailyDue(now time.Time) bool {
	return e.lastDailyRun(context.Background()).Before(e.LastSlot(now))
}

func (e *Engine) markDaily(ctx context.Context, now time.Time) {
	e.mu.Lock()
	if now.After(e.lastDaily) {
		e.lastDaily = now
	}
	e.mu.Unlock()
	if repo := repositories.R(); repo != nil {
		if err := repo.SetLastRun(ctx, DailyJob, now); err != nil {
			zap.L().Warn("pricing: record the daily refresh", zap.Error(err))
		}
	}
}

// runDailyIfDue runs the daily refresh when due and records it
func (e *Engine) runDailyIfDue(ctx context.Context) bool {
	now := e.Now()
	if !e.DailyDue(now) {
		return false
	}
	e.RefreshAll(ctx)
	if ctx.Err() == nil {
		e.markDaily(ctx, now)
	}
	return true
}

// ProcessPending backfills the assets marked for a prompt backfill (pricing_pending), batch after batch. A mark is
// cleared only after a successful backfill and when it was not bumped meanwhile; a failed one is retried once its
// lease expires. It returns the number of assets backfilled.
func (e *Engine) ProcessPending(ctx context.Context) int {
	repo := repositories.R()
	if repo == nil {
		return 0
	}
	done := 0
	for ctx.Err() == nil {
		batch, err := repo.ClaimPending(ctx, e.Config.PendingBatch, e.Config.PendingLease)
		if err != nil {
			zap.L().Warn("pricing: claim the pending assets", zap.Error(err))
			return done
		}
		for _, pending := range batch {
			if ctx.Err() != nil {
				return done
			}
			if err := e.RefreshAsset(ctx, pending.AssetID); err != nil {
				zap.L().Warn("pricing: prompt backfill", zap.String("asset_id", pending.AssetID.String()), zap.Error(err))
				continue
			}
			if err := repo.DonePending(ctx, pending); err != nil {
				zap.L().Warn("pricing: clear the pending asset", zap.String("asset_id", pending.AssetID.String()), zap.Error(err))
				continue
			}
			done++
		}
		if len(batch) < e.Config.PendingBatch {
			break
		}
	}
	if done > 0 {
		zap.L().Info("pricing: prompt backfill done", zap.Int("assets", done))
	}
	return done
}

// RefreshAll backfills and refreshes the closes of every held asset, then the exchange rates.
// It returns the number of assets refreshed without error.
func (e *Engine) RefreshAll(ctx context.Context) int {
	ctx, cancel := context.WithTimeout(ctx, e.Config.RunTimeout)
	defer cancel()
	assets, err := repositories.R().HeldAssets(ctx)
	if err != nil {
		zap.L().Error("pricing: list the held assets", zap.Error(err))
		return 0
	}
	today := pricing.Day(e.Now())
	refreshed := 0
	for _, asset := range assets {
		if ctx.Err() != nil {
			break
		}
		if _, err := e.Prices().Closes(ctx, asset.Asset, asset.FirstDate, today); err != nil {
			zap.L().Warn("pricing: refresh asset", zap.String("asset_id", asset.ID.String()), zap.Error(err))
			continue
		}
		refreshed++
	}
	e.RefreshRates(ctx)
	e.BackfillLogos(ctx)
	zap.L().Info("pricing: refresh done", zap.Int("assets", len(assets)), zap.Int("refreshed", refreshed))
	return refreshed
}

// RefreshAsset refreshes the closes of an asset from its first transaction (or OnDemandHistoryDays)
func (e *Engine) RefreshAsset(ctx context.Context, assetID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, e.Config.RunTimeout)
	defer cancel()
	asset, found, err := repositories.R().GetAsset(ctx, assetID)
	if err != nil || !found || !asset.PriceSource.IsProvider() {
		return err
	}
	today := pricing.Day(e.Now())
	start := today.AddDate(0, 0, -e.Config.OnDemandHistoryDays)
	first, err := repositories.R().FirstTransactionDate(ctx, assetID)
	if err != nil {
		return err
	}
	if first != nil {
		start = *first
	}
	_, err = e.Prices().Closes(ctx, pricing.Asset{ID: asset.ID, PriceSource: asset.PriceSource,
		PriceSourceID: asset.PriceSourceID, QuoteCurrency: asset.QuoteCurrency}, start, today)
	return err
}

// logosBatch bounds the number of assets whose logo is backfilled per refresh
const logosBatch = 500

// BackfillLogos sets the logo of the CoinGecko assets which have none (lazily, at each full refresh).
// It returns the number of logos set.
func (e *Engine) BackfillLogos(ctx context.Context) int {
	if e.Logos == nil {
		return 0
	}
	assets, err := repositories.R().AssetsWithoutLogo(ctx, models.PriceSourceCoinGecko, logosBatch)
	if err != nil {
		zap.L().Error("pricing: list the assets without logo", zap.Error(err))
		return 0
	}
	if len(assets) == 0 {
		return 0
	}
	ids := make([]string, 0, len(assets))
	for _, a := range assets {
		ids = append(ids, *a.PriceSourceID)
	}
	logos, err := e.Logos.Logos(ctx, ids)
	if err != nil {
		// partial results are still stored
		zap.L().Warn("pricing: fetch the logos", zap.Error(err))
	}
	set := 0
	for _, a := range assets {
		logo, ok := logos[*a.PriceSourceID]
		if !ok {
			continue
		}
		if err := repositories.R().SetLogo(ctx, a.ID, logo); err != nil {
			zap.L().Warn("pricing: set the logo", zap.String("asset_id", a.ID.String()), zap.Error(err))
			continue
		}
		set++
	}
	return set
}

// RefreshRates backfills the daily exchange rates of the currencies used by the users towards their base currency
func (e *Engine) RefreshRates(ctx context.Context) {
	if e.FX == nil || e.FX() == nil {
		return
	}
	pairs, err := repositories.R().CurrencyPairs(ctx)
	if err != nil {
		zap.L().Error("pricing: list the currency pairs", zap.Error(err))
		return
	}
	today := pricing.Day(e.Now())
	for _, pair := range pairs {
		if ctx.Err() != nil {
			return
		}
		var days []time.Time
		for d := pricing.Day(pair.FirstDate); !d.After(today); d = d.AddDate(0, 0, 1) {
			days = append(days, d)
		}
		if _, err := e.FX().Rates(ctx, pair.From, pair.To, days); err != nil {
			zap.L().Warn("pricing: backfill rates", zap.String("from", pair.From), zap.String("to", pair.To), zap.Error(err))
		}
	}
}

// Start runs, StartupDelay after the start, the catch-up of a missed daily refresh and the pending backfills,
// then the daily refreshes, the pending backfills and the on demand refreshes until ctx is done.
// It returns a function waiting for the end of the worker.
func (e *Engine) Start(ctx context.Context) func() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		startup := time.NewTimer(e.Config.StartupDelay)
		defer startup.Stop()
		ticker := time.NewTicker(e.Config.CheckEvery)
		defer ticker.Stop()
		pending := time.NewTicker(e.Config.PendingEvery)
		defer pending.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-startup.C:
				e.runDailyIfDue(ctx)
				e.ProcessPending(ctx)
			case assetID := <-e.trigger:
				if assetID == uuid.Nil {
					e.RefreshAll(ctx)
				} else if err := e.RefreshAsset(ctx, assetID); err != nil {
					zap.L().Warn("pricing: refresh asset on demand", zap.String("asset_id", assetID.String()), zap.Error(err))
				}
			case <-pending.C:
				e.ProcessPending(ctx)
			case <-ticker.C:
				e.runDailyIfDue(ctx)
			}
		}
	}()
	return wg.Wait
}
