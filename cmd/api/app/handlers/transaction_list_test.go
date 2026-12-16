package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func sampleProtoTransactions(brokerID string) []*transactionpb.Transaction {
	notes := "first, \"quoted\""
	isin := "US0378331005"
	return []*transactionpb.Transaction{
		{
			Id: uuid.NewString(), UserId: uuid.NewString(), BrokerId: brokerID, AssetId: uuid.NewString(),
			Asset:           &transactionpb.Asset{Id: uuid.NewString(), Symbol: "AAPL", Name: "Apple", Type: "stock", Isin: &isin},
			TransactionType: transactionpb.TransactionType_BUY,
			Quantity:        "0.00012345", Price: "19.5", PriceUnit: "39", Currency: "USD", Fee: "0", FeeCurrency: "USD",
			Source: "manual", Notes: &notes,
		},
		{Id: uuid.NewString(), BrokerId: uuid.NewString(), TransactionType: transactionpb.TransactionType_DIVIDEND, Quantity: "0", Price: "2"},
	}
}

// setupList mocks the user, the transaction client (returning transactions) and the broker client
func setupList(ctrl *gomock.Controller, check func(req *transactionpb.ListTransactionsRequest), total int64, listErr, brokersErr error) {
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(uuid.New().String(), true).AnyTimes()
	handlers.ReplaceGlobals(m)

	brokerID := uuid.NewString()
	tc := mocks.NewMockTransactionServiceClient(ctrl)
	tc.EXPECT().ListTransactions(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ interface{}, req *transactionpb.ListTransactionsRequest, _ ...interface{}) (*transactionpb.ListTransactionsResponse, error) {
			if check != nil {
				check(req)
			}
			if listErr != nil {
				return nil, listErr
			}
			return &transactionpb.ListTransactionsResponse{
				Transactions: sampleProtoTransactions(brokerID), Total: total, Page: 1, PageSize: 25,
			}, nil
		}).AnyTimes()
	bc := mocks.NewMockBrokerServiceClient(ctrl)
	bc.EXPECT().ListBrokers(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ interface{}, _ *brokerpb.ListBrokersRequest, _ ...interface{}) (*brokerpb.ListBrokersResponse, error) {
			if brokersErr != nil {
				return nil, brokersErr
			}
			return &brokerpb.ListBrokersResponse{Brokers: []*brokerpb.Broker{{Id: brokerID, Name: "Broker"}}}, nil
		}).AnyTimes()
	clients.ReplaceGlobals(clients.NewClients(clients.WithBrokerClient(bc), clients.WithTransactionClient(tc)))
}

