package portfolio

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	day0  = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	accA  = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	accB  = uuid.MustParse("00000000-0000-0000-0000-00000000000b")
	stock = uuid.MustParse("00000000-0000-0000-0000-000000000001")
	btc   = uuid.MustParse("00000000-0000-0000-0000-000000000002")
	eth   = uuid.MustParse("00000000-0000-0000-0000-000000000003")
	usdSt = uuid.MustParse("00000000-0000-0000-0000-000000000004")
	eur   = uuid.MustParse("00000000-0000-0000-0000-000000000005")
)

func d(n int) time.Time { return day0.AddDate(0, 0, n) }

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func assertDec(t *testing.T, expected string, actual decimal.Decimal, msg ...interface{}) {
	t.Helper()
	assert.True(t, dec(expected).Equal(actual.Round(10)), "expected %s, got %s %v", expected, actual.String(), msg)
}

var testAssets = []Asset{
	{ID: stock, Symbol: "CW8", Type: models.AssetETF, QuoteCurrency: "EUR"},
	{ID: btc, Symbol: "BTC", Type: models.AssetCrypto, QuoteCurrency: "EUR"},
	{ID: eth, Symbol: "ETH", Type: models.AssetCrypto, QuoteCurrency: "EUR"},
	{ID: usdSt, Symbol: "AAPL", Type: models.AssetStock, QuoteCurrency: "USD"},
	{ID: eur, Symbol: "EUR", Type: models.AssetCash},
}

func tx(n int, account, asset uuid.UUID, typ models.TransactionType, qty, price, fee string) Tx {
	return Tx{ID: uuid.New(), AccountID: account, AssetID: asset, Date: d(n).Add(10 * time.Hour), Type: typ,
		Quantity: dec(qty), Price: dec(price), Fee: dec(fee), Currency: "EUR", FeeCurrency: "EUR"}
}

func run(accounts []Account, market Market, txs []Tx, from, to time.Time) Result {
	if market == nil {
		market = NewMarketData()
	}
	return Run(Config{Base: "EUR", Accounts: accounts, Assets: testAssets, Market: market}, txs, from, to)
}

// lastPosition returns the last snapshot of a position
func lastPosition(t *testing.T, r Result, account, asset uuid.UUID) PositionSnapshot {
	t.Helper()
	for i := len(r.Positions) - 1; i >= 0; i-- {
		if r.Positions[i].AccountID == account && r.Positions[i].AssetID == asset {
			return r.Positions[i]
		}
	}
	t.Fatalf("no snapshot for %s/%s", account, asset)
	return PositionSnapshot{}
}

func accountOn(t *testing.T, r Result, account uuid.UUID, day time.Time) AccountSnapshot {
	t.Helper()
	for _, s := range r.Accounts {
		if s.AccountID == account && s.Date.Equal(day) {
			return s
		}
	}
	t.Fatalf("no account snapshot for %s on %s", account, day)
	return AccountSnapshot{}
}

func TestRun_WeightedAverageCost(t *testing.T) {
	// buy 10 for 1000 + fee 10: cost 1010, PRU 101
	// buy 10 for 1200:          cost 2210, qty 20, PRU 110.5
	// sell 5 for 600 − fee 5:   realized = 600 − 5 − 5 × 110.5 = 42.5; qty 15, cost 1657.5, PRU still 110.5
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "10", "1000", "10"),
		tx(1, accA, stock, models.BUY, "10", "1200", "0"),
		tx(2, accA, stock, models.SELL, "5", "600", "5"),
	}
	r := run(nil, nil, txs, d(0), d(2))
	p := lastPosition(t, r, accA, stock)
	assertDec(t, "15", p.Quantity)
	assertDec(t, "1657.5", p.CostBasis)
	assertDec(t, "110.5", p.AverageCost)
	assertDec(t, "110.5", p.AverageCostBase)
	assertDec(t, "42.5", p.RealizedBase)
	assertDec(t, "15", p.FeesBase)
	require.Len(t, r.Disposals, 1)
	assertDec(t, "42.5", r.Disposals[0].Realized)
	assertDec(t, "552.5", r.Disposals[0].CostBasis)
	assertDec(t, "110.5", r.Disposals[0].AverageCost)
	// no close: valued at the last transaction unit price (600 / 5 = 120)
	assert.False(t, p.Priced)
	assertDec(t, "1800", p.MarketValueBase)
	assertDec(t, "142.5", p.UnrealizedBase)
	// one snapshot per day
	assert.Len(t, r.Accounts, 3)
	assertDec(t, "42.5", accountOn(t, r, accA, d(2)).RealizedPnl)
}

