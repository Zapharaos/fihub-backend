package mappers

import (
	"encoding/json"

	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis"
)

// The portfolio analysis types (internal/analysis) carry the JSON contract; these mappers convert them to and from
// the portfolio service messages.

func optInt(v *int) *int32 {
	if v == nil {
		return nil
	}
	x := int32(*v)
	return &x
}

func intOpt(v *int32) *int {
	if v == nil {
		return nil
	}
	x := int(*v)
	return &x
}

// AnalysisPositionToProto converts position metrics
func AnalysisPositionToProto(m analysis.PositionMetrics) *portfoliopb.AnalysisPosition {
	p := &portfoliopb.AnalysisPosition{AssetId: m.AssetID, Symbol: m.Symbol, Name: m.Name, AssetType: m.AssetType,
		Country: m.Country, MarketValue: m.MarketValue, Weight: m.Weight, CostBasis: m.CostBasis,
		UnrealizedPnl: m.UnrealizedPnl, UnrealizedPnlPct: m.UnrealizedPnlPct, RealizedPnl: m.RealizedPnl,
		Income: m.Income, Fees: m.Fees, Twr: m.TWR, Xirr: m.XIRR, TotalReturn: m.TotalReturn,
		ExcessReturn: m.ExcessReturn, Volatility: m.Volatility, MaxDrawdown: m.MaxDrawdown,
		DrawdownFromHigh: m.DrawdownFromHigh, Beta: m.Beta, Sharpe: m.Sharpe, Sortino: m.Sortino,
		YieldOnCost: m.YieldOnCost, Contribution: m.Contribution, RiskContribution: m.RiskContribution,
		Score: optInt(m.Score), Bucket: m.Bucket, Sparkline: m.Sparkline, ScoreReasons: m.ScoreReasons}
	for _, c := range m.ScoreBreakdown {
		p.ScoreBreakdown = append(p.ScoreBreakdown, &portfoliopb.AnalysisScoreComponent{Key: c.Key, Value: c.Value,
			Points: int32(c.Points), MaxPoints: int32(c.MaxPoints), DetailKey: c.DetailKey})
	}
	if m.Benchmark != nil {
		p.Benchmark = &portfoliopb.AnalysisBenchmarkRef{AssetId: m.Benchmark.AssetID, Symbol: m.Benchmark.Symbol,
			Name: m.Benchmark.Name, Twr: m.Benchmark.TWR}
	}
	return p
}

// AnalysisPositionFromProto converts position metrics
func AnalysisPositionFromProto(p *portfoliopb.AnalysisPosition) analysis.PositionMetrics {
	m := analysis.PositionMetrics{AssetID: p.GetAssetId(), Symbol: p.GetSymbol(), Name: p.GetName(),
		AssetType: p.GetAssetType(), Country: p.GetCountry(), MarketValue: p.GetMarketValue(), Weight: p.GetWeight(),
		CostBasis: p.GetCostBasis(), UnrealizedPnl: p.GetUnrealizedPnl(), UnrealizedPnlPct: p.GetUnrealizedPnlPct(),
		RealizedPnl: p.GetRealizedPnl(), Income: p.GetIncome(), Fees: p.GetFees(), TWR: p.GetTwr(), XIRR: p.Xirr,
		TotalReturn: p.GetTotalReturn(), ExcessReturn: p.ExcessReturn, Volatility: p.GetVolatility(),
		MaxDrawdown: p.GetMaxDrawdown(), DrawdownFromHigh: p.GetDrawdownFromHigh(), Beta: p.Beta, Sharpe: p.Sharpe,
		Sortino: p.Sortino, YieldOnCost: p.YieldOnCost, Contribution: p.GetContribution(),
		RiskContribution: p.GetRiskContribution(), Score: intOpt(p.Score), Bucket: p.Bucket,
		Sparkline: p.GetSparkline()}
	if m.Sparkline == nil {
		m.Sparkline = []float64{}
	}
	m.ScoreReasons = append([]string{}, p.GetScoreReasons()...)
	m.ScoreBreakdown = make([]analysis.ScoreComponent, 0, len(p.GetScoreBreakdown()))
	for _, c := range p.GetScoreBreakdown() {
		m.ScoreBreakdown = append(m.ScoreBreakdown, analysis.ScoreComponent{Key: c.GetKey(), Value: c.Value,
			Points: int(c.GetPoints()), MaxPoints: int(c.GetMaxPoints()), DetailKey: c.GetDetailKey()})
	}
	if b := p.GetBenchmark(); b != nil {
		m.Benchmark = &analysis.BenchmarkRef{AssetID: b.GetAssetId(), Symbol: b.GetSymbol(), Name: b.GetName(), TWR: b.GetTwr()}
	}
	return m
}

// AnalysisPositionsFromProto converts the positions report
func AnalysisPositionsFromProto(r *portfoliopb.GetAnalysisPositionsResponse) analysis.PositionsReport {
	out := analysis.PositionsReport{Date: r.GetDate(), Period: r.GetPeriod(), BaseCurrency: r.GetBaseCurrency(),
		Items: make([]analysis.PositionMetrics, 0, len(r.GetItems()))}
	for _, p := range r.GetItems() {
		out.Items = append(out.Items, AnalysisPositionFromProto(p))
	}
	return out
}

