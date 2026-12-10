package analysis

import (
	"math"
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/shopspring/decimal"
)

const (
	// DaysPerYear annualizes the daily calendar returns (snapshots exist every calendar day)
	DaysPerYear = 365.0
	// MinObservations is the minimum number of daily returns for the risk ratios, the beta and the correlations
	MinObservations = 20
	// SparklinePoints is the maximum number of points of a sparkline
	SparklinePoints = 30
	// MaxCorrelated is the maximum number of positions of the correlation matrix (largest weights)
	MaxCorrelated = 20
	// RiskFreeRate is the annual risk-free rate of the Sharpe and Sortino ratios
	RiskFreeRate = 0.0
)

// Amounts are the cumulative amounts of a position at a day (base currency, summed over accounts)
type Amounts struct {
	MarketValue float64
	CostBasis   float64
	Unrealized  float64
	Realized    float64
	Income      float64
	Fees        float64
}

// AmountsOf returns the amounts of a position snapshot
func AmountsOf(s portfolio.PositionSnapshot) Amounts {
	f := func(d decimal.Decimal) float64 { v, _ := d.Float64(); return v }
	return Amounts{MarketValue: f(s.MarketValueBase), CostBasis: f(s.CostBasisBase), Unrealized: f(s.UnrealizedBase),
		Realized: f(s.RealizedBase), Income: f(s.IncomeBase), Fees: f(s.FeesBase)}
}

// Add sums two amounts
func (a Amounts) Add(b Amounts) Amounts {
	return Amounts{MarketValue: a.MarketValue + b.MarketValue, CostBasis: a.CostBasis + b.CostBasis,
		Unrealized: a.Unrealized + b.Unrealized, Realized: a.Realized + b.Realized, Income: a.Income + b.Income,
		Fees: a.Fees + b.Fees}
}

// PositionPoints builds the daily points of a position from its cumulative amounts per day (a missing day is
// worth nothing). The flow of a day is the money put in the position: change of the cost basis minus the realized
// P&L and the income of the day (a sale returns its cost plus its gain, a dividend leaves the position).
func PositionPoints(days []time.Time, byDay map[time.Time]Amounts) []portfolio.Point {
	points := make([]portfolio.Point, len(days))
	var prev Amounts
	for i, d := range days {
		cur := byDay[d]
		flow := 0.0
		if i > 0 {
			flow = (cur.CostBasis - prev.CostBasis) - (cur.Realized - prev.Realized) - (cur.Income - prev.Income)
		}
		points[i] = portfolio.Point{Date: d, Value: decimal.NewFromFloat(cur.MarketValue), Flow: decimal.NewFromFloat(flow)}
		prev = cur
	}
	return points
}

// Returns returns the daily returns of points (len(points)−1 values; NaN after a non positive value)
func Returns(points []portfolio.Point) []float64 {
	if len(points) < 2 {
		return nil
	}
	out := make([]float64, len(points)-1)
	for i := 1; i < len(points); i++ {
		prev, _ := points[i-1].Value.Float64()
		if prev <= 0 {
			out[i-1] = math.NaN()
			continue
		}
		v, _ := points[i].Value.Sub(points[i].Flow).Float64()
		out[i-1] = math.Max(v/prev-1, -1)
	}
	return out
}

// PriceReturns returns the daily returns of a price series (NaN when a price is unknown)
func PriceReturns(prices []decimal.Decimal) []float64 {
	if len(prices) < 2 {
		return nil
	}
	out := make([]float64, len(prices)-1)
	for i := 1; i < len(prices); i++ {
		if !prices[i-1].IsPositive() || !prices[i].IsPositive() {
			out[i-1] = math.NaN()
			continue
		}
		v, _ := prices[i].Div(prices[i-1]).Float64()
		out[i-1] = v - 1
	}
	return out
}

