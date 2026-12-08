package worker_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/worker"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePrices records the Closes requests
type fakePrices struct {
	mu    sync.Mutex
	calls map[uuid.UUID]time.Time
	err   error
}

func (f *fakePrices) Closes(_ context.Context, asset pricing.Asset, start, _ time.Time) (map[string]decimal.Decimal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[asset.ID] = start
	return map[string]decimal.Decimal{}, f.err
}

func (f *fakePrices) Search(context.Context, string) ([]pricing.Candidate, error) { return nil, nil }

func (f *fakePrices) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// fakeRates records the Rates requests
type fakeRates struct {
	mu    sync.Mutex
	pairs []string
	days  int
}

func (f *fakeRates) Rates(_ context.Context, from, to string, days []time.Time) (map[string]decimal.Decimal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pairs = append(f.pairs, from+to)
	f.days += len(days)
	return nil, errors.New("unsupported")
}

func day(s string) time.Time {
	d, _ := time.Parse(pricing.DateLayout, s)
	return d
}

func setup(t *testing.T) (*worker.Engine, *repositories.Memory, *fakePrices, *fakeRates, uuid.UUID) {
	memory := repositories.NewMemory()
	t.Cleanup(repositories.ReplaceGlobals(memory))
	id, sourceID := uuid.New(), "bitcoin"
	memory.Assets[id] = models.Asset{ID: id, PriceSource: models.PriceSourceCoinGecko, PriceSourceID: &sourceID}
	memory.FirstDates[id] = day("2025-01-01")
	manual := uuid.New()
	memory.Assets[manual] = models.Asset{ID: manual, PriceSource: models.PriceSourceManual}
	memory.FirstDates[manual] = day("2025-01-01")
	memory.Pairs = []repositories.CurrencyPair{{From: "USD", To: "EUR", FirstDate: day("2025-01-01")}}

	prices := &fakePrices{calls: map[uuid.UUID]time.Time{}}
	rates := &fakeRates{}
	engine := worker.New(worker.Config{RefreshHour: 22})
	engine.Prices = func() pricing.Service { return prices }
	engine.FX = func() fx.Service { return rates }
	engine.Now = func() time.Time { return day("2025-01-10").Add(23 * time.Hour) }
	return engine, memory, prices, rates, id
}

// TestRefreshAll tests the backfill of the held assets from their first transaction and of the rates
func TestRefreshAll(t *testing.T) {
	engine, memory, prices, rates, id := setup(t)

	assert.Equal(t, 1, engine.RefreshAll(context.Background()))
	assert.Equal(t, day("2025-01-01"), prices.calls[id], "history from the first transaction")
	assert.Equal(t, 1, prices.count(), "the manual assets are not fetched")
	assert.Equal(t, []string{"USDEUR"}, rates.pairs)
	assert.Equal(t, 10, rates.days, "every day from the first transaction to today")

	prices.err = errors.New("down")
	assert.Equal(t, 0, engine.RefreshAll(context.Background()))

	memory.Err = errors.New("db down")
	assert.Equal(t, 0, engine.RefreshAll(context.Background()))
	engine.RefreshRates(context.Background())
}

// TestRefreshAsset tests an on demand refresh
func TestRefreshAsset(t *testing.T) {
	engine, memory, prices, _, id := setup(t)

	require.NoError(t, engine.RefreshAsset(context.Background(), id))
	assert.Equal(t, day("2025-01-01"), prices.calls[id])

	// Without transaction: the last OnDemandHistoryDays
	delete(memory.FirstDates, id)
	require.NoError(t, engine.RefreshAsset(context.Background(), id))
	assert.Equal(t, day("2025-01-10").AddDate(0, 0, -365), prices.calls[id])

	// Unknown asset: nothing to do
	assert.NoError(t, engine.RefreshAsset(context.Background(), uuid.New()))

	memory.Err = errors.New("db down")
	assert.Error(t, engine.RefreshAsset(context.Background(), id))
}

// TestDailyDue tests the daily schedule
func TestDailyDue(t *testing.T) {
	engine := worker.New(worker.Config{RefreshHour: 22})
	assert.False(t, engine.DailyDue(day("2025-01-10").Add(21*time.Hour)), "before the refresh hour")
	assert.True(t, engine.DailyDue(day("2025-01-10").Add(22*time.Hour)))

	defaults := worker.New(worker.Config{RefreshHour: 30})
	assert.Equal(t, worker.DefaultConfig(), defaults.Config)
}

// TestTrigger tests the queue of the on demand refreshes
func TestTrigger(t *testing.T) {
	engine := worker.New(worker.Config{})
	for i := 0; i < 16; i++ {
		assert.True(t, engine.Trigger(uuid.New()))
	}
	assert.False(t, engine.Trigger(uuid.Nil), "the queue is full")
}

// TestStart tests the initial backfill, the on demand refreshes and the shutdown
func TestStart(t *testing.T) {
	engine, _, prices, rates, id := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	wait := engine.Start(ctx)

	assert.Eventually(t, func() bool { return prices.count() == 1 }, time.Second, 10*time.Millisecond)
	assert.Eventually(t, func() bool { return !engine.DailyDue(engine.Now()) }, time.Second, 10*time.Millisecond,
		"the initial backfill counts as the daily refresh")

	prices.mu.Lock()
	delete(prices.calls, id)
	prices.mu.Unlock()
	assert.True(t, engine.Trigger(id))
	assert.Eventually(t, func() bool { return prices.count() == 1 }, time.Second, 10*time.Millisecond)

	assert.True(t, engine.Trigger(uuid.Nil))
	assert.Eventually(t, func() bool {
		rates.mu.Lock()
		defer rates.mu.Unlock()
		return len(rates.pairs) >= 2
	}, time.Second, 10*time.Millisecond)

	cancel()
	wait()
}

type fakeLogos struct {
	logos map[string]string
	err   error
	ids   []string
}

func (f *fakeLogos) Logos(_ context.Context, ids []string) (map[string]string, error) {
	f.ids = ids
	return f.logos, f.err
}

// TestBackfillLogos tests the lazy backfill of the CoinGecko logos
func TestBackfillLogos(t *testing.T) {
	engine, memory, _, _, id := setup(t)
	assert.Zero(t, engine.BackfillLogos(context.Background()), "no provider: nothing done")

	logos := &fakeLogos{logos: map[string]string{"bitcoin": "https://coin-images.coingecko.com/b.png"}, err: errors.New("partial")}
	engine.Logos = logos
	assert.Equal(t, 1, engine.BackfillLogos(context.Background()), "partial results are stored")
	assert.Equal(t, []string{"bitcoin"}, logos.ids)
	assert.Equal(t, "https://coin-images.coingecko.com/b.png", *memory.Assets[id].LogoURL)

	logos.ids = nil
	assert.Zero(t, engine.BackfillLogos(context.Background()), "assets with a logo are skipped")
	assert.Nil(t, logos.ids)

	memory.Err = errors.New("boom")
	assert.Zero(t, engine.BackfillLogos(context.Background()))
}
