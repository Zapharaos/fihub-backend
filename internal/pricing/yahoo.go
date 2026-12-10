package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

const (
	// DefaultYahooBaseURL is the public Yahoo Finance API (no key)
	DefaultYahooBaseURL = "https://query1.finance.yahoo.com"
	// yahooUserAgent: the API rejects the requests without a browser-like user agent
	yahooUserAgent = "Mozilla/5.0 (compatible; fihub/1.0)"
	// yahooSearchLimit is the maximum number of candidates returned by a search
	yahooSearchLimit = 10
	// yahooCurrencyLookups bounds the chart requests made by a search to find unknown quote currencies
	yahooCurrencyLookups = 3
)

// yahooExchangeCurrencies maps the Yahoo exchange codes to the currency of their quotes
var yahooExchangeCurrencies = map[string]string{
	"PAR": "EUR", "AMS": "EUR", "BRU": "EUR", "LIS": "EUR", "MIL": "EUR", "MCE": "EUR", "GER": "EUR",
	"FRA": "EUR", "STU": "EUR", "MUN": "EUR", "BER": "EUR", "DUS": "EUR", "HAM": "EUR", "VIE": "EUR",
	"HEL": "EUR", "ISE": "EUR", "NMS": "USD", "NGM": "USD", "NCM": "USD", "NYQ": "USD", "ASE": "USD",
	"PCX": "USD", "BTS": "USD", "PNK": "USD", "LSE": "GBP", "EBS": "CHF", "VTX": "CHF", "TOR": "CAD",
	"VAN": "CAD", "TYO": "JPY", "JPX": "JPY", "HKG": "HKD", "ASX": "AUD", "STO": "SEK", "CPH": "DKK",
	"OSL": "NOK", "WSE": "PLN",
}

// yahooMinorUnits maps the minor currency units quoted by Yahoo to their currency and divisor
var yahooMinorUnits = map[string]struct {
	currency string
	divisor  int64
}{
	"GBp": {"GBP", 100}, "GBX": {"GBP", 100}, "ZAc": {"ZAR", 100}, "ILA": {"ILS", 100},
}

// YahooProvider fetches the daily closes of the stocks, ETFs and funds from Yahoo Finance (chart and search endpoints)
type YahooProvider struct {
	baseURL string
	client  *httpx.Client
}

// NewYahooProvider builds a provider (empty baseURL: DefaultYahooBaseURL); minInterval throttles the requests
func NewYahooProvider(baseURL string, timeout, minInterval time.Duration) *YahooProvider {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultYahooBaseURL
	}
	client := httpx.New(minInterval)
	if timeout > 0 {
		client.HTTP.Timeout = timeout
	}
	return &YahooProvider{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

// WithClient replaces the HTTP client (tests)
func (p *YahooProvider) WithClient(client *httpx.Client) *YahooProvider {
	p.client = client
	return p
}

type yahooChart struct {
	Chart struct {
		Result []struct {
			Meta struct {
				Currency  string `json:"currency"`
				GMTOffset int64  `json:"gmtoffset"`
			} `json:"meta"`
			Timestamp  []int64 `json:"timestamp"`
			Indicators struct {
				Quote []struct {
					Close []*float64 `json:"close"`
				} `json:"quote"`
			} `json:"indicators"`
		} `json:"result"`
		Error *struct {
			Code        string `json:"code"`
			Description string `json:"description"`
		} `json:"error"`
	} `json:"chart"`
}

func (p *YahooProvider) get(ctx context.Context, endpoint string) (httpx.Response, error) {
	return p.client.Do(ctx, func(ctx context.Context) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", yahooUserAgent)
		return req, nil
	})
}

// chart requests the daily chart of a symbol between start and end (inclusive)
func (p *YahooProvider) chart(ctx context.Context, symbol string, start, end time.Time) (yahooChart, error) {
	var body yahooChart
	endpoint := fmt.Sprintf("%s/v8/finance/chart/%s?interval=1d&events=history&period1=%d&period2=%d", p.baseURL,
		url.PathEscape(symbol), Day(start).Unix(), Day(end).AddDate(0, 0, 1).Unix())
	resp, err := p.get(ctx, endpoint)
	if err != nil {
		return body, err
	}
	if resp.Status == http.StatusNotFound || resp.Status == http.StatusBadRequest {
		return body, fmt.Errorf("%w: yahoo has no chart for %s", ErrPriceUnavailable, symbol)
	}
	if resp.Status != http.StatusOK {
		return body, fmt.Errorf("yahoo answered HTTP %d for %s", resp.Status, symbol)
	}
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		return body, err
	}
	if body.Chart.Error != nil || len(body.Chart.Result) == 0 {
		return body, fmt.Errorf("%w: yahoo has no chart for %s", ErrPriceUnavailable, symbol)
	}
	return body, nil
}

