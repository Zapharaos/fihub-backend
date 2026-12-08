package ethereum

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	own   = "0x5aaeb6053f3e94c9b9a09f33669435e7ef1beaed"
	other = "0x1111111111111111111111111111111111111111"
	usdc  = "0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48"
)

func TestValidAddress(t *testing.T) {
	assert.True(t, ValidAddress("0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed")) // EIP-55
	assert.True(t, ValidAddress(own))
	assert.True(t, ValidAddress("0x5AAEB6053F3E94C9B9A09F33669435E7EF1BEAED"))
	assert.False(t, ValidAddress("0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAeD")) // bad checksum
	assert.False(t, ValidAddress("0x123"))
	assert.False(t, ValidAddress("5aaeb6053f3e94c9b9a09f33669435e7ef1beaed"))

	chains, ok := ValidateChains(nil)
	assert.True(t, ok)
	assert.Equal(t, []string{"ethereum"}, chains)
	_, ok = ValidateChains([]string{"solana"})
	assert.False(t, ok)
}

type entry map[string]string

func etherscanServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		require.Equal(t, "KEY", q.Get("apikey"))
		require.Equal(t, "1", q.Get("chainid"))
		ok := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "1", "message": "OK", "result": result})
		}
		none := func() {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "0", "message": "No transactions found", "result": []any{}})
		}
		if q.Get("startblock") != "" && q.Get("startblock") != "0" {
			none()
			return
		}
		switch q.Get("action") {
		case "balance":
			ok("1500000000000000000") // 1.5 ETH
		case "txlist":
			ok([]entry{
				// receives 2 ETH
				{"blockNumber": "10", "timeStamp": "1700000000", "hash": "0xa", "from": other, "to": own, "value": "2000000000000000000", "gasUsed": "21000", "gasPrice": "1000000000", "isError": "0"},
				// sends 0.5 ETH, gas 21000 * 10 gwei
				{"blockNumber": "11", "timeStamp": "1700000100", "hash": "0xb", "from": own, "to": other, "value": "500000000000000000", "gasUsed": "21000", "gasPrice": "10000000000", "isError": "0"},
				// token transfer call: value 0, gas paid
				{"blockNumber": "12", "timeStamp": "1700000200", "hash": "0xc", "from": own, "to": usdc, "value": "0", "gasUsed": "50000", "gasPrice": "10000000000", "isError": "0"},
				// failed transaction: only gas
				{"blockNumber": "13", "timeStamp": "1700000300", "hash": "0xd", "from": own, "to": other, "value": "100", "gasUsed": "21000", "gasPrice": "1000000000", "isError": "1"},
			})
		case "txlistinternal":
			none()
		case "tokentx":
			ok([]entry{
				{"blockNumber": "9", "timeStamp": "1699999000", "hash": "0xe", "from": other, "to": own, "value": "100000000", "contractAddress": usdc, "tokenName": "USD Coin", "tokenSymbol": "USDC", "tokenDecimal": "6", "logIndex": "1"},
				{"blockNumber": "12", "timeStamp": "1700000200", "hash": "0xc", "from": own, "to": other, "value": "40000000", "contractAddress": usdc, "tokenName": "USD Coin", "tokenSymbol": "USDC", "tokenDecimal": "6", "logIndex": "3"},
				{"blockNumber": "12", "timeStamp": "1700000200", "hash": "0xf", "from": other, "to": own, "value": "1", "contractAddress": "0xspam", "tokenName": "Visit spam.io", "tokenSymbol": "Visit spam.io", "tokenDecimal": "0", "logIndex": "1"},
			})
		default:
			t.Errorf("unexpected action %s", q.Get("action"))
		}
	}))
}

func newTestConnector(url string) *Connector {
	client := httpx.New(0)
	client.Sleep = func(context.Context, time.Duration) error { return nil }
	return New(url, "KEY", client)
}

