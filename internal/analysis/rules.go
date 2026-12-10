package analysis

import (
	"math"
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
)

const (
	// DriftThreshold is the absolute drift from a target triggering a target_drift signal
	DriftThreshold = 0.05
	// StalePriceDays is the age of the last close of a priced asset triggering a stale_price signal
	StalePriceDays = 5
	// criticalFactor scales a threshold into its critical level
	criticalFactor = 1.5
)

// PriceStatus is the freshness of the price of a held asset priced by a provider
type PriceStatus struct {
	AssetID       string
	Symbol        string
	Name          string
	PriceSource   string
	LastPriceDate *time.Time
}

// RuleInput holds the data evaluated by the rules
type RuleInput struct {
	Date     time.Time
	Settings Settings
	// Positions12M and Positions6M are the position metrics over 1Y and 6M
	Positions12M []PositionMetrics
	Positions6M  []PositionMetrics
	// Portfolio is the portfolio report (duplicates, idle cash, target drift)
	Portfolio PortfolioReport
	Prices    []PriceStatus
}

func titleKey(rule string) string {
	return "analysis.signals." + rule + ".title"
}

func newSignal(rule, severity string, assetID *string, day time.Time, params map[string]any) Signal {
	return Signal{ID: uuid.NewString(), AssetID: assetID, Rule: rule, Severity: severity, TitleKey: titleKey(rule),
		Params: params, Date: day.Format(portfolio.DateLayout)}
}

func str(s string) *string { return &s }