func TestRun_SellAllThenRebuy(t *testing.T) {
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "2", "200", "0"),
		tx(1, accA, stock, models.SELL, "2", "300", "0"),
		tx(2, accA, stock, models.BUY, "1", "80", "0"),
	}
	r := run(nil, nil, txs, d(0), d(2))
	p := lastPosition(t, r, accA, stock)
	assertDec(t, "1", p.Quantity)
	assertDec(t, "80", p.AverageCost, "a new PRU after a full sale")
	assertDec(t, "100", p.RealizedBase)
	// the day of the full sale has a zero quantity snapshot (realized visible)
	var sold *PositionSnapshot
	for i := range r.Positions {
		if r.Positions[i].Date.Equal(d(1)) {
			sold = &r.Positions[i]
		}
	}
	require.NotNil(t, sold)
	assert.True(t, sold.Quantity.IsZero())
	assert.True(t, sold.CostBasis.IsZero())
}

func TestRun_Oversold(t *testing.T) {
	// hold 1 (cost 100), sell 2 for 300 − fee 10: only 1 is sold, proceeds and fee prorated (150, 5)
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "1", "100", "0"),
		tx(1, accA, stock, models.SELL, "2", "300", "10"),
	}
	r := run(nil, nil, txs, d(0), d(1))
	require.Len(t, r.Disposals, 1)
	assertDec(t, "1", r.Disposals[0].Quantity)
	assertDec(t, "150", r.Disposals[0].Proceeds)
	assertDec(t, "5", r.Disposals[0].Fees)
	assertDec(t, "45", r.Disposals[0].Realized)
	require.Len(t, r.Warnings, 1)
	assert.Equal(t, WarnOversold, r.Warnings[0].Code)
}

func TestRun_PartialSellsKeepPRU(t *testing.T) {
	// buy 3 for 100: PRU 33.333…; three sales of 1 for 40 each; the last one relieves the exact remaining cost
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "3", "100", "0"),
		tx(1, accA, stock, models.SELL, "1", "40", "0"),
		tx(2, accA, stock, models.SELL, "1", "40", "0"),
		tx(3, accA, stock, models.SELL, "1", "40", "0"),
	}
	r := run(nil, nil, txs, d(0), d(3))
	total := decimal.Zero
	for _, ds := range r.Disposals {
		total = total.Add(ds.Realized)
	}
	assertDec(t, "20", total, "120 − 100 without rounding residue")
	p := lastPosition(t, r, accA, stock)
	assert.True(t, p.CostBasis.IsZero())
	assert.True(t, p.CostBasisBase.IsZero())
}

func TestRun_Split(t *testing.T) {
	// buy 10 for 1000, split 2:1 recorded as 10 shares received: qty 20, cost 1000, PRU 50
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "10", "1000", "0"),
		tx(1, accA, stock, models.SPLIT, "10", "0", "0"),
	}
	r := run(nil, nil, txs, d(0), d(1))
	p := lastPosition(t, r, accA, stock)
	assertDec(t, "20", p.Quantity)
	assertDec(t, "1000", p.CostBasis)
	assertDec(t, "50", p.AverageCost)
	assertDec(t, "50", p.Price, "the last unit price is divided by the ratio")
}

func TestRun_ReverseSplit(t *testing.T) {
	// buy 100 for 1000, reverse split 1:10 recorded as 90 shares removed: qty 10, cost 1000, PRU 100
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "100", "1000", "0"),
		tx(1, accA, stock, models.SPLIT, "-90", "0", "0"),
	}
	r := run(nil, nil, txs, d(0), d(1))
	p := lastPosition(t, r, accA, stock)
	assertDec(t, "10", p.Quantity)
	assertDec(t, "1000", p.CostBasis)
	assertDec(t, "100", p.AverageCost)
	assertDec(t, "100", p.Price, "the last unit price is multiplied by the ratio")
	assert.Empty(t, r.Warnings)
}