// Range implements PriceProvider. The closes are converted from the minor units (GBp...) to their currency.
// currency is informative: Yahoo quotes a symbol in a single currency.
func (p *YahooProvider) Range(ctx context.Context, sourceID, _ string, start, end time.Time) (map[string]decimal.Decimal, error) {
	body, err := p.chart(ctx, sourceID, start, end)
	if err != nil {
		return nil, err
	}
	result := body.Chart.Result[0]
	divisor := decimal.NewFromInt(1)
	if minor, ok := yahooMinorUnits[result.Meta.Currency]; ok {
		divisor = decimal.NewFromInt(minor.divisor)
	}
	closes := map[string]decimal.Decimal{}
	if len(result.Indicators.Quote) == 0 {
		return closes, nil
	}
	quotes := result.Indicators.Quote[0].Close
	for i, ts := range result.Timestamp {
		if i >= len(quotes) || quotes[i] == nil || *quotes[i] <= 0 {
			continue
		}
		// The timestamps are the session opening times: the day is taken in the timezone of the exchange
		day := time.Unix(ts+result.Meta.GMTOffset, 0).UTC().Format(DateLayout)
		closes[day] = decimal.NewFromFloat(*quotes[i]).Div(divisor)
	}
	return closes, nil
}

type yahooQuote struct {
	Symbol    string `json:"symbol"`
	ShortName string `json:"shortname"`
	LongName  string `json:"longname"`
	Exchange  string `json:"exchange"`
	QuoteType string `json:"quoteType"`
}

type yahooSearch struct {
	Quotes []yahooQuote `json:"quotes"`
}

// yahooAssetType maps a Yahoo quote type to an asset type (false for the unsupported types)
func yahooAssetType(quoteType string) (models.AssetType, bool) {
	switch strings.ToUpper(quoteType) {
	case "EQUITY":
		return models.AssetStock, true
	case "ETF":
		return models.AssetETF, true
	case "MUTUALFUND":
		return models.AssetFund, true
	case "CRYPTOCURRENCY":
		return models.AssetCrypto, true
	case "BOND":
		return models.AssetBond, true
	}
	return "", false
}

// Search implements PriceProvider: the query is a ticker, a name or an ISIN.
//
// For many European ETFs, an ISIN search only returns a placeholder listing named after the ISIN
// (e.g. "LU1971906802.SG", quote type MUTUALFUND) that has no price history. The real listings
// (E50ESG.MI, UET5.MU...) are then searched by name and returned first, with the ISIN attached.
func (p *YahooProvider) Search(ctx context.Context, query string) ([]Candidate, error) {
	query = strings.TrimSpace(query)
	var isin *string
	if upper := strings.ToUpper(query); IsISIN(upper) {
		query, isin = upper, &upper
	}
	quotes, err := p.searchQuotes(ctx, query)
	if err != nil {
		return nil, err
	}
	if isin != nil && len(quotes) > 0 && allPlaceholderListings(quotes, *isin) {
		if name := quoteName(quotes[0]); name != "" && name != quotes[0].Symbol {
			// The full name often leads back to the placeholder: retry with simplified names
			var listings []yahooQuote
			for _, q := range nameQueries(name) {
				byName, err := p.searchQuotes(ctx, q)
				if err != nil {
					zap.L().Debug("yahoo: name search after ISIN failed", zap.String("isin", *isin), zap.Error(err))
					break
				}
				for _, bq := range byName {
					if t := strings.ToUpper(bq.QuoteType); (t == "ETF" || t == "EQUITY") && !isPlaceholderListing(bq, *isin) {
						listings = append(listings, bq)
					}
				}
				if len(listings) > 0 {
					break
				}
			}
			sortListings(listings)
			// Real listings first, the placeholder last (still selectable, but priceless)
			quotes = append(listings, quotes...)
		}
	}
	lookups := 0
	candidates := make([]Candidate, 0, len(quotes))
	for _, q := range quotes {
		if len(candidates) >= yahooSearchLimit {
			break
		}
		assetType, ok := yahooAssetType(q.QuoteType)
		if !ok || q.Symbol == "" {
			continue
		}
		name := quoteName(q)
		if name == "" {
			name = q.Symbol
		}
		// Yahoo files some UCITS ETFs as mutual funds: the name tells
		if assetType == models.AssetFund && looksLikeETF(name) {
			assetType = models.AssetETF
		}
		c := Candidate{
			Symbol:   yahooTicker(q.Symbol),
			Name:     name,
			ISIN:     isin,
			Type:     assetType,
			Source:   models.PriceSourceYahoo,
			SourceID: q.Symbol,
		}
		if q.Exchange != "" {
			exchange := q.Exchange
			c.Exchange = &exchange
		}
		if currency, ok := yahooExchangeCurrencies[q.Exchange]; ok {
			c.QuoteCurrency = &currency
		} else if lookups < yahooCurrencyLookups {
			lookups++
			if currency := p.currency(ctx, q.Symbol); currency != "" {
				c.QuoteCurrency = &currency
			}
		}
		candidates = append(candidates, c)
	}
	return candidates, nil
}