func valid(xs []float64) []float64 {
	out := make([]float64, 0, len(xs))
	for _, x := range xs {
		if !math.IsNaN(x) {
			out = append(out, x)
		}
	}
	return out
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func stdev(xs []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	m, s := mean(xs), 0.0
	for _, x := range xs {
		s += (x - m) * (x - m)
	}
	return math.Sqrt(s / float64(len(xs)-1))
}

// pairs returns the observations where both series are known
func pairs(a, b []float64) ([]float64, []float64) {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	xa, xb := make([]float64, 0, n), make([]float64, 0, n)
	for i := 0; i < n; i++ {
		if !math.IsNaN(a[i]) && !math.IsNaN(b[i]) {
			xa, xb = append(xa, a[i]), append(xb, b[i])
		}
	}
	return xa, xb
}

func covariance(a, b []float64) float64 {
	if len(a) < 2 {
		return 0
	}
	ma, mb, s := mean(a), mean(b), 0.0
	for i := range a {
		s += (a[i] - ma) * (b[i] - mb)
	}
	return s / float64(len(a)-1)
}

// Volatility returns the annualized standard deviation of daily returns
func Volatility(returns []float64) float64 {
	return stdev(valid(returns)) * math.Sqrt(DaysPerYear)
}

// Annualize converts a return over days into an annual return
func Annualize(total float64, days int) float64 {
	if days <= 0 || total <= -1 {
		return total
	}
	return math.Pow(1+total, DaysPerYear/float64(days)) - 1
}

// Drawdowns returns the maximum drawdown and the drawdown from the highest point of the cumulative TWR (≤ 0)
func Drawdowns(cumulative []float64) (float64, float64) {
	peak, maxDD, cur := 1.0, 0.0, 0.0
	for _, c := range cumulative {
		idx := 1 + c
		if idx > peak {
			peak = idx
		}
		if peak > 0 {
			cur = idx/peak - 1
		}
		if cur < maxDD {
			maxDD = cur
		}
	}
	return maxDD, cur
}

// Beta returns the beta of returns against a benchmark (nil without enough observations)
func Beta(returns, benchmark []float64) *float64 {
	a, b := pairs(returns, benchmark)
	if len(a) < MinObservations {
		return nil
	}
	v := stdev(b)
	if v == 0 {
		return nil
	}
	beta := covariance(a, b) / (v * v)
	return &beta
}

// Correlation returns the Pearson correlation of two return series (false without enough observations)
func Correlation(a, b []float64) (float64, bool) {
	xa, xb := pairs(a, b)
	if len(xa) < MinObservations {
		return 0, false
	}
	sa, sb := stdev(xa), stdev(xb)
	if sa == 0 || sb == 0 {
		return 0, false
	}
	return covariance(xa, xb) / (sa * sb), true
}

// Sharpe returns (annual return − risk free) / volatility (nil without enough observations or volatility)
func Sharpe(annual float64, returns []float64) *float64 {
	v := valid(returns)
	vol := stdev(v) * math.Sqrt(DaysPerYear)
	if len(v) < MinObservations || vol == 0 {
		return nil
	}
	s := (annual - RiskFreeRate) / vol
	return &s
}

// Sortino returns (annual return − risk free) / downside deviation (nil when not computable)
func Sortino(annual float64, returns []float64) *float64 {
	v := valid(returns)
	if len(v) < MinObservations {
		return nil
	}
	s := 0.0
	for _, r := range v {
		if r < 0 {
			s += r * r
		}
	}
	dd := math.Sqrt(s/float64(len(v))) * math.Sqrt(DaysPerYear)
	if dd == 0 {
		return nil
	}
	out := (annual - RiskFreeRate) / dd
	return &out
}

// Sparkline returns the growth index (base 100) of the cumulative TWR, sampled to at most SparklinePoints points
func Sparkline(cumulative []float64) []float64 {
	out := []float64{}
	n := len(cumulative)
	if n == 0 {
		return out
	}
	step := 1
	if n > SparklinePoints {
		step = int(math.Ceil(float64(n) / float64(SparklinePoints)))
	}
	for i := 0; i < n; i += step {
		out = append(out, round(100*(1+cumulative[i]), 2))
	}
	if (n-1)%step != 0 {
		out = append(out, round(100*(1+cumulative[n-1]), 2))
	}
	return out
}

// trend returns the return over the last quarter of the cumulative TWR series (at most 91 days)
func trend(cumulative []float64) float64 {
	n := len(cumulative)
	if n < 2 {
		return 0
	}
	span := n / 4
	if span > 91 {
		span = 91
	}
	if span < 1 {
		span = 1
	}
	from := 1 + cumulative[n-1-span]
	if from <= 0 {
		return 0
	}
	return (1+cumulative[n-1])/from - 1
}

func round(v float64, decimals int) float64 {
	p := math.Pow(10, float64(decimals))
	return math.Round(v*p) / p
}

func ptr(v float64) *float64 { return &v }

// PositionInput holds the data of a position over the period
type PositionInput struct {
	Asset portfolio.Asset
	// Points are the daily points of the position (see PositionPoints), Points[0] is the base day
	Points []portfolio.Point
	// Start and End are the cumulative amounts at the base and last days
	Start, End Amounts
	// Benchmark (nil: none) and its prices in the base currency aligned with Points (zero: unknown)
	Benchmark       *portfolio.Asset
	BenchmarkPrices []decimal.Decimal
}

// Holding is the value of an asset (or of cash: AssetType "cash") in an account
type Holding struct {
	AssetID     string
	AccountType string
	AssetType   string
	Country     string
	Currency    string
	Value       float64
}

// Target is an allocation target (table allocation_targets)
type Target struct {
	Dimension string
	Key       string
	Target    float64
}

// PortfolioInput holds the data of the portfolio over the period
type PortfolioInput struct {
	// Points are the daily total values (positions and cash) and the external flows
	Points    []portfolio.Point
	Cash      float64
	Positions []PositionInput
	Holdings  []Holding
	Targets   []Target
}

// positionCalc keeps the intermediate series of a position
type positionCalc struct {
	metrics PositionMetrics
	returns []float64
}

func (in PortfolioInput) totalValue() float64 {
	if len(in.Points) == 0 {
		return 0
	}
	v, _ := in.Points[len(in.Points)-1].Value.Float64()
	return v
}

// capital is the capital at stake over the period: the base value plus the money brought in
func (in PortfolioInput) capital() float64 {
	if len(in.Points) == 0 {
		return 0
	}
	c, _ := in.Points[0].Value.Float64()
	for _, p := range in.Points[1:] {
		if f, _ := p.Flow.Float64(); f > 0 {
			c += f
		}
	}
	return c
}

// ComputePositions returns the metrics of the positions held at the end of the period, by decreasing value.
// Scores are computed with the settings.
func ComputePositions(in PortfolioInput, settings Settings) []PositionMetrics {
	calcs := computePositions(in)
	out := make([]PositionMetrics, 0, len(calcs))
	for _, c := range calcs {
		obs := len(valid(c.returns))
		c.metrics.Score, c.metrics.Bucket = Score(c.metrics, settings, obs)
		c.metrics.ScoreBreakdown = ScoreBreakdown(c.metrics, settings, obs)
		if c.metrics.ScoreBreakdown == nil {
			c.metrics.ScoreBreakdown = []ScoreComponent{}
		}
		c.metrics.ScoreReasons = []string{}
		out = append(out, c.metrics)
	}
	return out
}

func computePositions(in PortfolioInput) []positionCalc {
	total, capital := in.totalValue(), in.capital()
	portfolioReturns := Returns(in.Points)
	pr := valid(portfolioReturns)
	portfolioVar := stdev(pr) * stdev(pr)
	days := len(in.Points) - 1

	var out []positionCalc
	for _, p := range in.Positions {
		if p.End.MarketValue <= 0 || len(p.Points) == 0 {
			continue
		}
		m := PositionMetrics{AssetID: p.Asset.ID.String(), Symbol: p.Asset.Symbol, Name: p.Asset.Name,
			AssetType: string(p.Asset.Type), Country: p.Asset.Country, MarketValue: round(p.End.MarketValue, 2),
			CostBasis: round(p.End.CostBasis, 2), UnrealizedPnl: round(p.End.Unrealized, 2),
			RealizedPnl: round(p.End.Realized, 2), Income: round(p.End.Income, 2), Fees: round(p.End.Fees, 2)}
		if total > 0 {
			m.Weight = round(p.End.MarketValue/total, 6)
		}
		if p.End.CostBasis > 0 {
			m.UnrealizedPnlPct = round(p.End.Unrealized/p.End.CostBasis, 6)
			m.TotalReturn = round((p.End.Unrealized+p.End.Realized+p.End.Income)/p.End.CostBasis, 6)
		}
		twr, cumulative := portfolio.TWR(p.Points)
		m.TWR = round(twr, 6)
		if x, ok := portfolio.XIRR(portfolio.FlowsForXIRR(p.Points)); ok {
			m.XIRR = ptr(round(x, 6))
		}
		returns := Returns(p.Points)
		m.Volatility = round(Volatility(returns), 6)
		mdd, fromHigh := Drawdowns(cumulative)
		m.MaxDrawdown, m.DrawdownFromHigh = round(mdd, 6), round(fromHigh, 6)
		annual := Annualize(twr, days)
		if s := Sharpe(annual, returns); s != nil {
			m.Sharpe = ptr(round(*s, 4))
		}
		if s := Sortino(annual, returns); s != nil {
			m.Sortino = ptr(round(*s, 4))
		}
		if p.End.CostBasis > 0 && days > 0 {
			m.YieldOnCost = ptr(round((p.End.Income-p.Start.Income)*DaysPerYear/float64(days)/p.End.CostBasis, 6))
		}
		if capital > 0 {
			gain := (p.End.Unrealized + p.End.Realized + p.End.Income) - (p.Start.Unrealized + p.Start.Realized + p.Start.Income)
			m.Contribution = round(gain/capital, 6)
		}
		if portfolioVar > 0 {
			a, b := pairs(returns, portfolioReturns)
			if len(a) >= MinObservations {
				m.RiskContribution = round(m.Weight*covariance(a, b)/portfolioVar, 6)
			}
		}
		if p.Benchmark != nil && len(p.BenchmarkPrices) == len(p.Points) {
			known := false
			for _, price := range p.BenchmarkPrices {
				known = known || price.IsPositive()
			}
			if known {
				b := portfolio.SimulateBenchmark(p.Points, p.BenchmarkPrices)
				m.Benchmark = &BenchmarkRef{AssetID: p.Benchmark.ID.String(), Symbol: p.Benchmark.Symbol,
					Name: p.Benchmark.Name, TWR: round(b.TWR, 6)}
				m.ExcessReturn = ptr(round(twr-b.TWR, 6))
				if beta := Beta(returns, PriceReturns(p.BenchmarkPrices)); beta != nil {
					m.Beta = ptr(round(*beta, 4))
				}
			}
		}
		m.Sparkline = Sparkline(cumulative)
		m.trend = trend(cumulative)
		out = append(out, positionCalc{metrics: m, returns: returns})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].metrics.MarketValue > out[j].metrics.MarketValue })
	return out
}

