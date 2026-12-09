package portfolio

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pts(values ...[2]string) []Point {
	out := make([]Point, len(values))
	for i, v := range values {
		out[i] = Point{Date: d(i), Value: dec(v[0]), Flow: dec(v[1])}
	}
	return out
}

func TestTWR(t *testing.T) {
	t.Run("flows on the first day", func(t *testing.T) {
		// base 0; day 1: 1000 deposited (r = 0); day 2: 1100 (+10 %); day 3: 1650 with 500 deposited:
		// r = (1650 − 500) / 1100 − 1 = 4.5454…%;  TWR = 1.1 × 1.0454545 − 1 = 15 %
		total, cum := TWR(pts([2]string{"0", "0"}, [2]string{"1000", "1000"}, [2]string{"1100", "0"}, [2]string{"1650", "500"}))
		assert.InDelta(t, 0.15, total, 1e-12)
		assert.InDelta(t, 0, cum[1], 1e-12)
		assert.InDelta(t, 0.10, cum[2], 1e-12)
	})
	t.Run("withdrawal", func(t *testing.T) {
		// 1000 → 1200 (+20 %), then 600 withdrawn and value 660: r = (660 + 600) / 1200 − 1 = 5 %
		total, _ := TWR(pts([2]string{"1000", "0"}, [2]string{"1200", "0"}, [2]string{"660", "-600"}))
		assert.InDelta(t, 1.2*1.05-1, total, 1e-12)
	})
	t.Run("zero value days", func(t *testing.T) {
		// everything sold on day 2 (value 0), nothing on day 3, reinvested on day 4 then +10 %
		total, cum := TWR(pts([2]string{"100", "0"}, [2]string{"110", "0"}, [2]string{"0", "-110"},
			[2]string{"0", "0"}, [2]string{"500", "500"}, [2]string{"550", "0"}))
		assert.InDelta(t, 1.1*1.1-1, total, 1e-12)
		assert.InDelta(t, 0.1, cum[3], 1e-12, "no return while nothing is invested")
	})
	t.Run("floored at -100%", func(t *testing.T) {
		total, _ := TWR(pts([2]string{"100", "0"}, [2]string{"-50", "0"}))
		assert.InDelta(t, -1, total, 1e-12)
	})
	t.Run("empty", func(t *testing.T) {
		total, cum := TWR(nil)
		assert.Zero(t, total)
		assert.Empty(t, cum)
	})
}

func TestXIRR(t *testing.T) {
	y0 := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	t.Run("one year", func(t *testing.T) {
		r, ok := XIRR([]CashFlow{{y0, -1000}, {y0.AddDate(1, 0, 0), 1100}})
		require.True(t, ok)
		assert.InDelta(t, 0.10, r, 1e-9)
	})
	t.Run("two contributions", func(t *testing.T) {
		// 1000 × 1.1² + 1000 × 1.1 = 2310 (365 days per year: 2021 and 2022 are not leap years)
		r, ok := XIRR([]CashFlow{{y0, -1000}, {y0.AddDate(1, 0, 0), -1000}, {y0.AddDate(2, 0, 0), 2310}})
		require.True(t, ok)
		assert.InDelta(t, 0.10, r, 1e-9)
	})
	t.Run("loss", func(t *testing.T) {
		r, ok := XIRR([]CashFlow{{y0, -1000}, {y0.AddDate(1, 0, 0), 500}})
		require.True(t, ok)
		assert.InDelta(t, -0.5, r, 1e-9)
	})
	t.Run("huge short term gain falls back to bisection", func(t *testing.T) {
		r, ok := XIRR([]CashFlow{{y0, -100}, {y0.AddDate(0, 0, 10), 200}})
		require.True(t, ok)
		assert.InDelta(t, math.Pow(2, 36.5)-1, r, math.Pow(2, 36.5)*1e-6)
	})
	t.Run("same day flows are merged", func(t *testing.T) {
		r, ok := XIRR([]CashFlow{{y0, -500}, {y0.Add(time.Hour), -500}, {y0.AddDate(1, 0, 0), 1100}})
		require.True(t, ok)
		assert.InDelta(t, 0.10, r, 1e-9)
	})
	t.Run("no solution", func(t *testing.T) {
		_, ok := XIRR([]CashFlow{{y0, -1000}, {y0.AddDate(1, 0, 0), -100}})
		assert.False(t, ok)
		_, ok = XIRR([]CashFlow{{y0, -1000}, {y0, 1000}})
		assert.False(t, ok, "a single day")
		_, ok = XIRR(nil)
		assert.False(t, ok)
	})
}

