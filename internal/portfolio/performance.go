package portfolio

import (
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Point is the value of a portfolio (or of a part of it) at the end of a day and its net external flow of the day
// (> 0: money brought in). Flows are assumed to happen at the end of the day.
type Point struct {
	Date  time.Time
	Value decimal.Decimal
	Flow  decimal.Decimal
}

// TWR returns the time-weighted return of a series of points and the cumulative return at each point.
// points[0] is the base valuation (end of the day before the period, value 0 before the inception): its flow is
// not used. For each next day t:
//
//	r_t = (V_t − F_t) / V_{t−1} − 1        TWR = Π (1 + r_t) − 1
//
// A day following a non positive value has r_t = 0 (nothing was invested: the first flow only sets the base).
// r_t is floored at −100 %.
func TWR(points []Point) (float64, []float64) {
	cumulative := make([]float64, len(points))
	growth := 1.0
	for i := 1; i < len(points); i++ {
		prev, _ := points[i-1].Value.Float64()
		if prev > 0 {
			v, _ := points[i].Value.Sub(points[i].Flow).Float64()
			r := v/prev - 1
			if r < -1 {
				r = -1
			}
			growth *= 1 + r
		}
		cumulative[i] = growth - 1
	}
	return growth - 1, cumulative
}

// CashFlow is a dated cash flow of the investor: < 0 money invested, > 0 money received
type CashFlow struct {
	Date   time.Time
	Amount float64
}

// FlowsForXIRR returns the investor cash flows of a series of points: the base valuation as an investment,
// each external flow with the opposite sign, and the final value as if everything was sold on the last day.
func FlowsForXIRR(points []Point) []CashFlow {
	if len(points) == 0 {
		return nil
	}
	flows := make([]CashFlow, 0, len(points)+1)
	v0, _ := points[0].Value.Float64()
	flows = append(flows, CashFlow{Date: points[0].Date, Amount: -v0})
	for _, p := range points[1:] {
		if f, _ := p.Flow.Float64(); f != 0 {
			flows = append(flows, CashFlow{Date: p.Date, Amount: -f})
		}
	}
	last := points[len(points)-1]
	vn, _ := last.Value.Float64()
	flows = append(flows, CashFlow{Date: last.Date, Amount: vn})
	return flows
}

// xnpv is Σ a_i / (1 + r)^(t_i), t_i in years of 365 days since the first flow, and its derivative in r
func xnpv(rate float64, flows []CashFlow) (float64, float64) {
	t0 := flows[0].Date
	value, derivative := 0.0, 0.0
	for _, f := range flows {
		t := f.Date.Sub(t0).Hours() / 24 / 365
		d := math.Pow(1+rate, t)
		value += f.Amount / d
		derivative -= t * f.Amount / (d * (1 + rate))
	}
	return value, derivative
}

// XIRR returns the annualized money-weighted return r solving Σ a_i / (1 + r)^((d_i − d_0) / 365) = 0.
// Newton's method is tried first (from 10 %), bisection on [−99.9999 %, 10^9 %] is the fallback.
// ok is false when the flows do not have both signs or when no root is found.
func XIRR(flows []CashFlow) (float64, bool) {
	flows = mergeFlows(flows)
	pos, neg := false, false
	for _, f := range flows {
		pos = pos || f.Amount > 0
		neg = neg || f.Amount < 0
	}
	if !pos || !neg || len(flows) < 2 || !flows[len(flows)-1].Date.After(flows[0].Date) {
		return 0, false
	}
	const tolerance = 1e-9
	rate := 0.1
	for i := 0; i < 100; i++ {
		v, d := xnpv(rate, flows)
		if math.Abs(v) < tolerance {
			return rate, true
		}
		if d == 0 || math.IsNaN(d) || math.IsInf(d, 0) {
			break
		}
		next := rate - v/d
		if next <= -1 || math.IsNaN(next) || math.IsInf(next, 0) {
			break
		}
		if math.Abs(next-rate) < 1e-12 {
			if vv, _ := xnpv(next, flows); math.Abs(vv) < 1e-6 {
				return next, true
			}
			break
		}
		rate = next
	}
	// Bisection: xnpv is monotonic in r for the usual "invest then receive" flows
	lo, hi := -0.999999, 1.0
	vlo, _ := xnpv(lo, flows)
	vhi, _ := xnpv(hi, flows)
	for vlo*vhi > 0 && hi < 1e7 {
		hi *= 10
		vhi, _ = xnpv(hi, flows)
	}
	if vlo*vhi > 0 || math.IsNaN(vlo*vhi) {
		return 0, false
	}
	for i := 0; i < 300; i++ {
		mid := (lo + hi) / 2
		vm, _ := xnpv(mid, flows)
		if math.Abs(vm) < tolerance || (hi-lo)/2 < 1e-12 {
			return mid, true
		}
		if vm*vlo < 0 {
			hi = mid
		} else {
			lo, vlo = mid, vm
		}
	}
	return (lo + hi) / 2, true
}

// mergeFlows sorts the flows and merges those of the same day
func mergeFlows(flows []CashFlow) []CashFlow {
	sorted := append([]CashFlow(nil), flows...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Date.Before(sorted[j].Date) })
	merged := make([]CashFlow, 0, len(sorted))
	for _, f := range sorted {
		if n := len(merged); n > 0 && Day(merged[n-1].Date).Equal(Day(f.Date)) {
			merged[n-1].Amount += f.Amount
			continue
		}
		merged = append(merged, CashFlow{Date: Day(f.Date), Amount: f.Amount})
	}
	return merged
}