func TestRun_ReverseSplitExceedsPosition(t *testing.T) {
	// removing more shares than held is ignored and reported: the position never goes negative
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "10", "1000", "0"),
		tx(1, accA, stock, models.SPLIT, "-15", "0", "0"),
	}
	r := run(nil, nil, txs, d(0), d(1))
	p := lastPosition(t, r, accA, stock)
	assertDec(t, "10", p.Quantity)
	assertDec(t, "1000", p.CostBasis)
	require.NotEmpty(t, r.Warnings)
	assert.Equal(t, WarnSplitExceeds, r.Warnings[0].Code)
}

func TestRun_MatchedTransferMovesCostBasis(t *testing.T) {
	m := NewMarketData()
	m.AddClose(btc, d(0), dec("30000"), "EUR")
	m.AddClose(btc, d(2), dec("40000"), "EUR")
	txs := []Tx{
		tx(0, accA, btc, models.BUY, "1", "30000", "0"),
		tx(1, accA, btc, models.TransferOut, "1", "0", "0"),
		tx(2, accB, btc, models.TransferIn, "0.99", "0", "0"), // 1 % network fee
	}
	r := run([]Account{{ID: accA, Type: models.AccountTypeExchange}, {ID: accB, Type: models.AccountTypeWallet}}, m, txs, d(0), d(2))
	b := lastPosition(t, r, accB, btc)
	assertDec(t, "0.99", b.Quantity)
	assertDec(t, "30000", b.CostBasisBase, "the cost basis follows the units")
	assertDec(t, "39600", b.MarketValueBase)
	a := lastPosition(t, r, accA, btc)
	assert.True(t, a.Quantity.IsZero())
	assert.True(t, a.RealizedBase.IsZero(), "a transfer realizes nothing")
	assert.Empty(t, r.Disposals)
	// flows: buy +30000 (no cash tracking), out −30000 (value on day 1), in +39600
	assertDec(t, "-30000", accountOn(t, r, accA, d(1)).NetExternalFlow)
	assertDec(t, "39600", accountOn(t, r, accB, d(2)).NetExternalFlow)
}

func TestRun_TransferReceivedBeforeSent(t *testing.T) {
	txs := []Tx{
		tx(0, accA, btc, models.BUY, "2", "20000", "0"),
		tx(1, accB, btc, models.TransferIn, "1", "0", "0"),
		tx(2, accA, btc, models.TransferOut, "1", "0", "0"),
	}
	r := run(nil, nil, txs, d(0), d(2))
	assertDec(t, "10000", lastPosition(t, r, accB, btc).CostBasisBase)
	assertDec(t, "10000", lastPosition(t, r, accA, btc).CostBasisBase)
}

func TestRun_UnmatchedTransferIn(t *testing.T) {
	m := NewMarketData()
	m.AddClose(eth, d(0), dec("2000"), "EUR")
	priced := tx(0, accA, btc, models.TransferIn, "1", "25000", "0")
	market := tx(0, accA, eth, models.TransferIn, "2", "0", "0")
	r := run(nil, m, []Tx{priced, market}, d(0), d(0))
	assertDec(t, "25000", lastPosition(t, r, accA, btc).CostBasisBase, "declared price")
	assertDec(t, "4000", lastPosition(t, r, accA, eth).CostBasisBase, "market value")
	require.Len(t, r.Acquisitions, 1, "only the declared price is an acquisition")
}

func TestMatchTransfers(t *testing.T) {
	out := tx(0, accA, btc, models.TransferOut, "1", "0", "0")
	far := tx(5, accB, btc, models.TransferIn, "1", "0", "0")
	tooMuch := tx(1, accB, btc, models.TransferIn, "1.1", "0", "0")
	tooLittle := tx(1, accB, btc, models.TransferIn, "0.9", "0", "0")
	sameAccount := tx(1, accA, btc, models.TransferIn, "1", "0", "0")
	otherAsset := tx(1, accB, eth, models.TransferIn, "1", "0", "0")
	good := tx(2, accB, btc, models.TransferIn, "0.995", "0", "0")
	better := tx(3, accB, btc, models.TransferIn, "1", "0", "0")
	pairs := MatchTransfers([]Tx{out, far, tooMuch, tooLittle, sameAccount, otherAsset, good, better})
	assert.Equal(t, better.ID, pairs[out.ID], "closest quantity wins")
	assert.Equal(t, out.ID, pairs[better.ID])
	assert.Len(t, pairs, 2)
}

