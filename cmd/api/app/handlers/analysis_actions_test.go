package handlers_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestAnalysisActionsRequireAuthentication(t *testing.T) {
	setAnalysisClient(t, "", false, uuid.New())
	for _, h := range []http.HandlerFunc{handlers.SimulateSale, handlers.Rebalance, handlers.GetAllocationTargets, handlers.ReplaceAllocationTargets} {
		resp := serve(h, "POST", "/analysis", strings.NewReader("{}"), "application/json")
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	}
}

func TestSimulateSaleHandler(t *testing.T) {
	user, account, asset := uuid.NewString(), uuid.NewString(), uuid.NewString()
	pc := setAnalysisClient(t, user, true, uuid.New())

	resp := serve(handlers.SimulateSale, "POST", "/analysis/simulate-sale", strings.NewReader("{"), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	pc.EXPECT().SimulateSale(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.SimulateSaleRequest)
		return req.GetUserId() == user && req.GetAccountId() == account && req.GetAssetId() == asset && req.GetQuantity() == 10
	}}).Return(&portfoliopb.SimulateSaleResponse{Proceeds: 1500, FeesEstimate: 2, CostBasis: 1000, RealizedPnl: 498, NetProceeds: 1348.6,
		NewWeight: 0.12, Tax: &portfoliopb.SaleTax{Regime: "pfu", TaxableGain: 498, IncomeTax: 63.74, SocialCharges: 85.66, Total: 149.4,
			NotesKeys: []string{"analysis.tax.pfu"}}}, nil)
	resp = serve(handlers.SimulateSale, "POST", "/analysis/simulate-sale",
		strings.NewReader(`{"account_id":"`+account+`","asset_id":"`+asset+`","quantity":10}`), "application/json")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	assert.Equal(t, 1500.0, body["proceeds"])
	assert.Equal(t, 0.12, body["new_weight"])
	assert.NotContains(t, body, "quantity")
	tax := body["tax"].(map[string]any)
	assert.Equal(t, "pfu", tax["regime"])
	assert.Equal(t, []any{"analysis.tax.pfu"}, tax["notes_keys"])

	pc.EXPECT().SimulateSale(gomock.Any(), &matcher{func(x any) bool {
		return x.(*portfoliopb.SimulateSaleRequest).Quantity == nil
	}}).Return(nil, status.Error(codes.NotFound, "position-not-found"))
	resp = serve(handlers.SimulateSale, "POST", "/analysis/simulate-sale", strings.NewReader(`{"account_id":"a","asset_id":"b"}`), "application/json")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestRebalanceHandler(t *testing.T) {
	user, account := uuid.NewString(), uuid.NewString()
	pc := setAnalysisClient(t, user, true, uuid.New())

	resp := serve(handlers.Rebalance, "POST", "/analysis/rebalance", strings.NewReader("x"), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	pc.EXPECT().Rebalance(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.RebalanceRequest)
		return req.GetUserId() == user && req.GetExtraCash() == 500 && req.GetAllowSales() && len(req.GetAccountIds()) == 1
	}}).Return(&portfoliopb.RebalanceResponse{
		Moves: []*portfoliopb.RebalanceMove{{AccountId: account, AssetId: uuid.NewString(), Symbol: "CW8", Action: "buy", Quantity: 2.5,
			Amount: 1200, ReasonKey: "analysis.rebalance.use_cash"}},
		Before:           []*portfoliopb.RebalanceDrift{{Dimension: "asset_type", Key: "stock", Actual: 0.6, Target: 0.5}},
		After:            []*portfoliopb.RebalanceDrift{{Dimension: "asset_type", Key: "stock", Actual: 0.51, Target: 0.5}},
		TotalTaxEstimate: 40, TotalFeesEstimate: 6}, nil)
	resp = serve(handlers.Rebalance, "POST", "/analysis/rebalance",
		strings.NewReader(`{"extra_cash":500,"allow_sales":true,"account_ids":["`+account+`"]}`), "application/json")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeJSON(t, resp)
	moves := body["moves"].([]any)
	require.Len(t, moves, 1)
	move := moves[0].(map[string]any)
	assert.Equal(t, account, move["account_id"])
	assert.Equal(t, "analysis.rebalance.use_cash", move["reason_key"])
	assert.Equal(t, 0.0, move["tax_estimate"])
	assert.Equal(t, 0.51, body["after"].([]any)[0].(map[string]any)["actual"])
	assert.Equal(t, 40.0, body["total_tax_estimate"])

	pc.EXPECT().Rebalance(gomock.Any(), gomock.Any()).Return(&portfoliopb.RebalanceResponse{}, nil)
	resp = serve(handlers.Rebalance, "POST", "/analysis/rebalance", strings.NewReader(`{}`), "application/json")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []any{}, decodeJSON(t, resp)["moves"])
}

func TestAllocationTargetsHandlers(t *testing.T) {
	user := uuid.NewString()
	pc := setAnalysisClient(t, user, true, uuid.New())

	pc.EXPECT().GetAllocationTargets(gomock.Any(), gomock.Any()).Return(&portfoliopb.AllocationTargets{
		Items: []*portfoliopb.AllocationTarget{{Dimension: "asset_type", Key: "stock", Target: 0.5}}}, nil)
	resp := serve(handlers.GetAllocationTargets, "GET", "/analysis/targets", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	items := decodeJSON(t, resp)["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, 0.5, items[0].(map[string]any)["target"])

	pc.EXPECT().GetAllocationTargets(gomock.Any(), gomock.Any()).Return(&portfoliopb.AllocationTargets{}, nil)
	resp = serve(handlers.GetAllocationTargets, "GET", "/analysis/targets", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []any{}, decodeJSON(t, resp)["items"])

	resp = serve(handlers.ReplaceAllocationTargets, "PUT", "/analysis/targets", strings.NewReader("{"), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	pc.EXPECT().ReplaceAllocationTargets(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.ReplaceAllocationTargetsRequest)
		return req.GetUserId() == user && len(req.GetItems()) == 2 && req.GetItems()[1].GetKey() == "FR"
	}}).Return(&portfoliopb.AllocationTargets{Items: []*portfoliopb.AllocationTarget{{Dimension: "country", Key: "FR", Target: 0.4}}}, nil)
	resp = serve(handlers.ReplaceAllocationTargets, "PUT", "/analysis/targets", strings.NewReader(
		`{"items":[{"dimension":"asset_type","key":"stock","target":0.6},{"dimension":"country","key":"FR","target":0.4}]}`), "application/json")
	require.Equal(t, http.StatusOK, resp.StatusCode)

	pc.EXPECT().ReplaceAllocationTargets(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "targets-invalid"))
	resp = serve(handlers.ReplaceAllocationTargets, "PUT", "/analysis/targets", strings.NewReader(
		`{"items":[{"dimension":"country","key":"FR","target":0.7},{"dimension":"country","key":"US","target":0.7}]}`), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}
