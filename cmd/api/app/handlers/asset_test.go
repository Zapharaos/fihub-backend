package handlers_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func setAssetClients(ctrl *gomock.Controller, idOK bool, setup func(tc *mocks.MockTransactionServiceClient)) {
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().ParseParamUUID(gomock.Any(), gomock.Any(), "id").DoAndReturn(
		func(w http.ResponseWriter, _ *http.Request, _ string) (uuid.UUID, bool) {
			if !idOK {
				w.WriteHeader(http.StatusBadRequest)
				return uuid.Nil, false
			}
			return uuid.New(), true
		}).AnyTimes()
	handlers.ReplaceGlobals(m)
	tc := mocks.NewMockTransactionServiceClient(ctrl)
	setup(tc)
	clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc)))
}

func TestAssetHandlers(t *testing.T) {
	asset := &transactionpb.Asset{Id: uuid.NewString(), Symbol: "BTC", Name: "Bitcoin", Type: "crypto"}
	body := []byte(`{"symbol":"BTC","name":"Bitcoin","type":"crypto"}`)
	existsErr, _ := status.New(codes.Aborted, "asset-exists").WithDetails(asset)

	tests := []struct {
		name           string
		handler        http.HandlerFunc
		method, query  string
		body           []byte
		idOK           bool
		setup          func(tc *mocks.MockTransactionServiceClient)
		expectedStatus int
		expectedBody   string
	}{
		{"create bad json", handlers.CreateAsset, "POST", "", []byte("x"), true, func(tc *mocks.MockTransactionServiceClient) {}, http.StatusBadRequest, ""},
		{"create invalid", handlers.CreateAsset, "POST", "", body, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().CreateAsset(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "asset-invalid"))
		}, http.StatusBadRequest, "asset-invalid"},
		{"create exists with asset", handlers.CreateAsset, "POST", "", body, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().CreateAsset(gomock.Any(), gomock.Any()).Return(nil, existsErr.Err())
		}, http.StatusConflict, `"id":"` + asset.Id + `"`},
		{"create exists without asset", handlers.CreateAsset, "POST", "", body, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().CreateAsset(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Aborted, "asset-exists"))
		}, http.StatusConflict, "asset-exists"},
		{"create", handlers.CreateAsset, "POST", "", body, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().CreateAsset(gomock.Any(), gomock.Any()).Return(&transactionpb.CreateAssetResponse{Asset: asset}, nil)
		}, http.StatusOK, `"symbol":"BTC"`},
		{"get bad id", handlers.GetAsset, "GET", "", nil, false, func(tc *mocks.MockTransactionServiceClient) {}, http.StatusBadRequest, ""},
		{"get not found", handlers.GetAsset, "GET", "", nil, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().GetAsset(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "x"))
		}, http.StatusNotFound, ""},
		{"get", handlers.GetAsset, "GET", "", nil, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().GetAsset(gomock.Any(), gomock.Any()).Return(&transactionpb.GetAssetResponse{Asset: asset}, nil)
		}, http.StatusOK, `"isin":null`},
		{"update bad id", handlers.UpdateAsset, "PUT", "", body, false, func(tc *mocks.MockTransactionServiceClient) {}, http.StatusBadRequest, ""},
		{"update bad json", handlers.UpdateAsset, "PUT", "", []byte("x"), true, func(tc *mocks.MockTransactionServiceClient) {}, http.StatusBadRequest, ""},
		{"update forbidden", handlers.UpdateAsset, "PUT", "", body, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().UpdateAsset(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.PermissionDenied, "x"))
		}, http.StatusUnauthorized, ""},
		{"update", handlers.UpdateAsset, "PUT", "", body, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().UpdateAsset(gomock.Any(), gomock.Any()).Return(&transactionpb.UpdateAssetResponse{Asset: asset}, nil)
		}, http.StatusOK, `"name":"Bitcoin"`},
		{"delete bad id", handlers.DeleteAsset, "DELETE", "", nil, false, func(tc *mocks.MockTransactionServiceClient) {}, http.StatusBadRequest, ""},
		{"delete in use", handlers.DeleteAsset, "DELETE", "", nil, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().DeleteAsset(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Aborted, "asset-in-use"))
		}, http.StatusConflict, "asset-in-use"},
		{"delete", handlers.DeleteAsset, "DELETE", "", nil, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().DeleteAsset(gomock.Any(), gomock.Any()).Return(&transactionpb.DeleteAssetResponse{}, nil)
		}, http.StatusOK, ""},
		{"list bad page", handlers.ListAssets, "GET", "page=x", nil, true, func(tc *mocks.MockTransactionServiceClient) {}, http.StatusBadRequest, "page-invalid"},
		{"list bad page size", handlers.ListAssets, "GET", "page_size=500", nil, true, func(tc *mocks.MockTransactionServiceClient) {}, http.StatusBadRequest, "page-invalid"},
		{"list error", handlers.ListAssets, "GET", "", nil, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().ListAssets(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "x"))
		}, http.StatusInternalServerError, ""},
		{"list", handlers.ListAssets, "GET", "search=bt&type=crypto&page=1&page_size=10", nil, true, func(tc *mocks.MockTransactionServiceClient) {
			tc.EXPECT().ListAssets(gomock.Any(), &transactionpb.ListAssetsRequest{Search: "bt", Type: "crypto", Page: 1, PageSize: 10}).
				Return(&transactionpb.ListAssetsResponse{Assets: []*transactionpb.Asset{asset}, Total: 1, Page: 1, PageSize: 10}, nil)
		}, http.StatusOK, `"total":1`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			setAssetClients(ctrl, tt.idOK, tt.setup)

			w := httptest.NewRecorder()
			r := httptest.NewRequest(tt.method, "/asset?"+tt.query, bytes.NewReader(tt.body))
			tt.handler(w, r)
			response := w.Result()
			defer response.Body.Close()

			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			b, _ := io.ReadAll(response.Body)
			if tt.expectedBody != "" {
				assert.Contains(t, string(b), tt.expectedBody)
			}
			if tt.name == "create exists with asset" {
				var resp handlers.AssetConflictResponse
				assert.NoError(t, json.Unmarshal(b, &resp))
				assert.Equal(t, "asset-exists", resp.Message)
				assert.Equal(t, "BTC", resp.Asset.Symbol)
			}
		})
	}
}