// Evaluate runs the rules and returns the signals, ordered by severity (critical first) then rule
func Evaluate(in RuleInput) []Signal {
	s := in.Settings
	day := in.Date
	out := []Signal{}
	sixMonths := map[string]PositionMetrics{}
	symbols := map[string]string{}
	for _, p := range in.Positions6M {
		sixMonths[p.AssetID] = p
	}
	for _, p := range in.Positions12M {
		symbols[p.AssetID] = p.Symbol
	}
	for _, p := range in.Positions12M {
		id := str(p.AssetID)
		base := map[string]any{"symbol": p.Symbol, "name": p.Name, "weight": p.Weight}
		with := func(extra map[string]any) map[string]any {
			m := map[string]any{}
			for k, v := range base {
				m[k] = v
			}
			for k, v := range extra {
				m[k] = v
			}
			return m
		}
		// underperformance / outperformance against the benchmark over 12 months (confirmed over 6 months)
		if p.ExcessReturn != nil && p.Benchmark != nil {
			e12 := *p.ExcessReturn
			var e6 *float64
			if p6, ok := sixMonths[p.AssetID]; ok && p6.ExcessReturn != nil {
				e6 = p6.ExcessReturn
			}
			params := with(map[string]any{"excess_12m": e12, "benchmark": p.Benchmark.Name,
				"benchmark_symbol": p.Benchmark.Symbol, "threshold": s.UnderperfThreshold})
			if e6 != nil {
				params["excess_6m"] = *e6
			}
			if e12 < -s.UnderperfThreshold {
				severity := SeverityWarning
				if e6 != nil && *e6 < -s.UnderperfThreshold/2 {
					severity = SeverityCritical
				}
				out = append(out, newSignal(RuleUnderperformance, severity, id, day, params))
			}
			if e12 > s.OutperfThreshold {
				params["threshold"] = s.OutperfThreshold
				out = append(out, newSignal(RuleOutperformance, SeverityPositive, id, day, params))
				if p.Weight > s.OverweightThreshold {
					out = append(out, newSignal(RuleTrimCandidate, SeverityInfo, id, day, with(map[string]any{
						"excess_12m": e12, "benchmark": p.Benchmark.Name, "threshold": s.OverweightThreshold,
						"unrealized_pnl": p.UnrealizedPnl, "gain": p.UnrealizedPnlPct})))
				}
			}
		}
		if p.Weight > s.OverweightThreshold {
			severity := SeverityWarning
			if p.Weight > s.OverweightThreshold*criticalFactor {
				severity = SeverityCritical
			}
			out = append(out, newSignal(RuleOverweight, severity, id, day, with(map[string]any{"threshold": s.OverweightThreshold})))
		}
		if p.DrawdownFromHigh < -s.DrawdownThreshold {
			severity := SeverityWarning
			if p.DrawdownFromHigh < -s.DrawdownThreshold*criticalFactor {
				severity = SeverityCritical
			}
			out = append(out, newSignal(RuleDeepDrawdown, severity, id, day, with(map[string]any{
				"drawdown": p.DrawdownFromHigh, "drawdown_from_high": p.DrawdownFromHigh, "max_drawdown": p.MaxDrawdown, "threshold": s.DrawdownThreshold})))
		}
	}
	for _, d := range in.Portfolio.Duplicates {
		out = append(out, newSignal(RuleDuplicate, SeverityWarning, str(d.AssetA), day, map[string]any{
			"symbol": d.SymbolA, "asset_b": d.AssetB, "symbol_a": d.SymbolA, "symbol_b": d.SymbolB, "correlation": d.Correlation,
			"threshold": s.DuplicateCorrelation}))
	}
	if r := in.Portfolio.IdleCashRatio; r > s.IdleCashThreshold {
		severity := SeverityInfo
		if r > 2*s.IdleCashThreshold {
			severity = SeverityWarning
		}
		out = append(out, newSignal(RuleIdleCash, severity, nil, day, map[string]any{"ratio": r, "idle_cash_ratio": r,
			"cash": in.Portfolio.Cash, "threshold": s.IdleCashThreshold}))
	}
	for _, d := range in.Portfolio.TargetDrift {
		if math.Abs(d.Drift) > DriftThreshold {
			var assetID *string
			params := map[string]any{"dimension": d.Dimension, "key": d.Key, "target": d.Target, "actual": d.Actual,
				"drift": d.Drift, "threshold": DriftThreshold}
			if d.Dimension == "asset" {
				assetID = str(d.Key)
				params["symbol"] = symbols[d.Key]
			}
			out = append(out, newSignal(RuleTargetDrift, SeverityWarning, assetID, day, params))
		}
	}
	for _, p := range in.Prices {
		if p.PriceSource != "yahoo" && p.PriceSource != "coingecko" {
			continue
		}
		if p.LastPriceDate != nil && day.Sub(portfolio.Day(*p.LastPriceDate)) <= StalePriceDays*24*time.Hour {
			continue
		}
		params := map[string]any{"symbol": p.Symbol, "name": p.Name, "price_source": p.PriceSource, "days": StalePriceDays}
		if p.LastPriceDate != nil {
			params["last_price_date"] = p.LastPriceDate.Format(portfolio.DateLayout)
		}
		out = append(out, newSignal(RuleStalePrice, SeverityWarning, str(p.AssetID), day, params))
	}
	rank := map[string]int{SeverityCritical: 0, SeverityWarning: 1, SeverityPositive: 2, SeverityInfo: 3}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Severity] != rank[out[j].Severity] {
			return rank[out[i].Severity] < rank[out[j].Severity]
		}
		return out[i].Rule < out[j].Rule
	})
	return out
}

// Reconcile keeps the id and creation time of the previous signals still raised and returns the signals raised as
// critical which were not critical before (to notify)
func Reconcile(previous, current []Signal, now time.Time) ([]Signal, []Signal) {
	prev := map[string]Signal{}
	for _, p := range previous {
		prev[p.Key()] = p
	}
	var fresh []Signal
	for i, c := range current {
		if p, ok := prev[c.Key()]; ok {
			current[i].ID, current[i].CreatedAt = p.ID, p.CreatedAt
			if c.Severity == SeverityCritical && p.Severity != SeverityCritical {
				fresh = append(fresh, current[i])
			}
			continue
		}
		current[i].CreatedAt = now.UTC().Format(time.RFC3339)
		if c.Severity == SeverityCritical {
			fresh = append(fresh, current[i])
		}
	}
	return current, fresh
}
