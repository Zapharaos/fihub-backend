package fx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const (
	// DefaultBaseURL is the Frankfurter API (free, no key)
	DefaultBaseURL = "https://api.frankfurter.dev/v1"
	// SourceFrankfurter is the source stored along with the cached rates
	SourceFrankfurter = "frankfurter"
	// maxRangeDays is the maximum number of days requested at once (daily data is returned up to a year)
	maxRangeDays = 365
)

// FrankfurterProvider fetches the ECB reference rates from a Frankfurter instance (https://frankfurter.dev)
type FrankfurterProvider struct {
	baseURL string
	client  *http.Client
}

// NewFrankfurterProvider builds a provider (empty baseURL: DefaultBaseURL, zero timeout: 10s)
func NewFrankfurterProvider(baseURL string, timeout time.Duration) *FrankfurterProvider {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &FrankfurterProvider{baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: timeout}}
}

type frankfurterSeries struct {
	Rates map[string]map[string]float64 `json:"rates"`
}

// Range implements Provider (the range is split in chunks of at most a year)
func (p *FrankfurterProvider) Range(ctx context.Context, start, end time.Time, from, to string) (map[string]decimal.Decimal, error) {
	result := map[string]decimal.Decimal{}
	for chunkStart := Day(start); !chunkStart.After(end); chunkStart = chunkStart.AddDate(0, 0, maxRangeDays+1) {
		chunkEnd := chunkStart.AddDate(0, 0, maxRangeDays)
		if chunkEnd.After(end) {
			chunkEnd = Day(end)
		}
		if err := p.fetch(ctx, chunkStart, chunkEnd, from, to, result); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (p *FrankfurterProvider) fetch(ctx context.Context, start, end time.Time, from, to string, into map[string]decimal.Decimal) error {
	endpoint := fmt.Sprintf("%s/%s..%s?base=%s&symbols=%s", p.baseURL,
		start.Format(DateLayout), end.Format(DateLayout), url.QueryEscape(from), url.QueryEscape(to))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: provider returned status %d for %s->%s", ErrRateUnavailable, resp.StatusCode, from, to)
	}

	var body frankfurterSeries
	if err = json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return err
	}
	for day, rates := range body.Rates {
		if rate, ok := rates[to]; ok && rate > 0 {
			into[day] = decimal.NewFromFloat(rate)
		}
	}
	return nil
}
