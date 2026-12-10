// Package analysis is the portfolio analysis: pure Go metrics per position and for the whole portfolio
// (returns, risk, concentration, correlations), a rules engine producing explained signals and a 0–100 score.
// It never produces buy / sell orders: every signal carries the figures which triggered it.
//
// Conventions: amounts are float64 in the base (analysis) currency, percentages are fractions (0.12 = 12 %),
// the series are daily calendar points (portfolio.Point) whose first point is the base day of the period.
// The JSON tags are the API contract (docs/analysis-contract.md).
package analysis

import (
	"errors"
	"time"
)

// Buckets of a position score
const (
	BucketReinforce = "reinforce"
	BucketHold      = "hold"
	BucketWatch     = "watch"
	BucketReview    = "review"
)

// Severities of a signal
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityPositive = "positive"
	SeverityInfo     = "info"
)

// Severities lists the valid severities
var Severities = []string{SeverityCritical, SeverityWarning, SeverityPositive, SeverityInfo}

// Rules of the signals
const (
	RuleUnderperformance = "underperformance"
	RuleOverweight       = "overweight"
	RuleDeepDrawdown     = "deep_drawdown"
	RuleDuplicate        = "duplicate"
	RuleOutperformance   = "outperformance"
	RuleTrimCandidate    = "trim_candidate"
	RuleIdleCash         = "idle_cash"
	RuleTargetDrift      = "target_drift"
	RuleStalePrice       = "stale_price"
)

// Periods of the position metrics
const (
	Period1M  = "1M"
	Period3M  = "3M"
	Period6M  = "6M"
	Period1Y  = "1Y"
	PeriodYTD = "YTD"
	PeriodAll = "ALL"
)

// Errors
var (
	ErrPeriodInvalid   = errors.New("period-invalid")
	ErrSettingsInvalid = errors.New("analysis-settings-invalid")
	ErrSeverityInvalid = errors.New("severity-invalid")
)

// Settings are the thresholds of the rules of a user
type Settings struct {
	UnderperfThreshold   float64 `json:"underperf_threshold" db:"underperf_threshold"`
	OverweightThreshold  float64 `json:"overweight_threshold" db:"overweight_threshold"`
	DrawdownThreshold    float64 `json:"drawdown_threshold" db:"drawdown_threshold"`
	DuplicateCorrelation float64 `json:"duplicate_correlation" db:"duplicate_correlation"`
	OutperfThreshold     float64 `json:"outperf_threshold" db:"outperf_threshold"`
	IdleCashThreshold    float64 `json:"idle_cash_threshold" db:"idle_cash_threshold"`
	NotifyCritical       bool    `json:"notify_critical" db:"notify_critical"`
}

// DefaultSettings returns the default thresholds (contract)
func DefaultSettings() Settings {
	return Settings{UnderperfThreshold: 0.10, OverweightThreshold: 0.15, DrawdownThreshold: 0.30,
		DuplicateCorrelation: 0.95, OutperfThreshold: 0.15, IdleCashThreshold: 0.05, NotifyCritical: true}
}

// Validate checks that every threshold is in (0, 1]
func (s Settings) Validate() error {
	for _, v := range []float64{s.UnderperfThreshold, s.OverweightThreshold, s.DrawdownThreshold,
		s.DuplicateCorrelation, s.OutperfThreshold, s.IdleCashThreshold} {
		if !(v > 0 && v <= 1) {
			return ErrSettingsInvalid
		}
	}
	return nil
}

// ValidSeverity indicates whether a severity is known
func ValidSeverity(s string) bool {
	for _, v := range Severities {
		if v == s {
			return true
		}
	}
	return false
}

// BenchmarkRef is the benchmark of a position and its TWR over the same flows
type BenchmarkRef struct {
	AssetID string  `json:"asset_id"`
	Symbol  string  `json:"symbol"`
	Name    string  `json:"name"`
	TWR     float64 `json:"twr"`
}

