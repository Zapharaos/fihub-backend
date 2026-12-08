package portfolio

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func isCryptoAsset(id uuid.UUID) bool { return id == btc || id == eth }

func TestCrypto2086Report(t *testing.T) {
	y := func(year, month, day int) time.Time {
		return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	}
	acquisitions := []Acquisition{
		{Date: y(2023, 1, 10), AssetID: btc, Currency: "EUR", Amount: dec("10000")},
		{Date: y(2023, 2, 10), AssetID: eth, Currency: "EUR", Amount: dec("5000")},
		{Date: y(2023, 3, 1), AssetID: eth, Currency: "USDT", Amount: dec("999")},  // crypto-to-crypto: not in A
		{Date: y(2023, 3, 1), AssetID: stock, Currency: "EUR", Amount: dec("777")}, // not a crypto-asset
	}
	disposals := []Disposal{
		// 2023: C = 6000, V = 20000, A_net = 15000 → fraction 4500, PV = 1500
		{Date: y(2023, 6, 1), AssetID: btc, Currency: "EUR", Proceeds: dec("6000"), CryptoPortfolioValue: dec("20000")},
		// crypto-to-crypto exchange: not taxable
		{Date: y(2024, 1, 5), AssetID: btc, Currency: "USDT", Proceeds: dec("2000"), CryptoPortfolioValue: dec("15000")},
		// 2024: C = 3000, fees 30, V = 12000, A_net = 15000 − 4500 = 10500 → fraction 2625, PV = 3000 − 30 − 2625 = 345
		{Date: y(2024, 4, 1), AssetID: eth, Currency: "EUR", Proceeds: dec("3000"), Fees: dec("30"), CryptoPortfolioValue: dec("12000")},
		// 2024: valuation lower than the proceeds (missing prices): V raised to C, A_net = 7875 → fraction 7875 × 100 / 100
		{Date: y(2024, 5, 1), AssetID: eth, Currency: "EUR", Proceeds: dec("100"), CryptoPortfolioValue: dec("50")},
		// not a crypto-asset
		{Date: y(2024, 5, 1), AssetID: stock, Currency: "EUR", Proceeds: dec("100"), CryptoPortfolioValue: dec("50")},
	}

	r2023 := Crypto2086Report(2023, disposals, acquisitions, isCryptoAsset)
	require.Len(t, r2023.Disposals, 1)
	assertDec(t, "15000", r2023.Disposals[0].AcquisitionTotal)
	assertDec(t, "4500", r2023.Disposals[0].Fraction)
	assertDec(t, "1500", r2023.Disposals[0].Gain)
	assertDec(t, "1500", r2023.TotalGain)
	assert.False(t, r2023.Exempt)

	r2024 := Crypto2086Report(2024, disposals, acquisitions, isCryptoAsset)
	require.Len(t, r2024.Disposals, 2)
	first := r2024.Disposals[0]
	assertDec(t, "4500", first.ImputedBefore)
	assertDec(t, "10500", first.NetAcquisition)
	assertDec(t, "2625", first.Fraction)
	assertDec(t, "345", first.Gain)
	second := r2024.Disposals[1]
	assert.True(t, second.ValueAdjusted)
	assertDec(t, "100", second.PortfolioValue)
	assertDec(t, "7875", second.NetAcquisition)
	assertDec(t, "-7775", second.Gain)
	assert.Equal(t, 1, r2024.CryptoExchanges)
	assertDec(t, "3100", r2024.TotalProceeds)
	assertDec(t, "30", r2024.TotalFees)
	assertDec(t, "-7430", r2024.TotalGain)

	t.Run("exemption threshold", func(t *testing.T) {
		small := []Disposal{{Date: y(2025, 1, 1), AssetID: btc, Currency: "EUR", Proceeds: dec("305"), CryptoPortfolioValue: dec("1000")}}
		assert.True(t, Crypto2086Report(2025, small, nil, isCryptoAsset).Exempt)
		small[0].Proceeds = dec("305.01")
		assert.False(t, Crypto2086Report(2025, small, nil, isCryptoAsset).Exempt)
		empty := Crypto2086Report(2025, nil, nil, isCryptoAsset)
		assert.True(t, empty.Exempt)
		assert.NotNil(t, empty.Disposals)
	})
}