func breakdownToProto(items []analysis.BreakdownItem) []*portfoliopb.AnalysisBreakdownItem {
	out := make([]*portfoliopb.AnalysisBreakdownItem, 0, len(items))
	for _, it := range items {
		out = append(out, &portfoliopb.AnalysisBreakdownItem{Key: it.Key, Weight: it.Weight, Value: it.Value})
	}
	return out
}

func breakdownFromProto(items []*portfoliopb.AnalysisBreakdownItem) []analysis.BreakdownItem {
	out := make([]analysis.BreakdownItem, 0, len(items))
	for _, it := range items {
		out = append(out, analysis.BreakdownItem{Key: it.GetKey(), Weight: it.GetWeight(), Value: it.GetValue()})
	}
	return out
}

// AnalysisPortfolioToProto converts the portfolio report
func AnalysisPortfolioToProto(r analysis.PortfolioReport) *portfoliopb.GetAnalysisPortfolioResponse {
	p := &portfoliopb.GetAnalysisPortfolioResponse{Date: r.Date, BaseCurrency: r.BaseCurrency, MarketValue: r.MarketValue,
		Cash: r.Cash, IdleCashRatio: r.IdleCashRatio, Twr: r.TWR, Xirr: r.XIRR, Volatility: r.Volatility,
		MaxDrawdown: r.MaxDrawdown, Sharpe: r.Sharpe,
		Concentration: &portfoliopb.AnalysisConcentration{Hhi: r.Concentration.HHI, Top1Weight: r.Concentration.Top1Weight,
			Top5Weight: r.Concentration.Top5Weight, EffectivePositions: r.Concentration.EffectivePositions},
		Breakdowns: &portfoliopb.AnalysisBreakdowns{AssetType: breakdownToProto(r.Breakdowns.AssetType),
			Country: breakdownToProto(r.Breakdowns.Country), Currency: breakdownToProto(r.Breakdowns.Currency),
			AccountType: breakdownToProto(r.Breakdowns.AccountType)},
		Correlations: &portfoliopb.AnalysisCorrelations{AssetIds: r.Correlations.AssetIDs, Symbols: r.Correlations.Symbols}}
	for _, row := range r.Correlations.Matrix {
		p.Correlations.Matrix = append(p.Correlations.Matrix, &portfoliopb.AnalysisMatrixRow{Values: row})
	}
	for _, d := range r.Duplicates {
		p.Duplicates = append(p.Duplicates, &portfoliopb.AnalysisDuplicate{AssetA: d.AssetA, AssetB: d.AssetB,
			SymbolA: d.SymbolA, SymbolB: d.SymbolB, Correlation: d.Correlation})
	}
	for _, d := range r.TargetDrift {
		p.TargetDrift = append(p.TargetDrift, &portfoliopb.AnalysisTargetDrift{Dimension: d.Dimension, Key: d.Key,
			Target: d.Target, Actual: d.Actual, Drift: d.Drift})
	}
	return p
}

// AnalysisPortfolioFromProto converts the portfolio report
func AnalysisPortfolioFromProto(p *portfoliopb.GetAnalysisPortfolioResponse) analysis.PortfolioReport {
	c, b, k := p.GetConcentration(), p.GetBreakdowns(), p.GetCorrelations()
	r := analysis.PortfolioReport{Date: p.GetDate(), BaseCurrency: p.GetBaseCurrency(), MarketValue: p.GetMarketValue(),
		Cash: p.GetCash(), IdleCashRatio: p.GetIdleCashRatio(), TWR: p.GetTwr(), XIRR: p.Xirr,
		Volatility: p.GetVolatility(), MaxDrawdown: p.GetMaxDrawdown(), Sharpe: p.Sharpe,
		Concentration: analysis.Concentration{HHI: c.GetHhi(), Top1Weight: c.GetTop1Weight(), Top5Weight: c.GetTop5Weight(),
			EffectivePositions: c.GetEffectivePositions()},
		Breakdowns: analysis.Breakdowns{AssetType: breakdownFromProto(b.GetAssetType()), Country: breakdownFromProto(b.GetCountry()),
			Currency: breakdownFromProto(b.GetCurrency()), AccountType: breakdownFromProto(b.GetAccountType())},
		Correlations: analysis.Correlations{AssetIDs: append([]string{}, k.GetAssetIds()...),
			Symbols: append([]string{}, k.GetSymbols()...), Matrix: [][]float64{}},
		Duplicates: []analysis.Duplicate{}, TargetDrift: []analysis.TargetDrift{}}
	for _, row := range k.GetMatrix() {
		r.Correlations.Matrix = append(r.Correlations.Matrix, append([]float64{}, row.GetValues()...))
	}
	for _, d := range p.GetDuplicates() {
		r.Duplicates = append(r.Duplicates, analysis.Duplicate{AssetA: d.GetAssetA(), AssetB: d.GetAssetB(),
			SymbolA: d.GetSymbolA(), SymbolB: d.GetSymbolB(), Correlation: d.GetCorrelation()})
	}
	for _, d := range p.GetTargetDrift() {
		r.TargetDrift = append(r.TargetDrift, analysis.TargetDrift{Dimension: d.GetDimension(), Key: d.GetKey(),
			Target: d.GetTarget(), Actual: d.GetActual(), Drift: d.GetDrift()})
	}
	return r
}

