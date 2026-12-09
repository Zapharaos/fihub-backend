package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/shopspring/decimal"
)

const (
	// DefaultCoinGeckoBaseURL is the public CoinGecko API (the demo API key is optional)
	DefaultCoinGeckoBaseURL = "https://api.coingecko.com/api/v3"
	// DefaultCoinGeckoHistoryDays is the depth of the history served by the public and demo plans
	DefaultCoinGeckoHistoryDays = 365
	// coingeckoSearchLimit is the maximum number of candidates returned by a search
	coingeckoSearchLimit = 10
	// coingeckoDefaultCurrency is the quote currency used when the asset has none
	coingeckoDefaultCurrency = "usd"
)

// CoinGeckoConfig is the configuration of the CoinGecko provider
type CoinGeckoConfig struct {
	// BaseURL of the API (empty: DefaultCoinGeckoBaseURL)
	BaseURL string
	// APIKey is the optional demo API key (x-cg-demo-api-key header); it must never be logged
	APIKey string
	// Timeout of a request (zero: 30s)
	Timeout time.Duration
	// MinInterval between two requests (rate limit: 30/min with a demo key, less without)
	MinInterval time.Duration
	// HistoryDays bounds the depth of the requested history (zero: DefaultCoinGeckoHistoryDays, negative: no bound)
	HistoryDays int
}

// CoinGeckoProvider fetches the daily prices of the crypto-assets from CoinGecko
type CoinGeckoProvider struct {
	cfg    CoinGeckoConfig
	client *httpx.Client
	// now returns the current time (replaced in tests)
	now func() time.Time
}

// NewCoinGeckoProvider builds a provider
func NewCoinGeckoProvider(cfg CoinGeckoConfig) *CoinGeckoProvider {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = DefaultCoinGeckoBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.MinInterval <= 0 {
		cfg.MinInterval = 2500 * time.Millisecond
		if cfg.APIKey == "" {
			cfg.MinInterval = 6 * time.Second
		}
	}
	if cfg.HistoryDays == 0 {
		cfg.HistoryDays = DefaultCoinGeckoHistoryDays
	}
	client := httpx.New(cfg.MinInterval)
	if cfg.Timeout > 0 {
		client.HTTP.Timeout = cfg.Timeout
	}
	return &CoinGeckoProvider{cfg: cfg, client: client, now: time.Now}
}

// WithClient replaces the HTTP client and the clock (tests)
func (p *CoinGeckoProvider) WithClient(client *httpx.Client, now func() time.Time) *CoinGeckoProvider {
	p.client = client
	if now != nil {
		p.now = now
	}
	return p
}

func (p *CoinGeckoProvider) get(ctx context.Context, endpoint string) (httpx.Response, error) {
	return p.client.Do(ctx, func(ctx context.Context) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		if p.cfg.APIKey != "" {
			req.Header.Set("x-cg-demo-api-key", p.cfg.APIKey)
		}
		return req, nil
	})
}

type coingeckoRange struct {
	Prices [][2]float64 `json:"prices"`
}

// Range implements PriceProvider. The close of a day is the last price of that day (UTC). The start is bounded
// by the history depth of the plan (older days are not returned).
func (p *CoinGeckoProvider) Range(ctx context.Context, sourceID, currency string, start, end time.Time) (map[string]decimal.Decimal, error) {
	start, end = Day(start), Day(end)
	if p.cfg.HistoryDays > 0 {
		if oldest := Day(p.now()).AddDate(0, 0, -p.cfg.HistoryDays+1); start.Before(oldest) {
			start = oldest
		}
	}
	closes := map[string]decimal.Decimal{}
	if start.After(end) {
		return closes, nil
	}
	vs := strings.ToLower(strings.TrimSpace(currency))
	if vs == "" {
		vs = coingeckoDefaultCurrency
	}
	endpoint := fmt.Sprintf("%s/coins/%s/market_chart/range?vs_currency=%s&from=%d&to=%d", p.cfg.BaseURL,
		url.PathEscape(sourceID), url.QueryEscape(vs), start.Unix(), end.AddDate(0, 0, 1).Unix()-1)
	resp, err := p.get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusBadRequest {
		return nil, fmt.Errorf("%w: coingecko has no prices for %s in %s", ErrPriceUnavailable, sourceID, vs)
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("coingecko answered HTTP %d for %s", resp.Status, sourceID)
	}
	var body coingeckoRange
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		return nil, err
	}
	latest := map[string]int64{}
	for _, point := range body.Prices {
		ms, price := int64(point[0]), point[1]
		if price <= 0 {
			continue
		}
		day := time.UnixMilli(ms).UTC().Format(DateLayout)
		if ms >= latest[day] {
			latest[day] = ms
			closes[day] = decimal.NewFromFloat(price)
		}
	}
	return closes, nil
}

