package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func setPricingClient(t *testing.T, user string, authenticated bool, assetID uuid.UUID) *mocks.MockPricingServiceClient {
	ctrl := gomock.NewController(t)
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(user, authenticated).AnyTimes()
	m.EXPECT().ParseParamUUID(gomock.Any(), gomock.Any(), "id").Return(assetID, true).AnyTimes()
	m.EXPECT().ParseParamString(gomock.Any(), gomock.Any(), "date").Return("2025-01-05", true).AnyTimes()
	handlers.ReplaceGlobals(m)
	pc := mocks.NewMockPricingServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithPricingClient(pc)))
	return pc
}

func readBody(t *testing.T, resp *http.Response) string {
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(body)
}

func TestSearchAssets(t *testing.T) {
	pc := setPricingClient(t, uuid.NewString(), true, uuid.New())

	pc.EXPECT().SearchAssets(gomock.Any(), &matcher{func(x any) bool {
		return x.(*pricingpb.SearchAssetsRequest).GetQuery() == "cw8"
	}}).Return(&pricingpb.SearchAssetsResponse{
		Assets:     []*pricingpb.Asset{{Id: uuid.NewString(), Symbol: "CW8", PriceSource: "yahoo"}},
		Candidates: []*pricingpb.AssetCandidate{{Symbol: "BTC", Source: "coingecko", SourceId: "bitcoin", Type: "crypto"}},
	}, nil)
	resp := serve(handlers.SearchAssets, "GET", "/assets/search?q=cw8", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var result map[string][]map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	assert.Equal(t, "CW8", result["assets"][0]["symbol"])
	assert.Equal(t, "bitcoin", result["candidates"][0]["source_id"])

	pc.EXPECT().SearchAssets(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "search-query-invalid"))
	resp = serve(handlers.SearchAssets, "GET", "/assets/search?q=", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, readBody(t, resp), "search-query-invalid")

	setPricingClient(t, "", false, uuid.New())
	resp = serve(handlers.SearchAssets, "GET", "/assets/search?q=x", nil, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestGetAssetPrices(t *testing.T) {
	assetID := uuid.New()
	pc := setPricingClient(t, uuid.NewString(), true, assetID)

	pc.EXPECT().GetAssetPrices(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*pricingpb.GetAssetPricesRequest)
		return req.GetAssetId() == assetID.String() && req.GetStart() == "2025-01-01" && req.GetEnd() == "2025-01-31"
	}}).Return(&pricingpb.GetAssetPricesResponse{Prices: []*pricingpb.AssetPrice{
		{Date: "2025-01-03", Close: "512.5", Currency: "EUR", Source: "yahoo"},
	}}, nil)
	resp := serve(handlers.GetAssetPrices, "GET", "/asset/x/prices?start=2025-01-01&end=2025-01-31", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.JSONEq(t, `[{"date":"2025-01-03","close":"512.5","currency":"EUR","source":"yahoo"}]`, readBody(t, resp))

	pc.EXPECT().GetAssetPrices(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "asset-not-found"))
	resp = serve(handlers.GetAssetPrices, "GET", "/asset/x/prices", nil, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestRefreshPrices(t *testing.T) {
	assetID := uuid.New()
	pc := setPricingClient(t, uuid.NewString(), true, assetID)

	pc.EXPECT().RefreshPrices(gomock.Any(), &matcher{func(x any) bool {
		return x.(*pricingpb.RefreshPricesRequest).GetAssetId() == assetID.String()
	}}).Return(&pricingpb.RefreshPricesResponse{Queued: true}, nil)
	resp := serve(handlers.RefreshAssetPrices, "POST", "/asset/x/prices/refresh", nil, "")
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	assert.JSONEq(t, `{"queued":true}`, readBody(t, resp))

	pc.EXPECT().RefreshPrices(gomock.Any(), &matcher{func(x any) bool {
		return x.(*pricingpb.RefreshPricesRequest).GetAssetId() == ""
	}}).Return(nil, status.Error(codes.Aborted, "price-refresh-busy"))
	resp = serve(handlers.RefreshAllPrices, "POST", "/asset/prices/refresh", nil, "")
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	setPricingClient(t, "", false, assetID)
	resp = serve(handlers.RefreshAllPrices, "POST", "/asset/prices/refresh", nil, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestManualPrices(t *testing.T) {
	user, assetID := uuid.NewString(), uuid.New()
	pc := setPricingClient(t, user, true, assetID)

	pc.EXPECT().UpsertManualPrice(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*pricingpb.UpsertManualPriceRequest)
		return req.GetUserId() == user && req.GetAssetId() == assetID.String() && req.GetDate() == "2025-01-05" && req.GetClose() == "104.2"
	}}).Return(&pricingpb.AssetPriceResponse{Price: &pricingpb.AssetPrice{Date: "2025-01-05", Close: "104.2", Currency: "EUR", Source: "manual"}}, nil)
	resp := serve(handlers.SetAssetManualPrice, "PUT", "/asset/x/prices", strings.NewReader(`{"date":"2025-01-05","close":"104.2"}`), "application/json")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, readBody(t, resp), `"source":"manual"`)

	resp = serve(handlers.SetAssetManualPrice, "PUT", "/asset/x/prices", strings.NewReader(`{`), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	pc.EXPECT().UpsertManualPrice(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.FailedPrecondition, "asset-price-not-manual"))
	resp = serve(handlers.SetAssetManualPrice, "PUT", "/asset/x/prices", strings.NewReader(`{"date":"2025-01-05","close":"1"}`), "application/json")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.Contains(t, readBody(t, resp), "asset-price-not-manual")

	pc.EXPECT().DeleteManualPrice(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*pricingpb.DeleteManualPriceRequest)
		return req.GetUserId() == user && req.GetDate() == "2025-01-05"
	}}).Return(&pricingpb.DeleteManualPriceResponse{}, nil)
	resp = serve(handlers.DeleteAssetManualPrice, "DELETE", "/asset/x/prices/2025-01-05", nil, "")
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	pc.EXPECT().DeleteManualPrice(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "price-not-found"))
	resp = serve(handlers.DeleteAssetManualPrice, "DELETE", "/asset/x/prices/2025-01-05", nil, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	setPricingClient(t, "", false, assetID)
	resp = serve(handlers.DeleteAssetManualPrice, "DELETE", "/asset/x/prices/2025-01-05", nil, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}
