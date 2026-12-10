package pricing_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	require.NoError(t, err)
	return data
}

// testClient is an httpx client without throttling nor waits
func testClient() *httpx.Client {
	client := httpx.New(0)
	client.MaxRetries = 1
	client.Sleep = func(context.Context, time.Duration) error { return nil }
	return client
}

func day(s string) time.Time {
	d, _ := time.Parse(pricing.DateLayout, s)
	return d
}

// TestYahooProvider_Range tests the decoding of the chart, the exchange timezone and the requested URL
func TestYahooProvider_Range(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v8/finance/chart/CW8.PA", r.URL.Path)
		assert.Equal(t, "1d", r.URL.Query().Get("interval"))
		assert.Equal(t, "1735689600", r.URL.Query().Get("period1"))
		assert.Equal(t, "1736380800", r.URL.Query().Get("period2"), "the end day is included")
		assert.NotEmpty(t, r.Header.Get("User-Agent"))
		_, _ = w.Write(fixture(t, "yahoo_chart_cw8.json"))
	}))
	defer server.Close()

	provider := pricing.NewYahooProvider(server.URL, time.Second, 0).WithClient(testClient())
	closes, err := provider.Range(context.Background(), "CW8.PA", "EUR", day("2025-01-01"), day("2025-01-08"))
	require.NoError(t, err)
	assert.Len(t, closes, 2, "null closes are skipped")
	assert.Equal(t, "512.5", closes["2025-01-03"].String())
	assert.Equal(t, "515.25", closes["2025-01-07"].String())
}

// TestYahooProvider_Range_MinorUnits tests the conversion of the pence quotes
func TestYahooProvider_Range_MinorUnits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fixture(t, "yahoo_chart_gbp.json"))
	}))
	defer server.Close()

	closes, err := pricing.NewYahooProvider(server.URL, 0, 0).WithClient(testClient()).
		Range(context.Background(), "VUSA.L", "GBP", day("2025-01-01"), day("2025-01-08"))
	require.NoError(t, err)
	assert.Equal(t, "90.5", closes["2025-01-03"].String())
}

// TestYahooProvider_Range_Errors tests the unknown symbols and the server errors
func TestYahooProvider_Range_Errors(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		unavailable bool
	}{
		{"not found", http.StatusNotFound, string(fixture(t, "yahoo_chart_notfound.json")), true},
		{"empty result", http.StatusOK, string(fixture(t, "yahoo_chart_notfound.json")), true},
		{"forbidden", http.StatusForbidden, "", false},
		{"server error", http.StatusInternalServerError, "", false},
		{"invalid json", http.StatusOK, "{", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			_, err := pricing.NewYahooProvider(server.URL, 0, 0).WithClient(testClient()).
				Range(context.Background(), "NOPE", "", day("2025-01-01"), day("2025-01-08"))
			assert.Error(t, err)
			assert.Equal(t, tt.unavailable, err != nil && strings.Contains(err.Error(), pricing.ErrPriceUnavailable.Error()))
		})
	}
}

