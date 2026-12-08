// Package ethereum synchronizes EVM wallets (public addresses) through the Etherscan API v2 (one API key
// for every supported chain): native coin (txlist, txlistinternal) and ERC-20 tokens (tokentx).
package ethereum

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/internal/sync/httpx"
	"github.com/shopspring/decimal"
)

// DefaultBaseURL is the Etherscan API v2 endpoint
const DefaultBaseURL = "https://api.etherscan.io/v2/api"

// DefaultChain is used when an account has no chain
const DefaultChain = "ethereum"

// pageSize is the number of results per request (startblock based pagination)
const pageSize = 1000

// maxPages bounds the number of pages per (chain, address, action)
const maxPages = 200

// Chain is a supported EVM chain
type Chain struct {
	ID         int
	Native     string
	NativeName string
}

// Chains lists the supported chains
var Chains = map[string]Chain{
	"ethereum": {ID: 1, Native: "ETH", NativeName: "Ethereum"},
	"arbitrum": {ID: 42161, Native: "ETH", NativeName: "Ethereum"},
	"optimism": {ID: 10, Native: "ETH", NativeName: "Ethereum"},
	"base":     {ID: 8453, Native: "ETH", NativeName: "Ethereum"},
	"polygon":  {ID: 137, Native: "POL", NativeName: "Polygon"},
	"bsc":      {ID: 56, Native: "BNB", NativeName: "BNB"},
}