func TestListTransactions(t *testing.T) {
	tests := []struct {
		name           string
		query          string
		noUser         bool
		check          func(req *transactionpb.ListTransactionsRequest)
		listErr        error
		brokersErr     error
		expectedStatus int
		expectedError  string
	}{
		{name: "no user", noUser: true, expectedStatus: http.StatusUnauthorized},
		{name: "bad page", query: "page=abc", expectedStatus: http.StatusBadRequest, expectedError: "page-invalid"},
		{name: "negative page size", query: "page_size=-1", expectedStatus: http.StatusBadRequest, expectedError: "page-invalid"},
		{name: "page size too big", query: "page_size=201", expectedStatus: http.StatusBadRequest, expectedError: "page-invalid"},
		{name: "bad sort", query: "sort=id", expectedStatus: http.StatusBadRequest, expectedError: "sort-invalid"},
		{name: "bad type", query: "type=NOPE", expectedStatus: http.StatusBadRequest, expectedError: "type-invalid"},
		{name: "bad date", query: "from=2026-12-04", expectedStatus: http.StatusBadRequest, expectedError: "date-invalid"},
		{name: "list error", listErr: status.Error(codes.InvalidArgument, "currency-invalid"), expectedStatus: http.StatusBadRequest, expectedError: "currency-invalid"},
		{name: "brokers error", brokersErr: status.Error(codes.Internal, "error"), expectedStatus: http.StatusInternalServerError},
		{
			name:  "success with filters",
			query: "page=2&page_size=50&broker_id=b1&broker_id=b2&asset_id=a1&type=BUY&type=sell&currency=EUR&from=2026-12-01T00:00:00Z&to=2026-12-04T23:59:59Z&search=btc&sort=-price",
			check: func(req *transactionpb.ListTransactionsRequest) {
				assert.Equal(t, int32(2), req.Page)
				assert.Equal(t, int32(50), req.PageSize)
				assert.Equal(t, []string{"b1", "b2"}, req.BrokerIds)
				assert.Equal(t, []string{"a1"}, req.AssetIds)
				assert.Equal(t, []transactionpb.TransactionType{transactionpb.TransactionType_BUY, transactionpb.TransactionType_SELL}, req.Types)
				assert.Equal(t, "EUR", req.Currency)
				assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), req.From.AsTime())
				// "to" includes the whole last second
				assert.Equal(t, time.Date(2026, 12, 4, 23, 59, 59, 999999999, time.UTC), req.To.AsTime())
				assert.Equal(t, "btc", req.Search)
				assert.Equal(t, "-price", req.Sort)
			},
			expectedStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			if tt.noUser {
				m := mocks.NewMockApiUtils(ctrl)
				m.EXPECT().GetUserIDFromContext(gomock.Any()).Return("", false)
				handlers.ReplaceGlobals(m)
			} else {
				setupList(ctrl, tt.check, 2, tt.listErr, tt.brokersErr)
			}

			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/transaction?"+tt.query, nil)
			handlers.ListTransactions(w, r)
			response := w.Result()
			defer response.Body.Close()

			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			body, _ := io.ReadAll(response.Body)
			if tt.expectedError != "" {
				assert.Contains(t, string(body), tt.expectedError)
			}
			if tt.expectedStatus == http.StatusOK {
				var page models.TransactionPage
				assert.NoError(t, json.Unmarshal(body, &page))
				assert.Equal(t, int64(2), page.Total)
				assert.Len(t, page.Items, 2)
				assert.Equal(t, "Broker", page.Items[0].Broker.Name)
				assert.Equal(t, "AAPL", page.Items[0].Asset.Symbol)
				assert.Contains(t, string(body), `"quantity":"0.00012345"`)
			}
		})
	}
}

func TestExportTransactions(t *testing.T) {
	tests := []struct {
		name           string
		query          string
		noUser         bool
		total          int64
		listErr        error
		expectedStatus int
		contentType    string
		truncated      bool
	}{
		{name: "no user", query: "format=csv", noUser: true, expectedStatus: http.StatusUnauthorized},
		{name: "bad format", query: "format=pdf", expectedStatus: http.StatusBadRequest},
		{name: "bad filter", query: "format=csv&sort=id", expectedStatus: http.StatusBadRequest},
		{name: "list error", query: "format=csv", listErr: status.Error(codes.Internal, "error"), expectedStatus: http.StatusInternalServerError},
		{name: "csv", query: "format=csv&type=BUY", total: 2, expectedStatus: http.StatusOK, contentType: "text/csv; charset=utf-8"},
		{name: "xlsx truncated", query: "format=xlsx", total: models.MaxExportRows + 1, expectedStatus: http.StatusOK,
			contentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", truncated: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			if tt.noUser {
				m := mocks.NewMockApiUtils(ctrl)
				m.EXPECT().GetUserIDFromContext(gomock.Any()).Return("", false)
				handlers.ReplaceGlobals(m)
			} else {
				setupList(ctrl, func(req *transactionpb.ListTransactionsRequest) {
					assert.Equal(t, int32(1), req.Page)
					assert.Equal(t, int32(models.MaxExportRows), req.PageSize)
				}, tt.total, tt.listErr, nil)
			}

			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/transaction/export?"+tt.query, nil)
			r.Header.Set("Accept", "application/octet-stream")
			handlers.ExportTransactions(w, r)
			response := w.Result()
			defer response.Body.Close()

			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			if tt.expectedStatus != http.StatusOK {
				return
			}
			assert.Equal(t, tt.contentType, response.Header.Get("Content-Type"))
			assert.Regexp(t, `^attachment; filename="fihub_transactions_\d{4}-\d{2}-\d{2}\.(csv|xlsx)"; filename\*=UTF-8`, response.Header.Get("Content-Disposition"))
			assert.Equal(t, tt.truncated, response.Header.Get(handlers.HeaderExportTruncated) == "true")
			body, _ := io.ReadAll(response.Body)
			assert.NotEmpty(t, body)
			if strings.HasPrefix(tt.contentType, "text/csv") {
				lines := strings.Split(strings.TrimSpace(string(body)), "\n")
				assert.Len(t, lines, 3)
				assert.Equal(t, "date,type,broker,account,asset_symbol,asset_name,asset_type,isin,quantity,price_unit,price,currency,fee,fee_currency,source,notes,external_id", strings.TrimSpace(lines[0]))
				assert.Contains(t, lines[1], "BUY,Broker,,AAPL,Apple,stock,US0378331005,0.00012345,39,19.5,USD,0,USD,manual")
			} else {
				assert.Equal(t, "PK", string(body[:2]))
			}
		})
	}
}

