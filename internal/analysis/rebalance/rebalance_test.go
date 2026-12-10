package rebalance

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/analysis/simulate"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	today   = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	noFees  = simulate.Fees{Rate: 0, Min: 1e-9}
	ctoID   = uuid.MustParse("00000000-0000-0000-0000-00000000000c")
	peaID   = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	savID   = uuid.MustParse("00000000-0000-0000-0000-000000000005")
	stockFR = uuid.MustParse("00000000-0000-0000-0000-0000000000f1")
	stockUS = uuid.MustParse("00000000-0000-0000-0000-0000000000f2")
	bondID  = uuid.MustParse("00000000-0000-0000-0000-0000000000b1")
)

func acc(id uuid.UUID, t models.AccountType, cash float64) Account {
	o := today.AddDate(-2, 0, 0)
	return Account{Account: portfolio.Account{ID: id, Type: t, OpenedAt: &o}, Cash: cash}
}

func pos(account, asset uuid.UUID, typ models.AssetType, country string, qty, price, cost float64) Position {
	return Position{AccountID: account, AssetID: asset, Symbol: asset.String()[32:], AssetType: typ, Country: country,
		Currency: "EUR", Quantity: qty, Price: price, CostBasis: cost}
}

func sumMoves(moves []Move, action string) float64 {
	t := 0.0
	for _, m := range moves {
		if m.Action == action {
			t += m.Amount
		}
	}
	return t
}

func TestEligible(t *testing.T) {
	tests := []struct {
		account models.AccountType
		asset   models.AssetType
		country string
		want    bool
	}{
		{models.AccountTypePEA, models.AssetStock, "FR", true},
		{models.AccountTypePEA, models.AssetStock, "no", true},
		{models.AccountTypePEA, models.AssetStock, "US", false},
		{models.AccountTypePEAPME, models.AssetETF, "", false},
		{models.AccountTypePEA, models.AssetCrypto, "", false},
		{models.AccountTypeCTO, models.AssetStock, "US", true},
		{models.AccountTypeSavings, models.AssetStock, "FR", false},
		{models.AccountTypeBank, models.AssetBond, "FR", false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, Eligible(tt.account, tt.asset, tt.country), "%s %s %s", tt.account, tt.asset, tt.country)
	}
}

func TestKeyOf(t *testing.T) {
	p := Position{AssetID: stockFR, AssetType: models.AssetStock, Country: "fr", Currency: "eur"}
	assert.Equal(t, "stock", KeyOf(p, DimensionAssetType))
	assert.Equal(t, "FR", KeyOf(p, DimensionCountry))
	assert.Equal(t, "EUR", KeyOf(p, DimensionCurrency))
	assert.Equal(t, stockFR.String(), KeyOf(p, DimensionAsset))
	assert.Equal(t, "", KeyOf(p, "nope"))
}

