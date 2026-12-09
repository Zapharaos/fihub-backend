package handlers_test

import (
	"encoding/json"
	"net/http"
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

func setPortfolioClient(t *testing.T, user string, authenticated bool, assetID uuid.UUID, year string) *mocks.MockPortfolioServiceClient {
	ctrl := gomock.NewController(t)
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(user, authenticated).AnyTimes()
	m.EXPECT().ParseParamUUID(gomock.Any(), gomock.Any(), "id").Return(assetID, true).AnyTimes()
	m.EXPECT().ParseParamString(gomock.Any(), gomock.Any(), "year").Return(year, true).AnyTimes()
	handlers.ReplaceGlobals(m)
	pc := mocks.NewMockPortfolioServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithPortfolioClient(pc)))
	return pc
}

func decodeJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	return out
}

func TestPortfolioHandlersRequireAuthentication(t *testing.T) {
	setPortfolioClient(t, "", false, uuid.New(), "2024")
	for _, h := range []http.HandlerFunc{handlers.GetPortfolioStatus, handlers.RefreshPortfolio, handlers.GetPortfolioPositions,
		handlers.GetPortfolioAssetPosition, handlers.GetPortfolioSeries, handlers.GetPortfolioAllocation,
		handlers.GetPortfolioPerformance, handlers.GetPortfolioTopFlop, handlers.GetPortfolioIncome, handlers.GetPortfolioTaxReport} {
		resp := serve(h, "GET", "/portfolio", nil, "")
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	}
}

