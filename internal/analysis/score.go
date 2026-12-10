package analysis

import "math"

// Score components (key, max points). The max points sum to 100.
const (
	ScoreRelativePerformance = "relative_performance"
	ScoreRiskAdjusted        = "risk_adjusted"
	ScoreTrend               = "trend"
	ScoreDrawdown            = "drawdown"
	ScoreConcentration       = "concentration"
)

// ScoreComponent is the contribution of a criterion to the score of a position
type ScoreComponent struct {
	Key string `json:"key"`
	// Value is the raw metric of the criterion (nil: not computable, neutral points)
	Value     *float64 `json:"value"`
	Points    int      `json:"points"`
	MaxPoints int      `json:"max_points"`
	DetailKey string   `json:"detail_key"`
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// linear maps v from [lo, hi] to [0, max] (clamped)
func linear(v, lo, hi float64, max int) float64 {
	return clamp((v-lo)/(hi-lo), 0, 1) * float64(max)
}

func component(key string, value *float64, points float64, max int) ScoreComponent {
	return ScoreComponent{Key: key, Value: value, Points: int(math.Round(points)), MaxPoints: max, DetailKey: "analysis.score." + key}
}

// ScoreBreakdown returns the components of the score of a position (nil when not computable: fewer than
// MinObservations daily returns):
//   - relative_performance (35): excess return over the benchmark from −25 % to +25 % (without benchmark: the TWR
//     from −30 % to +30 %);
//   - risk_adjusted (20): Sharpe ratio from −1 to 1 (unknown: neutral 10);
//   - trend (15): return over the last quarter of the period (at most 3 months) from −10 % to +10 %;
//   - drawdown (15): full when at its highest, 0 at a drawdown from the high equal to the drawdown threshold;
//   - concentration (15): full up to half the overweight threshold, 0 at twice the threshold.
func ScoreBreakdown(m PositionMetrics, s Settings, observations int) []ScoreComponent {
	if observations < MinObservations {
		return nil
	}
	var out []ScoreComponent
	if m.ExcessReturn != nil {
		out = append(out, component(ScoreRelativePerformance, ptr(*m.ExcessReturn), linear(*m.ExcessReturn, -0.25, 0.25, 35), 35))
	} else {
		out = append(out, component(ScoreRelativePerformance, ptr(m.TWR), linear(m.TWR, -0.30, 0.30, 35), 35))
	}
	if m.Sharpe != nil {
		out = append(out, component(ScoreRiskAdjusted, ptr(*m.Sharpe), linear(*m.Sharpe, -1, 1, 20), 20))
	} else {
		out = append(out, component(ScoreRiskAdjusted, nil, 10, 20))
	}
	out = append(out, component(ScoreTrend, ptr(m.trend), linear(m.trend, -0.10, 0.10, 15), 15))
	dd := 15.0
	if s.DrawdownThreshold > 0 {
		dd = 15 * clamp(1+m.DrawdownFromHigh/s.DrawdownThreshold, 0, 1)
	}
	out = append(out, component(ScoreDrawdown, ptr(m.DrawdownFromHigh), dd, 15))
	conc := 15.0
	if t := s.OverweightThreshold; t > 0 {
		conc = 15 * clamp((2*t-m.Weight)/(1.5*t), 0, 1)
	}
	out = append(out, component(ScoreConcentration, ptr(m.Weight), conc, 15))
	return out
}

// Score returns the 0–100 score of a position (sum of the points of ScoreBreakdown) and its bucket (nil when
// not computable). Buckets: ≥ 70 reinforce (never when overweight: hold), ≥ 50 hold, ≥ 35 watch, else review.
func Score(m PositionMetrics, s Settings, observations int) (*int, *string) {
	parts := ScoreBreakdown(m, s, observations)
	if parts == nil {
		return nil, nil
	}
	v := 0
	for _, p := range parts {
		v += p.Points
	}
	var bucket string
	switch {
	case v >= 70 && m.Weight <= s.OverweightThreshold:
		bucket = BucketReinforce
	case v >= 50:
		bucket = BucketHold
	case v >= 35:
		bucket = BucketWatch
	default:
		bucket = BucketReview
	}
	return &v, &bucket
}

// ScoreReasons returns the rules of the signals concerning an asset (also as second asset of a duplicate),
// without repetition
func ScoreReasons(assetID string, signals []Signal) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range signals {
		match := s.AssetID != nil && *s.AssetID == assetID
		if b, ok := s.Params["asset_b"].(string); ok && b == assetID {
			match = true
		}
		if match && !seen[s.Rule] {
			seen[s.Rule] = true
			out = append(out, s.Rule)
		}
	}
	return out
}