func TestRebalance(t *testing.T) {
	tests := []struct {
		name  string
		in    Input
		check func(t *testing.T, r Result)
	}{
		{
			name: "cash first, no sale needed",
			in: Input{
				Accounts:   []Account{acc(ctoID, models.AccountTypeCTO, 2000)},
				Positions:  []Position{pos(ctoID, stockFR, models.AssetStock, "FR", 10, 600, 5000), pos(ctoID, bondID, models.AssetBond, "FR", 20, 100, 2000)},
				Targets:    []Target{{DimensionAssetType, "stock", 0.6}, {DimensionAssetType, "bond", 0.4}},
				AllowSales: true,
				Fees:       noFees,
			},
			check: func(t *testing.T, r Result) {
				// total 10000: stock 0.6 ok, bond 0.2 → +2000 from cash
				require.Len(t, r.Moves, 1)
				assert.Equal(t, ActionBuy, r.Moves[0].Action)
				assert.Equal(t, bondID, r.Moves[0].AssetID)
				assert.InDelta(t, 2000, r.Moves[0].Amount, 0.01)
				assert.Equal(t, ReasonUseCash, r.Moves[0].ReasonKey)
				assert.InDelta(t, 0.2, r.Before[1].Actual, 1e-6)
				assert.InDelta(t, 0.4, r.After[1].Actual, 1e-6)
				assert.Zero(t, r.TotalTaxEstimate)
			},
		},
		{
			name: "no sales when not allowed",
			in: Input{
				Accounts:  []Account{acc(ctoID, models.AccountTypeCTO, 0)},
				Positions: []Position{pos(ctoID, stockFR, models.AssetStock, "FR", 10, 800, 5000), pos(ctoID, bondID, models.AssetBond, "FR", 20, 100, 2000)},
				Targets:   []Target{{DimensionAssetType, "stock", 0.5}, {DimensionAssetType, "bond", 0.5}},
			},
			check: func(t *testing.T, r Result) {
				assert.Empty(t, r.Moves)
				assert.Equal(t, r.Before, r.After)
			},
		},
		{
			name: "extra cash is used",
			in: Input{
				Accounts:  []Account{acc(ctoID, models.AccountTypeCTO, 0)},
				Positions: []Position{pos(ctoID, stockFR, models.AssetStock, "FR", 10, 100, 1000), pos(ctoID, bondID, models.AssetBond, "FR", 10, 100, 1000)},
				Targets:   []Target{{DimensionAssetType, "bond", 0.75}},
				ExtraCash: 2000,
				Fees:      noFees,
			},
			check: func(t *testing.T, r Result) {
				assert.InDelta(t, 2000, sumMoves(r.Moves, ActionBuy), 0.01)
				assert.InDelta(t, 0.75, r.After[0].Actual, 1e-6)
			},
		},
		{
			name: "sales: wrapper before CTO, proceeds reinvested in the same account",
			in: Input{
				Accounts: []Account{acc(ctoID, models.AccountTypeCTO, 0), acc(peaID, models.AccountTypePEA, 0)},
				Positions: []Position{
					pos(ctoID, stockFR, models.AssetStock, "FR", 10, 400, 1000), // big CTO gain
					pos(peaID, stockFR, models.AssetStock, "FR", 10, 400, 1000), // same gain inside the PEA
					pos(peaID, bondID, models.AssetBond, "FR", 10, 200, 2000),
				},
				Targets:    []Target{{DimensionAssetType, "stock", 0.5}, {DimensionAssetType, "bond", 0.5}},
				AllowSales: true,
				Fees:       noFees,
			},
			check: func(t *testing.T, r Result) {
				// total 10000, stock 8000 → sell 3000 in the PEA (tax free), buy 3000 bond in the PEA
				require.Len(t, r.Moves, 2)
				assert.Equal(t, ActionSell, r.Moves[0].Action)
				assert.Equal(t, peaID, r.Moves[0].AccountID)
				assert.InDelta(t, 3000, r.Moves[0].Amount, 0.01)
				assert.Zero(t, r.Moves[0].TaxEstimate)
				assert.Equal(t, ReasonCheapestWrapper, r.Moves[0].ReasonKey)
				assert.Equal(t, ReasonUnderweight, r.Moves[1].ReasonKey)
				assert.Equal(t, ActionBuy, r.Moves[1].Action)
				assert.Equal(t, peaID, r.Moves[1].AccountID)
				assert.Equal(t, bondID, r.Moves[1].AssetID)
				assert.InDelta(t, 0.5, r.After[0].Actual, 1e-3)
				assert.Zero(t, r.TotalTaxEstimate)
			},
		},
		{
			name: "sales in CTO: losses first, then taxed gains",
			in: Input{
				Accounts: []Account{acc(ctoID, models.AccountTypeCTO, 0)},
				Positions: []Position{
					pos(ctoID, stockFR, models.AssetStock, "FR", 10, 300, 1000), // gain 2000
					pos(ctoID, stockUS, models.AssetStock, "US", 10, 300, 4000), // loss 1000
					pos(ctoID, bondID, models.AssetBond, "FR", 10, 400, 4000),
				},
				Targets:    []Target{{DimensionAssetType, "stock", 0.3}},
				AllowSales: true,
				Fees:       noFees,
			},
			check: func(t *testing.T, r Result) {
				// total 10000, stock 6000 → sell 3000: whole US position (loss, no tax), nothing else
				sells := []Move{}
				for _, m := range r.Moves {
					if m.Action == ActionSell {
						sells = append(sells, m)
					}
				}
				require.Len(t, sells, 1)
				assert.Equal(t, stockUS, sells[0].AssetID)
				assert.InDelta(t, 3000, sells[0].Amount, 0.01)
				assert.Zero(t, sells[0].TaxEstimate)
				assert.Equal(t, ReasonTaxHarvest, sells[0].ReasonKey)
			},
		},
		{
			name: "CTO gain taxed with PFU",
			in: Input{
				Accounts:   []Account{acc(ctoID, models.AccountTypeCTO, 0)},
				Positions:  []Position{pos(ctoID, stockFR, models.AssetStock, "FR", 10, 200, 1000), pos(ctoID, bondID, models.AssetBond, "FR", 10, 200, 2000)},
				Targets:    []Target{{DimensionAsset, stockFR.String(), 0.25}},
				AllowSales: true,
				Fees:       noFees,
			},
			check: func(t *testing.T, r Result) {
				// total 4000, stock 2000 → sell 1000 (cost 500, gain 500, tax 150)
				require.Len(t, r.Moves, 1)
				assert.InDelta(t, 1000, r.Moves[0].Amount, 0.01)
				assert.InDelta(t, 5, r.Moves[0].Quantity, 1e-6)
				assert.InDelta(t, 150, r.Moves[0].TaxEstimate, 0.01)
				assert.Equal(t, ReasonOverweight, r.Moves[0].ReasonKey)
				assert.InDelta(t, 150, r.TotalTaxEstimate, 0.01)
			},
		},
		{
			name: "eligibility: no US stock bought in the PEA",
			in: Input{
				Accounts:  []Account{acc(peaID, models.AccountTypePEA, 5000), acc(ctoID, models.AccountTypeCTO, 1000)},
				Positions: []Position{pos(ctoID, stockUS, models.AssetStock, "US", 10, 100, 1000)},
				Targets:   []Target{{DimensionCountry, "US", 1}},
			},
			check: func(t *testing.T, r Result) {
				for _, m := range r.Moves {
					assert.Equal(t, ctoID, m.AccountID)
					assert.Equal(t, ReasonEligibility, m.ReasonKey)
				}
				assert.InDelta(t, 999, sumMoves(r.Moves, ActionBuy), 0.01, "1000 cash minus 1 € fee")
				assert.InDelta(t, 1, r.TotalFeesEstimate, 1e-9)
			},
		},
		{
			name: "savings cash is not invested but counts in the total",
			in: Input{
				Accounts:  []Account{acc(savID, models.AccountTypeSavings, 1000), acc(ctoID, models.AccountTypeCTO, 0)},
				Positions: []Position{pos(ctoID, stockFR, models.AssetStock, "FR", 10, 100, 1000)},
				Targets:   []Target{{DimensionAssetType, "stock", 1}},
			},
			check: func(t *testing.T, r Result) {
				assert.Empty(t, r.Moves)
				assert.InDelta(t, 0.5, r.Before[0].Actual, 1e-9)
			},
		},
		{
			name: "empty portfolio",
			in:   Input{Targets: []Target{{DimensionCurrency, "EUR", 1}}},
			check: func(t *testing.T, r Result) {
				assert.Empty(t, r.Moves)
				assert.Equal(t, []Drift{{DimensionCurrency, "EUR", 0, 1}}, r.Before)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.Today = today
			tt.check(t, Rebalance(tt.in))
		})
	}
}
