package service

import (
	"context"
	"strings"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/insights"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// insights returns the analysis builder
func (s *Service) insights() *insights.Builder {
	b := s.Insights
	if b == nil {
		b = insights.New()
	}
	if s.FX != nil || s.Now != nil {
		cp := *b
		if s.FX != nil {
			cp.FX = s.FX
		}
		if s.Now != nil {
			cp.Now = s.Now
		}
		b = &cp
	}
	return b
}

// analysisStore returns the analysis storage (Unavailable when not set up)
func analysisStore(b *insights.Builder) (insights.Repository, error) {
	if b.Store == nil || b.Store() == nil {
		return nil, status.Error(codes.Unavailable, "analysis-unavailable")
	}
	return b.Store(), nil
}

// analysisContext parses the common parameters and loads the context of an analysis
func (s *Service) analysisContext(ctx context.Context, user string, accountIDs []string, date string) (*insights.Builder, insights.Context, error) {
	b := s.insights()
	userID, err := parseUser(user)
	if err != nil {
		return b, insights.Context{}, err
	}
	accounts, err := parseAccounts(accountIDs)
	if err != nil {
		return b, insights.Context{}, err
	}
	day, err := parseDay(date)
	if err != nil {
		return b, insights.Context{}, err
	}
	c, err := b.Load(ctx, userID, accounts, day)
	if err != nil {
		return b, c, internal(err, "Failed to load the analysis")
	}
	return b, c, nil
}

// GetAnalysisPositions implements the GetAnalysisPositions RPC method: the metrics of each held position
func (s *Service) GetAnalysisPositions(ctx context.Context, req *portfoliopb.GetAnalysisPositionsRequest) (*portfoliopb.GetAnalysisPositionsResponse, error) {
	period := strings.ToUpper(req.GetPeriod())
	if period == "" {
		period = analysis.Period1Y
	}
	response := &portfoliopb.GetAnalysisPositionsResponse{Period: period, Items: []*portfoliopb.AnalysisPosition{}}
	if _, err := analysis.PeriodBase(period, s.now(), s.now()); err != nil {
		return response, invalid(err)
	}
	b, c, err := s.analysisContext(ctx, req.GetUserId(), req.GetAccountIds(), req.GetDate())
	if err != nil {
		return response, err
	}
	response.Date, response.BaseCurrency = dayString(c.End), c.Base
	in, err := b.Input(ctx, c, period)
	if err != nil {
		return response, internal(err, "Failed to build the analysis")
	}
	var signals []analysis.Signal
	if store := b.Store; store != nil && store() != nil {
		if signals, err = store().Signals(ctx, c.UserID); err != nil {
			return response, internal(err, "Failed to get the signals")
		}
	}
	for _, m := range analysis.ComputePositions(in, c.Settings) {
		m.ScoreReasons = analysis.ScoreReasons(m.AssetID, signals)
		response.Items = append(response.Items, mappers.AnalysisPositionToProto(m))
	}
	return response, nil
}

// GetAnalysisPortfolio implements the GetAnalysisPortfolio RPC method: the portfolio metrics over 1 year
func (s *Service) GetAnalysisPortfolio(ctx context.Context, req *portfoliopb.GetAnalysisPortfolioRequest) (*portfoliopb.GetAnalysisPortfolioResponse, error) {
	b, c, err := s.analysisContext(ctx, req.GetUserId(), req.GetAccountIds(), req.GetDate())
	if err != nil {
		return &portfoliopb.GetAnalysisPortfolioResponse{}, err
	}
	in, err := b.Input(ctx, c, analysis.Period1Y)
	if err != nil {
		return &portfoliopb.GetAnalysisPortfolioResponse{}, internal(err, "Failed to build the analysis")
	}
	report := analysis.ComputePortfolio(in, c.Settings)
	report.Date, report.BaseCurrency = dayString(c.End), c.Base
	return mappers.AnalysisPortfolioToProto(report), nil
}

// GetAnalysisSignals implements the GetAnalysisSignals RPC method: the stored signals of the last evaluation
func (s *Service) GetAnalysisSignals(ctx context.Context, req *portfoliopb.GetAnalysisSignalsRequest) (*portfoliopb.GetAnalysisSignalsResponse, error) {
	response := &portfoliopb.GetAnalysisSignalsResponse{Items: []*portfoliopb.AnalysisSignal{}}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return response, err
	}
	wanted := map[string]bool{}
	for _, sev := range req.GetSeverities() {
		sev = strings.ToLower(sev)
		if !analysis.ValidSeverity(sev) {
			return response, invalid(analysis.ErrSeverityInvalid)
		}
		wanted[sev] = true
	}
	store, err := analysisStore(s.insights())
	if err != nil {
		return response, err
	}
	signals, err := store.Signals(ctx, userID)
	if err != nil {
		return response, internal(err, "Failed to get the signals")
	}
	for _, sg := range signals {
		if len(wanted) == 0 || wanted[sg.Severity] {
			response.Items = append(response.Items, mappers.AnalysisSignalToProto(sg))
		}
	}
	return response, nil
}

// GetAnalysisSettings implements the GetAnalysisSettings RPC method
func (s *Service) GetAnalysisSettings(ctx context.Context, req *portfoliopb.GetAnalysisSettingsRequest) (*portfoliopb.AnalysisSettings, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	store, err := analysisStore(s.insights())
	if err != nil {
		return nil, err
	}
	settings, err := store.Settings(ctx, userID)
	if err != nil {
		return nil, internal(err, "Failed to get the analysis settings")
	}
	return mappers.AnalysisSettingsToProto(settings), nil
}

