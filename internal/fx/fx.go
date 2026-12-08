// Package fx converts amounts between currencies at the daily exchange rate.
//
// Rates are the ECB reference rates served by the free Frankfurter API (no API key). They are cached in the
// exchange_rates table: a given day is only ever fetched once. Days without publication (week-ends, holidays)
// use the last published rate, like the ECB convention.
package fx

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/shopspring/decimal"
)

// ErrRateUnavailable is returned when no rate can be resolved for a currency pair
var ErrRateUnavailable = errors.New("fx-rate-unavailable")

// DateLayout is the layout of the days used by the provider and the cache
const DateLayout = "2006-01-02"

// Rate is the value of 1 unit of From expressed in To on a day
type Rate struct {
	Date time.Time
	From string
	To   string
	Rate decimal.Decimal
}

// Provider fetches the published daily rates of a currency pair
type Provider interface {
	// Range returns the rates published between start and end (inclusive), keyed by day (YYYY-MM-DD).
	// It also includes the last rate published before start so that every day of the range can be resolved.
	Range(ctx context.Context, start, end time.Time, from, to string) (map[string]decimal.Decimal, error)
}

// Repository caches the daily rates
type Repository interface {
	// GetRange returns the cached rates of the pair between start and end (inclusive), keyed by day
	GetRange(ctx context.Context, from, to string, start, end time.Time) (map[string]decimal.Decimal, error)
	// Upsert stores rates
	Upsert(ctx context.Context, rates []Rate, source string) error
}

// Service resolves the daily rates (cache first, then provider)
type Service interface {
	// Rates returns, for each of the days, the rate converting 1 unit of from into to.
	// The result is keyed by day (YYYY-MM-DD, UTC). Days without any rate are absent.
	Rates(ctx context.Context, from, to string, days []time.Time) (map[string]decimal.Decimal, error)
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
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