type coingeckoSearch struct {
	Coins []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Symbol string `json:"symbol"`
		Large  string `json:"large"`
	} `json:"coins"`
}

// Search implements PriceProvider (an ISIN never matches a crypto-asset)
func (p *CoinGeckoProvider) Search(ctx context.Context, query string) ([]Candidate, error) {
	query = strings.TrimSpace(query)
	if IsISIN(strings.ToUpper(query)) {
		return []Candidate{}, nil
	}
	resp, err := p.get(ctx, fmt.Sprintf("%s/search?query=%s", p.cfg.BaseURL, url.QueryEscape(query)))
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("coingecko search answered HTTP %d", resp.Status)
	}
	var body coingeckoSearch
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		return nil, err
	}
	candidates := make([]Candidate, 0, min(len(body.Coins), coingeckoSearchLimit))
	for _, coin := range body.Coins {
		if len(candidates) == coingeckoSearchLimit {
			break
		}
		if coin.ID == "" || coin.Symbol == "" {
			continue
		}
		currency := strings.ToUpper(coingeckoDefaultCurrency)
		candidates = append(candidates, Candidate{
			Symbol:        strings.ToUpper(coin.Symbol),
			Name:          coin.Name,
			QuoteCurrency: &currency,
			Type:          models.AssetCrypto,
			Source:        models.PriceSourceCoinGecko,
			SourceID:      coin.ID,
			LogoURL:       logoURL(coin.Large),
		})
	}
	return candidates, nil
}

// logoURL keeps a CoinGecko image (nil when empty or not an https URL hosted by CoinGecko)
func logoURL(value string) *string {
	value = strings.TrimSpace(value)
	if !models.IsCoinGeckoLogoURL(value) {
		return nil
	}
	return &value
}

// coingeckoLogosBatch is the maximum number of coins requested at once by Logos
const coingeckoLogosBatch = 100

// Logos implements LogoProvider: the images of coins (by CoinGecko id), from the markets endpoint (one request per
// 100 coins). Coins without image are absent from the result.
func (p *CoinGeckoProvider) Logos(ctx context.Context, sourceIDs []string) (map[string]string, error) {
	logos := map[string]string{}
	for start := 0; start < len(sourceIDs); start += coingeckoLogosBatch {
		batch := sourceIDs[start:min(start+coingeckoLogosBatch, len(sourceIDs))]
		endpoint := fmt.Sprintf("%s/coins/markets?vs_currency=%s&ids=%s&per_page=%d&page=1", p.cfg.BaseURL,
			coingeckoDefaultCurrency, url.QueryEscape(strings.Join(batch, ",")), coingeckoLogosBatch)
		resp, err := p.get(ctx, endpoint)
		if err != nil {
			return logos, err
		}
		if resp.Status != http.StatusOK {
			return logos, fmt.Errorf("coingecko markets answered HTTP %d", resp.Status)
		}
		var body []struct {
			ID    string `json:"id"`
			Image string `json:"image"`
		}
		if err := json.Unmarshal(resp.Body, &body); err != nil {
			return logos, err
		}
		for _, coin := range body {
			if logo := logoURL(coin.Image); coin.ID != "" && logo != nil {
				logos[coin.ID] = *logo
			}
		}
	}
	return logos, nil
}