func TestRun_MultiCurrency(t *testing.T) {
	// base EUR; buy 10 AAPL for 1000 USD at 0.9 → cost 900 EUR (1000 USD)
	// day 1: close 110 USD at 0.8 → value 880 EUR, unrealized −20
	// day 2: sell 10 for 1200 USD at 0.85 → proceeds 1020 EUR, realized 120 EUR (historical cost)
	m := NewMarketData()
	m.AddRate("USD", "EUR", d(0), dec("0.9"))
	m.AddRate("USD", "EUR", d(1), dec("0.8"))
	m.AddRate("USD", "EUR", d(2), dec("0.85"))
	m.AddClose(usdSt, d(1), dec("110"), "USD")
	buy := tx(0, accA, usdSt, models.BUY, "10", "1000", "0")
	buy.Currency, buy.FeeCurrency = "USD", "USD"
	sell := tx(2, accA, usdSt, models.SELL, "10", "1200", "0")
	sell.Currency, sell.FeeCurrency = "USD", "USD"
	r := run(nil, m, []Tx{buy, sell}, d(0), d(2))
	var day1 PositionSnapshot
	for _, p := range r.Positions {
		if p.Date.Equal(d(1)) {
			day1 = p
		}
	}
	assert.Equal(t, "USD", day1.Currency)
	assertDec(t, "1000", day1.CostBasis)
	assertDec(t, "900", day1.CostBasisBase)
	assertDec(t, "1100", day1.MarketValue)
	assertDec(t, "880", day1.MarketValueBase)
	assertDec(t, "-20", day1.UnrealizedBase)
	require.Len(t, r.Disposals, 1)
	assertDec(t, "1020", r.Disposals[0].Proceeds)
	assertDec(t, "120", r.Disposals[0].Realized)
	// external flows without cash tracking: +900 then −1020
	assertDec(t, "900", accountOn(t, r, accA, d(0)).NetExternalFlow)
	assertDec(t, "-1020", accountOn(t, r, accA, d(2)).NetExternalFlow)
}

func TestRun_MissingRateWarns(t *testing.T) {
	buy := tx(0, accA, usdSt, models.BUY, "1", "100", "0")
	buy.Currency, buy.FeeCurrency = "USD", "USD"
	r := run(nil, nil, []Tx{buy}, d(0), d(0))
	require.NotEmpty(t, r.Warnings)
	assert.Equal(t, WarnRateMissing, r.Warnings[0].Code)
	assert.True(t, lastPosition(t, r, accA, usdSt).CostBasisBase.IsZero())
}

func TestRun_CashTracking(t *testing.T) {
	m := NewMarketData()
	m.AddClose(stock, d(0), dec("100"), "EUR")
	m.AddClose(stock, d(1), dec("110"), "EUR")
	acc := []Account{{ID: accA, Type: models.AccountTypePEA, TrackCash: true}}
	txs := []Tx{
		tx(0, accA, eur, models.DEPOSIT, "0", "1000", "0"),
		tx(0, accA, stock, models.BUY, "5", "500", "2"),
		tx(1, accA, stock, models.DIVIDEND, "0", "10", "0"),
		tx(1, accA, eur, models.FEE, "0", "3", "0"),
		tx(1, accA, eur, models.WITHDRAWAL, "0", "100", "0"),
	}
	r := run(acc, m, txs, d(0), d(1))
	s0 := accountOn(t, r, accA, d(0))
	assertDec(t, "498", s0.Cash)
	assertDec(t, "998", s0.MarketValue, "498 cash + 5 × 100")
	assertDec(t, "1000", s0.NetExternalFlow, "only the deposit is an external flow")
	assertDec(t, "2", s0.Fees)
	s1 := accountOn(t, r, accA, d(1))
	assertDec(t, "405", s1.Cash, "498 + 10 − 3 − 100")
	assertDec(t, "955", s1.MarketValue)
	assertDec(t, "-100", s1.NetExternalFlow)
	assertDec(t, "10", s1.Dividends)
	assertDec(t, "10", s1.Income)
	assertDec(t, "3", s1.Fees)
	assertDec(t, "405", s1.CashByCurrency["EUR"])
	assertDec(t, "1000", r.Flows[accA].Inflows)
	assertDec(t, "100", r.Flows[accA].Outflows)
}

