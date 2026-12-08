package binance

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	apiKey    = "test-api-key"
	apiSecret = "test-api-secret"
)

var (
	now   = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	creds = &connector.Credentials{APIKey: apiKey, APISecret: apiSecret}
)

type fakeBinance struct {
	t            *testing.T
	restrictions map[string]bool
	mu           sync.Mutex
	paths        map[string]int
}

func (f *fakeBinance) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.paths[r.URL.Path]++
	f.mu.Unlock()
	q := r.URL.Query()
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }

	if r.URL.Path != "/api/v3/exchangeInfo" {
		// signed endpoint: check the api key header and the HMAC signature
		raw := r.URL.RawQuery
		i := strings.LastIndex(raw, "&signature=")
		if r.Header.Get("X-MBX-APIKEY") != apiKey || i < 0 || sign(apiSecret, raw[:i]) != raw[i+len("&signature="):] {
			w.WriteHeader(http.StatusUnauthorized)
			write(map[string]any{"code": -2015, "msg": "Invalid API-key, IP, or permissions for action."})
			return
		}
		require.Equal(f.t, recvWindow, q.Get("recvWindow"))
	}
	if start, end := q.Get("startTime"), q.Get("endTime"); start != "" {
		s, _ := strconv.ParseInt(start, 10, 64)
		e, _ := strconv.ParseInt(end, 10, 64)
		maxRange := window90d
		if r.URL.Path == "/sapi/v1/convert/tradeFlow" {
			maxRange = window30d
		}
		require.LessOrEqual(f.t, time.Duration(e-s)*time.Millisecond, maxRange, r.URL.Path)
	}
	inWindow := func(ts time.Time) bool {
		s, _ := strconv.ParseInt(q.Get("startTime"), 10, 64)
		e, _ := strconv.ParseInt(q.Get("endTime"), 10, 64)
		return ts.UnixMilli() >= s && ts.UnixMilli() <= e
	}
	day := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	switch r.URL.Path {
	case "/sapi/v1/account/apiRestrictions":
		write(f.restrictions)
	case "/api/v3/account":
		write(map[string]any{"balances": []map[string]string{
			{"asset": "BTC", "free": "0.5", "locked": "0.1"},
			{"asset": "USDT", "free": "100", "locked": "0"},
		}})
	case "/sapi/v1/capital/deposit/hisrec":
		var list []map[string]any
		if inWindow(day) && q.Get("offset") == "0" {
			list = append(list,
				map[string]any{"id": "d1", "amount": "1000", "coin": "USDT", "network": "ETH", "status": 1, "txId": "0xabc", "insertTime": day.UnixMilli()},
				map[string]any{"id": "d2", "amount": "5", "coin": "ADA", "network": "ADA", "status": 0, "insertTime": day.UnixMilli()}, // pending
			)
		}
		write(list)
	case "/sapi/v1/capital/withdraw/history":
		var list []map[string]any
		if inWindow(day) {
			list = append(list, map[string]any{"id": "w1", "amount": "0.1", "transactionFee": "0.0005", "coin": "BTC", "network": "BTC",
				"status": 6, "txId": "tx", "applyTime": "2026-11-21 10:00:00", "completeTime": "2026-11-21 10:30:00"})
		}
		write(list)
	case "/sapi/v1/asset/assetDividend":
		var rows []map[string]any
		if inWindow(day) {
			rows = append(rows, map[string]any{"id": 77, "tranId": 1, "amount": "0.01", "asset": "BNB", "divTime": day.UnixMilli(), "enInfo": "BNB Vault"})
		}
		write(map[string]any{"rows": rows, "total": len(rows)})
	case "/sapi/v1/convert/tradeFlow":
		var list []map[string]any
		if inWindow(day) {
			list = append(list, map[string]any{"orderId": 9, "orderStatus": "SUCCESS", "fromAsset": "USDT", "fromAmount": "100",
				"toAsset": "ETH", "toAmount": "0.04", "createTime": day.UnixMilli()})
		}
		write(map[string]any{"list": list, "moreData": false})
	case "/api/v3/exchangeInfo":
		write(map[string]any{"symbols": []map[string]string{
			{"symbol": "BTCUSDT", "baseAsset": "BTC", "quoteAsset": "USDT"},
			{"symbol": "ETHUSDT", "baseAsset": "ETH", "quoteAsset": "USDT"},
			{"symbol": "DOGEEUR", "baseAsset": "DOGE", "quoteAsset": "EUR"},
		}})
	case "/api/v3/myTrades":
		var list []map[string]any
		if q.Get("symbol") == "BTCUSDT" && q.Get("fromId") == "0" {
			list = append(list, map[string]any{"id": 5, "orderId": 50, "price": "40000", "qty": "0.6", "quoteQty": "24000",
				"commission": "0.0006", "commissionAsset": "BTC", "time": day.UnixMilli(), "isBuyer": true})
		}
		write(list)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newTest(t *testing.T, restrictions map[string]bool) (*Connector, *fakeBinance, func()) {
	f := &fakeBinance{t: t, restrictions: restrictions, paths: map[string]int{}}
	srv := httptest.NewServer(f)
	client := httpx.New(0)
	client.Sleep = func(context.Context, time.Duration) error { return nil }
	c := New(srv.URL, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), client)
	c.now = func() time.Time { return now }
	return c, f, srv.Close
}

