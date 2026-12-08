package fx_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

type memoryRepository struct {
	rates  map[string]decimal.Decimal
	stored int
}

func (m *memoryRepository) GetRange(_ context.Context, _, _ string, start, end time.Time) (map[string]decimal.Decimal, error) {
	result := map[string]decimal.Decimal{}
	for k, v := range m.rates {
		if d, _ := time.Parse(fx.DateLayout, k); !d.Before(fx.Day(start)) && !d.After(fx.Day(end)) {
			result[k] = v
		}
	}
	return result, nil
}

func (m *memoryRepository) Upsert(_ context.Context, rates []fx.Rate, _ string) error {
	for _, r := range rates {
		m.rates[r.Date.Format(fx.DateLayout)] = r.Rate
		m.stored++
	}
	return nil
}

type fakeProvider struct {
	calls     int
	published map[string]decimal.Decimal
	err       error
}

func (p *fakeProvider) Range(context.Context, time.Time, time.Time, string, string) (map[string]decimal.Decimal, error) {
	p.calls++
	return p.published, p.err
}

func day(s string) time.Time {
	d, _ := time.Parse(fx.DateLayout, s)
	return d
}

// TestService_Rates tests the resolution of the daily rates
func TestService_Rates(t *testing.T) {
	// 2025-01-03 is a friday : the saturday and the sunday use its rate, then monday has its own
	provider := &fakeProvider{published: map[string]decimal.Decimal{
		"2025-01-03": decimal.RequireFromString("0.97"),
		"2025-01-06": decimal.RequireFromString("0.96"),
	}}
	repository := &memoryRepository{rates: map[string]decimal.Decimal{}}
	service := fx.NewService(repository, provider, "")
	days := []time.Time{day("2025-01-04"), day("2025-01-05"), day("2025-01-06"), day("2025-01-03")}

	rates, err := service.Rates(context.Background(), "USD", "EUR", days)
	assert.NoError(t, err)
	assert.Equal(t, "0.97", rates["2025-01-04"].String(), "saturday uses the friday rate")
	assert.Equal(t, "0.97", rates["2025-01-05"].String(), "sunday uses the friday rate")
	assert.Equal(t, "0.96", rates["2025-01-06"].String())
	assert.Equal(t, "0.97", rates["2025-01-03"].String())
	assert.Equal(t, 1, provider.calls)

	// Cached : the provider is not called again
	rates, err = service.Rates(context.Background(), "USD", "EUR", days)
	assert.NoError(t, err)
	assert.Len(t, rates, 4)
	assert.Equal(t, 1, provider.calls, "a day is only ever fetched once")
}

// TestService_Rates_SameCurrency tests that the identity needs no lookup
func TestService_Rates_SameCurrency(t *testing.T) {
	provider := &fakeProvider{}
	service := fx.NewService(&memoryRepository{rates: map[string]decimal.Decimal{}}, provider, "")
	rates, err := service.Rates(context.Background(), "EUR", "EUR", []time.Time{day("2025-01-03")})
	assert.NoError(t, err)
	assert.True(t, rates["2025-01-03"].Equal(decimal.NewFromInt(1)))
	assert.Equal(t, 0, provider.calls)
}

// TestService_Rates_ProviderFailure tests that nothing is invented when the provider fails
func TestService_Rates_ProviderFailure(t *testing.T) {
	provider := &fakeProvider{err: errors.New("down")}
	service := fx.NewService(&memoryRepository{rates: map[string]decimal.Decimal{}}, provider, "")
	rates, err := service.Rates(context.Background(), "BTC", "EUR", []time.Time{day("2025-01-03")})
	assert.NoError(t, err)
	assert.Empty(t, rates)
}

// TestFrankfurterProvider tests the decoding of the time series and the requested URL
func TestFrankfurterProvider(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "/2025-01-01..2025-01-10", r.URL.Path)
		assert.Equal(t, "USD", r.URL.Query().Get("base"))
		assert.Equal(t, "EUR", r.URL.Query().Get("symbols"))
		_, _ = w.Write([]byte(`{"base":"USD","rates":{"2024-12-31":{"EUR":0.96},"2025-01-02":{"EUR":0.97}}}`))
	}))
	defer server.Close()

	provider := fx.NewFrankfurterProvider(server.URL, time.Second)
	rates, err := provider.Range(context.Background(), day("2025-01-01"), day("2025-01-10"), "USD", "EUR")
	assert.NoError(t, err)
	assert.Equal(t, "0.96", rates["2024-12-31"].String())
	assert.Equal(t, "0.97", rates["2025-01-02"].String())
	assert.Equal(t, int32(1), calls.Load())
}

// TestFrankfurterProvider_Unsupported tests the error for a currency unknown to the provider
func TestFrankfurterProvider_Unsupported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	_, err := fx.NewFrankfurterProvider(server.URL, time.Second).Range(context.Background(), day("2025-01-01"), day("2025-01-10"), "BTC", "EUR")
	assert.ErrorIs(t, err, fx.ErrRateUnavailable)
}

// TestFrankfurterProvider_LongRange tests that a range longer than a year is split
func TestFrankfurterProvider_LongRange(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"rates":{}}`))
	}))
	defer server.Close()

	_, err := fx.NewFrankfurterProvider(server.URL, time.Second).Range(context.Background(), day("2020-01-01"), day("2025-01-01"), "USD", "EUR")
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, int(calls.Load()), 5)
}