func TestRun_CashTrackingImplicitDeposit(t *testing.T) {
	m := NewMarketData()
	m.AddClose(stock, d(0), dec("100"), "EUR")
	m.AddClose(stock, d(1), dec("120"), "EUR")
	acc := []Account{{ID: accA, Type: models.AccountTypePEA, TrackCash: true}}
	txs := []Tx{
		tx(0, accA, eur, models.DEPOSIT, "0", "200", "0"),
		tx(0, accA, stock, models.BUY, "5", "500", "2"),
	}
	r := run(acc, m, txs, d(0), d(1))
	s0 := accountOn(t, r, accA, d(0))
	assertDec(t, "0", s0.Cash, "the missing deposits never make the cash negative")
	assertDec(t, "502", s0.NetExternalFlow, "the deposit + the 302 shortfall paid from outside")
	assertDec(t, "500", s0.MarketValue)
	assertDec(t, "600", accountOn(t, r, accA, d(1)).MarketValue)
}

func TestRun_NoCashTrackingFlows(t *testing.T) {
	txs := []Tx{
		tx(0, accA, eur, models.DEPOSIT, "0", "5000", "0"), // ignored
		tx(0, accA, stock, models.BUY, "5", "500", "2"),
		tx(1, accA, stock, models.DIVIDEND, "0", "10", "1"),
		tx(1, accA, eur, models.FEE, "0", "3", "0"),
		tx(2, accA, stock, models.SELL, "1", "120", "1"),
	}
	r := run([]Account{{ID: accA, Type: models.AccountTypeCTO}}, nil, txs, d(0), d(2))
	assertDec(t, "502", accountOn(t, r, accA, d(0)).NetExternalFlow, "the buy, fee included")
	assertDec(t, "-6", accountOn(t, r, accA, d(1)).NetExternalFlow, "dividend net of fee paid out (−9), fee paid in (+3)")
	assertDec(t, "-119", accountOn(t, r, accA, d(2)).NetExternalFlow)
	assert.True(t, accountOn(t, r, accA, d(2)).Cash.IsZero())
}

func TestRun_SavingsAccountTracksCash(t *testing.T) {
	txs := []Tx{
		tx(0, accA, eur, models.DEPOSIT, "0", "1000", "0"),
		tx(1, accA, eur, models.INTEREST, "0", "30", "0"),
	}
	r := run([]Account{{ID: accA, Type: models.AccountTypeSavings}}, nil, txs, d(0), d(1))
	assertDec(t, "1030", accountOn(t, r, accA, d(1)).MarketValue)
	assertDec(t, "30", accountOn(t, r, accA, d(1)).Interest)
	assert.Empty(t, r.Positions, "no position for the cash asset")
}

func TestRun_StakingRewardAtMarketValue(t *testing.T) {
	m := NewMarketData()
	m.AddClose(eth, d(0), dec("2"), "EUR")
	txs := []Tx{
		tx(0, accA, eth, models.BUY, "10", "20", "0"),
		tx(0, accA, eth, models.StakingReward, "10", "0", "0"),
	}
	r := run(nil, m, txs, d(0), d(0))
	p := lastPosition(t, r, accA, eth)
	assertDec(t, "20", p.Quantity)
	assertDec(t, "40", p.CostBasisBase)
	assertDec(t, "20", p.IncomeBase)
	s := accountOn(t, r, accA, d(0))
	assertDec(t, "20", s.Staking)
	assertDec(t, "20", s.NetExternalFlow, "the reward is not an external flow")
}

func TestRun_FeePaidInUnits(t *testing.T) {
	txs := []Tx{
		tx(0, accA, btc, models.BUY, "1", "1000", "0"),
		tx(1, accA, btc, models.FEE, "0.1", "0", "0"),
	}
	r := run(nil, nil, txs, d(0), d(1))
	p := lastPosition(t, r, accA, btc)
	assertDec(t, "0.9", p.Quantity)
	assertDec(t, "900", p.CostBasisBase)
	assertDec(t, "100", p.FeesBase)
}

