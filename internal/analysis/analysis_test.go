package analysis

import (
	"math"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var day0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func days(n int) []time.Time {
	out := make([]time.Time, n)
	for i := range out {
		out[i] = day0.AddDate(0, 0, i)
	}
	return out
}

// growth builds points of a position bought for 1000 at day 0 growing by rate per day (alternating noise)
func growth(n int, rate, noise float64) ([]portfolio.Point, map[time.Time]Amounts) {
	ds := days(n)
	byDay := map[time.Time]Amounts{}
	v := 1000.0
	for i, d := range ds {
		if i > 0 {
			r := rate
			if i%2 == 0 {
				r += noise
			} else {
				r -= noise
			}
			v *= 1 + r
		}
		byDay[d] = Amounts{MarketValue: v, CostBasis: 1000, Unrealized: v - 1000}
	}
	return PositionPoints(ds, byDay), byDay
}

func TestPositionPointsFlows(t *testing.T) {
	ds := days(3)
	byDay := map[time.Time]Amounts{
		ds[0]: {MarketValue: 100, CostBasis: 100},
		ds[1]: {MarketValue: 210, CostBasis: 200},               // bought 100
		ds[2]: {MarketValue: 110, CostBasis: 100, Realized: 10}, // sold half for 110
	}
	points := PositionPoints(ds, byDay)
	assert.True(t, points[1].Flow.Equal(decimal.NewFromInt(100)))
	assert.True(t, points[2].Flow.Equal(decimal.NewFromInt(-110)))
	twr, _ := portfolio.TWR(points)
	assert.InDelta(t, 1.1*220/210-1, twr, 1e-9)
}

func TestRiskMeasures(t *testing.T) {
	assert.InDelta(t, -0.5, func() float64 { m, _ := Drawdowns([]float64{0, 1, 0, 0.5}); return m }(), 1e-9)
	_, cur := Drawdowns([]float64{0, 1, 0, 0.5})
	assert.InDelta(t, -0.25, cur, 1e-9)

	a := []float64{0.01, -0.02, 0.03, 0.01, -0.01}
	var b []float64
	for _, x := range a {
		b = append(b, 2*x)
	}
	for len(a) < MinObservations {
		a, b = append(a, a...), append(b, b...)
	}
	beta := Beta(b, a)
	require.NotNil(t, beta)
	assert.InDelta(t, 2, *beta, 1e-9)
	c, ok := Correlation(a, b)
	assert.True(t, ok)
	assert.InDelta(t, 1, c, 1e-9)
	assert.Nil(t, Beta(a[:3], b[:3]), "not enough observations")
	assert.Greater(t, Volatility(a), 0.0)
	assert.NotNil(t, Sharpe(0.1, a))
	assert.NotNil(t, Sortino(0.1, a))
	assert.Equal(t, 0.0, Volatility([]float64{math.NaN()}))
}

func TestSparkline(t *testing.T) {
	cum := make([]float64, 100)
	for i := range cum {
		cum[i] = float64(i) / 100
	}
	s := Sparkline(cum)
	assert.LessOrEqual(t, len(s), SparklinePoints+1)
	assert.Equal(t, 100.0, s[0])
	assert.Equal(t, 199.0, s[len(s)-1])
	assert.Equal(t, []float64{}, Sparkline(nil))
}

func TestPeriodBase(t *testing.T) {
	end := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	b, err := PeriodBase(Period1Y, end, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Equal(t, time.Date(2025, 12, 10, 0, 0, 0, 0, time.UTC), b)
	b, _ = PeriodBase(Period1Y, end, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	assert.Equal(t, time.Date(2026, 5, 31, 0, 0, 0, 0, time.UTC), b)
	b, _ = PeriodBase(PeriodYTD, end, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	assert.Equal(t, time.Date(2025, 12, 31, 0, 0, 0, 0, time.UTC), b)
	_, err = PeriodBase("2W", end, end)
	assert.ErrorIs(t, err, ErrPeriodInvalid)
}

func TestComputePositionsAndPortfolio(t *testing.T) {
	n := 60
	pa, byA := growth(n, 0.004, 0.01)
	pb, byB := growth(n, 0.004, 0.0101) // nearly identical: duplicate
	pc, byC := growth(n, -0.003, -0.002)
	ds := days(n)
	total := make([]portfolio.Point, n)
	for i, d := range ds {
		v := byA[d].MarketValue + byB[d].MarketValue + byC[d].MarketValue + 500
		total[i] = portfolio.Point{Date: d, Value: decimal.NewFromFloat(v)}
	}
	bench := portfolio.Asset{ID: uuid.New(), Symbol: BenchmarkCAC40, Name: "CAC 40"}
	prices := make([]decimal.Decimal, n)
	for i := range prices {
		prices[i] = decimal.NewFromFloat(100 * math.Pow(1.001, float64(i)))
	}
	mk := func(sym string, pts []portfolio.Point, by map[time.Time]Amounts, b *portfolio.Asset) PositionInput {
		in := PositionInput{Asset: portfolio.Asset{ID: uuid.New(), Symbol: sym, Name: sym, Type: models.AssetStock, Country: "FR"},
			Points: pts, Start: by[ds[0]], End: by[ds[n-1]], Benchmark: b}
		if b != nil {
			in.BenchmarkPrices = prices
		}
		return in
	}
	a, b, c := mk("A", pa, byA, &bench), mk("B", pb, byB, nil), mk("C", pc, byC, &bench)
	in := PortfolioInput{Points: total, Cash: 500, Positions: []PositionInput{c, a, b},
		Holdings: []Holding{
			{AssetID: a.Asset.ID.String(), AccountType: "pea", AssetType: "stock", Country: "FR", Currency: "EUR", Value: byA[ds[n-1]].MarketValue},
			{AssetID: b.Asset.ID.String(), AccountType: "cto", AssetType: "stock", Country: "US", Currency: "USD", Value: byB[ds[n-1]].MarketValue},
			{AssetID: c.Asset.ID.String(), AccountType: "cto", AssetType: "etf", Country: "", Currency: "EUR", Value: byC[ds[n-1]].MarketValue},
			{AccountType: "cto", AssetType: "cash", Currency: "EUR", Value: 500},
		},
		Targets: []Target{{Dimension: "asset_type", Key: "stock", Target: 0.5}, {Dimension: "asset", Key: c.Asset.ID.String(), Target: 0.5}},
	}
	settings := DefaultSettings()
	items := ComputePositions(in, settings)
	require.Len(t, items, 3)
	assert.True(t, items[0].MarketValue >= items[1].MarketValue)
	var ma PositionMetrics
	for _, it := range items {
		if it.Symbol == "A" {
			ma = it
		}
	}
	require.NotNil(t, ma.Benchmark)
	require.NotNil(t, ma.ExcessReturn)
	assert.Greater(t, *ma.ExcessReturn, 0.0)
	assert.NotNil(t, ma.Score)
	assert.NotNil(t, ma.Bucket)
	assert.NotNil(t, ma.XIRR)
	assert.Greater(t, ma.Volatility, 0.0)
	assert.NotEmpty(t, ma.Sparkline)

	report := ComputePortfolio(in, settings)
	assert.InDelta(t, 500/report.MarketValue, report.IdleCashRatio, 1e-4)
	assert.Len(t, report.Correlations.Matrix, 3)
	assert.Len(t, report.Duplicates, 1)
	assert.Greater(t, report.Concentration.EffectivePositions, 2.0)
	assert.Len(t, report.Breakdowns.AccountType, 2)
	assert.Equal(t, "none", func() string {
		for _, b := range report.Breakdowns.Country {
			if b.Key == "none" {
				return b.Key
			}
		}
		return ""
	}())
	require.Len(t, report.TargetDrift, 2)
	assert.InDelta(t, report.TargetDrift[0].Actual-0.5, report.TargetDrift[0].Drift, 1e-6)
}

func TestScore(t *testing.T) {
	s := DefaultSettings()
	sc, b := Score(PositionMetrics{}, s, 3)
	assert.Nil(t, sc)
	assert.Nil(t, b)
	ex, sh := 0.3, 2.0
	sc, b = Score(PositionMetrics{ExcessReturn: &ex, Sharpe: &sh, Weight: 0.05}, s, 100)
	assert.Equal(t, 93, *sc)
	assert.Equal(t, BucketReinforce, *b)
	parts := ScoreBreakdown(PositionMetrics{ExcessReturn: &ex, Sharpe: &sh, Weight: 0.05}, s, 100)
	require.Len(t, parts, 5)
	sum, max := 0, 0
	for _, p := range parts {
		sum, max = sum+p.Points, max+p.MaxPoints
		assert.Equal(t, "analysis.score."+p.Key, p.DetailKey)
	}
	assert.Equal(t, 93, sum)
	assert.Equal(t, 100, max)
	assert.Nil(t, ScoreBreakdown(PositionMetrics{}, s, 3))
	a, bb := "a", "b"
	reasons := ScoreReasons("b", []Signal{{Rule: RuleOverweight, AssetID: &bb}, {Rule: RuleDuplicate, AssetID: &a,
		Params: map[string]any{"asset_b": "b"}}, {Rule: RuleOverweight, AssetID: &bb}, {Rule: RuleIdleCash}})
	assert.Equal(t, []string{RuleOverweight, RuleDuplicate}, reasons)
	_, b = Score(PositionMetrics{ExcessReturn: &ex, Sharpe: &sh, Weight: 0.2}, s, 100)
	assert.Equal(t, BucketHold, *b, "overweight never reinforce")
	neg := -0.3
	sc, b = Score(PositionMetrics{ExcessReturn: &neg, DrawdownFromHigh: -0.45, Weight: 0.05}, s, 100)
	assert.Less(t, *sc, 35)
	assert.Equal(t, BucketReview, *b)
}

func TestEvaluateAndReconcile(t *testing.T) {
	s := DefaultSettings()
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	under, under6, over := -0.2, -0.1, 0.3
	bench := &BenchmarkRef{Name: "CAC 40", Symbol: BenchmarkCAC40}
	old := day.AddDate(0, 0, -10)
	in := RuleInput{Date: day, Settings: s,
		Positions12M: []PositionMetrics{
			{AssetID: "a", Symbol: "A", ExcessReturn: &under, Benchmark: bench, Weight: 0.1},
			{AssetID: "b", Symbol: "B", ExcessReturn: &over, Benchmark: bench, Weight: 0.25, DrawdownFromHigh: -0.35},
		},
		Positions6M: []PositionMetrics{{AssetID: "a", ExcessReturn: &under6}},
		Portfolio: PortfolioReport{IdleCashRatio: 0.12, Cash: 1200,
			Duplicates:  []Duplicate{{AssetA: "a", AssetB: "b", Correlation: 0.97}},
			TargetDrift: []TargetDrift{{Dimension: "asset_type", Key: "stock", Drift: 0.1}, {Dimension: "country", Key: "FR", Drift: 0.01}}},
		Prices: []PriceStatus{{AssetID: "a", PriceSource: "yahoo", LastPriceDate: &old}, {AssetID: "c", PriceSource: "manual"}},
	}
	signals := Evaluate(in)
	rules := map[string]string{}
	for _, sg := range signals {
		rules[sg.Rule] = sg.Severity
		assert.Equal(t, "analysis.signals."+sg.Rule+".title", sg.TitleKey)
		assert.Equal(t, "2026-12-10", sg.Date)
	}
	assert.Equal(t, map[string]string{
		RuleUnderperformance: SeverityCritical, RuleOutperformance: SeverityPositive, RuleTrimCandidate: SeverityInfo,
		RuleOverweight: SeverityCritical, RuleDeepDrawdown: SeverityWarning, RuleDuplicate: SeverityWarning,
		RuleIdleCash: SeverityWarning, RuleTargetDrift: SeverityWarning, RuleStalePrice: SeverityWarning,
	}, rules)
	assert.Equal(t, SeverityCritical, signals[0].Severity)

	// params expected by the UI (i18n interpolation)
	expected := map[string][]string{
		RuleUnderperformance: {"symbol", "excess_12m", "excess_6m", "benchmark"},
		RuleOutperformance:   {"symbol", "excess_12m", "benchmark"},
		RuleTrimCandidate:    {"symbol", "gain", "weight"},
		RuleOverweight:       {"symbol", "weight", "threshold"},
		RuleDeepDrawdown:     {"symbol", "drawdown", "threshold"},
		RuleDuplicate:        {"symbol", "symbol_a", "symbol_b", "correlation"},
		RuleIdleCash:         {"ratio"},
		RuleTargetDrift:      {"key", "actual", "target", "drift"},
		RuleStalePrice:       {"symbol", "days"},
	}
	for _, sg := range signals {
		for _, k := range expected[sg.Rule] {
			assert.Contains(t, sg.Params, k, "%s.%s", sg.Rule, k)
		}
	}
	drift := Evaluate(RuleInput{Date: day, Settings: s, Positions12M: []PositionMetrics{{AssetID: "a", Symbol: "A"}},
		Portfolio: PortfolioReport{TargetDrift: []TargetDrift{{Dimension: "asset", Key: "a", Drift: 0.2}}}})
	require.Len(t, drift, 1)
	assert.Equal(t, "A", drift[0].Params["symbol"])

	now := day.Add(time.Hour)
	current, fresh := Reconcile(nil, signals, now)
	assert.Len(t, fresh, 2)
	assert.NotEmpty(t, current[0].CreatedAt)

	again := Evaluate(in)
	again, fresh = Reconcile(current, again, now.Add(time.Hour))
	assert.Empty(t, fresh, "already raised")
	assert.Equal(t, current[0].ID, again[0].ID)
}

func TestSettingsAndBenchmarks(t *testing.T) {
	assert.NoError(t, DefaultSettings().Validate())
	bad := DefaultSettings()
	bad.DrawdownThreshold = 0
	assert.ErrorIs(t, bad.Validate(), ErrSettingsInvalid)
	assert.True(t, ValidSeverity("critical"))
	assert.False(t, ValidSeverity("x"))

	assert.Equal(t, BenchmarkCAC40, DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetStock, Country: "FR"}))
	assert.Equal(t, BenchmarkSP500, DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetStock, Country: "US"}))
	assert.Equal(t, BenchmarkEuroStoxx, DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetStock, Country: "DE"}))
	assert.Equal(t, BenchmarkMSCIWorld, DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetETF}))
	assert.Equal(t, BenchmarkBitcoin, DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetCrypto}))
	assert.Equal(t, "", DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetCash}))
}