// AnalysisSignalToProto converts a signal
func AnalysisSignalToProto(s analysis.Signal) *portfoliopb.AnalysisSignal {
	params, _ := json.Marshal(s.Params)
	if s.Params == nil {
		params = []byte("{}")
	}
	return &portfoliopb.AnalysisSignal{Id: s.ID, AssetId: s.AssetID, AccountId: s.AccountID, Rule: s.Rule,
		Severity: s.Severity, TitleKey: s.TitleKey, ParamsJson: string(params), CreatedAt: s.CreatedAt, Date: s.Date}
}

// AnalysisSignalsFromProto converts the signals
func AnalysisSignalsFromProto(r *portfoliopb.GetAnalysisSignalsResponse) analysis.SignalsReport {
	out := analysis.SignalsReport{Items: make([]analysis.Signal, 0, len(r.GetItems()))}
	for _, s := range r.GetItems() {
		params := map[string]any{}
		_ = json.Unmarshal([]byte(s.GetParamsJson()), &params)
		if params == nil {
			params = map[string]any{}
		}
		out.Items = append(out.Items, analysis.Signal{ID: s.GetId(), AssetID: s.AssetId, AccountID: s.AccountId,
			Rule: s.GetRule(), Severity: s.GetSeverity(), TitleKey: s.GetTitleKey(), Params: params,
			CreatedAt: s.GetCreatedAt(), Date: s.GetDate()})
	}
	return out
}

// AnalysisSettingsToProto converts settings
func AnalysisSettingsToProto(s analysis.Settings) *portfoliopb.AnalysisSettings {
	return &portfoliopb.AnalysisSettings{UnderperfThreshold: s.UnderperfThreshold, OverweightThreshold: s.OverweightThreshold,
		DrawdownThreshold: s.DrawdownThreshold, DuplicateCorrelation: s.DuplicateCorrelation,
		OutperfThreshold: s.OutperfThreshold, IdleCashThreshold: s.IdleCashThreshold, NotifyCritical: s.NotifyCritical}
}

// AnalysisSettingsFromProto converts settings
func AnalysisSettingsFromProto(p *portfoliopb.AnalysisSettings) analysis.Settings {
	return analysis.Settings{UnderperfThreshold: p.GetUnderperfThreshold(), OverweightThreshold: p.GetOverweightThreshold(),
		DrawdownThreshold: p.GetDrawdownThreshold(), DuplicateCorrelation: p.GetDuplicateCorrelation(),
		OutperfThreshold: p.GetOutperfThreshold(), IdleCashThreshold: p.GetIdleCashThreshold(), NotifyCritical: p.GetNotifyCritical()}
}

// AnalysisOverrideToProto converts a benchmark override
func AnalysisOverrideToProto(o analysis.BenchmarkOverride) *portfoliopb.AnalysisBenchmarkOverride {
	return &portfoliopb.AnalysisBenchmarkOverride{AssetId: o.AssetID, BenchmarkAssetId: o.BenchmarkAssetID, IsDefault: o.IsDefault}
}

// AnalysisOverrideFromProto converts a benchmark override
func AnalysisOverrideFromProto(p *portfoliopb.AnalysisBenchmarkOverride) analysis.BenchmarkOverride {
	return analysis.BenchmarkOverride{AssetID: p.GetAssetId(), BenchmarkAssetID: p.BenchmarkAssetId, IsDefault: p.GetIsDefault()}
}

// AnalysisBenchmarksToProto converts the benchmarks
func AnalysisBenchmarksToProto(r analysis.BenchmarksReport) *portfoliopb.GetAnalysisBenchmarksResponse {
	p := &portfoliopb.GetAnalysisBenchmarksResponse{}
	for _, i := range r.Indices {
		p.Indices = append(p.Indices, &portfoliopb.AnalysisBenchmarkIndex{AssetId: i.AssetID, Symbol: i.Symbol, Name: i.Name})
	}
	for _, o := range r.Overrides {
		p.Overrides = append(p.Overrides, AnalysisOverrideToProto(o))
	}
	return p
}

// AnalysisBenchmarksFromProto converts the benchmarks
func AnalysisBenchmarksFromProto(p *portfoliopb.GetAnalysisBenchmarksResponse) analysis.BenchmarksReport {
	r := analysis.BenchmarksReport{Indices: []analysis.BenchmarkIndex{}, Overrides: []analysis.BenchmarkOverride{}}
	for _, i := range p.GetIndices() {
		r.Indices = append(r.Indices, analysis.BenchmarkIndex{AssetID: i.GetAssetId(), Symbol: i.GetSymbol(), Name: i.GetName()})
	}
	for _, o := range p.GetOverrides() {
		r.Overrides = append(r.Overrides, AnalysisOverrideFromProto(o))
	}
	return r
}
