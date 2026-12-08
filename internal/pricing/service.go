package pricing

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

// maxCarryDays is the margin requested before the first missing day, so that it can carry a previous close
const maxCarryDays = 10

type service struct {
	repository Repository
	providers  map[models.PriceSource]PriceProvider
	// now returns the current time (replaced in tests)
	now func() time.Time
}

// NewService builds a Service from its collaborators (providers keyed by their price source)
func NewService(repository Repository, providers map[models.PriceSource]PriceProvider) Service {
	return NewServiceWithClock(repository, providers, time.Now)
}

// NewServiceWithClock builds a Service with a clock (tests)
func NewServiceWithClock(repository Repository, providers map[models.PriceSource]PriceProvider, now func() time.Time) Service {
	if providers == nil {
		providers = map[models.PriceSource]PriceProvider{}
	}
	return &service{repository: repository, providers: providers, now: now}
}

// Closes implements Service
func (s *service) Closes(ctx context.Context, asset Asset, start, end time.Time) (map[string]decimal.Decimal, error) {
	result := map[string]decimal.Decimal{}
	start, end = Day(start), Day(end)
	if today := Day(s.now()); end.After(today) {
		end = today
	}
	if start.After(end) || asset.PriceSource == models.PriceSourceNone || asset.PriceSource == "" {
		return result, nil
	}

	cached, err := s.repository.GetRange(ctx, asset.ID, start, end)
	if err != nil {
		return nil, err
	}

	// Provider sources: fetch the days which are not cached yet
	if asset.PriceSource.IsProvider() {
		var missing []time.Time
		for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
			if _, ok := cached[d.Format(DateLayout)]; !ok {
				missing = append(missing, d)
			}
		}
		if len(missing) > 0 {
			if err := s.fetch(ctx, asset, missing[0], missing[len(missing)-1], cached); err != nil {
				zap.L().Warn("pricing: cannot fetch the closes", zap.String("asset_id", asset.ID.String()),
					zap.String("source", string(asset.PriceSource)), zap.Error(err))
				if len(cached) == 0 {
					return result, nil
				}
			}
		}
	}

	// Resolve each day: its own close or the last known before it
	current, found, err := s.repository.LastBefore(ctx, asset.ID, start)
	if err != nil {
		return nil, err
	}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := d.Format(DateLayout)
		if value, ok := cached[key]; ok {
			current, found = value, true
		}
		if found {
			result[key] = current
		}
	}
	return result, nil
}

// fetch requests the closes of [first, last] from the provider of the asset, expands them to every calendar day
// (up to the last publication) and caches them. The current day is not cached (its close is not final).
func (s *service) fetch(ctx context.Context, asset Asset, first, last time.Time, cached map[string]decimal.Decimal) error {
	provider, ok := s.providers[asset.PriceSource]
	if !ok || provider == nil {
		return ErrProviderUnavailable
	}
	published, err := provider.Range(ctx, asset.SourceID(), asset.Currency(), first.AddDate(0, 0, -maxCarryDays), last)
	if err != nil {
		return err
	}
	if len(published) == 0 {
		return nil
	}
	keys := make([]string, 0, len(published))
	for k := range published {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	startDay, _ := time.Parse(DateLayout, keys[0])
	endDay, _ := time.Parse(DateLayout, keys[len(keys)-1])
	today := Day(s.now())

	var toStore []Price
	var current decimal.Decimal
	for d := startDay; !d.After(endDay); d = d.AddDate(0, 0, 1) {
		key := d.Format(DateLayout)
		if value, ok := published[key]; ok {
			current = value
		}
		// Earlier days only served the carry over
		if d.Before(first) {
			continue
		}
		if _, ok := cached[key]; ok {
			continue
		}
		cached[key] = current
		if d.Before(today) {
			toStore = append(toStore, Price{AssetID: asset.ID, Date: d, Close: current, Currency: asset.Currency(), Source: asset.PriceSource})
		}
	}
	if err := s.repository.Insert(ctx, toStore); err != nil {
		zap.L().Warn("pricing: cannot cache the closes", zap.String("asset_id", asset.ID.String()), zap.Error(err))
	}
	return nil
}

// Search implements Service: the candidates of every provider (in a stable order: yahoo, then coingecko).
// A failing provider is skipped; the error is only returned when every provider failed.
func (s *service) Search(ctx context.Context, query string) ([]Candidate, error) {
	query = strings.TrimSpace(query)
	result := []Candidate{}
	if query == "" {
		return result, nil
	}
	var lastErr error
	failed := 0
	for _, source := range []models.PriceSource{models.PriceSourceYahoo, models.PriceSourceCoinGecko} {
		provider, ok := s.providers[source]
		if !ok || provider == nil {
			continue
		}
		candidates, err := provider.Search(ctx, query)
		if err != nil {
			zap.L().Warn("pricing: search failed", zap.String("source", string(source)), zap.Error(err))
			lastErr = err
			failed++
			continue
		}
		result = append(result, candidates...)
	}
	if failed > 0 && failed == len(s.providers) {
		return nil, lastErr
	}
	return result, nil
}