func TestCrypto2086FromEngine(t *testing.T) {
	// buy 1 BTC for 10000 (2024-01-01); day 1 BTC at 20000: sell 0.25 for 5000 with 50 of fees.
	// V = 20000, C = 5000 → fraction = 10000 × 5000 / 20000 = 2500, PV = 5000 − 50 − 2500 = 2450
	m := NewMarketData()
	m.AddClose(btc, d(1), dec("20000"), "EUR")
	r := run(nil, m, []Tx{
		tx(0, accA, btc, models.BUY, "1", "10000", "0"),
		tx(1, accA, btc, models.SELL, "0.25", "5000", "50"),
	}, d(0), d(1))
	report := Crypto2086Report(2024, r.Disposals, r.Acquisitions, isCryptoAsset)
	require.Len(t, report.Disposals, 1)
	assertDec(t, "2450", report.Disposals[0].Gain)
	// with the PRU method the same sale realizes 5000 − 50 − 2500 = 2450 as well (single asset, price doubled)
	assertDec(t, "2450", r.Disposals[0].Realized)
}

func TestSecurities2074Report(t *testing.T) {
	y := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
	disposals := []Disposal{
		{Date: y, AccountID: accA, AssetID: stock, Proceeds: dec("1000"), Realized: dec("200")},
		{Date: y, AccountID: accA, AssetID: usdSt, Proceeds: dec("500"), Realized: dec("-80")},
		{Date: y.AddDate(-1, 0, 0), AccountID: accA, AssetID: stock, Proceeds: dec("1"), Realized: dec("1")},
		{Date: y, AccountID: accB, AssetID: stock, Proceeds: dec("1"), Realized: dec("1")},
	}
	incomes := []IncomeEvent{
		{Date: y, AccountID: accA, AssetID: stock, Type: models.DIVIDEND, Amount: dec("30")},
		{Date: y, AccountID: accA, AssetID: stock, Type: models.INTEREST, Amount: dec("4")},
		{Date: y, AccountID: accA, AssetID: stock, Type: models.StakingReward, Amount: dec("9")},
		{Date: y, AccountID: accB, AssetID: stock, Type: models.DIVIDEND, Amount: dec("99")},
	}
	r := Securities2074Report(2024, disposals, incomes, func(account, _ uuid.UUID) bool { return account == accA })
	assert.Len(t, r.Disposals, 2)
	assertDec(t, "1500", r.Proceeds)
	assertDec(t, "200", r.Gains)
	assertDec(t, "80", r.Losses)
	assertDec(t, "120", r.Net)
	assertDec(t, "30", r.Dividends)
	assertDec(t, "4", r.Interest)
}

func TestWrapperReport(t *testing.T) {
	opened := time.Date(2020, 3, 15, 0, 0, 0, 0, time.UTC)
	av := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
	accounts := []Account{
		{ID: accA, Type: models.AccountTypePEA, OpenedAt: &opened},
		{ID: accB, Type: models.AccountTypeAssuranceVie, OpenedAt: &av},
		{ID: uuid.New(), Type: models.AccountTypeCTO},
		{ID: btc, Type: models.AccountTypePEAPME},
		{ID: eth, Type: models.AccountTypePER},
	}
	flows := map[uuid.UUID]FlowTotals{accA: {Inflows: dec("160000"), Outflows: dec("100")}, btc: {Inflows: dec("1000")}}
	out := WrapperReport(accounts, flows, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	require.Len(t, out, 4)
	pea := out[0]
	assert.Equal(t, "2025-03-15", pea.MilestoneDate.Format(DateLayout))
	assert.True(t, pea.MilestoneReached)
	assertDec(t, "150000", *pea.Ceiling)
	assertDec(t, "0", *pea.Remaining, "never negative")
	assertDec(t, "100", pea.Withdrawals)
	life := out[1]
	assert.Equal(t, 8, life.MilestoneYears)
	assert.False(t, life.MilestoneReached)
	assert.Nil(t, life.Ceiling)
	pme := out[2]
	assert.Nil(t, pme.MilestoneDate, "no opening date")
	assertDec(t, "224000", *pme.Remaining)
	assert.Equal(t, models.AccountTypePER, out[3].Type)
	assert.Equal(t, 0, out[3].MilestoneYears)
	// the package ceilings cannot be changed through a report
	*pea.Ceiling = dec("1")
	assertDec(t, "150000", PEACeiling)
}