// TestYahooProvider_Search tests a search by ISIN: supported types only, exchange currencies and chart lookups
func TestYahooProvider_Search(t *testing.T) {
	var chartCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/finance/search":
			assert.Equal(t, "LU1681043599", r.URL.Query().Get("q"))
			_, _ = w.Write(fixture(t, "yahoo_search_isin.json"))
		case strings.HasPrefix(r.URL.Path, "/v8/finance/chart/"):
			chartCalls.Add(1)
			assert.Equal(t, "/v8/finance/chart/CW8.XY", r.URL.Path, "only the unknown exchanges are looked up")
			_, _ = w.Write(fixture(t, "yahoo_chart_gbp.json"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	candidates, err := pricing.NewYahooProvider(server.URL, 0, 0).WithClient(testClient()).
		Search(context.Background(), " lu1681043599 ")
	require.NoError(t, err)
	require.Len(t, candidates, 2, "the options are skipped")
	c := candidates[0]
	assert.Equal(t, "CW8", c.Symbol)
	assert.Equal(t, "Amundi MSCI World UCITS ETF - EUR (C)", c.Name)
	assert.Equal(t, "LU1681043599", *c.ISIN)
	assert.Equal(t, "PAR", *c.Exchange)
	assert.Equal(t, "EUR", *c.QuoteCurrency)
	assert.Equal(t, models.AssetETF, c.Type)
	assert.Equal(t, models.PriceSourceYahoo, c.Source)
	assert.Equal(t, "CW8.PA", c.SourceID)
	assert.Equal(t, "GBP", *candidates[1].QuoteCurrency, "currency read from the chart (minor unit converted)")
	assert.Equal(t, int32(1), chartCalls.Load())
}

// TestYahooProvider_Search_Error tests a failing search
func TestYahooProvider_Search_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	_, err := pricing.NewYahooProvider(server.URL, 0, 0).WithClient(testClient()).Search(context.Background(), "x")
	assert.Error(t, err)
}

// TestCoinGeckoProvider_Range tests the daily close (last point of the day), the api key and the history bound
func TestCoinGeckoProvider_Range(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/coins/bitcoin/market_chart/range", r.URL.Path)
		assert.Equal(t, "eur", r.URL.Query().Get("vs_currency"))
		assert.Equal(t, "1735776000", r.URL.Query().Get("from"), "the start is bounded by the history depth")
		assert.Equal(t, "1736035199", r.URL.Query().Get("to"))
		assert.Equal(t, "demo-key", r.Header.Get("x-cg-demo-api-key"))
		_, _ = w.Write(fixture(t, "coingecko_range.json"))
	}))
	defer server.Close()

	now := func() time.Time { return day("2025-01-04").Add(10 * time.Hour) }
	provider := pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{BaseURL: server.URL, APIKey: "demo-key", HistoryDays: 3}).
		WithClient(testClient(), now)
	closes, err := provider.Range(context.Background(), "bitcoin", "EUR", day("2024-01-01"), day("2025-01-04"))
	require.NoError(t, err)
	assert.Len(t, closes, 2)
	assert.Equal(t, "91000.25", closes["2025-01-03"].String(), "last price of the day")
	assert.Equal(t, "92000", closes["2025-01-04"].String(), "zero prices are skipped")
}

// TestCoinGeckoProvider_Range_Bounds tests a range entirely older than the history depth, and the defaults
func TestCoinGeckoProvider_Range_Bounds(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "usd", r.URL.Query().Get("vs_currency"), "default quote currency")
		assert.Empty(t, r.Header.Get("x-cg-demo-api-key"), "no key")
		_, _ = w.Write([]byte(`{"prices":[]}`))
	}))
	defer server.Close()

	now := func() time.Time { return day("2025-01-04") }
	provider := pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{BaseURL: server.URL}).WithClient(testClient(), now)
	closes, err := provider.Range(context.Background(), "bitcoin", "", day("2020-01-01"), day("2020-02-01"))
	assert.NoError(t, err)
	assert.Empty(t, closes)
	assert.Equal(t, int32(0), calls.Load(), "nothing to request before the history depth")

	_, err = provider.Range(context.Background(), "bitcoin", "", day("2025-01-01"), day("2025-01-03"))
	assert.NoError(t, err)
	assert.Equal(t, int32(1), calls.Load())
}

// TestCoinGeckoProvider_Range_Errors tests the unknown coins and the server errors
func TestCoinGeckoProvider_Range_Errors(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusUnauthorized, http.StatusBadGateway} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		provider := pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{BaseURL: server.URL, HistoryDays: -1}).WithClient(testClient(), nil)
		_, err := provider.Range(context.Background(), "nope", "usd", day("2025-01-01"), day("2025-01-03"))
		assert.Error(t, err)
		assert.Equal(t, status == http.StatusNotFound, strings.Contains(err.Error(), pricing.ErrPriceUnavailable.Error()))
		server.Close()
	}
}

// TestCoinGeckoProvider_Search tests the candidates of a search, and that an ISIN is not searched
func TestCoinGeckoProvider_Search(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "/search", r.URL.Path)
		assert.Equal(t, "bitcoin", r.URL.Query().Get("query"))
		_, _ = w.Write(fixture(t, "coingecko_search.json"))
	}))
	defer server.Close()

	provider := pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{BaseURL: server.URL}).WithClient(testClient(), nil)
	candidates, err := provider.Search(context.Background(), "bitcoin")
	require.NoError(t, err)
	require.Len(t, candidates, 2, "invalid coins are skipped")
	assert.Equal(t, "BTC", candidates[0].Symbol)
	assert.Equal(t, "bitcoin", candidates[0].SourceID)
	assert.Equal(t, models.AssetCrypto, candidates[0].Type)
	assert.Equal(t, models.PriceSourceCoinGecko, candidates[0].Source)
	assert.Equal(t, "USD", *candidates[0].QuoteCurrency)
	assert.Equal(t, "https://coin-images.coingecko.com/coins/images/1/large/bitcoin.png", *candidates[0].LogoURL)
	assert.Equal(t, "WBTC", candidates[1].Symbol)
	assert.Nil(t, candidates[1].LogoURL, "only https CoinGecko images are kept")

	candidates, err = provider.Search(context.Background(), "US0378331005")
	assert.NoError(t, err)
	assert.Empty(t, candidates)
	assert.Equal(t, int32(1), calls.Load())
}