// Benchmark is the simulation of the same external flows invested in a benchmark asset
type Benchmark struct {
	// Values are the simulated values at each point
	Values []decimal.Decimal
	// TWR is the time-weighted return of the simulation (the return of the benchmark itself once invested)
	TWR float64
	// Cumulative is the cumulative TWR at each point
	Cumulative []float64
	// XIRR is the money-weighted return of the simulation (same flows, final simulated value)
	XIRR   float64
	XIRROK bool
}

// SimulateBenchmark invests the base valuation and every external flow of the points in a benchmark whose price
// (base currency) is given for each point (zero: unknown, the last known price is used):
//
//	units_0 = V_0 / P_0;  units_t = units_{t−1} + F_t / P_t (withdrawals sell units, never below zero);  B_t = units_t × P_t
//
// Money received before the first known price waits as cash and is invested at the first price.
func SimulateBenchmark(points []Point, prices []decimal.Decimal) Benchmark {
	out := Benchmark{Values: make([]decimal.Decimal, len(points))}
	if len(points) == 0 || len(prices) != len(points) {
		return out
	}
	units, pending, last := decimal.Zero, decimal.Zero, decimal.Zero
	simulated := make([]Point, len(points))
	for i, p := range points {
		if prices[i].IsPositive() {
			last = prices[i]
		}
		flow := p.Flow
		if i == 0 {
			flow = p.Value
		}
		if flow.IsPositive() {
			pending = pending.Add(flow)
		} else if flow.IsNegative() {
			withdrawn := flow.Neg()
			if pending.GreaterThanOrEqual(withdrawn) {
				pending = pending.Sub(withdrawn)
			} else {
				withdrawn = withdrawn.Sub(pending)
				pending = decimal.Zero
				if last.IsPositive() {
					units = decimal.Max(decimal.Zero, units.Sub(withdrawn.Div(last)))
				}
			}
		}
		if last.IsPositive() && pending.IsPositive() {
			units = units.Add(pending.Div(last))
			pending = decimal.Zero
		}
		value := units.Mul(last).Add(pending)
		out.Values[i] = value
		simulated[i] = Point{Date: p.Date, Value: value, Flow: p.Flow}
	}
	out.TWR, out.Cumulative = TWR(simulated)
	out.XIRR, out.XIRROK = XIRR(FlowsForXIRR(simulated))
	return out
}

