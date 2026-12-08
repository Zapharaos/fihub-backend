// Package bitcoin synchronizes bitcoin wallets (public addresses) through an Esplora API (mempool.space,
// blockstream.info...).
package bitcoin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/shopspring/decimal"
)

// DefaultBaseURL is the default Esplora API
const DefaultBaseURL = "https://mempool.space/api"

// MaxPages bounds the number of transaction pages (25 transactions each) read per address
const MaxPages = 400

var assetName = "Bitcoin"

// Connector is the bitcoin connector
type Connector struct {
	baseURL string
	client  *httpx.Client
}

// New returns a bitcoin connector using the Esplora API at baseURL
func New(baseURL string, client *httpx.Client) *Connector {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if client == nil {
		client = httpx.New(250 * time.Millisecond)
	}
	return &Connector{baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

// Provider returns the provider id
func (c *Connector) Provider() string { return connector.ProviderBitcoin }

type addressStats struct {
	ChainStats struct {
		FundedTxoSum int64 `json:"funded_txo_sum"`
		SpentTxoSum  int64 `json:"spent_txo_sum"`
	} `json:"chain_stats"`
}

type esploraTx struct {
	TxID   string `json:"txid"`
	Fee    int64  `json:"fee"`
	Status struct {
		Confirmed bool  `json:"confirmed"`
		BlockTime int64 `json:"block_time"`
	} `json:"status"`
	Vin []struct {
		Prevout *struct {
			Address string `json:"scriptpubkey_address"`
			Value   int64  `json:"value"`
		} `json:"prevout"`
	} `json:"vin"`
	Vout []struct {
		Address string `json:"scriptpubkey_address"`
		Value   int64  `json:"value"`
	} `json:"vout"`
}

// ValidateAddresses checks and normalizes addresses (at least one, at most 50, no duplicates)
func ValidateAddresses(addresses []string) ([]string, error) {
	if len(addresses) == 0 || len(addresses) > 50 {
		return nil, connector.Permanent(connector.CodeAddressInvalid, "between 1 and 50 addresses are required")
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(addresses))
	for _, a := range addresses {
		a = NormalizeAddress(a)
		if !ValidAddress(a) {
			return nil, connector.Permanent(connector.CodeAddressInvalid, "invalid bitcoin address")
		}
		if !seen[a] {
			seen[a] = true
			result = append(result, a)
		}
	}
	return result, nil
}

func (c *Connector) get(ctx context.Context, path string, out any) error {
	resp, err := c.client.Do(ctx, func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	})
	if err != nil {
		return err
	}
	switch {
	case resp.Status == http.StatusBadRequest || resp.Status == http.StatusNotFound:
		return connector.Permanent(connector.CodeAddressInvalid, "address rejected by the provider (HTTP %d)", resp.Status)
	case resp.Status != http.StatusOK:
		return connector.Transient(connector.CodeProviderError, "esplora answered HTTP %d", resp.Status)
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return connector.Transient(connector.CodeProviderError, "unexpected esplora response")
	}
	return nil
}

// Validate checks the addresses format and that the provider knows the first one
func (c *Connector) Validate(ctx context.Context, cfg connector.Config) error {
	addresses, err := ValidateAddresses(cfg.Addresses)
	if err != nil {
		return err
	}
	var stats addressStats
	return c.get(ctx, "/address/"+url.PathEscape(addresses[0]), &stats)
}

// Fetch returns the confirmed transactions (net amount per transaction over all the addresses of the
// account) since `since`, and the balance of the addresses
func (c *Connector) Fetch(ctx context.Context, cfg connector.Config, since time.Time) (connector.Result, error) {
	addresses, err := ValidateAddresses(cfg.Addresses)
	if err != nil {
		return connector.Result{}, err
	}
	own := make(map[string]bool, len(addresses))
	for _, a := range addresses {
		own[a] = true
	}

	now := time.Now().UTC()
	var balance int64
	txs := map[string]esploraTx{}
	for _, addr := range addresses {
		var stats addressStats
		if err := c.get(ctx, "/address/"+url.PathEscape(addr), &stats); err != nil {
			return connector.Result{}, err
		}
		balance += stats.ChainStats.FundedTxoSum - stats.ChainStats.SpentTxoSum

		lastSeen := ""
		for page := 0; page < MaxPages; page++ {
			path := "/address/" + url.PathEscape(addr) + "/txs/chain"
			if lastSeen != "" {
				path += "/" + url.PathEscape(lastSeen)
			}
			var batch []esploraTx
			if err := c.get(ctx, path, &batch); err != nil {
				return connector.Result{}, err
			}
			reachedSince := false
			for _, tx := range batch {
				if !tx.Status.Confirmed {
					continue
				}
				if !since.IsZero() && time.Unix(tx.Status.BlockTime, 0).Before(since) {
					reachedSince = true
					continue
				}
				txs[tx.TxID] = tx
			}
			if len(batch) < 25 || reachedSince {
				break
			}
			lastSeen = batch[len(batch)-1].TxID
		}
	}

	result := connector.Result{
		Balances: []connector.Balance{{AssetSymbol: "BTC", AssetName: &assetName, Quantity: sats(balance), AsOf: now}},
	}
	for _, tx := range txs {
		if n, ok := normalize(tx, own); ok {
			result.Transactions = append(result.Transactions, n)
		}
	}
	sort.Slice(result.Transactions, func(i, j int) bool {
		return result.Transactions[i].Date.Before(result.Transactions[j].Date)
	})
	return result, nil
}

func sats(v int64) decimal.Decimal {
	return decimal.New(v, -8)
}

// normalize converts a transaction to the net movement of the account addresses
func normalize(tx esploraTx, own map[string]bool) (connector.NormalizedTx, bool) {
	var in, out int64
	for _, vin := range tx.Vin {
		if vin.Prevout != nil && own[vin.Prevout.Address] {
			out += vin.Prevout.Value
		}
	}
	for _, vout := range tx.Vout {
		if own[vout.Address] {
			in += vout.Value
		}
	}
	net := in - out
	n := connector.NormalizedTx{
		ExternalID:  "btc:" + tx.TxID,
		Date:        time.Unix(tx.Status.BlockTime, 0).UTC(),
		AssetSymbol: "BTC",
		AssetName:   &assetName,
		FeeCurrency: "BTC",
	}
	txid := tx.TxID
	n.Notes = &txid
	switch {
	case net > 0:
		n.Type = models.TransferIn
		n.Quantity = sats(net)
	case net < 0 && out > 0:
		// the account funded the transaction: it paid the fee
		fee := min(tx.Fee, -net)
		sent := -net - fee
		if sent == 0 {
			// consolidation between own addresses: only the fee is spent
			n.Type = models.FEE
			n.Quantity = sats(fee)
			return n, true
		}
		n.Type = models.TransferOut
		n.Quantity = sats(sent)
		n.Fee = sats(fee)
	default:
		return n, false
	}
	return n, true
}