// TestXIRREqualsTWRWithoutFlows documents that over exactly one year without external flows the XIRR equals the
// TWR (both are V_end / V_base − 1): equal figures are not a fallback
func TestXIRREqualsTWRWithoutFlows(t *testing.T) {
	ds := days(366)
	points := make([]portfolio.Point, len(ds))
	for i, d := range ds {
		points[i] = portfolio.Point{Date: d, Value: decimal.NewFromFloat(1000 * (1 + 0.1223*float64(i)/365))}
	}
	twr, _ := portfolio.TWR(points)
	x, ok := portfolio.XIRR(portfolio.FlowsForXIRR(points))
	require.True(t, ok)
	assert.InDelta(t, twr, x, 1e-6)
	assert.InDelta(t, 0.1223, x, 1e-6)

	points[200].Flow = decimal.NewFromInt(500) // a deposit: the measures differ
	for i := 200; i < len(points); i++ {
		points[i].Value = points[i].Value.Add(decimal.NewFromInt(500))
	}
	twr, _ = portfolio.TWR(points)
	x, _ = portfolio.XIRR(portfolio.FlowsForXIRR(points))
	assert.Greater(t, math.Abs(twr-x), 1e-4)
}

func TestFundBenchmarks(t *testing.T) {
	for _, c := range []struct{ name, symbol, want string }{
		{"Amundi Core Stoxx Europe 600 UCITS ETF Acc", "MEUD", BenchmarkStoxx600},
		{"UBS ETF Euro Stoxx 50 ESG UCITS", "LU1971906802", BenchmarkEuroStoxx},
		{"Amundi PEA S&P 500 Screened UCITS ETF - Acc", "PE500", BenchmarkSP500},
		{"Amundi Index Solutions - Amundi MSCI Emerging Markets Swap UCITS ETF EUR Acc", "AEEM", BenchmarkEmerging},
		{"Amundi PEA Asie Émergente (MSCI Emerging Asia) Screened UCITS ETF Acc", "PAASI", BenchmarkEmerging},
		{"iShares Nasdaq 100 UCITS ETF", "CNDX", BenchmarkNasdaq100},
		{"Amundi CAC 40 UCITS ETF", "C40", BenchmarkCAC40},
		{"Xtrackers MSCI World Momentum UCITS ETF 1C", "XDEM", BenchmarkMSCIWorld},
		{"iShares MSCI ACWI", "SSAC", BenchmarkMSCIWorld},
		{"Lyxor MSCI Europe", "MEU", BenchmarkStoxx600},
		{"Some SP500 tracker", "X", BenchmarkSP500},
		{"Gold fund", "GLD", ""},
		{"Premium Member Fund", "PMF", ""}, // "EM" only as a whole word
	} {
		assert.Equal(t, c.want, FundBenchmarkSymbol(c.name, c.symbol), c.name)
	}
	assert.Equal(t, BenchmarkStoxx600, DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetETF, Name: "Amundi Core Stoxx Europe 600", Symbol: "MEUD"}))
	assert.Equal(t, BenchmarkMSCIWorld, DefaultBenchmarkSymbol(portfolio.Asset{Type: models.AssetFund, Name: "Gold fund"}))
}
