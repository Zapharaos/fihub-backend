package pricing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// memoryRepository is an in memory Repository
type memoryRepository struct {
	closes map[string]decimal.Decimal
	stored []pricing.Price
	err    error
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{closes: map[string]decimal.Decimal{}}
}

func (m *memoryRepository) GetRange(_ context.Context, _ uuid.UUID, start, end time.Time) (map[string]decimal.Decimal, error) {
	if m.err != nil {
		return nil, m.err
	}
	result := map[string]decimal.Decimal{}
	for k, v := range m.closes {
		if d := day(k); !d.Before(pricing.Day(start)) && !d.After(pricing.Day(end)) {
			result[k] = v
		}
	}
	return result, nil
}

func (m *memoryRepository) LastBefore(_ context.Context, _ uuid.UUID, d time.Time) (decimal.Decimal, bool, error) {
	var best string
	for k := range m.closes {
		if day(k).Before(pricing.Day(d)) && k > best {
			best = k
		}
	}
	if best == "" {
		return decimal.Zero, false, nil
	}
	return m.closes[best], true, nil
}

func (m *memoryRepository) Insert(_ context.Context, prices []pricing.Price) error {
	for _, p := range prices {
		if _, ok := m.closes[p.Date.Format(pricing.DateLayout)]; !ok {
			m.closes[p.Date.Format(pricing.DateLayout)] = p.Close
		}
		m.stored = append(m.stored, p)
	}
	return nil
}

func (m *memoryRepository) Upsert(_ context.Context, p pricing.Price) error {
	m.closes[p.Date.Format(pricing.DateLayout)] = p.Close
	return nil
}

func (m *memoryRepository) Delete(_ context.Context, _ uuid.UUID, d time.Time) (bool, error) {
	key := d.Format(pricing.DateLayout)
	_, ok := m.closes[key]
	delete(m.closes, key)
	return ok, nil
}

// fakeProvider is a PriceProvider returning fixed closes
type fakeProvider struct {
	calls      int
	published  map[string]decimal.Decimal
	candidates []pricing.Candidate
	err        error
}

func (p *fakeProvider) Range(context.Context, string, string, time.Time, time.Time) (map[string]decimal.Decimal, error) {
	p.calls++
	return p.published, p.err
}

func (p *fakeProvider) Search(context.Context, string) ([]pricing.Candidate, error) {
	p.calls++
	return p.candidates, p.err
}

func clock(s string) func() time.Time {
	return func() time.Time { return day(s).Add(15 * time.Hour) }
}

func yahooAsset() pricing.Asset {
	id, currency := "CW8.PA", "EUR"
	return pricing.Asset{ID: uuid.New(), PriceSource: models.PriceSourceYahoo, PriceSourceID: &id, QuoteCurrency: &currency}
}

// TestService_Closes tests the gap fill, the carry over of the last close and the cache
func TestService_Closes(t *testing.T) {
	// 2025-01-03 is a friday: the week-end carries its close, monday has its own
	provider := &fakeProvider{published: map[string]decimal.Decimal{
		"2025-01-02": decimal.RequireFromString("100"),
		"2025-01-03": decimal.RequireFromString("101"),
		"2025-01-06": decimal.RequireFromString("103"),
	}}
	repository := newMemoryRepository()
	service := pricing.NewServiceWithClock(repository, map[models.PriceSource]pricing.PriceProvider{models.PriceSourceYahoo: provider}, clock("2025-01-07"))
	asset := yahooAsset()

	closes, err := service.Closes(context.Background(), asset, day("2025-01-03"), day("2025-01-10"))
	require.NoError(t, err)
	assert.Equal(t, "101", closes["2025-01-03"].String())
	assert.Equal(t, "101", closes["2025-01-04"].String(), "saturday uses the friday close")
	assert.Equal(t, "101", closes["2025-01-05"].String(), "sunday uses the friday close")
	assert.Equal(t, "103", closes["2025-01-06"].String())
	assert.Equal(t, "103", closes["2025-01-07"].String(), "today carries the last close")
	assert.Len(t, closes, 5, "the days after today are ignored")
	assert.Equal(t, 1, provider.calls)
	assert.Len(t, repository.stored, 4, "only the requested days before today are cached")

	// Cached: only the days which are still missing (today) are requested again
	closes, err = service.Closes(context.Background(), asset, day("2025-01-03"), day("2025-01-06"))
	require.NoError(t, err)
	assert.Len(t, closes, 4)
	assert.Equal(t, 1, provider.calls, "a cached day is never requested again")
}

// TestService_Closes_CarryFromHistory tests the carry over of a close cached before the range
func TestService_Closes_CarryFromHistory(t *testing.T) {
	repository := newMemoryRepository()
	repository.closes["2024-12-01"] = decimal.RequireFromString("42")
	manual := pricing.Asset{ID: uuid.New(), PriceSource: models.PriceSourceManual}
	service := pricing.NewServiceWithClock(repository, nil, clock("2025-01-10"))

	closes, err := service.Closes(context.Background(), manual, day("2025-01-01"), day("2025-01-02"))
	require.NoError(t, err)
	assert.Equal(t, "42", closes["2025-01-01"].String())
	assert.Equal(t, "42", closes["2025-01-02"].String())
}

