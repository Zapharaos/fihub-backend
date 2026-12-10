package handlers_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func setAnalysisClient(t *testing.T, user string, authenticated bool, assetID uuid.UUID) *mocks.MockPortfolioServiceClient {
	ctrl := gomock.NewController(t)
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(user, authenticated).AnyTimes()
	m.EXPECT().ParseParamUUID(gomock.Any(), gomock.Any(), "asset_id").Return(assetID, true).AnyTimes()
	handlers.ReplaceGlobals(m)
	pc := mocks.NewMockPortfolioServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithPortfolioClient(pc)))
	return pc
}

func f(v float64) *float64 { return &v }

func TestAnalysisHandlersRequireAuthentication(t *testing.T) {
	setAnalysisClient(t, "", false, uuid.New())
	for _, h := range []http.HandlerFunc{handlers.GetAnalysisPositions, handlers.GetAnalysisPortfolio, handlers.GetAnalysisSignals,
		handlers.GetAnalysisSettings, handlers.UpdateAnalysisSettings, handlers.GetAnalysisBenchmarks, handlers.SetAnalysisBenchmark} {
		resp := serve(h, "GET", "/analysis", nil, "")
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	}
}

func TestGetAnalysisPositions(t *testing.T) {
	user, a1 := uuid.NewString(), uuid.NewString()
	pc := setAnalysisClient(t, user, true, uuid.New())
	score, bucket := int32(72), "hold"
	pc.EXPECT().GetAnalysisPositions(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.GetAnalysisPositionsRequest)
		return req.GetUserId() == user && req.GetPeriod() == "6M" && req.GetDate() == "2026-12-10" && len(req.GetAccountIds()) == 1
	}}).Return(&portfoliopb.GetAnalysisPositionsResponse{Date: "2026-12-10", Period: "6M", BaseCurrency: "EUR",
		Items: []*portfoliopb.AnalysisPosition{
			{AssetId: "x", Symbol: "AIR.PA", MarketValue: 12000, Twr: 0.21, Xirr: f(0.19), Score: &score, Bucket: &bucket,
				Benchmark: &portfoliopb.AnalysisBenchmarkRef{Symbol: "^FCHI", Name: "CAC 40", Twr: 0.08}, ExcessReturn: f(0.13),
				Sparkline: []float64{100, 101.2}, ScoreReasons: []string{"overweight"},
				ScoreBreakdown: []*portfoliopb.AnalysisScoreComponent{{Key: "trend", Value: f(0.02), Points: 9, MaxPoints: 15, DetailKey: "analysis.score.trend"},
					{Key: "risk_adjusted", Points: 10, MaxPoints: 20, DetailKey: "analysis.score.risk_adjusted"}}},
			{AssetId: "y", Symbol: "BTC"},
		}}, nil)
	resp := serve(handlers.GetAnalysisPositions, "GET", "/analysis/positions?period=6M&date=2026-12-10&account_id="+a1, nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, "6M", body["period"])
	items := body["items"].([]any)
	require.Len(t, items, 2)
	first, second := items[0].(map[string]any), items[1].(map[string]any)
	assert.Equal(t, 0.19, first["xirr"])
	assert.Equal(t, float64(72), first["score"])
	assert.Equal(t, "hold", first["bucket"])
	assert.Equal(t, "CAC 40", first["benchmark"].(map[string]any)["name"])
	for _, k := range []string{"xirr", "benchmark", "excess_return", "beta", "sharpe", "sortino", "yield_on_cost", "score", "bucket"} {
		v, present := second[k]
		assert.True(t, present, k)
		assert.Nil(t, v, k)
	}
	assert.Equal(t, []any{}, second["sparkline"])
	assert.Equal(t, []any{}, second["score_breakdown"])
	assert.Equal(t, []any{}, second["score_reasons"])
	assert.Equal(t, []any{"overweight"}, first["score_reasons"])
	parts := first["score_breakdown"].([]any)
	require.Len(t, parts, 2)
	assert.Equal(t, map[string]any{"key": "trend", "value": 0.02, "points": float64(9), "max_points": float64(15),
		"detail_key": "analysis.score.trend"}, parts[0])
	assert.Nil(t, parts[1].(map[string]any)["value"])
	assert.Equal(t, float64(0), second["weight"], "zero not omitted")

	pc.EXPECT().GetAnalysisPositions(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "period-invalid"))
	resp = serve(handlers.GetAnalysisPositions, "GET", "/analysis/positions?period=2W", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestGetAnalysisPortfolio(t *testing.T) {
	user := uuid.NewString()
	pc := setAnalysisClient(t, user, true, uuid.New())
	pc.EXPECT().GetAnalysisPortfolio(gomock.Any(), gomock.Any()).Return(&portfoliopb.GetAnalysisPortfolioResponse{
		Date: "2026-12-10", BaseCurrency: "EUR", MarketValue: 66000, Cash: 1500, IdleCashRatio: 0.022,
		Concentration: &portfoliopb.AnalysisConcentration{Hhi: 0.11, Top1Weight: 0.18},
		Breakdowns:    &portfoliopb.AnalysisBreakdowns{AssetType: []*portfoliopb.AnalysisBreakdownItem{{Key: "stock", Weight: 0.6, Value: 39600}}},
		Correlations: &portfoliopb.AnalysisCorrelations{AssetIds: []string{"a"}, Symbols: []string{"AIR.PA"},
			Matrix: []*portfoliopb.AnalysisMatrixRow{{Values: []float64{1}}}},
		Duplicates:  []*portfoliopb.AnalysisDuplicate{{AssetA: "a", AssetB: "b", SymbolA: "CW8", SymbolB: "EWLD", Correlation: 0.98}},
		TargetDrift: []*portfoliopb.AnalysisTargetDrift{{Dimension: "asset_type", Key: "stock", Target: 0.5, Actual: 0.6, Drift: 0.1}},
	}, nil)
	resp := serve(handlers.GetAnalysisPortfolio, "GET", "/analysis/portfolio", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, 0.022, body["idle_cash_ratio"])
	assert.Nil(t, body["xirr"])
	assert.Equal(t, 0.11, body["concentration"].(map[string]any)["hhi"])
	bd := body["breakdowns"].(map[string]any)
	assert.Len(t, bd["asset_type"], 1)
	assert.Equal(t, []any{}, bd["country"])
	assert.Equal(t, []any{[]any{1.0}}, body["correlations"].(map[string]any)["matrix"])
	assert.Equal(t, "EWLD", body["duplicates"].([]any)[0].(map[string]any)["symbol_b"])
	assert.Equal(t, 0.1, body["target_drift"].([]any)[0].(map[string]any)["drift"])
}

func TestGetAnalysisSignals(t *testing.T) {
	user, asset := uuid.NewString(), uuid.NewString()
	pc := setAnalysisClient(t, user, true, uuid.New())
	pc.EXPECT().GetAnalysisSignals(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.GetAnalysisSignalsRequest)
		return len(req.GetSeverities()) == 2
	}}).Return(&portfoliopb.GetAnalysisSignalsResponse{Items: []*portfoliopb.AnalysisSignal{
		{Id: "s1", AssetId: &asset, Rule: "underperformance", Severity: "critical", TitleKey: "analysis.signals.underperformance.title",
			ParamsJson: `{"excess_12m":-0.14,"benchmark":"CAC 40"}`, CreatedAt: "2026-12-10T10:00:00Z", Date: "2026-12-10"},
	}}, nil)
	resp := serve(handlers.GetAnalysisSignals, "GET", "/analysis/signals?severity=critical&severity=warning", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	item := decodeJSON(t, resp)["items"].([]any)[0].(map[string]any)
	assert.Equal(t, asset, item["asset_id"])
	assert.Nil(t, item["account_id"])
	assert.Equal(t, -0.14, item["params"].(map[string]any)["excess_12m"])
	assert.Equal(t, "2026-12-10", item["date"])
}