var readOnly = map[string]bool{"enableReading": true}

func TestValidate(t *testing.T) {
	c, _, stop := newTest(t, readOnly)
	defer stop()
	require.NoError(t, c.Validate(context.Background(), connector.Config{Credentials: creds}))

	err := c.Validate(context.Background(), connector.Config{})
	assert.Equal(t, connector.CodeCredentialsInvalid, connector.AsError(err).Code)

	err = c.Validate(context.Background(), connector.Config{Credentials: &connector.Credentials{APIKey: apiKey, APISecret: "wrong"}})
	e := connector.AsError(err)
	assert.Equal(t, connector.CodeCredentialsInvalid, e.Code)
	assert.False(t, e.Transient)
	assert.NotContains(t, err.Error(), "wrong")
	assert.NotContains(t, err.Error(), apiKey)

	for _, right := range []string{"enableWithdrawals", "enableSpotAndMarginTrading", "enableFutures", "enableMargin", "permitsUniversalTransfer"} {
		c2, _, stop2 := newTest(t, map[string]bool{"enableReading": true, right: true})
		err := c2.Validate(context.Background(), connector.Config{Credentials: creds})
		assert.Equal(t, connector.CodeKeyNotReadOnly, connector.AsError(err).Code, right)
		stop2()
	}
	c3, _, stop3 := newTest(t, map[string]bool{})
	defer stop3()
	err = c3.Validate(context.Background(), connector.Config{Credentials: creds})
	assert.Equal(t, connector.CodePermissionDenied, connector.AsError(err).Code)
}

func TestFetch(t *testing.T) {
	c, f, stop := newTest(t, readOnly)
	defer stop()
	res, err := c.Fetch(context.Background(), connector.Config{Credentials: creds}, time.Time{})
	require.NoError(t, err)

	byID := map[string]connector.NormalizedTx{}
	for _, tx := range res.Transactions {
		byID[tx.ExternalID] = tx
	}
	require.Len(t, byID, 5)
	dep := byID["binance:deposit:d1"]
	assert.Equal(t, models.TransferIn, dep.Type)
	assert.Equal(t, "USDT", dep.AssetSymbol)
	assert.Equal(t, "1000", dep.Quantity.String())
	wd := byID["binance:withdraw:w1"]
	assert.Equal(t, models.TransferOut, wd.Type)
	assert.Equal(t, "0.0005", wd.Fee.String())
	assert.Equal(t, time.Date(2026, 11, 21, 10, 30, 0, 0, time.UTC), wd.Date)
	assert.Equal(t, models.StakingReward, byID["binance:dividend:77"].Type)
	conv := byID["binance:convert:9"]
	assert.Equal(t, models.BUY, conv.Type)
	assert.Equal(t, "ETH", conv.AssetSymbol)
	assert.Equal(t, "USDT", conv.Currency)
	assert.Equal(t, "2500", conv.PriceUnit.String())
	trade := byID["binance:trade:BTCUSDT:5"]
	assert.Equal(t, models.BUY, trade.Type)
	assert.Equal(t, "0.6", trade.Quantity.String())
	assert.Equal(t, "24000", trade.Price.String())
	assert.Equal(t, "40000", trade.PriceUnit.String())
	assert.Equal(t, "BTC", trade.FeeCurrency)

	require.Len(t, res.Balances, 2)
	assert.Equal(t, "0.6", res.Balances[0].Quantity.String())

	// symbols: BTC and USDT held, ETH converted; DOGEEUR is not queried
	assert.Equal(t, 2, f.paths["/api/v3/myTrades"])
	assert.Contains(t, res.Cursor, `"BTCUSDT":5`)

	// incremental: trades are read after the cursor
	res, err = c.Fetch(context.Background(), connector.Config{Credentials: creds, Cursor: res.Cursor}, now.Add(-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, res.Transactions)
	assert.Contains(t, res.Cursor, `"BTCUSDT":5`)
}

func TestFetchRefusesATradingKey(t *testing.T) {
	c, f, stop := newTest(t, map[string]bool{"enableReading": true, "enableSpotAndMarginTrading": true})
	defer stop()
	_, err := c.Fetch(context.Background(), connector.Config{Credentials: creds}, time.Time{})
	assert.Equal(t, connector.CodeKeyNotReadOnly, connector.AsError(err).Code)
	assert.Zero(t, f.paths["/api/v3/account"])
}

func TestWindows(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	w := windows(start, start.Add(100*24*time.Hour), window90d)
	require.Len(t, w, 2)
	assert.Equal(t, start, w[0][0])
	assert.Equal(t, start.Add(window90d), w[1][0])
	assert.Equal(t, start.Add(100*24*time.Hour), w[1][1])
	assert.Empty(t, windows(start, start, window90d))
}

func TestWeightDelay(t *testing.T) {
	h := http.Header{}
	assert.Zero(t, weightDelay(h))
	h.Set("X-MBX-USED-WEIGHT-1M", "100")
	assert.Zero(t, weightDelay(h))
	h.Set("X-MBX-USED-WEIGHT-1M", "5900")
	assert.Positive(t, weightDelay(h))
}