// PositionMetrics are the metrics of a position (aggregated over the selected accounts)
type PositionMetrics struct {
	AssetID          string        `json:"asset_id"`
	Symbol           string        `json:"symbol"`
	Name             string        `json:"name"`
	AssetType        string        `json:"asset_type"`
	Country          string        `json:"country"`
	MarketValue      float64       `json:"market_value"`
	Weight           float64       `json:"weight"`
	CostBasis        float64       `json:"cost_basis"`
	UnrealizedPnl    float64       `json:"unrealized_pnl"`
	UnrealizedPnlPct float64       `json:"unrealized_pnl_pct"`
	RealizedPnl      float64       `json:"realized_pnl"`
	Income           float64       `json:"income"`
	Fees             float64       `json:"fees"`
	TWR              float64       `json:"twr"`
	XIRR             *float64      `json:"xirr"`
	TotalReturn      float64       `json:"total_return"`
	Benchmark        *BenchmarkRef `json:"benchmark"`
	ExcessReturn     *float64      `json:"excess_return"`
	Volatility       float64       `json:"volatility"`
	MaxDrawdown      float64       `json:"max_drawdown"`
	DrawdownFromHigh float64       `json:"drawdown_from_high"`
	Beta             *float64      `json:"beta"`
	Sharpe           *float64      `json:"sharpe"`
	Sortino          *float64      `json:"sortino"`
	YieldOnCost      *float64      `json:"yield_on_cost"`
	Contribution     float64       `json:"contribution"`
	RiskContribution float64       `json:"risk_contribution"`
	Score            *int          `json:"score"`
	Bucket           *string       `json:"bucket"`
	Sparkline        []float64     `json:"sparkline"`
	// ScoreBreakdown details the points of the score (empty when the score is null)
	ScoreBreakdown []ScoreComponent `json:"score_breakdown"`
	// ScoreReasons are the rules of the current signals concerning the asset
	ScoreReasons []string `json:"score_reasons"`

	// trend is the return over the last quarter of the period (at most 3 months), see ScoreBreakdown
	trend float64
}

// PositionsReport is the response of GET /analysis/positions
type PositionsReport struct {
	Date         string            `json:"date"`
	Period       string            `json:"period"`
	BaseCurrency string            `json:"base_currency"`
	Items        []PositionMetrics `json:"items"`
}

// Concentration measures the concentration of the positions
type Concentration struct {
	HHI                float64 `json:"hhi"`
	Top1Weight         float64 `json:"top1_weight"`
	Top5Weight         float64 `json:"top5_weight"`
	EffectivePositions float64 `json:"effective_positions"`
}

// BreakdownItem is the weight of a group
type BreakdownItem struct {
	Key    string  `json:"key"`
	Weight float64 `json:"weight"`
	Value  float64 `json:"value"`
}

// Breakdowns split the value by dimension
type Breakdowns struct {
	AssetType   []BreakdownItem `json:"asset_type"`
	Country     []BreakdownItem `json:"country"`
	Currency    []BreakdownItem `json:"currency"`
	AccountType []BreakdownItem `json:"account_type"`
}

// Correlations is the correlation matrix of the daily returns of the main positions
type Correlations struct {
	AssetIDs []string    `json:"asset_ids"`
	Symbols  []string    `json:"symbols"`
	Matrix   [][]float64 `json:"matrix"`
}

// Duplicate is a pair of highly correlated positions
type Duplicate struct {
	AssetA      string  `json:"asset_a"`
	AssetB      string  `json:"asset_b"`
	SymbolA     string  `json:"symbol_a"`
	SymbolB     string  `json:"symbol_b"`
	Correlation float64 `json:"correlation"`
}

// TargetDrift is the gap between the actual weight of a group and its target
type TargetDrift struct {
	Dimension string  `json:"dimension"`
	Key       string  `json:"key"`
	Target    float64 `json:"target"`
	Actual    float64 `json:"actual"`
	Drift     float64 `json:"drift"`
}

