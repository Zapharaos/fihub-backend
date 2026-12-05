package bitcoin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	addrA = "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq" // BIP-173 example (P2WPKH)
	addrB = "1BvBMSEYstWetqTFn5Au4m4GFg7xJaNVN2"         // legacy P2PKH
)

func TestValidAddress(t *testing.T) {
	valid := []string{
		addrA, addrB,
		"3J98t1WpEZ73CNmQviecrnyiWrnqRhWNLy",
		"bc1qrp33g0q5c5txsp9arysrx4k6zdkfs4nce4xj0gdcccefvpysxf3qccfmv3", // P2WSH
		"bc1p5d7rjq7g6rdk2yhzks9smlaqtedr4dekq08ge8ztwac72sfr9rusxg3297", // taproot (bech32m)
		"BC1QAR0SRRR7XFKVY5L643LYDNW9RE59GTZZWF5MDQ",                     // upper case
	}
	for _, a := range valid {
		assert.True(t, ValidAddress(a), a)
	}
	invalid := []string{
		"", "hello", "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdx", // bad checksum
		"1BvBMSEYstWetqTFn5Au4m4GFg7xJaNVN3",         // bad checksum
		"tb1qw508d6qejxtdg4y5r3zarvary0c5xw7kxpjzsx", // testnet
		"bc1Qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq", // mixed case
		"xpub6CUGRUonZSQ4TWtTMmzXdrXDtypWKiKrhko4egpiMZbpiaQL2jkwSB1icqYh2cfDfVxdx4df189oLKnC5fSwqPfgyP3hooxujYzAu3fDVmz",
	}
	for _, a := range invalid {
		assert.False(t, ValidAddress(a), a)
	}
	_, err := ValidateAddresses(nil)
	assert.Equal(t, connector.CodeAddressInvalid, connector.AsError(err).Code)
	got, err := ValidateAddresses([]string{" " + strings.ToUpper(addrA), addrA})
	require.NoError(t, err)
	assert.Equal(t, []string{addrA}, got)
}

type vout struct {
	Address string `json:"scriptpubkey_address"`
	Value   int64  `json:"value"`
}

func tx(id string, blockTime, fee int64, ins []vout, outs []vout) map[string]any {
	vin := make([]map[string]any, len(ins))
	for i, in := range ins {
		vin[i] = map[string]any{"prevout": in}
	}
	return map[string]any{
		"txid": id, "fee": fee,
		"status": map[string]any{"confirmed": true, "block_time": blockTime},
		"vin":    vin, "vout": outs,
	}
}

func esploraServer(t *testing.T) *httptest.Server {
	txsA := []any{
		// A sends 0.3 BTC to a third party (change back to A), fee 1000 sats
		tx("t2", 1700000200, 1000, []vout{{addrA, 100_000_000}}, []vout{{"bc1other", 30_000_000}, {addrA, 69_999_000}}),
		// A receives 1 BTC
		tx("t1", 1700000100, 500, []vout{{"bc1ext", 200_000_000}}, []vout{{addrA, 100_000_000}, {"bc1ext", 99_999_500}}),
	}
	txsB := []any{
		// A -> B transfer between own addresses: only the fee is spent
		tx("t3", 1700000300, 2000, []vout{{addrA, 69_999_000}}, []vout{{addrB, 69_997_000}}),
	}
	txsA = append([]any{txsB[0]}, txsA...)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/address/" + addrA:
			write(map[string]any{"chain_stats": map[string]any{"funded_txo_sum": 169_999_000, "spent_txo_sum": 169_999_000}})
		case "/address/" + addrB:
			write(map[string]any{"chain_stats": map[string]any{"funded_txo_sum": 69_997_000, "spent_txo_sum": 0}})
		case "/address/" + addrA + "/txs/chain":
			write(txsA)
		case "/address/" + addrB + "/txs/chain":
			write(txsB)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
}

func newTestConnector(url string) *Connector {
	client := httpx.New(0)
	client.Sleep = func(context.Context, time.Duration) error { return nil }
	return New(url, client)
}

func TestFetch(t *testing.T) {
	srv := esploraServer(t)
	defer srv.Close()
	c := newTestConnector(srv.URL)
	cfg := connector.Config{Addresses: []string{addrA, addrB}}
	require.NoError(t, c.Validate(context.Background(), cfg))

	res, err := c.Fetch(context.Background(), cfg, time.Time{})
	require.NoError(t, err)
	require.Len(t, res.Balances, 1)
	assert.Equal(t, "0.69997", res.Balances[0].Quantity.String())

	require.Len(t, res.Transactions, 3)
	in, out, fee := res.Transactions[0], res.Transactions[1], res.Transactions[2]
	assert.Equal(t, models.TransferIn, in.Type)
	assert.Equal(t, "1", in.Quantity.String())
	assert.Equal(t, "btc:t1", in.ExternalID)
	assert.Equal(t, models.TransferOut, out.Type)
	assert.Equal(t, "0.3", out.Quantity.String())
	assert.Equal(t, "0.00001", out.Fee.String())
	assert.Equal(t, models.FEE, fee.Type)
	assert.Equal(t, "0.00002", fee.Quantity.String())

	// since: older transactions are skipped
	res, err = c.Fetch(context.Background(), cfg, time.Unix(1700000250, 0))
	require.NoError(t, err)
	require.Len(t, res.Transactions, 1)
	assert.Equal(t, "btc:t3", res.Transactions[0].ExternalID)
}

func TestValidateRejectedByProvider(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	err := newTestConnector(srv.URL).Validate(context.Background(), connector.Config{Addresses: []string{addrB}})
	e := connector.AsError(err)
	assert.Equal(t, connector.CodeAddressInvalid, e.Code)
	assert.False(t, e.Transient)

	err = newTestConnector(srv.URL).Validate(context.Background(), connector.Config{Addresses: []string{"nope"}})
	assert.Equal(t, connector.CodeAddressInvalid, connector.AsError(err).Code)
}