// TestService_Closes_NoSource tests the assets without price source, and an empty range
func TestService_Closes_NoSource(t *testing.T) {
	service := pricing.NewService(newMemoryRepository(), nil)
	closes, err := service.Closes(context.Background(), pricing.Asset{ID: uuid.New(), PriceSource: models.PriceSourceNone},
		day("2025-01-01"), day("2025-01-02"))
	assert.NoError(t, err)
	assert.Empty(t, closes)

	closes, err = service.Closes(context.Background(), yahooAsset(), day("2025-01-02"), day("2025-01-01"))
	assert.NoError(t, err)
	assert.Empty(t, closes)
}

// TestService_Closes_ProviderFailure tests that nothing is invented when the provider fails or is not configured
func TestService_Closes_ProviderFailure(t *testing.T) {
	provider := &fakeProvider{err: errors.New("down")}
	service := pricing.NewServiceWithClock(newMemoryRepository(), map[models.PriceSource]pricing.PriceProvider{models.PriceSourceYahoo: provider}, clock("2025-01-10"))
	closes, err := service.Closes(context.Background(), yahooAsset(), day("2025-01-01"), day("2025-01-02"))
	assert.NoError(t, err)
	assert.Empty(t, closes)

	id := "bitcoin"
	crypto := pricing.Asset{ID: uuid.New(), PriceSource: models.PriceSourceCoinGecko, PriceSourceID: &id}
	closes, err = service.Closes(context.Background(), crypto, day("2025-01-01"), day("2025-01-02"))
	assert.NoError(t, err)
	assert.Empty(t, closes)

	// A partial cache is still served
	repository := newMemoryRepository()
	repository.closes["2025-01-01"] = decimal.RequireFromString("7")
	service = pricing.NewServiceWithClock(repository, map[models.PriceSource]pricing.PriceProvider{models.PriceSourceYahoo: provider}, clock("2025-01-10"))
	closes, err = service.Closes(context.Background(), yahooAsset(), day("2025-01-01"), day("2025-01-02"))
	assert.NoError(t, err)
	assert.Equal(t, "7", closes["2025-01-02"].String())
}

// TestService_Closes_RepositoryFailure tests a cache failure
func TestService_Closes_RepositoryFailure(t *testing.T) {
	repository := newMemoryRepository()
	repository.err = errors.New("db down")
	service := pricing.NewService(repository, nil)
	_, err := service.Closes(context.Background(), yahooAsset(), day("2025-01-01"), day("2025-01-02"))
	assert.Error(t, err)
}

// TestService_Search tests the merge of the providers and the failures
func TestService_Search(t *testing.T) {
	yahoo := &fakeProvider{candidates: []pricing.Candidate{{Symbol: "CW8", Source: models.PriceSourceYahoo}}}
	coingecko := &fakeProvider{candidates: []pricing.Candidate{{Symbol: "BTC", Source: models.PriceSourceCoinGecko}}}
	service := pricing.NewService(newMemoryRepository(), map[models.PriceSource]pricing.PriceProvider{
		models.PriceSourceYahoo: yahoo, models.PriceSourceCoinGecko: coingecko,
	})

	candidates, err := service.Search(context.Background(), "x")
	require.NoError(t, err)
	require.Len(t, candidates, 2)
	assert.Equal(t, "CW8", candidates[0].Symbol)
	assert.Equal(t, "BTC", candidates[1].Symbol)

	candidates, err = service.Search(context.Background(), "  ")
	assert.NoError(t, err)
	assert.Empty(t, candidates)

	coingecko.err = errors.New("rate limited")
	candidates, err = service.Search(context.Background(), "x")
	assert.NoError(t, err, "a failing provider is skipped")
	assert.Len(t, candidates, 1)

	yahoo.err = errors.New("down")
	_, err = service.Search(context.Background(), "x")
	assert.Error(t, err, "every provider failed")
}

// TestGlobals tests the singletons
func TestGlobals(t *testing.T) {
	service := pricing.NewService(newMemoryRepository(), nil)
	restore := pricing.ReplaceGlobals(service)
	assert.Equal(t, service, pricing.S())
	restore()

	repository := newMemoryRepository()
	restoreRepository := pricing.ReplaceRepositoryGlobals(repository)
	assert.Equal(t, repository, pricing.R())
	restoreRepository()

	currency, id := "EUR", "X"
	assert.Equal(t, "EUR", pricing.Asset{QuoteCurrency: &currency}.Currency())
	assert.Equal(t, "X", pricing.Asset{PriceSourceID: &id}.SourceID())
	assert.Empty(t, pricing.Asset{}.Currency())
	assert.Empty(t, pricing.Asset{}.SourceID())
	assert.True(t, pricing.IsISIN("LU1681043599"))
	assert.False(t, pricing.IsISIN("CW8"))
}
