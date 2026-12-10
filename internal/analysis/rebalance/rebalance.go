// Package rebalance proposes moves bringing a portfolio closer to its allocation targets (POST /analysis/rebalance).
//
// The proposal is a greedy heuristic producing signals with figures, never orders:
//  1. buy the underweight keys with the available cash (account cash + extra_cash);
//  2. when allow_sales, sell the overweight keys, cheapest tax first: inside a wrapper (PEA, PEA-PME, life
//     insurance, PER: no tax while the proceeds stay inside), then CTO lots in loss (harvesting), then CTO lots
//     with the smallest gain ratio;
//  3. buy again the underweight keys with the proceeds (in the account where they were raised).
//
// Buys only reinforce assets already held (the engine knows no other asset) and respect the eligibility rules:
// no non-EEA equities in a PEA / PEA-PME, no securities bought in savings / bank accounts.
// All amounts are in the base currency; weights are fractions of the total value (positions + cash + extra_cash).
package rebalance

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/analysis/simulate"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
)

// Dimensions of the targets
const (
	DimensionAssetType = "asset_type"
	DimensionCountry   = "country"
	DimensionCurrency  = "currency"
	DimensionAsset     = "asset"
)

// Actions and reasons
const (
	ActionBuy  = "buy"
	ActionSell = "sell"
	// ReasonUseCash: buy funded by the available cash / extra cash (first pass)
	ReasonUseCash = "analysis.rebalance.use_cash"
	// ReasonUnderweight: buy funded by the proceeds of the sales
	ReasonUnderweight = "analysis.rebalance.underweight"
	// ReasonEligibility: buy placed in another account because an account with cash cannot hold the asset (PEA)
	ReasonEligibility = "analysis.rebalance.eligibility"
	// ReasonCheapestWrapper: sale inside a wrapper (no tax while the money stays inside)
	ReasonCheapestWrapper = "analysis.rebalance.cheapest_wrapper"
	// ReasonTaxHarvest: CTO sale at a loss
	ReasonTaxHarvest = "analysis.rebalance.tax_harvest"
	// ReasonOverweight: taxed CTO sale
	ReasonOverweight = "analysis.rebalance.overweight"
)

// minAmount is the smallest move proposed
const minAmount = 1.0

// Tolerance is the drift band (fraction of the total value) within which a target is left alone, so that fees do
// not trigger dust trades
const Tolerance = 0.005

// Position is a holding of an account
type Position struct {
	AccountID uuid.UUID
	AssetID   uuid.UUID
	Symbol    string
	AssetType models.AssetType
	Country   string
	Currency  string
	Quantity  float64
	Price     float64 // unit market price
	CostBasis float64 // total cost basis of Quantity (PRU × Quantity)
}

// Value returns the market value of the position
func (p Position) Value() float64 { return p.Quantity * p.Price }

// Account is an account in scope with its cash
type Account struct {
	portfolio.Account
	Cash float64
}

// Target is an allocation target
type Target struct {
	Dimension string  `json:"dimension"`
	Key       string  `json:"key"`
	Target    float64 `json:"target"`
}

// Input of a rebalance
type Input struct {
	Accounts   []Account
	Positions  []Position
	Targets    []Target
	ExtraCash  float64
	AllowSales bool
	Fees       simulate.Fees
	Today      time.Time
}

// Move is a proposed trade (contract move)
type Move struct {
	AccountID   uuid.UUID `json:"account_id"`
	AssetID     uuid.UUID `json:"asset_id"`
	Symbol      string    `json:"symbol"`
	Action      string    `json:"action"`
	Quantity    float64   `json:"quantity"`
	Amount      float64   `json:"amount"`
	TaxEstimate float64   `json:"tax_estimate"`
	ReasonKey   string    `json:"reason_key"`
	// FeesEstimate is the fee estimate of the move (summed in Result.TotalFeesEstimate)
	FeesEstimate float64 `json:"-"`
}

// Drift is the actual weight of a target key
type Drift struct {
	Dimension string  `json:"dimension"`
	Key       string  `json:"key"`
	Actual    float64 `json:"actual"`
	Target    float64 `json:"target"`
}

// Result of a rebalance (contract response)
type Result struct {
	Moves             []Move  `json:"moves"`
	Before            []Drift `json:"before"`
	After             []Drift `json:"after"`
	TotalTaxEstimate  float64 `json:"total_tax_estimate"`
	TotalFeesEstimate float64 `json:"total_fees_estimate"`
}