func TestFlowsForXIRR(t *testing.T) {
	flows := FlowsForXIRR(pts([2]string{"100", "999"}, [2]string{"150", "50"}, [2]string{"160", "0"}))
	require.Len(t, flows, 3)
	assert.Equal(t, -100.0, flows[0].Amount, "the base valuation is invested, its flow ignored")
	assert.Equal(t, -50.0, flows[1].Amount)
	assert.Equal(t, 160.0, flows[2].Amount)
	assert.Nil(t, FlowsForXIRR(nil))
}

func TestSimulateBenchmark(t *testing.T) {
	// base 0; day 1: 1000 at 100 (10 units); day 2: +1100 at 110 (20 units, 2200); day 3: price 121 → 2420
	// day 4: 1210 withdrawn at 121 (10 units left, 1210)
	points := pts([2]string{"0", "0"}, [2]string{"1000", "1000"}, [2]string{"2100", "1100"}, [2]string{"2300", "0"},
		[2]string{"1100", "-1210"})
	prices := []decimal.Decimal{dec("0"), dec("100"), dec("110"), dec("121"), dec("121")}
	b := SimulateBenchmark(points, prices)
	assertDec(t, "1000", b.Values[1])
	assertDec(t, "2200", b.Values[2])
	assertDec(t, "2420", b.Values[3])
	assertDec(t, "1210", b.Values[4])
	assert.InDelta(t, 0.21, b.TWR, 1e-12, "the benchmark return once invested: 121 / 100 − 1")
	assert.True(t, b.XIRROK)

	t.Run("cash waits for the first price", func(t *testing.T) {
		b := SimulateBenchmark(pts([2]string{"0", "0"}, [2]string{"1000", "1000"}, [2]string{"1000", "0"}),
			[]decimal.Decimal{dec("0"), dec("0"), dec("50")})
		assertDec(t, "1000", b.Values[1])
		assertDec(t, "1000", b.Values[2])
	})
	t.Run("withdrawals never go below zero", func(t *testing.T) {
		b := SimulateBenchmark(pts([2]string{"100", "0"}, [2]string{"0", "-500"}), []decimal.Decimal{dec("10"), dec("10")})
		assertDec(t, "0", b.Values[1])
	})
	t.Run("length mismatch", func(t *testing.T) {
		assert.Len(t, SimulateBenchmark(pts([2]string{"1", "0"}), nil).Values, 1)
	})
}

func TestPeriodRange(t *testing.T) {
	today := time.Date(2026, 3, 15, 18, 0, 0, 0, time.UTC)
	inception := time.Date(2020, 6, 1, 0, 0, 0, 0, time.UTC)
	check := func(period string, base, end string, from, to *time.Time) {
		t.Helper()
		b, e, err := PeriodRange(period, from, to, inception, today)
		require.NoError(t, err)
		assert.Equal(t, base, b.Format(DateLayout), period)
		assert.Equal(t, end, e.Format(DateLayout), period)
	}
	check("1D", "2026-03-14", "2026-03-15", nil, nil)
	check("7d", "2026-03-08", "2026-03-15", nil, nil)
	check("1W", "2026-03-08", "2026-03-15", nil, nil)
	check("1M", "2026-02-15", "2026-03-15", nil, nil)
	check("3m", "2025-12-15", "2026-03-15", nil, nil)
	check("YTD", "2025-12-31", "2026-03-15", nil, nil)
	check("1Y", "2025-03-15", "2026-03-15", nil, nil)
	check("3Y", "2023-03-15", "2026-03-15", nil, nil)
	check("ALL", "2020-05-31", "2026-03-15", nil, nil)
	from, to := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC)
	check("CUSTOM", "2023-12-31", "2024-12-31", &from, &to)
	// never before the inception
	b, _, err := PeriodRange("3Y", nil, nil, time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC), today)
	require.NoError(t, err)
	assert.Equal(t, "2025-01-09", b.Format(DateLayout))

	_, _, err = PeriodRange("2W", nil, nil, inception, today)
	assert.ErrorIs(t, err, ErrPeriodInvalid)
	_, _, err = PeriodRange("CUSTOM", nil, nil, inception, today)
	assert.ErrorIs(t, err, ErrPeriodInvalid)
	late := today.AddDate(0, 0, 5)
	_, _, err = PeriodRange("CUSTOM", &late, nil, inception, today)
	assert.ErrorIs(t, err, ErrPeriodInvalid)
}