func TestFetch(t *testing.T) {
	var calls atomic.Int32
	srv := etherscanServer(t, &calls)
	defer srv.Close()
	c := newTestConnector(srv.URL)
	cfg := connector.Config{Addresses: []string{"0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed"}}
	require.NoError(t, c.Validate(context.Background(), cfg))

	res, err := c.Fetch(context.Background(), cfg, time.Time{})
	require.NoError(t, err)
	byID := map[string]connector.NormalizedTx{}
	for _, tx := range res.Transactions {
		byID[tx.ExternalID] = tx
	}
	require.Len(t, byID, 6)
	assert.Equal(t, models.TransferIn, byID["ethereum:0xa:native"].Type)
	assert.Equal(t, "2", byID["ethereum:0xa:native"].Quantity.String())
	assert.True(t, byID["ethereum:0xa:native"].Fee.IsZero())
	out := byID["ethereum:0xb:native"]
	assert.Equal(t, models.TransferOut, out.Type)
	assert.Equal(t, "0.5", out.Quantity.String())
	assert.Equal(t, "0.00021", out.Fee.String())
	assert.Equal(t, "ETH", out.FeeCurrency)
	assert.Equal(t, models.FEE, byID["ethereum:0xc:native"].Type)
	assert.Equal(t, "0.0005", byID["ethereum:0xc:native"].Quantity.String())
	assert.Equal(t, models.FEE, byID["ethereum:0xd:native"].Type)
	assert.Equal(t, "USDC", byID["ethereum:0xc:"+usdc].AssetSymbol)
	assert.Equal(t, models.TransferOut, byID["ethereum:0xc:"+usdc].Type)
	assert.Equal(t, "40", byID["ethereum:0xc:"+usdc].Quantity.String())
	assert.Equal(t, "100", byID["ethereum:0xe:"+usdc].Quantity.String())

	balances := map[string]string{}
	for _, b := range res.Balances {
		balances[b.AssetSymbol] = b.Quantity.String()
	}
	assert.Equal(t, map[string]string{"ETH": "1.5", "USDC": "60"}, balances)

	// incremental fetch from the cursor: nothing new, token balances kept
	res2, err := c.Fetch(context.Background(), connector.Config{Addresses: cfg.Addresses, Cursor: res.Cursor}, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, res2.Transactions)
	balances = map[string]string{}
	for _, b := range res2.Balances {
		balances[b.AssetSymbol] = b.Quantity.String()
	}
	assert.Equal(t, "60", balances["USDC"])
}

func TestErrors(t *testing.T) {
	respond := func(status, message, result string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "message": message, "result": result})
		}))
	}
	cfg := connector.Config{Addresses: []string{own}}
	cases := map[string]struct {
		message, result, code string
		transient             bool
	}{
		"key":   {"NOTOK", "Invalid API Key", connector.CodeProviderUnavailable, false},
		"rate":  {"NOTOK", "Max rate limit reached", connector.CodeRateLimited, true},
		"addr":  {"NOTOK", "Error! Invalid address format", connector.CodeAddressInvalid, false},
		"other": {"NOTOK", "boom", connector.CodeProviderError, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := respond("0", tc.message, tc.result)
			defer srv.Close()
			err := newTestConnector(srv.URL).Validate(context.Background(), cfg)
			e := connector.AsError(err)
			require.NotNil(t, e)
			assert.Equal(t, tc.code, e.Code)
			assert.Equal(t, tc.transient, e.Transient)
			assert.NotContains(t, err.Error(), "KEY")
		})
	}
	err := newTestConnector("http://unused").Validate(context.Background(), connector.Config{Addresses: []string{"0x12"}})
	assert.Equal(t, connector.CodeAddressInvalid, connector.AsError(err).Code)
	err = newTestConnector("http://unused").Validate(context.Background(), connector.Config{Addresses: []string{own}, Chains: []string{"solana"}})
	assert.Equal(t, models.ErrSyncChainInvalid.Error(), connector.AsError(err).Code)
}