// Periods
const (
	Period1D     = "1D"
	Period7D     = "7D"
	Period1M     = "1M"
	Period3M     = "3M"
	PeriodYTD    = "YTD"
	Period1Y     = "1Y"
	Period3Y     = "3Y"
	PeriodAll    = "ALL"
	PeriodCustom = "CUSTOM"
)

// ErrPeriodInvalid is returned for an unknown period or inconsistent custom dates
var ErrPeriodInvalid = errors.New("period-invalid")

// PeriodRange returns the base day (its end of day value is the starting value) and the last day of a period.
// The flows of the period are those of the days after the base, up to the end.
//   - 1D, 7D (alias 1W), 1M, 3M, 1Y, 3Y: base = end − duration; YTD: base = 31 December of the previous year;
//   - ALL: base = the day before the inception (value 0);
//   - CUSTOM: base = from − 1 day, end = to (default: today).
//
// The base is never before the day preceding the inception; end is never after today.
func PeriodRange(period string, from, to *time.Time, inception, today time.Time) (time.Time, time.Time, error) {
	today = Day(today)
	end := today
	if to != nil && strings.EqualFold(period, PeriodCustom) {
		end = Day(*to)
		if end.After(today) {
			end = today
		}
	}
	var base time.Time
	switch strings.ToUpper(period) {
	case Period1D:
		base = end.AddDate(0, 0, -1)
	case Period7D, "1W":
		base = end.AddDate(0, 0, -7)
	case Period1M:
		base = end.AddDate(0, -1, 0)
	case Period3M:
		base = end.AddDate(0, -3, 0)
	case PeriodYTD:
		base = time.Date(end.Year()-1, 12, 31, 0, 0, 0, 0, time.UTC)
	case Period1Y:
		base = end.AddDate(-1, 0, 0)
	case Period3Y:
		base = end.AddDate(-3, 0, 0)
	case PeriodAll, "":
		base = Day(inception).AddDate(0, 0, -1)
	case PeriodCustom:
		if from == nil {
			return time.Time{}, time.Time{}, ErrPeriodInvalid
		}
		base = Day(*from).AddDate(0, 0, -1)
	default:
		return time.Time{}, time.Time{}, ErrPeriodInvalid
	}
	if !inception.IsZero() && base.Before(Day(inception).AddDate(0, 0, -1)) {
		base = Day(inception).AddDate(0, 0, -1)
	}
	if base.After(end) {
		return time.Time{}, time.Time{}, ErrPeriodInvalid
	}
	return base, end, nil
}

// Granularities of the series
const (
	GranularityDay   = "day"
	GranularityWeek  = "week"
	GranularityMonth = "month"
)

// BucketStart returns the first day of the bucket of a day (Monday for the weeks)
func BucketStart(day time.Time, granularity string) time.Time {
	day = Day(day)
	switch granularity {
	case GranularityWeek:
		offset := (int(day.Weekday()) + 6) % 7
		return day.AddDate(0, 0, -offset)
	case GranularityMonth:
		return time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	default:
		return day
	}
}

// Resample keeps the last point of each bucket (value at the end of the bucket) and sums the flows of the bucket.
// The points must be sorted by date. The date of a point is the last day of the bucket present in the data.
func Resample(points []Point, granularity string) []Point {
	if granularity == "" || granularity == GranularityDay {
		return points
	}
	out := make([]Point, 0, len(points))
	var current time.Time
	for _, p := range points {
		b := BucketStart(p.Date, granularity)
		if n := len(out); n > 0 && b.Equal(current) {
			out[n-1].Date, out[n-1].Value = p.Date, p.Value
			out[n-1].Flow = out[n-1].Flow.Add(p.Flow)
			continue
		}
		current = b
		out = append(out, p)
	}
	return out
}

// Contribution returns the gain of a position over a period: the change of its unrealized P&L, plus the realized
// P&L and the income of the period (cumulative values at the end minus at the base day).
func Contribution(base, end PositionSnapshot) decimal.Decimal {
	total := func(s PositionSnapshot) decimal.Decimal {
		return s.UnrealizedBase.Add(s.RealizedBase).Add(s.IncomeBase)
	}
	return total(end).Sub(total(base))
}