// eeaCountries are the countries of the European Economic Area (PEA eligibility)
var eeaCountries = map[string]bool{
	"AT": true, "BE": true, "BG": true, "HR": true, "CY": true, "CZ": true, "DK": true, "EE": true, "FI": true,
	"FR": true, "DE": true, "GR": true, "HU": true, "IE": true, "IT": true, "LV": true, "LT": true, "LU": true,
	"MT": true, "NL": true, "PL": true, "PT": true, "RO": true, "SK": true, "SI": true, "ES": true, "SE": true,
	"IS": true, "LI": true, "NO": true,
}

// IsEEA indicates whether a country (ISO alpha-2) belongs to the European Economic Area
func IsEEA(country string) bool { return eeaCountries[strings.ToUpper(country)] }

// Eligible indicates whether an asset can be bought in an account: no securities in savings / bank accounts, and
// no non-EEA (or unknown country) equities in a PEA / PEA-PME
func Eligible(account models.AccountType, assetType models.AssetType, country string) bool {
	switch account {
	case models.AccountTypeSavings, models.AccountTypeBank:
		return false
	case models.AccountTypePEA, models.AccountTypePEAPME:
		if assetType == models.AssetStock || assetType == models.AssetETF || assetType == models.AssetFund {
			return IsEEA(country)
		}
		return assetType != models.AssetCrypto
	}
	return true
}

// KeyOf returns the key of a position for a dimension
func KeyOf(p Position, dimension string) string {
	switch dimension {
	case DimensionAssetType:
		return string(p.AssetType)
	case DimensionCountry:
		return strings.ToUpper(p.Country)
	case DimensionCurrency:
		return strings.ToUpper(p.Currency)
	case DimensionAsset:
		return p.AssetID.String()
	}
	return ""
}

func matches(p Position, t Target) bool {
	return strings.EqualFold(KeyOf(p, t.Dimension), t.Key)
}

// state is the running state of the proposal
type state struct {
	in        Input
	positions []Position // updated in place, bought positions appended
	accounts  map[uuid.UUID]*Account
	order     []uuid.UUID // account order (determinism)
	extra     float64
	moves     []Move
	buyReason string
}

// Rebalance proposes the moves
func Rebalance(in Input) Result {
	s := &state{in: in, accounts: map[uuid.UUID]*Account{}, extra: math.Max(0, in.ExtraCash)}
	for i := range in.Accounts {
		a := in.Accounts[i]
		s.accounts[a.ID] = &a
		s.order = append(s.order, a.ID)
	}
	for _, p := range in.Positions {
		if p.Quantity > 0 && p.Price > 0 {
			s.positions = append(s.positions, p)
		}
	}

	res := Result{Before: s.drifts(), Moves: []Move{}}
	s.buyReason = ReasonUseCash
	s.buyPass()
	if in.AllowSales {
		s.sellPass()
		s.buyReason = ReasonUnderweight
		s.buyPass()
	}
	res.After = s.drifts()
	res.Moves = append(res.Moves, s.moves...)
	for _, m := range s.moves {
		res.TotalTaxEstimate += m.TaxEstimate
		res.TotalFeesEstimate += m.FeesEstimate
	}
	res.TotalTaxEstimate, res.TotalFeesEstimate = round2(res.TotalTaxEstimate), round2(res.TotalFeesEstimate)
	return res
}

// total returns the total value: positions + usable and unusable cash + remaining extra cash
func (s *state) total() float64 {
	t := s.extra
	for _, p := range s.positions {
		t += p.Value()
	}
	for _, id := range s.order {
		t += s.accounts[id].Cash
	}
	return t
}

// threshold returns the smallest gap acted upon
func (s *state) threshold() float64 { return math.Max(minAmount, Tolerance*s.total()) }

func (s *state) valueOf(t Target) float64 {
	v := 0.0
	for _, p := range s.positions {
		if matches(p, t) {
			v += p.Value()
		}
	}
	return v
}

func (s *state) drifts() []Drift {
	total := s.total()
	out := make([]Drift, 0, len(s.in.Targets))
	for _, t := range s.in.Targets {
		d := Drift{Dimension: t.Dimension, Key: t.Key, Target: t.Target}
		if total > 0 {
			d.Actual = round6(s.valueOf(t) / total)
		}
		out = append(out, d)
	}
	return out
}