func TestAnalysisSettingsHandlers(t *testing.T) {
	user := uuid.NewString()
	pc := setAnalysisClient(t, user, true, uuid.New())
	settings := &portfoliopb.AnalysisSettings{UnderperfThreshold: 0.1, OverweightThreshold: 0.15, DrawdownThreshold: 0.3,
		DuplicateCorrelation: 0.95, OutperfThreshold: 0.15, IdleCashThreshold: 0.05, NotifyCritical: false}
	pc.EXPECT().GetAnalysisSettings(gomock.Any(), gomock.Any()).Return(settings, nil)
	resp := serve(handlers.GetAnalysisSettings, "GET", "/analysis/settings", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, false, body["notify_critical"])
	assert.Equal(t, 0.95, body["duplicate_correlation"])

	resp = serve(handlers.UpdateAnalysisSettings, "PUT", "/analysis/settings", strings.NewReader("{"), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	resp = serve(handlers.UpdateAnalysisSettings, "PUT", "/analysis/settings", strings.NewReader(`{"underperf_threshold":2}`), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	pc.EXPECT().UpdateAnalysisSettings(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.UpdateAnalysisSettingsRequest)
		return req.GetUserId() == user && req.GetSettings().GetOverweightThreshold() == 0.2
	}}).Return(settings, nil)
	resp = serve(handlers.UpdateAnalysisSettings, "PUT", "/analysis/settings", strings.NewReader(`{"underperf_threshold":0.1,
		"overweight_threshold":0.2,"drawdown_threshold":0.3,"duplicate_correlation":0.95,"outperf_threshold":0.15,
		"idle_cash_threshold":0.05,"notify_critical":true}`), "application/json")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestAnalysisBenchmarkHandlers(t *testing.T) {
	user, assetID, bench := uuid.NewString(), uuid.New(), uuid.NewString()
	pc := setAnalysisClient(t, user, true, assetID)
	pc.EXPECT().GetAnalysisBenchmarks(gomock.Any(), gomock.Any()).Return(&portfoliopb.GetAnalysisBenchmarksResponse{
		Indices:   []*portfoliopb.AnalysisBenchmarkIndex{{AssetId: bench, Symbol: "^FCHI", Name: "CAC 40"}},
		Overrides: []*portfoliopb.AnalysisBenchmarkOverride{{AssetId: assetID.String(), BenchmarkAssetId: &bench, IsDefault: true}},
	}, nil)
	resp := serve(handlers.GetAnalysisBenchmarks, "GET", "/analysis/benchmarks", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, "^FCHI", body["indices"].([]any)[0].(map[string]any)["symbol"])
	assert.Equal(t, true, body["overrides"].([]any)[0].(map[string]any)["is_default"])

	pc.EXPECT().SetAnalysisBenchmark(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.SetAnalysisBenchmarkRequest)
		return req.GetAssetId() == assetID.String() && req.BenchmarkAssetId == nil
	}}).Return(&portfoliopb.SetAnalysisBenchmarkResponse{Override: &portfoliopb.AnalysisBenchmarkOverride{AssetId: assetID.String(), IsDefault: true}}, nil)
	resp = serve(handlers.SetAnalysisBenchmark, "PUT", "/analysis/benchmarks/x", strings.NewReader(`{"benchmark_asset_id":null}`), "application/json")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body = decodeJSON(t, resp)
	assert.Nil(t, body["benchmark_asset_id"])
	assert.Equal(t, true, body["is_default"])

	pc.EXPECT().SetAnalysisBenchmark(gomock.Any(), &matcher{func(x any) bool {
		return x.(*portfoliopb.SetAnalysisBenchmarkRequest).GetBenchmarkAssetId() == bench
	}}).Return(nil, status.Error(codes.NotFound, "asset-not-found"))
	resp = serve(handlers.SetAnalysisBenchmark, "PUT", "/analysis/benchmarks/x", strings.NewReader(`{"benchmark_asset_id":"`+bench+`"}`), "application/json")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	resp = serve(handlers.SetAnalysisBenchmark, "PUT", "/analysis/benchmarks/x", strings.NewReader("{"), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}