var symbolRegex = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.\-_]{0,19}$`)

// Connector is the ethereum connector
type Connector struct {
	baseURL string
	apiKey  string
	client  *httpx.Client
}

// New returns an ethereum connector (apiKey is the server Etherscan key, required)
func New(baseURL, apiKey string, client *httpx.Client) *Connector {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if client == nil {
		// free plan: 5 calls per second
		client = httpx.New(250 * time.Millisecond)
	}
	return &Connector{baseURL: baseURL, apiKey: apiKey, client: client}
}

// Provider returns the provider id
func (c *Connector) Provider() string { return connector.ProviderEthereum }

// ValidateAddresses checks and normalizes (lower case) addresses: between 1 and 50, deduplicated
func ValidateAddresses(addresses []string) ([]string, error) {
	if len(addresses) == 0 || len(addresses) > 50 {
		return nil, connector.Permanent(connector.CodeAddressInvalid, "between 1 and 50 addresses are required")
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(addresses))
	for _, a := range addresses {
		a = strings.TrimSpace(a)
		if !ValidAddress(a) {
			return nil, connector.Permanent(connector.CodeAddressInvalid, "invalid EVM address")
		}
		a = strings.ToLower(a)
		if !seen[a] {
			seen[a] = true
			result = append(result, a)
		}
	}
	return result, nil
}

// ValidateChains checks and normalizes chains (default: ethereum)
func ValidateChains(chains []string) ([]string, bool) {
	if len(chains) == 0 {
		return []string{DefaultChain}, true
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(chains))
	for _, ch := range chains {
		ch = strings.ToLower(strings.TrimSpace(ch))
		if _, ok := Chains[ch]; !ok {
			return nil, false
		}
		if !seen[ch] {
			seen[ch] = true
			result = append(result, ch)
		}
	}
	return result, true
}

type apiResponse struct {
	Status  string          `json:"status"`
	Message string          `json:"message"`
	Result  json.RawMessage `json:"result"`
}

// call sends an Etherscan request; "No transactions found" is an empty list
func (c *Connector) call(ctx context.Context, chainID int, params url.Values, out any) error {
	params.Set("chainid", strconv.Itoa(chainID))
	params.Set("apikey", c.apiKey)
	target := c.baseURL + "?" + params.Encode()
	resp, err := c.client.Do(ctx, func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	})
	if err != nil {
		return err
	}
	if resp.Status != http.StatusOK {
		return connector.Transient(connector.CodeProviderError, "etherscan answered HTTP %d", resp.Status)
	}
	var r apiResponse
	if err := json.Unmarshal(resp.Body, &r); err != nil {
		return connector.Transient(connector.CodeProviderError, "unexpected etherscan response")
	}
	if r.Status != "1" {
		var text string
		_ = json.Unmarshal(r.Result, &text)
		lower := strings.ToLower(r.Message + " " + text)
		switch {
		case strings.Contains(lower, "no transactions found"), strings.Contains(lower, "no records found"):
			return json.Unmarshal([]byte("[]"), out)
		case strings.Contains(lower, "rate limit"):
			return connector.Transient(connector.CodeRateLimited, "etherscan rate limit reached")
		case strings.Contains(lower, "invalid api key"), strings.Contains(lower, "missing/invalid api key"):
			return connector.Permanent(connector.CodeProviderUnavailable, "etherscan api key rejected")
		case strings.Contains(lower, "invalid address"):
			return connector.Permanent(connector.CodeAddressInvalid, "address rejected by etherscan")
		case strings.Contains(lower, "chain"):
			return connector.Permanent(connector.CodeProviderUnavailable, "chain not supported by etherscan")
		}
		return connector.Transient(connector.CodeProviderError, "etherscan error")
	}
	if err := json.Unmarshal(r.Result, out); err != nil {
		return connector.Transient(connector.CodeProviderError, "unexpected etherscan result")
	}
	return nil
}

func (c *Connector) nativeBalance(ctx context.Context, chainID int, address string) (*big.Int, error) {
	var raw string
	if err := c.call(ctx, chainID, url.Values{"module": {"account"}, "action": {"balance"}, "address": {address}, "tag": {"latest"}}, &raw); err != nil {
		return nil, err
	}
	v, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		return nil, connector.Transient(connector.CodeProviderError, "unexpected etherscan balance")
	}
	return v, nil
}

// Validate checks the addresses and chains, and that Etherscan accepts the first address
func (c *Connector) Validate(ctx context.Context, cfg connector.Config) error {
	addresses, err := ValidateAddresses(cfg.Addresses)
	if err != nil {
		return err
	}
	chains, ok := ValidateChains(cfg.Chains)
	if !ok {
		return connector.Permanent(models.ErrSyncChainInvalid.Error(), "unsupported chain")
	}
	_, err = c.nativeBalance(ctx, Chains[chains[0]].ID, addresses[0])
	return err
}

// etherscanTx is a txlist, txlistinternal or tokentx entry
type etherscanTx struct {
	BlockNumber     string `json:"blockNumber"`
	TimeStamp       string `json:"timeStamp"`
	Hash            string `json:"hash"`
	From            string `json:"from"`
	To              string `json:"to"`
	Value           string `json:"value"`
	GasUsed         string `json:"gasUsed"`
	GasPrice        string `json:"gasPrice"`
	IsError         string `json:"isError"`
	ContractAddress string `json:"contractAddress"`
	TokenName       string `json:"tokenName"`
	TokenSymbol     string `json:"tokenSymbol"`
	TokenDecimal    string `json:"tokenDecimal"`
	LogIndex        string `json:"logIndex"`
	TraceID         string `json:"traceId"`
}

// list reads every entry of an action from startBlock (startblock based pagination, deduplicated)
func (c *Connector) list(ctx context.Context, chainID int, action, address string, startBlock int64) ([]etherscanTx, error) {
	var result []etherscanTx
	seen := map[string]bool{}
	for page := 0; page < maxPages; page++ {
		var batch []etherscanTx
		params := url.Values{
			"module": {"account"}, "action": {action}, "address": {address},
			"startblock": {strconv.FormatInt(startBlock, 10)}, "endblock": {"999999999"},
			"page": {"1"}, "offset": {strconv.Itoa(pageSize)}, "sort": {"asc"},
		}
		if err := c.call(ctx, chainID, params, &batch); err != nil {
			return nil, err
		}
		added := 0
		for _, tx := range batch {
			key := tx.Hash + "|" + tx.LogIndex + "|" + tx.TraceID + "|" + tx.From + "|" + tx.To + "|" + tx.Value + "|" + tx.ContractAddress
			if seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, tx)
			added++
		}
		if len(batch) < pageSize || added == 0 {
			break
		}
		last, _ := strconv.ParseInt(batch[len(batch)-1].BlockNumber, 10, 64)
		startBlock = last // the last block may be truncated: read it again
	}
	return result, nil
}

// tokenState is the running balance of a token, kept in the cursor
type tokenState struct {
	Symbol   string `json:"symbol"`
	Name     string `json:"name"`
	Decimals int32  `json:"decimals"`
	Balance  string `json:"balance"`
}

type chainState struct {
	Block  int64                  `json:"block"`
	Tokens map[string]*tokenState `json:"tokens"`
}

type cursorState struct {
	Addresses string                 `json:"addresses"`
	Chains    map[string]*chainState `json:"chains"`
}

func addressesKey(addresses []string) string {
	sorted := append([]string(nil), addresses...)
	sort.Strings(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, ",")))
	return hex.EncodeToString(sum[:8])
}

func parseBig(s string) *big.Int {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return new(big.Int)
	}
	return v
}

func toDecimal(v *big.Int, decimals int32) decimal.Decimal {
	return decimal.NewFromBigInt(v, -decimals)
}

type movement struct {
	in, out, fee *big.Int
	date         time.Time
	symbol, name string
	decimals     int32
}

func newMovement() *movement {
	return &movement{in: new(big.Int), out: new(big.Int), fee: new(big.Int)}
}

// Fetch returns the transactions of every (chain, address) since the block of the cursor and the balances.
// The cursor keeps the last block and the token balances per chain; `since` is not used (blocks are).
func (c *Connector) Fetch(ctx context.Context, cfg connector.Config, _ time.Time) (connector.Result, error) {
	addresses, err := ValidateAddresses(cfg.Addresses)
	if err != nil {
		return connector.Result{}, err
	}
	chains, ok := ValidateChains(cfg.Chains)
	if !ok {
		return connector.Result{}, connector.Permanent(models.ErrSyncChainInvalid.Error(), "unsupported chain")
	}
	own := map[string]bool{}
	for _, a := range addresses {
		own[a] = true
	}

	state := cursorState{}
	if cfg.Cursor != "" {
		_ = json.Unmarshal([]byte(cfg.Cursor), &state)
	}
	if state.Addresses != addressesKey(addresses) || state.Chains == nil {
		// new or changed addresses: read the whole history again
		state = cursorState{Addresses: addressesKey(addresses), Chains: map[string]*chainState{}}
	}

	now := time.Now().UTC()
	var result connector.Result
	for _, chainName := range chains {
		chain := Chains[chainName]
		cs := state.Chains[chainName]
		if cs == nil {
			cs = &chainState{Tokens: map[string]*tokenState{}}
			state.Chains[chainName] = cs
		}
		if cs.Tokens == nil {
			cs.Tokens = map[string]*tokenState{}
		}
		start := int64(0)
		if cs.Block > 0 {
			start = cs.Block + 1
		}

		native := map[string]*movement{}
		tokens := map[string]*movement{} // key: hash|contract
		maxBlock := cs.Block
		nativeBalance := new(big.Int)
		seenNative := map[string]bool{}
		seenToken := map[string]bool{}

		for _, addr := range addresses {
			balance, err := c.nativeBalance(ctx, chain.ID, addr)
			if err != nil {
				return connector.Result{}, err
			}
			nativeBalance.Add(nativeBalance, balance)

			for _, action := range []string{"txlist", "txlistinternal"} {
				entries, err := c.list(ctx, chain.ID, action, addr, start)
				if err != nil {
					return connector.Result{}, err
				}
				for _, tx := range entries {
					// the same entry is listed for both addresses of a transfer between own addresses
					key := action + "|" + tx.Hash + "|" + tx.TraceID + "|" + tx.From + "|" + tx.To + "|" + tx.Value
					if seenNative[key] {
						continue
					}
					seenNative[key] = true
					block, _ := strconv.ParseInt(tx.BlockNumber, 10, 64)
					maxBlock = max(maxBlock, block)
					m := native[tx.Hash]
					if m == nil {
						m = newMovement()
						ts, _ := strconv.ParseInt(tx.TimeStamp, 10, 64)
						m.date = time.Unix(ts, 0).UTC()
						native[tx.Hash] = m
					}
					from, to := strings.ToLower(tx.From), strings.ToLower(tx.To)
					if action == "txlist" && own[from] {
						// gas is paid even by a failed transaction
						m.fee.Add(m.fee, new(big.Int).Mul(parseBig(tx.GasUsed), parseBig(tx.GasPrice)))
					}
					if tx.IsError == "1" {
						continue
					}
					value := parseBig(tx.Value)
					if own[from] {
						m.out.Add(m.out, value)
					}
					if own[to] {
						m.in.Add(m.in, value)
					}
				}
			}

			entries, err := c.list(ctx, chain.ID, "tokentx", addr, start)
			if err != nil {
				return connector.Result{}, err
			}
			for _, tx := range entries {
				key := tx.Hash + "|" + tx.LogIndex
				if seenToken[key] {
					continue
				}
				seenToken[key] = true
				block, _ := strconv.ParseInt(tx.BlockNumber, 10, 64)
				maxBlock = max(maxBlock, block)
				symbol := strings.ToUpper(strings.TrimSpace(tx.TokenSymbol))
				decimals, err := strconv.ParseInt(tx.TokenDecimal, 10, 32)
				if !symbolRegex.MatchString(symbol) || err != nil || decimals < 0 || decimals > 36 {
					continue // unusable token (spam, invalid metadata)
				}
				contract := strings.ToLower(tx.ContractAddress)
				mk := tx.Hash + "|" + contract
				m := tokens[mk]
				if m == nil {
					m = newMovement()
					ts, _ := strconv.ParseInt(tx.TimeStamp, 10, 64)
					m.date = time.Unix(ts, 0).UTC()
					m.symbol, m.name, m.decimals = symbol, strings.TrimSpace(tx.TokenName), int32(decimals)
					tokens[mk] = m
				}
				value := parseBig(tx.Value)
				if own[strings.ToLower(tx.From)] {
					m.out.Add(m.out, value)
				}
				if own[strings.ToLower(tx.To)] {
					m.in.Add(m.in, value)
				}
			}
		}
		cs.Block = maxBlock

		nativeName := chain.NativeName
		for hash, m := range native {
			if n, ok := m.normalize(chainName+":"+hash+":native", chain.Native, &nativeName, 18, hash); ok {
				result.Transactions = append(result.Transactions, n)
			}
		}
		for key, m := range tokens {
			hash, contract, _ := strings.Cut(key, "|")
			name := m.name
			if n, ok := m.normalize(chainName+":"+hash+":"+contract, m.symbol, &name, m.decimals, hash); ok {
				result.Transactions = append(result.Transactions, n)
			}
			ts := cs.Tokens[contract]
			if ts == nil {
				ts = &tokenState{Symbol: m.symbol, Name: m.name, Decimals: m.decimals, Balance: "0"}
				cs.Tokens[contract] = ts
			}
			bal, _ := decimal.NewFromString(ts.Balance)
			delta := toDecimal(new(big.Int).Sub(m.in, m.out), m.decimals)
			ts.Balance = bal.Add(delta).String()
		}

		result.Balances = append(result.Balances, connector.Balance{
			AssetSymbol: chain.Native, AssetName: &nativeName, Quantity: toDecimal(nativeBalance, 18), AsOf: now,
		})
		for _, ts := range cs.Tokens {
			bal, _ := decimal.NewFromString(ts.Balance)
			if bal.IsPositive() {
				name := ts.Name
				result.Balances = append(result.Balances, connector.Balance{AssetSymbol: ts.Symbol, AssetName: &name, Quantity: bal, AsOf: now})
			}
		}
	}

	result.Balances = mergeBalances(result.Balances)
	sort.Slice(result.Transactions, func(i, j int) bool {
		if result.Transactions[i].Date.Equal(result.Transactions[j].Date) {
			return result.Transactions[i].ExternalID < result.Transactions[j].ExternalID
		}
		return result.Transactions[i].Date.Before(result.Transactions[j].Date)
	})
	cursor, err := json.Marshal(state)
	if err != nil {
		return connector.Result{}, connector.Permanent(connector.CodeInternal, "cursor")
	}
	result.Cursor = string(cursor)
	return result, nil
}

// mergeBalances sums the balances of the same symbol (e.g. ETH on several chains)
func mergeBalances(balances []connector.Balance) []connector.Balance {
	index := map[string]int{}
	var result []connector.Balance
	for _, b := range balances {
		if i, ok := index[b.AssetSymbol]; ok {
			result[i].Quantity = result[i].Quantity.Add(b.Quantity)
			continue
		}
		index[b.AssetSymbol] = len(result)
		result = append(result, b)
	}
	return result
}

// normalize converts the net movement of a transaction for an asset
func (m *movement) normalize(externalID, symbol string, name *string, decimals int32, hash string) (connector.NormalizedTx, bool) {
	net := new(big.Int).Sub(m.in, m.out)
	n := connector.NormalizedTx{
		ExternalID:  externalID,
		Date:        m.date,
		AssetSymbol: symbol,
		AssetName:   name,
		FeeCurrency: symbol,
		Notes:       &hash,
	}
	switch net.Sign() {
	case 1:
		n.Type = models.TransferIn
		n.Quantity = toDecimal(net, decimals)
		n.Fee = toDecimal(m.fee, 18)
	case -1:
		n.Type = models.TransferOut
		n.Quantity = toDecimal(new(big.Int).Neg(net), decimals)
		n.Fee = toDecimal(m.fee, 18)
	default:
		if m.fee.Sign() == 0 {
			return n, false
		}
		// contract call (token transfer, swap...) or self transfer: only the gas is spent
		n.Type = models.FEE
		n.Quantity = toDecimal(m.fee, 18)
	}
	return n, true
}
