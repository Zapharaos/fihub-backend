// Package binance synchronizes Binance spot accounts with a read-only API key: spot trades, deposits,
// withdrawals, asset distributions (staking, earn, airdrops), convert trades and balances.
package binance

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/shopspring/decimal"
)

// DefaultBaseURL is the Binance API
const DefaultBaseURL = "https://api.binance.com"

// DefaultHistoryStart is the start of the full history (Binance launch)
var DefaultHistoryStart = time.Date(2017, 7, 1, 0, 0, 0, 0, time.UTC)

const (
	recvWindow = "10000"
	// window90d is the maximum range of the deposit / withdrawal / dividend history requests
	window90d = 90 * 24 * time.Hour
	// window30d is the maximum range of the convert history requests
	window30d = 30 * 24 * time.Hour
	// weightThreshold: above this used weight (per minute, limit 6000) the client waits for the next minute
	weightThreshold = 4800
	tradesLimit     = 1000
	dividendLimit   = 500
	// maxPages bounds the number of trade pages per symbol
	maxPages = 500
)

// commonQuotes are the quote assets tried for the trade symbols of an asset
var commonQuotes = []string{"USDT", "USDC", "FDUSD", "BUSD", "EUR", "BTC", "ETH", "BNB", "TUSD", "DAI", "GBP", "TRY", "BRL"}

// Connector is the Binance connector
type Connector struct {
	baseURL      string
	client       *httpx.Client
	historyStart time.Time
	now          func() time.Time
}

// New returns a Binance connector
func New(baseURL string, historyStart time.Time, client *httpx.Client) *Connector {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if historyStart.IsZero() {
		historyStart = DefaultHistoryStart
	}
	if client == nil {
		client = httpx.New(100 * time.Millisecond)
	}
	if client.AfterResponse == nil {
		client.AfterResponse = weightDelay
	}
	return &Connector{baseURL: strings.TrimRight(baseURL, "/"), client: client, historyStart: historyStart, now: time.Now}
}

// weightDelay waits for the next minute when the used request weight approaches the limit
func weightDelay(h http.Header) time.Duration {
	used, err := strconv.Atoi(h.Get("X-Mbx-Used-Weight-1m"))
	if err != nil || used < weightThreshold {
		return 0
	}
	now := time.Now()
	return now.Truncate(time.Minute).Add(time.Minute).Sub(now) + time.Second
}

// Provider returns the provider id
func (c *Connector) Provider() string { return connector.ProviderBinance }

type apiError struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

// mapError converts an error response. The Binance message is not kept (it can quote the request).
func mapError(status int, body []byte) error {
	var e apiError
	_ = json.Unmarshal(body, &e)
	switch {
	case e.Code == -2015 || e.Code == -2014 || e.Code == -2008 || e.Code == -1022 || e.Code == -1002 || status == http.StatusUnauthorized:
		return connector.Permanent(connector.CodeCredentialsInvalid, "api key rejected by binance (code %d)", e.Code)
	case status == http.StatusForbidden:
		return connector.Permanent(connector.CodePermissionDenied, "access refused by binance (HTTP 403)")
	case e.Code == -1021:
		return connector.Transient(connector.CodeProviderError, "timestamp outside of the recv window")
	case status >= 400 && status < 500:
		return connector.Permanent(connector.CodeProviderError, "binance refused the request (code %d)", e.Code)
	}
	return connector.Transient(connector.CodeProviderError, "binance answered HTTP %d", status)
}

func credentialsOf(cfg connector.Config) (*connector.Credentials, error) {
	if cfg.Credentials == nil || cfg.Credentials.APIKey == "" || cfg.Credentials.APISecret == "" {
		return nil, connector.Permanent(connector.CodeCredentialsInvalid, "api key required")
	}
	return cfg.Credentials, nil
}

// sign returns the HMAC-SHA256 signature of a query string
func sign(secret, query string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(query))
	return hex.EncodeToString(mac.Sum(nil))
}