// ComputePortfolio returns the portfolio metrics; duplicates use the correlation threshold of the settings
func ComputePortfolio(in PortfolioInput, settings Settings) PortfolioReport {
	r := PortfolioReport{Duplicates: []Duplicate{}, TargetDrift: []TargetDrift{},
		Correlations: Correlations{AssetIDs: []string{}, Symbols: []string{}, Matrix: [][]float64{}},
		Breakdowns:   Breakdowns{AssetType: []BreakdownItem{}, Country: []BreakdownItem{}, Currency: []BreakdownItem{}, AccountType: []BreakdownItem{}}}
	total := in.totalValue()
	r.MarketValue, r.Cash = round(total, 2), round(in.Cash, 2)
	if total > 0 {
		r.IdleCashRatio = round(in.Cash/total, 6)
	}
	if len(in.Points) > 0 {
		twr, cumulative := portfolio.TWR(in.Points)
		r.TWR = round(twr, 6)
		if x, ok := portfolio.XIRR(portfolio.FlowsForXIRR(in.Points)); ok {
			r.XIRR = ptr(round(x, 6))
		}
		returns := Returns(in.Points)
		r.Volatility = round(Volatility(returns), 6)
		r.MaxDrawdown, _ = Drawdowns(cumulative)
		r.MaxDrawdown = round(r.MaxDrawdown, 6)
		if s := Sharpe(Annualize(twr, len(in.Points)-1), returns); s != nil {
			r.Sharpe = ptr(round(*s, 4))
		}
	}

	calcs := computePositions(in)
	// concentration
	var invested float64
	for _, c := range calcs {
		invested += c.metrics.MarketValue
	}
	for i, c := range calcs {
		if i == 0 {
			r.Concentration.Top1Weight = c.metrics.Weight
		}
		if i < 5 {
			r.Concentration.Top5Weight += c.metrics.Weight
		}
		if invested > 0 {
			w := c.metrics.MarketValue / invested
			r.Concentration.HHI += w * w
		}
	}
	r.Concentration.Top5Weight = round(r.Concentration.Top5Weight, 6)
	if r.Concentration.HHI > 0 {
		r.Concentration.EffectivePositions = round(1/r.Concentration.HHI, 2)
	}
	r.Concentration.HHI = round(r.Concentration.HHI, 6)

	// breakdowns
	r.Breakdowns.AssetType = breakdown(in.Holdings, total, func(h Holding) string { return h.AssetType })
	r.Breakdowns.Country = breakdown(in.Holdings, total, func(h Holding) string { return CountryKey(h.AssetType, h.Country) })
	r.Breakdowns.Currency = breakdown(in.Holdings, total, func(h Holding) string { return h.Currency })
	r.Breakdowns.AccountType = breakdown(in.Holdings, total, func(h Holding) string { return h.AccountType })

	// correlations of the largest positions
	n := len(calcs)
	if n > MaxCorrelated {
		n = MaxCorrelated
	}
	for i := 0; i < n; i++ {
		r.Correlations.AssetIDs = append(r.Correlations.AssetIDs, calcs[i].metrics.AssetID)
		r.Correlations.Symbols = append(r.Correlations.Symbols, calcs[i].metrics.Symbol)
		row := make([]float64, n)
		for j := 0; j < n; j++ {
			if i == j {
				row[j] = 1
				continue
			}
			if c, ok := Correlation(calcs[i].returns, calcs[j].returns); ok {
				row[j] = round(c, 4)
				if j > i && c >= settings.DuplicateCorrelation {
					r.Duplicates = append(r.Duplicates, Duplicate{AssetA: calcs[i].metrics.AssetID, AssetB: calcs[j].metrics.AssetID,
						SymbolA: calcs[i].metrics.Symbol, SymbolB: calcs[j].metrics.Symbol, Correlation: round(c, 4)})
				}
			}
		}
		r.Correlations.Matrix = append(r.Correlations.Matrix, row)
	}

	r.TargetDrift = Drift(in.Targets, r.Breakdowns, calcs)
	return r
}

