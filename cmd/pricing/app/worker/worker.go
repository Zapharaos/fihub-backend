// Package worker keeps the price history up to date: it backfills the missing closes of every held asset from its
// first transaction, refreshes them daily at a configurable hour or on demand, and backfills the exchange rates
// of the currencies used by the users towards their base currency.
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
}

// DefaultConfig returns the default configuration (refresh after 22:00 UTC, once the markets are closed)
func DefaultConfig() Config {
	return Config{RefreshHour: 22, CheckEvery: 5 * time.Minute, RunTimeout: 2 * time.Hour, OnDemandHistoryDays: 365}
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
	lastDaily string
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

// DailyDue indicates whether the daily refresh is due at now (after the refresh hour, not done yet today)
func (e *Engine) DailyDue(now time.Time) bool {
	now = now.UTC()
	e.mu.Lock()
	defer e.mu.Unlock()
	return now.Hour() >= e.Config.RefreshHour && e.lastDaily != now.Format(pricing.DateLayout)
}

func (e *Engine) markDaily(now time.Time) {
	e.mu.Lock()
	e.lastDaily = now.UTC().Format(pricing.DateLayout)
	e.mu.Unlock()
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

// Start runs the initial backfill, then the daily refreshes and the on demand ones until ctx is done.
// It returns a function waiting for the end of the worker.
func (e *Engine) Start(ctx context.Context) func() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		// Initial backfill (new assets, missed days while stopped)
		e.RefreshAll(ctx)
		if e.DailyDue(e.Now()) {
			e.markDaily(e.Now())
		}
		ticker := time.NewTicker(e.Config.CheckEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case assetID := <-e.trigger:
				if assetID == uuid.Nil {
					e.RefreshAll(ctx)
				} else if err := e.RefreshAsset(ctx, assetID); err != nil {
					zap.L().Warn("pricing: refresh asset on demand", zap.String("asset_id", assetID.String()), zap.Error(err))
				}
			case <-ticker.C:
				if now := e.Now(); e.DailyDue(now) {
					e.markDaily(now)
					e.RefreshAll(ctx)
				}
			}
		}
	}()
	return wg.Wait
}