func TestGetPortfolioStatusAndRefresh(t *testing.T) {
	user := uuid.NewString()
	pc := setPortfolioClient(t, user, true, uuid.New(), "2024")
	pc.EXPECT().GetStatus(gomock.Any(), &matcher{func(x any) bool { return x.(*portfoliopb.GetStatusRequest).GetUserId() == user }}).
		Return(&portfoliopb.GetStatusResponse{BaseCurrency: "EUR", AsOf: "2024-01-10"}, nil)
	resp := serve(handlers.GetPortfolioStatus, "GET", "/portfolio/status", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, "2024-01-10", body["as_of"])
	assert.Equal(t, false, body["pending"], "false is not omitted")

	pc.EXPECT().Refresh(gomock.Any(), gomock.Any()).Return(&portfoliopb.RefreshResponse{Queued: true}, nil)
	resp = serve(handlers.RefreshPortfolio, "POST", "/portfolio/refresh", nil, "")
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	assert.Equal(t, true, decodeJSON(t, resp)["queued"])

	pc.EXPECT().GetStatus(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "boom"))
	resp = serve(handlers.GetPortfolioStatus, "GET", "/portfolio/status", nil, "")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
	pc.EXPECT().Refresh(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "boom"))
	resp = serve(handlers.RefreshPortfolio, "POST", "/portfolio/refresh", nil, "")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestGetPortfolioPositions(t *testing.T) {
	user, a1, a2 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	assetID := uuid.New()
	pc := setPortfolioClient(t, user, true, assetID, "2024")
	pc.EXPECT().GetPositions(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.GetPositionsRequest)
		return req.GetUserId() == user && req.GetDate() == "2024-01-05" && len(req.GetAccountIds()) == 2
	}}).Return(&portfoliopb.GetPositionsResponse{Date: "2024-01-05", BaseCurrency: "EUR",
		Positions: []*portfoliopb.Position{{AssetId: assetID.String(), Symbol: "CW8", Quantity: "2",
			Accounts: []*portfoliopb.PositionAccount{{AccountId: a1, Quantity: "2"}}}},
		Totals: &portfoliopb.PositionTotals{MarketValue: "200"}}, nil)
	resp := serve(handlers.GetPortfolioPositions, "GET", "/portfolio/positions?date=2024-01-05&account_id="+a1+"&account_id="+a2, nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, "200", body["totals"].(map[string]any)["market_value"])
	position := body["positions"].([]any)[0].(map[string]any)
	assert.Equal(t, "CW8", position["symbol"])
	assert.Len(t, position["accounts"], 1)

	pc.EXPECT().GetPositions(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "date-invalid"))
	resp = serve(handlers.GetPortfolioPositions, "GET", "/portfolio/positions?date=x", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, readBody(t, resp), "date-invalid")

	pc.EXPECT().GetAssetPosition(gomock.Any(), &matcher{func(x any) bool {
		return x.(*portfoliopb.GetAssetPositionRequest).GetAssetId() == assetID.String()
	}}).Return(&portfoliopb.GetAssetPositionResponse{Position: &portfoliopb.Position{Symbol: "CW8"},
		History: []*portfoliopb.CostPoint{{Date: "2024-01-01", AverageCost: "100"}}}, nil)
	resp = serve(handlers.GetPortfolioAssetPosition, "GET", "/portfolio/positions/"+assetID.String(), nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body = decodeJSON(t, resp)
	assert.Equal(t, "CW8", body["position"].(map[string]any)["symbol"])
	assert.Len(t, body["history"], 1)

	pc.EXPECT().GetAssetPosition(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "asset-not-found"))
	resp = serve(handlers.GetPortfolioAssetPosition, "GET", "/portfolio/positions/"+assetID.String(), nil, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestGetPortfolioSeriesAndAllocation(t *testing.T) {
	pc := setPortfolioClient(t, uuid.NewString(), true, uuid.New(), "2024")
	pc.EXPECT().GetValueSeries(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.GetValueSeriesRequest)
		return req.GetGroupBy() == "asset_class" && req.GetGranularity() == "week" && req.GetFrom() == "2024-01-01"
	}}).Return(&portfoliopb.GetValueSeriesResponse{GroupBy: "asset_class", Series: []*portfoliopb.Series{{Key: "etf",
		Points: []*portfoliopb.SeriesPoint{{Date: "2024-01-07", Value: "10"}}}}}, nil)
	resp := serve(handlers.GetPortfolioSeries, "GET", "/portfolio/series?group_by=asset_class&granularity=week&from=2024-01-01", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	point := body["series"].([]any)[0].(map[string]any)["points"].([]any)[0].(map[string]any)
	assert.Equal(t, "10", point["value"])
	_, hasCost := point["cost_basis"]
	assert.False(t, hasCost, "only on the total series")

	pc.EXPECT().GetValueSeries(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "group-by-invalid"))
	resp = serve(handlers.GetPortfolioSeries, "GET", "/portfolio/series?group_by=x", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	pc.EXPECT().GetAllocation(gomock.Any(), &matcher{func(x any) bool {
		return x.(*portfoliopb.GetAllocationRequest).GetGroupBy() == "currency"
	}}).Return(&portfoliopb.GetAllocationResponse{Total: "10", Items: []*portfoliopb.AllocationItem{{Key: "EUR", Weight: "100"}}}, nil)
	resp = serve(handlers.GetPortfolioAllocation, "GET", "/portfolio/allocation?group_by=currency", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "100", decodeJSON(t, resp)["items"].([]any)[0].(map[string]any)["weight"])

	pc.EXPECT().GetAllocation(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "boom"))
	resp = serve(handlers.GetPortfolioAllocation, "GET", "/portfolio/allocation", nil, "")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)
}