// get sends a GET request (signed when creds is not nil) and decodes the JSON response in out
func (c *Connector) get(ctx context.Context, creds *connector.Credentials, path string, params url.Values, out any) error {
	resp, err := c.client.Do(ctx, func(ctx context.Context) (*http.Request, error) {
		q := url.Values{}
		for k, v := range params {
			q[k] = v
		}
		query := q.Encode()
		if creds != nil {
			q.Set("recvWindow", recvWindow)
			q.Set("timestamp", strconv.FormatInt(c.now().UnixMilli(), 10))
			query = q.Encode()
			query += "&signature=" + sign(creds.APISecret, query)
		}
		target := c.baseURL + path
		if query != "" {
			target += "?" + query
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		if creds != nil {
			req.Header.Set("X-MBX-APIKEY", creds.APIKey)
		}
		return req, nil
	})
	if err != nil {
		return err
	}
	if resp.Status != http.StatusOK {
		return mapError(resp.Status, resp.Body)
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return connector.Transient(connector.CodeProviderError, "unexpected binance response for %s", path)
	}
	return nil
}

type apiRestrictions struct {
	EnableReading              bool `json:"enableReading"`
	EnableWithdrawals          bool `json:"enableWithdrawals"`
	EnableInternalTransfer     bool `json:"enableInternalTransfer"`
	PermitsUniversalTransfer   bool `json:"permitsUniversalTransfer"`
	EnableSpotAndMarginTrading bool `json:"enableSpotAndMarginTrading"`
	EnableMargin               bool `json:"enableMargin"`
	EnableFutures              bool `json:"enableFutures"`
	EnableVanillaOptions       bool `json:"enableVanillaOptions"`
	EnablePortfolioMarginTrade bool `json:"enablePortfolioMarginTrading"`
}

// Validate checks that the key is valid and read-only (key-not-read-only otherwise)
func (c *Connector) Validate(ctx context.Context, cfg connector.Config) error {
	creds, err := credentialsOf(cfg)
	if err != nil {
		return err
	}
	var r apiRestrictions
	if err := c.get(ctx, creds, "/sapi/v1/account/apiRestrictions", nil, &r); err != nil {
		return err
	}
	if r.EnableWithdrawals || r.EnableInternalTransfer || r.PermitsUniversalTransfer || r.EnableSpotAndMarginTrading ||
		r.EnableMargin || r.EnableFutures || r.EnableVanillaOptions || r.EnablePortfolioMarginTrade {
		return connector.Permanent(connector.CodeKeyNotReadOnly, "the api key allows trading or withdrawals")
	}
	if !r.EnableReading {
		return connector.Permanent(connector.CodePermissionDenied, "the api key cannot read the account")
	}
	return nil
}

// cursorState keeps the last trade id read per symbol
type cursorState struct {
	Trades map[string]int64 `json:"trades"`
}

func dec(s string) decimal.Decimal {
	d, err := decimal.NewFromString(strings.TrimSpace(s))
	if err != nil {
		return decimal.Zero
	}
	return d
}

func ms(v int64) time.Time {
	return time.UnixMilli(v).UTC()
}

func optional(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

// Fetch returns the transactions since `since` (zero: since the history start) and the balances
func (c *Connector) Fetch(ctx context.Context, cfg connector.Config, since time.Time) (connector.Result, error) {
	if err := c.Validate(ctx, cfg); err != nil {
		return connector.Result{}, err
	}
	creds, _ := credentialsOf(cfg)
	state := cursorState{}
	if cfg.Cursor != "" {
		_ = json.Unmarshal([]byte(cfg.Cursor), &state)
	}
	if state.Trades == nil {
		state.Trades = map[string]int64{}
	}
	start := c.historyStart
	if !since.IsZero() && since.After(start) {
		start = since
	}
	end := c.now().UTC()

	var result connector.Result
	assets := map[string]bool{}

	// balances
	balances, err := c.balances(ctx, creds, end)
	if err != nil {
		return connector.Result{}, err
	}
	result.Balances = balances
	for _, b := range balances {
		assets[b.AssetSymbol] = true
	}

	// deposits and withdrawals
	deposits, err := c.deposits(ctx, creds, start, end)
	if err != nil {
		return connector.Result{}, err
	}
	withdrawals, err := c.withdrawals(ctx, creds, start, end)
	if err != nil {
		return connector.Result{}, err
	}
	for _, list := range [][]connector.NormalizedTx{deposits, withdrawals} {
		for _, t := range list {
			assets[t.AssetSymbol] = true
		}
		result.Transactions = append(result.Transactions, list...)
	}

	// asset distributions
	dividends, err := c.dividends(ctx, creds, start, end)
	if err != nil {
		return connector.Result{}, err
	}
	result.Transactions = append(result.Transactions, dividends...)

	// convert trades
	converts, err := c.converts(ctx, creds, start, end)
	if err != nil {
		return connector.Result{}, err
	}
	for _, t := range converts {
		assets[t.AssetSymbol] = true
		assets[t.Currency] = true
	}
	result.Transactions = append(result.Transactions, converts...)

	// spot trades of the symbols deduced from the balances, deposits and previous trades
	symbols, err := c.symbols(ctx, assets, state.Trades)
	if err != nil {
		return connector.Result{}, err
	}
	for _, symbol := range symbols {
		trades, lastID, err := c.trades(ctx, creds, symbol, state.Trades)
		if err != nil {
			return connector.Result{}, err
		}
		if lastID >= 0 {
			state.Trades[symbol.Symbol] = lastID
		}
		result.Transactions = append(result.Transactions, trades...)
	}

	sort.SliceStable(result.Transactions, func(i, j int) bool {
		return result.Transactions[i].Date.Before(result.Transactions[j].Date)
	})
	cursor, err := json.Marshal(state)
	if err != nil {
		return connector.Result{}, connector.Permanent(connector.CodeInternal, "cursor")
	}
	result.Cursor = string(cursor)
	return result, nil
}

func (c *Connector) balances(ctx context.Context, creds *connector.Credentials, now time.Time) ([]connector.Balance, error) {
	var account struct {
		Balances []struct {
			Asset  string `json:"asset"`
			Free   string `json:"free"`
			Locked string `json:"locked"`
		} `json:"balances"`
	}
	if err := c.get(ctx, creds, "/api/v3/account", url.Values{"omitZeroBalances": {"true"}}, &account); err != nil {
		return nil, err
	}
	var result []connector.Balance
	for _, b := range account.Balances {
		q := dec(b.Free).Add(dec(b.Locked))
		if q.IsZero() || b.Asset == "" {
			continue
		}
		result = append(result, connector.Balance{AssetSymbol: strings.ToUpper(b.Asset), Quantity: q, AsOf: now})
	}
	return result, nil
}

// windows splits [start, end] in consecutive windows of at most size
func windows(start, end time.Time, size time.Duration) [][2]time.Time {
	var result [][2]time.Time
	for from := start; from.Before(end); from = from.Add(size) {
		to := from.Add(size).Add(-time.Millisecond)
		if to.After(end) {
			to = end
		}
		result = append(result, [2]time.Time{from, to})
	}
	return result
}

func rangeParams(from, to time.Time) url.Values {
	return url.Values{
		"startTime": {strconv.FormatInt(from.UnixMilli(), 10)},
		"endTime":   {strconv.FormatInt(to.UnixMilli(), 10)},
	}
}

func (c *Connector) deposits(ctx context.Context, creds *connector.Credentials, start, end time.Time) ([]connector.NormalizedTx, error) {
	var result []connector.NormalizedTx
	for _, w := range windows(start, end, window90d) {
		for offset := 0; ; offset += 1000 {
			var list []struct {
				ID         string `json:"id"`
				Amount     string `json:"amount"`
				Coin       string `json:"coin"`
				Network    string `json:"network"`
				Status     int    `json:"status"`
				TxID       string `json:"txId"`
				InsertTime int64  `json:"insertTime"`
			}
			params := rangeParams(w[0], w[1])
			params.Set("limit", "1000")
			params.Set("offset", strconv.Itoa(offset))
			if err := c.get(ctx, creds, "/sapi/v1/capital/deposit/hisrec", params, &list); err != nil {
				return nil, err
			}
			for _, d := range list {
				// 1: success, 6: credited but cannot withdraw
				if d.Status != 1 && d.Status != 6 {
					continue
				}
				id := d.ID
				if id == "" {
					id = d.TxID
				}
				result = append(result, connector.NormalizedTx{
					ExternalID:  "binance:deposit:" + id,
					Date:        ms(d.InsertTime),
					Type:        models.TransferIn,
					AssetSymbol: strings.ToUpper(d.Coin),
					Quantity:    dec(d.Amount).Abs(),
					FeeCurrency: strings.ToUpper(d.Coin),
					Notes:       optional("Deposit " + d.Network + " " + d.TxID),
				})
			}
			if len(list) < 1000 {
				break
			}
		}
	}
	return result, nil
}

func (c *Connector) withdrawals(ctx context.Context, creds *connector.Credentials, start, end time.Time) ([]connector.NormalizedTx, error) {
	var result []connector.NormalizedTx
	for _, w := range windows(start, end, window90d) {
		for offset := 0; ; offset += 1000 {
			var list []struct {
				ID             string `json:"id"`
				Amount         string `json:"amount"`
				TransactionFee string `json:"transactionFee"`
				Coin           string `json:"coin"`
				Network        string `json:"network"`
				Status         int    `json:"status"`
				TxID           string `json:"txId"`
				ApplyTime      string `json:"applyTime"`
				CompleteTime   string `json:"completeTime"`
			}
			params := rangeParams(w[0], w[1])
			params.Set("limit", "1000")
			params.Set("offset", strconv.Itoa(offset))
			if err := c.get(ctx, creds, "/sapi/v1/capital/withdraw/history", params, &list); err != nil {
				return nil, err
			}
			for _, wd := range list {
				// 6: completed
				if wd.Status != 6 {
					continue
				}
				date, err := time.Parse(time.DateTime, wd.CompleteTime)
				if err != nil {
					if date, err = time.Parse(time.DateTime, wd.ApplyTime); err != nil {
						continue
					}
				}
				coin := strings.ToUpper(wd.Coin)
				result = append(result, connector.NormalizedTx{
					ExternalID:  "binance:withdraw:" + wd.ID,
					Date:        date.UTC(),
					Type:        models.TransferOut,
					AssetSymbol: coin,
					Quantity:    dec(wd.Amount).Abs(),
					Fee:         dec(wd.TransactionFee).Abs(),
					FeeCurrency: coin,
					Notes:       optional("Withdrawal " + wd.Network + " " + wd.TxID),
				})
			}
			if len(list) < 1000 {
				break
			}
		}
	}
	return result, nil
}

type dividendRow struct {
	ID      int64  `json:"id"`
	TranID  int64  `json:"tranId"`
	Amount  string `json:"amount"`
	Asset   string `json:"asset"`
	DivTime int64  `json:"divTime"`
	EnInfo  string `json:"enInfo"`
}

// dividendWindow reads the distributions of a window, splitting it when the page is full
func (c *Connector) dividendWindow(ctx context.Context, creds *connector.Credentials, from, to time.Time, depth int) ([]dividendRow, error) {
	var page struct {
		Rows  []dividendRow `json:"rows"`
		Total int           `json:"total"`
	}
	params := rangeParams(from, to)
	params.Set("limit", strconv.Itoa(dividendLimit))
	if err := c.get(ctx, creds, "/sapi/v1/asset/assetDividend", params, &page); err != nil {
		return nil, err
	}
	if len(page.Rows) < dividendLimit || depth >= 12 || to.Sub(from) < time.Hour {
		return page.Rows, nil
	}
	mid := from.Add(to.Sub(from) / 2)
	first, err := c.dividendWindow(ctx, creds, from, mid, depth+1)
	if err != nil {
		return nil, err
	}
	second, err := c.dividendWindow(ctx, creds, mid.Add(time.Millisecond), to, depth+1)
	if err != nil {
		return nil, err
	}
	return append(first, second...), nil
}

func (c *Connector) dividends(ctx context.Context, creds *connector.Credentials, start, end time.Time) ([]connector.NormalizedTx, error) {
	var result []connector.NormalizedTx
	seen := map[int64]bool{}
	for _, w := range windows(start, end, window90d) {
		rows, err := c.dividendWindow(ctx, creds, w[0], w[1], 0)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			key := r.ID
			if key == 0 {
				key = r.TranID
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			asset := strings.ToUpper(r.Asset)
			result = append(result, connector.NormalizedTx{
				ExternalID:  "binance:dividend:" + strconv.FormatInt(key, 10),
				Date:        ms(r.DivTime),
				Type:        models.StakingReward,
				AssetSymbol: asset,
				Quantity:    dec(r.Amount).Abs(),
				FeeCurrency: asset,
				Notes:       optional(r.EnInfo),
			})
		}
	}
	return result, nil
}

func (c *Connector) converts(ctx context.Context, creds *connector.Credentials, start, end time.Time) ([]connector.NormalizedTx, error) {
	var result []connector.NormalizedTx
	for _, w := range windows(start, end, window30d) {
		var page struct {
			List []struct {
				OrderID     int64  `json:"orderId"`
				OrderStatus string `json:"orderStatus"`
				FromAsset   string `json:"fromAsset"`
				FromAmount  string `json:"fromAmount"`
				ToAsset     string `json:"toAsset"`
				ToAmount    string `json:"toAmount"`
				Ratio       string `json:"ratio"`
				InverseRat  string `json:"inverseRatio"`
				CreateTime  int64  `json:"createTime"`
			} `json:"list"`
		}
		params := rangeParams(w[0], w[1])
		params.Set("limit", "1000")
		if err := c.get(ctx, creds, "/sapi/v1/convert/tradeFlow", params, &page); err != nil {
			return nil, err
		}
		for _, t := range page.List {
			if t.OrderStatus != "SUCCESS" {
				continue
			}
			// one leg, like a spot trade: the received asset is bought, priced in the given asset
			toAmount, fromAmount := dec(t.ToAmount).Abs(), dec(t.FromAmount).Abs()
			unit := decimal.Zero
			if !toAmount.IsZero() {
				unit = fromAmount.DivRound(toAmount, 18)
			}
			result = append(result, connector.NormalizedTx{
				ExternalID:  "binance:convert:" + strconv.FormatInt(t.OrderID, 10),
				Date:        ms(t.CreateTime),
				Type:        models.BUY,
				AssetSymbol: strings.ToUpper(t.ToAsset),
				Quantity:    toAmount,
				Price:       fromAmount,
				PriceUnit:   unit,
				Currency:    strings.ToUpper(t.FromAsset),
				FeeCurrency: strings.ToUpper(t.FromAsset),
				Notes:       optional("Binance Convert"),
			})
		}
	}
	return result, nil
}

// Symbol is a spot market
type Symbol struct {
	Symbol     string `json:"symbol"`
	BaseAsset  string `json:"baseAsset"`
	QuoteAsset string `json:"quoteAsset"`
}

// symbols returns the markets between the known assets (and the common quotes), plus the markets already
// traded (cursor)
func (c *Connector) symbols(ctx context.Context, assets map[string]bool, traded map[string]int64) ([]Symbol, error) {
	var info struct {
		Symbols []Symbol `json:"symbols"`
	}
	if err := c.get(ctx, nil, "/api/v3/exchangeInfo", url.Values{"permissions": {"SPOT"}}, &info); err != nil {
		return nil, err
	}
	quotes := map[string]bool{}
	for _, q := range commonQuotes {
		quotes[q] = true
	}
	var result []Symbol
	for _, s := range info.Symbols {
		_, known := traded[s.Symbol]
		base, quote := strings.ToUpper(s.BaseAsset), strings.ToUpper(s.QuoteAsset)
		if known || (assets[base] && (assets[quote] || quotes[quote])) || (assets[quote] && quotes[base]) {
			result = append(result, s)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Symbol < result[j].Symbol })
	return result, nil
}

// trades reads the trades of a symbol after the last id of the cursor; lastID is -1 when there is none
func (c *Connector) trades(ctx context.Context, creds *connector.Credentials, s Symbol, cursor map[string]int64) ([]connector.NormalizedTx, int64, error) {
	lastID := int64(-1)
	fromID := int64(0)
	if id, ok := cursor[s.Symbol]; ok {
		lastID = id
		fromID = id + 1
	}
	var result []connector.NormalizedTx
	for page := 0; page < maxPages; page++ {
		var list []struct {
			ID              int64  `json:"id"`
			OrderID         int64  `json:"orderId"`
			Price           string `json:"price"`
			Qty             string `json:"qty"`
			QuoteQty        string `json:"quoteQty"`
			Commission      string `json:"commission"`
			CommissionAsset string `json:"commissionAsset"`
			Time            int64  `json:"time"`
			IsBuyer         bool   `json:"isBuyer"`
		}
		params := url.Values{"symbol": {s.Symbol}, "fromId": {strconv.FormatInt(fromID, 10)}, "limit": {strconv.Itoa(tradesLimit)}}
		if err := c.get(ctx, creds, "/api/v3/myTrades", params, &list); err != nil {
			return nil, lastID, err
		}
		for _, t := range list {
			typ := models.SELL
			if t.IsBuyer {
				typ = models.BUY
			}
			result = append(result, connector.NormalizedTx{
				ExternalID:  "binance:trade:" + s.Symbol + ":" + strconv.FormatInt(t.ID, 10),
				Date:        ms(t.Time),
				Type:        typ,
				AssetSymbol: strings.ToUpper(s.BaseAsset),
				Quantity:    dec(t.Qty).Abs(),
				Price:       dec(t.QuoteQty).Abs(),
				PriceUnit:   dec(t.Price).Abs(),
				Currency:    strings.ToUpper(s.QuoteAsset),
				Fee:         dec(t.Commission).Abs(),
				FeeCurrency: strings.ToUpper(t.CommissionAsset),
				Notes:       optional("Order " + strconv.FormatInt(t.OrderID, 10)),
			})
			lastID = max(lastID, t.ID)
		}
		if len(list) < tradesLimit {
			break
		}
		fromID = lastID + 1
	}
	return result, lastID, nil
}