// CountryKey is the country group of an asset: "none" for cash, crypto-assets and unknown countries
func CountryKey(assetType, country string) string {
	if assetType == string(models.AssetCash) || assetType == string(models.AssetCrypto) || country == "" {
		return "none"
	}
	return country
}

func breakdown(holdings []Holding, total float64, key func(Holding) string) []BreakdownItem {
	values := map[string]float64{}
	for _, h := range holdings {
		k := key(h)
		if k == "" {
			k = "none"
		}
		values[k] += h.Value
	}
	out := make([]BreakdownItem, 0, len(values))
	for k, v := range values {
		item := BreakdownItem{Key: k, Value: round(v, 2)}
		if total > 0 {
			item.Weight = round(v/total, 6)
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Drift compares the targets with the actual weights (dimension asset: weight of the position)
func Drift(targets []Target, b Breakdowns, calcs []positionCalc) []TargetDrift {
	out := []TargetDrift{}
	lookup := func(items []BreakdownItem, key string) float64 {
		for _, it := range items {
			if it.Key == key {
				return it.Weight
			}
		}
		return 0
	}
	for _, t := range targets {
		var actual float64
		switch t.Dimension {
		case "asset_type":
			actual = lookup(b.AssetType, t.Key)
		case "country":
			actual = lookup(b.Country, t.Key)
		case "currency":
			actual = lookup(b.Currency, t.Key)
		case "asset":
			for _, c := range calcs {
				if c.metrics.AssetID == t.Key {
					actual = c.metrics.Weight
				}
			}
		default:
			continue
		}
		out = append(out, TargetDrift{Dimension: t.Dimension, Key: t.Key, Target: t.Target, Actual: actual,
			Drift: round(actual-t.Target, 6)})
	}
	return out
}