func TestGetTransactionStats(t *testing.T) {
	tests := []struct {
		name           string
		query          string
		noUser         bool
		statsErr       error
		expectedStatus int
		expectedError  string
	}{
		{name: "no user", noUser: true, expectedStatus: http.StatusUnauthorized},
		{name: "bad date", query: "from=2026-12-04", expectedStatus: http.StatusBadRequest, expectedError: "date-invalid"},
		{name: "stats error", statsErr: status.Error(codes.InvalidArgument, "currency-invalid"), expectedStatus: http.StatusBadRequest, expectedError: "currency-invalid"},
		{name: "internal error", statsErr: status.Error(codes.Internal, "error"), expectedStatus: http.StatusInternalServerError},
		{name: "success", query: "broker_id=b1&currency=EUR&from=2026-12-01T00:00:00Z&to=2026-12-04T23:59:59Z", expectedStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			m := mocks.NewMockApiUtils(ctrl)
			if tt.noUser {
				m.EXPECT().GetUserIDFromContext(gomock.Any()).Return("", false)
			} else {
				m.EXPECT().GetUserIDFromContext(gomock.Any()).Return("user-id", true)
				tc := mocks.NewMockTransactionServiceClient(ctrl)
				calls := 1
				if tt.expectedError == "date-invalid" {
					calls = 0
				}
				tc.EXPECT().GetTransactionStats(gomock.Any(), gomock.Any()).DoAndReturn(
					func(_ interface{}, req *transactionpb.GetTransactionStatsRequest, _ ...interface{}) (*transactionpb.GetTransactionStatsResponse, error) {
						if tt.statsErr != nil {
							return nil, tt.statsErr
						}
						assert.Equal(t, "user-id", req.UserId)
						assert.Equal(t, []string{"b1"}, req.BrokerIds)
						assert.Equal(t, "EUR", req.Currency)
						assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), req.From.AsTime())
						assert.Equal(t, time.Date(2026, 12, 4, 23, 59, 59, 999999999, time.UTC), req.To.AsTime())
						return &transactionpb.GetTransactionStatsResponse{
							Currency: "EUR",
							Totals:   &transactionpb.TransactionStatsTotals{TransactionCount: 2, NetInvested: "100.5", RealizedPnl: "-3"},
							Positions: []*transactionpb.TransactionStatsPosition{
								{AssetId: uuid.NewString(), Symbol: "AAPL", Quantity: "0.5", AverageCost: "39", CostBasis: "19.5", Weight: "100"},
							},
							Series: []*transactionpb.TransactionStatsPoint{{Month: "2026-12", NetInvested: "100.5"}},
						}, nil
					}).Times(calls)
				clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc)))
			}
			handlers.ReplaceGlobals(m)

			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/transaction/stats?"+tt.query, nil)
			handlers.GetTransactionStats(w, r)
			response := w.Result()
			defer response.Body.Close()

			assert.Equal(t, tt.expectedStatus, response.StatusCode)
			body, _ := io.ReadAll(response.Body)
			if tt.expectedError != "" {
				assert.Contains(t, string(body), tt.expectedError)
			}
			if tt.expectedStatus == http.StatusOK {
				var stats models.TransactionStats
				assert.NoError(t, json.Unmarshal(body, &stats))
				assert.Equal(t, "EUR", stats.Currency)
				assert.Equal(t, int64(2), stats.Totals.TransactionCount)
				assert.Equal(t, "100.5", stats.Totals.NetInvested)
				assert.Len(t, stats.Positions, 1)
				assert.Empty(t, stats.AllocationByAsset)
				assert.Contains(t, string(body), `"allocation_by_asset":[]`)
				assert.Contains(t, string(body), `"average_cost":"39"`)
			}
		})
	}
}
