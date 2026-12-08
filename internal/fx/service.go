package fx

import (
	"context"
	"sort"
	"time"

	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

// maxCarryDays is how far back a rate is carried over days without publication
const maxCarryDays = 10

type service struct {
	repository Repository
	provider   Provider
	source     string
}

// NewService builds a Service from its collaborators
func NewService(repository Repository, provider Provider, source string) Service {
	if source == "" {
		source = SourceFrankfurter
	}
	return &service{repository: repository, provider: provider, source: source}
}

// Rates implements Service
func (s *service) Rates(ctx context.Context, from, to string, days []time.Time) (map[string]decimal.Decimal, error) {
	result := map[string]decimal.Decimal{}
	if len(days) == 0 {
		return result, nil
	}
	if from == to {
		for _, d := range days {
			result[Day(d).Format(DateLayout)] = decimal.NewFromInt(1)
		}
		return result, nil
	}

	wanted := make([]time.Time, 0, len(days))
	seen := map[string]bool{}
	for _, d := range days {
		d = Day(d)
		if key := d.Format(DateLayout); !seen[key] {
			seen[key] = true
			wanted = append(wanted, d)
		}
	}
	sort.Slice(wanted, func(i, j int) bool { return wanted[i].Before(wanted[j]) })
	first, last := wanted[0], wanted[len(wanted)-1]

	// Cache first (with a margin before the first day for the carry over)
	cached, err := s.repository.GetRange(ctx, from, to, first.AddDate(0, 0, -maxCarryDays), last)
	if err != nil {
		return nil, err
	}

	// Days of the request which are not cached yet
	var missing []time.Time
	for _, d := range wanted {
		if _, ok := cached[d.Format(DateLayout)]; !ok {
			missing = append(missing, d)
		}
	}

	if len(missing) > 0 {
		published, err := s.provider.Range(ctx, missing[0].AddDate(0, 0, -maxCarryDays), missing[len(missing)-1], from, to)
		if err != nil {
			zap.L().Warn("fx: cannot fetch the rates", zap.String("from", from), zap.String("to", to), zap.Error(err))
			if len(cached) == 0 {
				return result, nil
			}
		} else {
			cached = s.fill(ctx, from, to, missing[0], published, cached)
		}
	}

	// Resolve each day: its own rate or the last known before it (carry over)
	for _, d := range wanted {
		for back := 0; back <= maxCarryDays; back++ {
			if rate, ok := cached[d.AddDate(0, 0, -back).Format(DateLayout)]; ok {
				result[d.Format(DateLayout)] = rate
				break
			}
		}
	}
	return result, nil
}

// fill expands the published rates to every calendar day (up to the last publication) and caches them
func (s *service) fill(ctx context.Context, from, to string, firstMissing time.Time, published, cached map[string]decimal.Decimal) map[string]decimal.Decimal {
	if len(published) == 0 {
		return cached
	}
	keys := make([]string, 0, len(published))
	for k := range published {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	startDay, _ := time.Parse(DateLayout, keys[0])
	endDay, _ := time.Parse(DateLayout, keys[len(keys)-1])

	var toStore []Rate
	var current decimal.Decimal
	for d := startDay; !d.After(endDay); d = d.AddDate(0, 0, 1) {
		key := d.Format(DateLayout)
		if rate, ok := published[key]; ok {
			current = rate
		}
		// Only the days of the request are stored (earlier days only served the carry over)
		if d.Before(firstMissing) {
			continue
		}
		if _, ok := cached[key]; !ok {
			cached[key] = current
			toStore = append(toStore, Rate{Date: d, From: from, To: to, Rate: current})
		}
	}
	if err := s.repository.Upsert(ctx, toStore, s.source); err != nil {
		zap.L().Warn("fx: cannot cache the rates", zap.Error(err))
	}
	return cached
}