// gap returns target value − actual value (positive: underweight)
func (s *state) gap(t Target) float64 {
	return t.Target*s.total() - s.valueOf(t)
}

// targetsByGap returns the targets sorted by gap, largest first (underweight) or last
func (s *state) targetsByGap(underweightFirst bool) []Target {
	ts := append([]Target(nil), s.in.Targets...)
	gaps := map[int]float64{}
	for i, t := range ts {
		gaps[i] = s.gap(t)
	}
	idx := make([]int, len(ts))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		if underweightFirst {
			return gaps[idx[a]] > gaps[idx[b]]
		}
		return gaps[idx[a]] < gaps[idx[b]]
	})
	out := make([]Target, len(ts))
	for i, j := range idx {
		out[i] = ts[j]
	}
	return out
}

// overweightElsewhere indicates whether buying p would worsen another overweight target
func (s *state) overweightElsewhere(p Position, current Target) bool {
	for _, t := range s.in.Targets {
		if t == current || !matches(p, t) {
			continue
		}
		if s.gap(t) < 0 {
			return true
		}
	}
	return false
}

// buyPass buys the underweight targets with the available cash
func (s *state) buyPass() {
	for _, t := range s.targetsByGap(true) {
		need := s.gap(t)
		if need < s.threshold() {
			continue
		}
		// candidates: held assets matching the target, preferring those not overweight elsewhere, then the largest
		type cand struct {
			p     Position
			worse bool
		}
		var cands []cand
		seen := map[uuid.UUID]bool{}
		for _, p := range s.positions {
			if matches(p, t) && !seen[p.AssetID] {
				seen[p.AssetID] = true
				cands = append(cands, cand{p: p, worse: s.overweightElsewhere(p, t)})
			}
		}
		sort.SliceStable(cands, func(a, b int) bool {
			if cands[a].worse != cands[b].worse {
				return !cands[a].worse
			}
			return s.assetValue(cands[a].p.AssetID) > s.assetValue(cands[b].p.AssetID)
		})
		for _, c := range cands {
			if need < minAmount {
				break
			}
			need -= s.buy(c.p, need)
		}
	}
}

func (s *state) assetValue(id uuid.UUID) float64 {
	v := 0.0
	for _, p := range s.positions {
		if p.AssetID == id {
			v += p.Value()
		}
	}
	return v
}

// buy buys up to amount of an asset in the eligible accounts with cash (accounts holding it first), then with the
// extra cash; returns the amount bought
func (s *state) buy(asset Position, amount float64) float64 {
	bought := 0.0
	accounts := s.eligibleAccounts(asset)
	for _, id := range accounts {
		if amount-bought < minAmount {
			break
		}
		a := s.accounts[id]
		if a.Cash < minAmount {
			continue
		}
		spent := s.trade(a, asset, math.Min(amount-bought, s.affordable(a.Cash)), &a.Cash)
		bought += spent
	}
	if amount-bought >= minAmount && s.extra >= minAmount && len(accounts) > 0 {
		a := s.accounts[accounts[0]]
		bought += s.trade(a, asset, math.Min(amount-bought, s.affordable(s.extra)), &s.extra)
	}
	return bought
}

// affordable returns the largest amount whose amount + fees fits in cash
func (s *state) affordable(cash float64) float64 {
	amount := cash
	for i := 0; i < 5; i++ {
		amount = cash - s.in.Fees.Estimate(amount)
	}
	return math.Max(0, amount)
}

// trade records a buy of amount paid from cash
func (s *state) trade(a *Account, asset Position, amount float64, cash *float64) float64 {
	if amount < minAmount {
		return 0
	}
	fees := s.in.Fees.Estimate(amount)
	*cash -= amount + fees
	qty := amount / asset.Price
	found := false
	for i := range s.positions {
		p := &s.positions[i]
		if p.AccountID == a.ID && p.AssetID == asset.AssetID {
			p.Quantity += qty
			p.CostBasis += amount + fees
			found = true
			break
		}
	}
	if !found {
		np := asset
		np.AccountID, np.Quantity, np.CostBasis = a.ID, qty, amount+fees
		s.positions = append(s.positions, np)
	}
	reason := s.buyReason
	if s.blockedCash(asset) {
		reason = ReasonEligibility
	}
	s.moves = append(s.moves, Move{AccountID: a.ID, AssetID: asset.AssetID, Symbol: asset.Symbol, Action: ActionBuy,
		Quantity: round6(qty), Amount: round2(amount), ReasonKey: reason, FeesEstimate: fees})
	return amount
}