// PortfolioReport is the response of GET /analysis/portfolio
type PortfolioReport struct {
	Date          string        `json:"date"`
	BaseCurrency  string        `json:"base_currency"`
	MarketValue   float64       `json:"market_value"`
	Cash          float64       `json:"cash"`
	IdleCashRatio float64       `json:"idle_cash_ratio"`
	TWR           float64       `json:"twr"`
	XIRR          *float64      `json:"xirr"`
	Volatility    float64       `json:"volatility"`
	MaxDrawdown   float64       `json:"max_drawdown"`
	Sharpe        *float64      `json:"sharpe"`
	Concentration Concentration `json:"concentration"`
	Breakdowns    Breakdowns    `json:"breakdowns"`
	Correlations  Correlations  `json:"correlations"`
	Duplicates    []Duplicate   `json:"duplicates"`
	TargetDrift   []TargetDrift `json:"target_drift"`
}

// Signal is an explained finding of the rules engine
type Signal struct {
	ID        string         `json:"id"`
	AssetID   *string        `json:"asset_id"`
	AccountID *string        `json:"account_id"`
	Rule      string         `json:"rule"`
	Severity  string         `json:"severity"`
	TitleKey  string         `json:"title_key"`
	Params    map[string]any `json:"params"`
	CreatedAt string         `json:"created_at"`
	Date      string         `json:"date"`
}

// Key identifies a signal across runs (rule and target)
func (s Signal) Key() string {
	k := s.Rule
	if s.AssetID != nil {
		k += "|asset:" + *s.AssetID
	}
	if s.AccountID != nil {
		k += "|account:" + *s.AccountID
	}
	if s.Rule == RuleDuplicate || s.Rule == RuleTargetDrift {
		if v, ok := s.Params["asset_b"].(string); ok {
			k += "|b:" + v
		}
		if v, ok := s.Params["dimension"].(string); ok {
			k += "|dim:" + v + ":" + toString(s.Params["key"])
		}
	}
	return k
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// SignalsReport is the response of GET /analysis/signals
type SignalsReport struct {
	Items []Signal `json:"items"`
}

// BenchmarkIndex is an available benchmark
type BenchmarkIndex struct {
	AssetID string `json:"asset_id"`
	Symbol  string `json:"symbol"`
	Name    string `json:"name"`
}

// BenchmarkOverride is the benchmark of a held asset (is_default: no user override)
type BenchmarkOverride struct {
	AssetID          string  `json:"asset_id"`
	BenchmarkAssetID *string `json:"benchmark_asset_id"`
	IsDefault        bool    `json:"is_default"`
}

// BenchmarksReport is the response of GET /analysis/benchmarks
type BenchmarksReport struct {
	Indices   []BenchmarkIndex    `json:"indices"`
	Overrides []BenchmarkOverride `json:"overrides"`
}

// BenchmarkUpdate is the body of PUT /analysis/benchmarks/{asset_id} (nil: back to the default)
type BenchmarkUpdate struct {
	BenchmarkAssetID *string `json:"benchmark_asset_id"`
}

// PeriodBase returns the base day of a period ending at end (never before the day preceding inception)
func PeriodBase(period string, end, inception time.Time) (time.Time, error) {
	var base time.Time
	switch period {
	case Period1M:
		base = end.AddDate(0, -1, 0)
	case Period3M:
		base = end.AddDate(0, -3, 0)
	case Period6M:
		base = end.AddDate(0, -6, 0)
	case Period1Y:
		base = end.AddDate(-1, 0, 0)
	case PeriodYTD:
		base = time.Date(end.Year()-1, 12, 31, 0, 0, 0, 0, time.UTC)
	case PeriodAll:
		base = inception.AddDate(0, 0, -1)
	default:
		return time.Time{}, ErrPeriodInvalid
	}
	if floor := inception.AddDate(0, 0, -1); base.Before(floor) {
		base = floor
	}
	return base, nil
}