func TestGetPortfolioPerformance(t *testing.T) {
	benchmark := uuid.NewString()
	pc := setPortfolioClient(t, uuid.NewString(), true, uuid.New(), "2024")
	xirr := "0.12"
	pc.EXPECT().GetPerformance(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.GetPerformanceRequest)
		return req.GetPeriod() == "1Y" && req.GetBenchmarkAssetId() == benchmark
	}}).Return(&portfoliopb.GetPerformanceResponse{Period: "1Y", Twr: "0.1", Xirr: &xirr,
		Benchmark: &portfoliopb.Benchmark{Symbol: "CW8", Twr: "0.08"},
		Points:    []*portfoliopb.PerformancePoint{{Date: "2024-01-01", Twr: "0"}}}, nil)
	resp := serve(handlers.GetPortfolioPerformance, "GET", "/portfolio/performance?period=1Y&benchmark_asset_id="+benchmark, nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, "0.1", body["twr"])
	assert.Equal(t, "0.12", body["xirr"])
	assert.Equal(t, "CW8", body["benchmark"].(map[string]any)["symbol"])
	assert.Nil(t, body["benchmark"].(map[string]any)["xirr"])

	pc.EXPECT().GetPerformance(gomock.Any(), gomock.Any()).Return(&portfoliopb.GetPerformanceResponse{Twr: "0"}, nil)
	resp = serve(handlers.GetPortfolioPerformance, "GET", "/portfolio/performance", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body = decodeJSON(t, resp)
	assert.Nil(t, body["xirr"])
	assert.Nil(t, body["benchmark"])

	pc.EXPECT().GetPerformance(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "period-invalid"))
	resp = serve(handlers.GetPortfolioPerformance, "GET", "/portfolio/performance?period=2W", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestGetPortfolioTopFlopAndIncome(t *testing.T) {
	pc := setPortfolioClient(t, uuid.NewString(), true, uuid.New(), "2024")
	pc.EXPECT().GetTopFlop(gomock.Any(), &matcher{func(x any) bool { return x.(*portfoliopb.GetTopFlopRequest).GetLimit() == 3 }}).
		Return(&portfoliopb.GetTopFlopResponse{Top: []*portfoliopb.Contribution{{Symbol: "BTC", Gain: "10"}}}, nil)
	resp := serve(handlers.GetPortfolioTopFlop, "GET", "/portfolio/top-flop?limit=3", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Len(t, body["top"], 1)
	assert.Len(t, body["flop"], 0)

	resp = serve(handlers.GetPortfolioTopFlop, "GET", "/portfolio/top-flop?limit=x", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, readBody(t, resp), "limit-invalid")
	pc.EXPECT().GetTopFlop(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "boom"))
	resp = serve(handlers.GetPortfolioTopFlop, "GET", "/portfolio/top-flop", nil, "")
	assert.Equal(t, http.StatusInternalServerError, resp.StatusCode)

	pc.EXPECT().GetIncome(gomock.Any(), gomock.Any()).Return(&portfoliopb.GetIncomeResponse{
		Months: []*portfoliopb.IncomeMonth{{Month: "2024-01", Dividends: "5", Total: "5"}}, Totals: &portfoliopb.IncomeMonth{Total: "5"}}, nil)
	resp = serve(handlers.GetPortfolioIncome, "GET", "/portfolio/income", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body = decodeJSON(t, resp)
	assert.Equal(t, "5", body["totals"].(map[string]any)["total"])
	pc.EXPECT().GetIncome(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "date-invalid"))
	resp = serve(handlers.GetPortfolioIncome, "GET", "/portfolio/income?from=x", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestGetPortfolioTaxReport(t *testing.T) {
	pc := setPortfolioClient(t, uuid.NewString(), true, uuid.New(), "2024")
	ceiling := "150000"
	pc.EXPECT().GetTaxReport(gomock.Any(), &matcher{func(x any) bool { return x.(*portfoliopb.GetTaxReportRequest).GetYear() == 2024 }}).
		Return(&portfoliopb.GetTaxReportResponse{Year: 2024, Currency: "EUR",
			Crypto:     &portfoliopb.CryptoTax{Exempt: true, Disposals: []*portfoliopb.CryptoDisposal{{Gain: "1"}}},
			Securities: &portfoliopb.SecuritiesTax{Net: "10", Disposals: []*portfoliopb.SecuritiesDisposal{{Gain: "10"}}},
			Wrappers:   []*portfoliopb.Wrapper{{Type: "pea", Ceiling: &ceiling}}}, nil)
	resp := serve(handlers.GetPortfolioTaxReport, "GET", "/portfolio/tax/2024", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, true, body["crypto"].(map[string]any)["exempt"])
	assert.Equal(t, "10", body["securities"].(map[string]any)["net"])
	assert.Equal(t, "150000", body["wrappers"].([]any)[0].(map[string]any)["ceiling"])
	assert.Len(t, body["warnings"], 0)

	pc.EXPECT().GetTaxReport(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "tax-year-invalid"))
	resp = serve(handlers.GetPortfolioTaxReport, "GET", "/portfolio/tax/2024", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	setPortfolioClient(t, uuid.NewString(), true, uuid.New(), "abc")
	resp = serve(handlers.GetPortfolioTaxReport, "GET", "/portfolio/tax/abc", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, readBody(t, resp), "tax-year-invalid")
}