// blockedCash indicates whether an account holding cash cannot buy the asset (eligibility rule)
func (s *state) blockedCash(asset Position) bool {
	for _, id := range s.order {
		a := s.accounts[id]
		if a.Cash >= minAmount && !Eligible(a.Type, asset.AssetType, asset.Country) &&
			a.Type != models.AccountTypeSavings && a.Type != models.AccountTypeBank {
			return true
		}
	}
	return false
}

// eligibleAccounts returns the accounts where an asset can be bought: holding accounts first, then by cash
func (s *state) eligibleAccounts(asset Position) []uuid.UUID {
	holds := map[uuid.UUID]bool{}
	for _, p := range s.positions {
		if p.AssetID == asset.AssetID {
			holds[p.AccountID] = true
		}
	}
	var out []uuid.UUID
	for _, id := range s.order {
		a := s.accounts[id]
		if Eligible(a.Type, asset.AssetType, asset.Country) {
			out = append(out, id)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if holds[out[i]] != holds[out[j]] {
			return holds[out[i]]
		}
		return s.accounts[out[i]].Cash > s.accounts[out[j]].Cash
	})
	return out
}

// saleCost returns the tax rank of selling a position: wrappers (0), CTO losses (1), CTO gains (2) and the tax
// ratio within the rank (losses: deepest first)
func (s *state) saleCost(p Position) (rank int, ratio float64) {
	a := s.accounts[p.AccountID]
	pnlRatio := 0.0
	if p.Value() > 0 {
		pnlRatio = (p.Value() - p.CostBasis) / p.Value()
	}
	if a != nil && simulate.IsWrapper(a.Type) {
		return 0, pnlRatio
	}
	if pnlRatio <= 0 {
		return 1, pnlRatio
	}
	return 2, pnlRatio
}

// sellPass sells the overweight targets
func (s *state) sellPass() {
	for _, t := range s.targetsByGap(false) {
		excess := -s.gap(t)
		if excess < s.threshold() {
			continue
		}
		var idx []int
		for i, p := range s.positions {
			if matches(p, t) && p.Quantity > 0 && s.accounts[p.AccountID] != nil && !s.underweightElsewhere(p, t) {
				idx = append(idx, i)
			}
		}
		sort.SliceStable(idx, func(a, b int) bool {
			ra, xa := s.saleCost(s.positions[idx[a]])
			rb, xb := s.saleCost(s.positions[idx[b]])
			if ra != rb {
				return ra < rb
			}
			return xa < xb
		})
		for _, i := range idx {
			if excess < minAmount {
				break
			}
			excess -= s.sell(i, excess)
		}
	}
}

// underweightElsewhere indicates whether selling p would worsen another underweight target
func (s *state) underweightElsewhere(p Position, current Target) bool {
	for _, t := range s.in.Targets {
		if t != current && matches(p, t) && s.gap(t) >= minAmount {
			return true
		}
	}
	return false
}

// sell sells up to amount of position i; the proceeds net of fees and tax stay in the account cash
func (s *state) sell(i int, amount float64) float64 {
	p := &s.positions[i]
	a := s.accounts[p.AccountID]
	amount = math.Min(amount, p.Value())
	if amount < minAmount {
		return 0
	}
	qty := amount / p.Price
	if amount >= p.Value()-1e-9 {
		qty = p.Quantity
	}
	cost := simulate.CostOf(p.CostBasis, p.Quantity, qty)
	fees := s.in.Fees.Estimate(amount)
	tax, reason := 0.0, ReasonCheapestWrapper
	if !simulate.IsWrapper(a.Type) {
		gain := amount - fees - cost
		tax, reason = simulate.Taxes(a.Account, gain, s.in.Today).Total, ReasonOverweight
		if gain <= 0 {
			reason = ReasonTaxHarvest
		}
	}
	p.Quantity -= qty
	p.CostBasis -= cost
	a.Cash += amount - fees - tax
	s.moves = append(s.moves, Move{AccountID: a.ID, AssetID: p.AssetID, Symbol: p.Symbol, Action: ActionSell,
		Quantity: round6(qty), Amount: round2(amount), TaxEstimate: tax, ReasonKey: reason, FeesEstimate: fees})
	return amount
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }

// Targets is the allocation targets set (contract of GET/PUT /analysis/targets)
type Targets struct {
	Items []Target `json:"items"`
}