// TestCoinGeckoProvider_Search_Error tests a failing search
func TestCoinGeckoProvider_Search_Error(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer server.Close()
	_, err := pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{BaseURL: server.URL}).WithClient(testClient(), nil).
		Search(context.Background(), "x")
	assert.Error(t, err)
}

// TestCoinGeckoProvider_Logos tests the logos fetched from the markets endpoint
func TestCoinGeckoProvider_Logos(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/coins/markets", r.URL.Path)
		assert.Equal(t, "bitcoin,ethereum,unknown", r.URL.Query().Get("ids"))
		_, _ = w.Write([]byte(`[{"id":"bitcoin","image":"https://coin-images.coingecko.com/coins/images/1/large/bitcoin.png"},
			{"id":"ethereum","image":"ftp://bad"}]`))
	}))
	defer server.Close()
	provider := pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{BaseURL: server.URL}).WithClient(testClient(), nil)
	logos, err := provider.Logos(context.Background(), []string{"bitcoin", "ethereum", "unknown"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"bitcoin": "https://coin-images.coingecko.com/coins/images/1/large/bitcoin.png"}, logos)

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer failing.Close()
	_, err = pricing.NewCoinGeckoProvider(pricing.CoinGeckoConfig{BaseURL: failing.URL}).WithClient(testClient(), nil).
		Logos(context.Background(), []string{"bitcoin"})
	assert.Error(t, err)
}

// TestYahooProvider_Search_ISINPlaceholder tests an ISIN only known as a priceless placeholder listing:
// the real ETF listings are searched by name and returned first, typed ETF, with the ISIN attached
func TestYahooProvider_Search_ISINPlaceholder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasPrefix(r.URL.Path, "/v1/finance/search") {
			_, _ = w.Write([]byte(`{"chart":{"result":[{"meta":{"currency":"EUR"}}]}}`))
			return
		}
		if r.URL.Query().Get("q") == "LU1971906802" {
			_, _ = w.Write([]byte(`{"quotes":[{"symbol":"LU1971906802.SG","quoteType":"MUTUALFUND","exchange":"STU","longname":"UBS ETF Euro Stoxx 50 ESG UCITS"}]}`))
			return
		}
		if r.URL.Query().Get("q") == "UBS ETF Euro Stoxx 50 ESG UCITS" {
			// The full name leads back to the placeholder
			_, _ = w.Write([]byte(`{"quotes":[{"symbol":"LU1971906802.SG","quoteType":"MUTUALFUND","exchange":"STU","longname":"UBS ETF Euro Stoxx 50 ESG UCITS"}]}`))
			return
		}
		assert.Equal(t, "UBS Euro Stoxx 50 ESG UCITS", r.URL.Query().Get("q"))
		_, _ = w.Write([]byte(`{"quotes":[
			{"symbol":"UET5.MU","quoteType":"ETF","exchange":"MUN","shortname":"UBS EURO STOXX 50 ESG A"},
			{"symbol":"E50ESG.MI","quoteType":"ETF","exchange":"MIL","longname":"UBS EURO STOXX 50 ESG UCITS ETF EUR dis"},
			{"symbol":"UBS","quoteType":"OPTION","exchange":"NYQ","shortname":"ignored"}]}`))
	}))
	defer server.Close()

	candidates, err := pricing.NewYahooProvider(server.URL, 0, 0).WithClient(testClient()).
		Search(context.Background(), "LU1971906802")
	require.NoError(t, err)
	require.Len(t, candidates, 3)
	assert.Equal(t, "E50ESG.MI", candidates[0].SourceID) // Milan ranks before Munich
	assert.Equal(t, "UET5.MU", candidates[1].SourceID)
	assert.Equal(t, "LU1971906802.SG", candidates[2].SourceID)
	for _, c := range candidates {
		assert.Equal(t, models.AssetETF, c.Type, c.SourceID) // the placeholder too: its name says ETF
		require.NotNil(t, c.ISIN)
		assert.Equal(t, "LU1971906802", *c.ISIN)
	}
}