// searchQuotes calls the Yahoo search endpoint
func (p *YahooProvider) searchQuotes(ctx context.Context, query string) ([]yahooQuote, error) {
	endpoint := fmt.Sprintf("%s/v1/finance/search?q=%s&quotesCount=%d&newsCount=0&listsCount=0", p.baseURL,
		url.QueryEscape(query), yahooSearchLimit)
	resp, err := p.get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if resp.Status != http.StatusOK {
		return nil, fmt.Errorf("yahoo search answered HTTP %d", resp.Status)
	}
	var body yahooSearch
	if err := json.Unmarshal(resp.Body, &body); err != nil {
		return nil, err
	}
	return body.Quotes, nil
}

func quoteName(q yahooQuote) string {
	if q.LongName != "" {
		return strings.TrimSpace(q.LongName)
	}
	return strings.TrimSpace(q.ShortName)
}

// isPlaceholderListing indicates a listing named after the ISIN itself (no price history at Yahoo)
func isPlaceholderListing(q yahooQuote, isin string) bool {
	return strings.HasPrefix(strings.ToUpper(q.Symbol), isin)
}

func allPlaceholderListings(quotes []yahooQuote, isin string) bool {
	for _, q := range quotes {
		if !isPlaceholderListing(q, isin) {
			return false
		}
	}
	return true
}

// nameQueries returns the name searches tried to find the real listings of an instrument: the full name, then
// without the legal / wrapper words that Yahoo's listing names usually omit ("ETF", "(LU)", "SICAV"...)
func nameQueries(name string) []string {
	queries := []string{name}
	words := strings.Fields(name)
	kept := make([]string, 0, len(words))
	for _, w := range words {
		switch strings.ToUpper(strings.Trim(w, "()")) {
		case "ETF", "LU", "IE", "SICAV", "PLC", "FCP", "SA":
			continue
		}
		kept = append(kept, w)
	}
	if simplified := strings.Join(kept, " "); simplified != "" && simplified != name {
		queries = append(queries, simplified)
	}
	return queries
}

// looksLikeETF indicates whether an instrument name is the one of an ETF
func looksLikeETF(name string) bool {
	upper := " " + strings.ToUpper(name) + " "
	return strings.Contains(upper, " ETF ") || strings.Contains(upper, " ETF)") || strings.Contains(upper, "(ETF")
}

// yahooListingPreference ranks the European exchanges (most liquid first) for the listings found by name
var yahooListingPreference = map[string]int{"GER": 0, "PAR": 1, "AMS": 2, "MIL": 3, "EBS": 4, "LSE": 5, "MUN": 6, "STU": 7}

func sortListings(quotes []yahooQuote) {
	rank := func(q yahooQuote) int {
		if r, ok := yahooListingPreference[q.Exchange]; ok {
			return r
		}
		return len(yahooListingPreference)
	}
	sort.SliceStable(quotes, func(i, j int) bool { return rank(quotes[i]) < rank(quotes[j]) })
}

func (p *YahooProvider) currency(ctx context.Context, symbol string) string {
	now := time.Now().UTC()
	body, err := p.chart(ctx, symbol, now.AddDate(0, 0, -7), now)
	if err != nil {
		return ""
	}
	currency := body.Chart.Result[0].Meta.Currency
	if minor, ok := yahooMinorUnits[currency]; ok {
		return minor.currency
	}
	return models.NormalizeCurrency(currency)
}

// yahooTicker strips the exchange suffix of a Yahoo symbol (CW8.PA -> CW8, BTC-USD -> BTC)
func yahooTicker(symbol string) string {
	if i := strings.LastIndex(symbol, "."); i > 0 {
		symbol = symbol[:i]
	}
	if i := strings.Index(symbol, "-"); i > 0 {
		symbol = symbol[:i]
	}
	return symbol
}

// IsISIN indicates whether a value is formatted as an ISIN code
func IsISIN(value string) bool {
	return len(value) == 12 && models.IsValidISIN(value)
}