func TestRun_CryptoPortfolioValueAtDisposal(t *testing.T) {
	m := NewMarketData()
	m.AddClose(btc, d(1), dec("20000"), "EUR")
	m.AddClose(eth, d(1), dec("1500"), "EUR")
	txs := []Tx{
		tx(0, accA, btc, models.BUY, "1", "10000", "0"),
		tx(0, accB, eth, models.BUY, "2", "2000", "0"),
		tx(1, accA, btc, models.SELL, "0.5", "10000", "0"),
	}
	r := run(nil, m, txs, d(0), d(1))
	require.Len(t, r.Disposals, 1)
	assertDec(t, "23000", r.Disposals[0].CryptoPortfolioValue, "1 × 20000 + 2 × 1500, every account, before the sale")
}

func TestRun_SnapshotsFromDateOnly(t *testing.T) {
	txs := []Tx{
		tx(0, accA, stock, models.BUY, "1", "100", "0"),
		tx(5, accA, stock, models.BUY, "1", "200", "0"),
	}
	r := run(nil, nil, txs, d(4), d(6))
	assert.Len(t, r.Accounts, 3)
	assert.True(t, r.Accounts[0].Date.Equal(d(4)))
	assertDec(t, "150", lastPosition(t, r, accA, stock).AverageCost, "history before from is replayed")
	// transactions after to are ignored
	r = run(nil, nil, txs, d(0), d(2))
	assertDec(t, "1", lastPosition(t, r, accA, stock).Quantity)
	// no transaction
	assert.Empty(t, run(nil, nil, nil, d(0), d(2)).Accounts)
}

func TestRun_SameInstantInflowsFirst(t *testing.T) {
	sell := tx(0, accA, stock, models.SELL, "1", "120", "0")
	buy := tx(0, accA, stock, models.BUY, "1", "100", "0")
	r := run(nil, nil, []Tx{sell, buy}, d(0), d(0))
	assert.Empty(t, r.Warnings)
	assertDec(t, "20", r.Disposals[0].Realized)
}

func TestRun_CryptoQuoteCurrencyThroughSymbol(t *testing.T) {
	// BTC bought for 30000 USDT, USDT priced 0.9 EUR
	usdt := uuid.New()
	m := NewMarketData()
	m.AddClose(usdt, d(0), dec("0.9"), "EUR")
	m.MapSymbol("USDT", usdt)
	buy := tx(0, accA, btc, models.BUY, "1", "30000", "0")
	buy.Currency, buy.FeeCurrency = "USDT", "USDT"
	r := run(nil, m, []Tx{buy}, d(0), d(0))
	assertDec(t, "27000", lastPosition(t, r, accA, btc).CostBasisBase)
}

func TestRun_DepositOfCryptoIsTransfer(t *testing.T) {
	m := NewMarketData()
	m.AddClose(btc, d(0), dec("100"), "EUR")
	dep := tx(0, accA, btc, models.DEPOSIT, "2", "0", "0")
	r := run(nil, m, []Tx{dep}, d(0), d(0))
	assertDec(t, "2", lastPosition(t, r, accA, btc).Quantity)
	assertDec(t, "200", accountOn(t, r, accA, d(0)).NetExternalFlow)
}

func TestRun_CashTransferBetweenBankAccounts(t *testing.T) {
	txs := []Tx{
		tx(0, accA, eur, models.DEPOSIT, "0", "1000", "0"),
		tx(1, accA, eur, models.TransferOut, "0", "400", "0"),
		tx(1, accB, eur, models.TransferIn, "0", "400", "0"),
		tx(2, accB, eur, models.INTEREST, "0", "5", "0"),
	}
	acc := []Account{{ID: accA, Type: models.AccountTypeBank}, {ID: accB, Type: models.AccountTypeBank}}
	r := run(acc, nil, txs, d(0), d(2))
	assertDec(t, "600", accountOn(t, r, accA, d(2)).MarketValue, "the transfer leaves the cash of the source")
	assertDec(t, "405", accountOn(t, r, accB, d(2)).MarketValue, "and enters the cash of the target")
	assertDec(t, "5", accountOn(t, r, accB, d(2)).Interest, "bank interest is income")
	assert.Empty(t, r.Positions, "no position for the cash asset")
}