// UpdateAnalysisSettings implements the UpdateAnalysisSettings RPC method (thresholds in (0, 1]); the signals are
// evaluated again with the new thresholds
func (s *Service) UpdateAnalysisSettings(ctx context.Context, req *portfoliopb.UpdateAnalysisSettingsRequest) (*portfoliopb.AnalysisSettings, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	settings := mappers.AnalysisSettingsFromProto(req.GetSettings())
	if err := settings.Validate(); err != nil {
		return nil, invalid(err)
	}
	b := s.insights()
	store, err := analysisStore(b)
	if err != nil {
		return nil, err
	}
	if err := store.SaveSettings(ctx, userID, settings); err != nil {
		return nil, internal(err, "Failed to save the analysis settings")
	}
	b.AfterRecompute(ctx, userID)
	return mappers.AnalysisSettingsToProto(settings), nil
}

// GetAnalysisBenchmarks implements the GetAnalysisBenchmarks RPC method: the benchmark indices and the benchmark
// of each asset of the user (override or default)
func (s *Service) GetAnalysisBenchmarks(ctx context.Context, req *portfoliopb.GetAnalysisBenchmarksRequest) (*portfoliopb.GetAnalysisBenchmarksResponse, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	b := s.insights()
	store, err := analysisStore(b)
	if err != nil {
		return nil, err
	}
	indices, err := store.BenchmarkIndices(ctx)
	if err != nil {
		return nil, internal(err, "Failed to get the benchmarks")
	}
	overrides, err := store.Overrides(ctx, userID)
	if err != nil {
		return nil, internal(err, "Failed to get the benchmarks")
	}
	catalog, err := b.Repository().Catalog(ctx, userID)
	if err != nil {
		return nil, internal(err, "Failed to get the assets")
	}
	report := analysis.BenchmarksReport{Indices: []analysis.BenchmarkIndex{}, Overrides: []analysis.BenchmarkOverride{}}
	for _, i := range indices {
		report.Indices = append(report.Indices, analysis.BenchmarkIndex{AssetID: i.ID.String(), Symbol: i.Symbol, Name: i.Name})
	}
	resolved := insights.ResolveBenchmarks(catalog.Assets, indices, overrides)
	for _, a := range catalog.Assets {
		if a.Type == models.AssetCash {
			continue
		}
		o := analysis.BenchmarkOverride{AssetID: a.ID.String(), IsDefault: true}
		if _, ok := overrides[a.ID]; ok {
			o.IsDefault = false
		}
		if bench, ok := resolved[a.ID]; ok {
			id := bench.ID.String()
			o.BenchmarkAssetID = &id
		}
		report.Overrides = append(report.Overrides, o)
	}
	return mappers.AnalysisBenchmarksToProto(report), nil
}

// SetAnalysisBenchmark implements the SetAnalysisBenchmark RPC method: the benchmark of an asset (empty: default)
func (s *Service) SetAnalysisBenchmark(ctx context.Context, req *portfoliopb.SetAnalysisBenchmarkRequest) (*portfoliopb.SetAnalysisBenchmarkResponse, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	assetID, err := uuid.Parse(req.GetAssetId())
	if err != nil {
		return nil, invalid(models.ErrAssetInvalid)
	}
	b := s.insights()
	store, err := analysisStore(b)
	if err != nil {
		return nil, err
	}
	var benchmark *uuid.UUID
	if req.BenchmarkAssetId != nil && *req.BenchmarkAssetId != "" {
		id, err := uuid.Parse(*req.BenchmarkAssetId)
		if err != nil {
			return nil, invalid(ErrBenchmarkInvalid)
		}
		indices, err := store.BenchmarkIndices(ctx)
		if err != nil {
			return nil, internal(err, "Failed to get the benchmarks")
		}
		found := false
		for _, i := range indices {
			found = found || i.ID == id
		}
		if !found {
			return nil, invalid(ErrBenchmarkInvalid)
		}
		benchmark = &id
	}
	if _, found, err := b.Repository().Asset(ctx, assetID); err != nil {
		return nil, internal(err, "Failed to get the asset")
	} else if !found {
		return nil, status.Error(codes.NotFound, models.ErrAssetNotFound.Error())
	}
	if err := store.SetOverride(ctx, userID, assetID, benchmark); err != nil {
		return nil, internal(err, "Failed to save the benchmark")
	}
	b.AfterRecompute(ctx, userID)
	o := analysis.BenchmarkOverride{AssetID: assetID.String(), IsDefault: benchmark == nil}
	if benchmark != nil {
		id := benchmark.String()
		o.BenchmarkAssetID = &id
	} else if indices, err := store.BenchmarkIndices(ctx); err == nil {
		asset, _, _ := b.Repository().Asset(ctx, assetID)
		if bench, ok := insights.ResolveBenchmarks([]portfolio.Asset{asset}, indices, nil)[assetID]; ok {
			id := bench.ID.String()
			o.BenchmarkAssetID = &id
		}
	}
	return &portfoliopb.SetAnalysisBenchmarkResponse{Override: mappers.AnalysisOverrideToProto(o)}, nil
}