func TestResample(t *testing.T) {
	// 2024-01-01 is a Monday
	points := make([]Point, 10)
	for i := range points {
		points[i] = Point{Date: d(i), Value: decimal.NewFromInt(int64(i)), Flow: decimal.NewFromInt(1)}
	}
	weeks := Resample(points, GranularityWeek)
	require.Len(t, weeks, 2)
	assert.Equal(t, d(6), weeks[0].Date)
	assertDec(t, "6", weeks[0].Value)
	assertDec(t, "7", weeks[0].Flow)
	assertDec(t, "3", weeks[1].Flow)
	assert.Len(t, Resample(points, GranularityMonth), 1)
	assert.Len(t, Resample(points, GranularityDay), 10)
	assert.Equal(t, d(28), BucketStart(time.Date(2024, 1, 31, 5, 0, 0, 0, time.UTC), GranularityWeek), "monday")
	assert.Equal(t, d(0), BucketStart(d(30), GranularityMonth))
}

func TestContribution(t *testing.T) {
	base := PositionSnapshot{UnrealizedBase: dec("100"), RealizedBase: dec("10"), IncomeBase: dec("5")}
	end := PositionSnapshot{UnrealizedBase: dec("50"), RealizedBase: dec("80"), IncomeBase: dec("7")}
	assertDec(t, "22", Contribution(base, end))
}

func TestMarketData(t *testing.T) {
	m := NewMarketData()
	m.AddClose(btc, d(5), dec("2"), "eur")
	m.AddClose(btc, d(1), dec("1"), "EUR")
	_, _, ok := m.Close(btc, d(0))
	assert.False(t, ok, "no close before the first one")
	c, ccy, ok := m.Close(btc, d(3))
	require.True(t, ok)
	assertDec(t, "1", c, "last known close")
	assert.Equal(t, "EUR", ccy)
	c, _, _ = m.Close(btc, d(9))
	assertDec(t, "2", c)

	m.AddRate("USD", "EUR", d(2), dec("0.8"))
	r, ok := m.Rate("USD", "EUR", d(0))
	require.True(t, ok)
	assertDec(t, "0.8", r, "first known rate before the series")
	r, _ = m.Rate("eur", "usd", d(3))
	assertDec(t, "1.25", r, "inverse pair")
	m.AddRate("GBP", "EUR", d(2), dec("1.2"))
	r, ok = m.Rate("GBP", "USD", d(3))
	require.True(t, ok)
	assertDec(t, "1.5", r, "cross rate through EUR")
	_, ok = m.Rate("JPY", "EUR", d(3))
	assert.False(t, ok)
	r, _ = m.Rate("EUR", "EUR", d(3))
	assertDec(t, "1", r)

	usdc := uuid.New()
	m.AddClose(usdc, d(0), dec("1"), "USD")
	m.MapSymbol("USDC", usdc)
	r, ok = m.Rate("USDC", "EUR", d(3))
	require.True(t, ok)
	assertDec(t, "0.8", r, "through the close of the asset")
	r, ok = m.Rate("EUR", "USDC", d(3))
	require.True(t, ok)
	assertDec(t, "1.25", r)
}
