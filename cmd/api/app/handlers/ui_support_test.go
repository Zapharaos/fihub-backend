package handlers_test

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type uiClients struct {
	sync        *mocks.MockSyncServiceClient
	transaction *mocks.MockTransactionServiceClient
	broker      *mocks.MockBrokerServiceClient
	portfolio   *mocks.MockPortfolioServiceClient
}

// setUIClients mocks the authenticated user, the path id and the gRPC clients
func setUIClients(t *testing.T, user string, id uuid.UUID) uiClients {
	ctrl := gomock.NewController(t)
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(user, true).AnyTimes()
	m.EXPECT().ParseParamUUID(gomock.Any(), gomock.Any(), "id").Return(id, true).AnyTimes()
	handlers.ReplaceGlobals(m)
	c := uiClients{sync: mocks.NewMockSyncServiceClient(ctrl), transaction: mocks.NewMockTransactionServiceClient(ctrl),
		broker: mocks.NewMockBrokerServiceClient(ctrl), portfolio: mocks.NewMockPortfolioServiceClient(ctrl)}
	clients.ReplaceGlobals(clients.NewClients(clients.WithSyncClient(c.sync), clients.WithTransactionClient(c.transaction),
		clients.WithBrokerClient(c.broker), clients.WithPortfolioClient(c.portfolio)))
	return c
}

func decodeMap(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	return body
}

func TestSyncHistoryHandlers(t *testing.T) {
	user, runID := uuid.NewString(), uuid.New()
	c := setUIClients(t, user, runID)
	account := uuid.NewString()
	started := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	detail := "HTTP 401"
	code := "credentials-invalid"
	provider := "binance"
	run := &syncpb.SyncRun{Id: runID.String(), AccountId: account, Status: "error", Trigger: "manual",
		StartedAt: timestamppb.New(started), FinishedAt: timestamppb.New(started.Add(2 * time.Second)), ErrorCode: &code,
		ErrorDetail: &detail, AccountName: "Binance", Provider: &provider, UserId: user, CreatedAt: timestamppb.New(started)}

	// user list: filters forwarded, error detail never exposed
	c.sync.EXPECT().ListUserSyncRuns(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*syncpb.ListUserSyncRunsRequest)
		f := req.GetFilter()
		return req.GetUserId() == user && len(f.GetStatuses()) == 2 && f.GetTriggers()[0] == "manual" &&
			f.GetAccountIds()[0] == account && f.GetFrom() != nil && req.GetPage() == 2
	}}).Return(&syncpb.ListSyncRunsResponse{Runs: []*syncpb.SyncRun{run}, Total: 1, Page: 2, PageSize: 20}, nil)
	resp := serve(handlers.ListSyncRuns, "GET", "/sync/runs?status=success,error&trigger=manual&account_id="+account+
		"&from=2026-12-01T00:00:00Z&page=2", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	page := decodeMap(t, resp)
	item := page["items"].([]any)[0].(map[string]any)
	assert.Equal(t, float64(2000), item["duration_ms"])
	assert.Equal(t, "Binance", item["account_name"])
	assert.NotContains(t, item, "error_detail")

	for _, target := range []string{"/sync/runs?account_id=x", "/sync/runs?from=yesterday", "/sync/runs?page_size=1000"} {
		resp = serve(handlers.ListSyncRuns, "GET", target, nil, "")
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, target)
	}

	// detail with the transactions of the run
	c.sync.EXPECT().GetSyncRun(gomock.Any(), gomock.Any()).Return(&syncpb.SyncRunResponse{Run: run}, nil)
	c.transaction.EXPECT().ListTransactions(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*transactionpb.ListTransactionsRequest)
		return req.GetSyncRunId() == runID.String() && req.GetUserId() == user
	}}).Return(&transactionpb.ListTransactionsResponse{Total: 0}, nil)
	resp = serve(handlers.GetSyncRunDetail, "GET", "/sync/runs/x", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeMap(t, resp)
	assert.Equal(t, detail, body["error_detail"])
	assert.Equal(t, []any{}, body["transactions"])
	c.sync.EXPECT().GetSyncRun(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "sync-run-not-found"))
	resp = serve(handlers.GetSyncRunDetail, "GET", "/sync/runs/x", nil, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// account list: the account of the path wins
	c.sync.EXPECT().ListSyncRuns(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*syncpb.ListSyncRunsRequest)
		return len(req.GetFilter().GetAccountIds()) == 0 && req.GetFilter().GetStatuses()[0] == "error"
	}}).Return(&syncpb.ListSyncRunsResponse{}, nil)
	resp = serve(handlers.ListAccountSyncRuns, "GET", "/account/x/sync/runs?status=error&account_id="+account, nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// admin list and stats
	email := "a@b.c"
	adminRun := proto.Clone(run).(*syncpb.SyncRun)
	adminRun.UserEmail = &email
	c.sync.EXPECT().AdminListSyncRuns(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*syncpb.AdminListSyncRunsRequest)
		return req.GetSearch() == "bob" && req.GetUserIds()[0] == user && req.GetFilter().GetProviders()[0] == "binance"
	}}).Return(&syncpb.ListSyncRunsResponse{Runs: []*syncpb.SyncRun{adminRun}, Total: 1, Page: 1, PageSize: 20}, nil)
	resp = serve(handlers.AdminListSyncRuns, "GET", "/admin/sync/runs?search=bob&user_id="+user+"&provider=binance", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	item = decodeMap(t, resp)["items"].([]any)[0].(map[string]any)
	assert.Equal(t, email, item["user_email"])
	assert.Equal(t, detail, item["error_detail"])
	resp = serve(handlers.AdminListSyncRuns, "GET", "/admin/sync/runs?user_id=x", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	c.sync.EXPECT().AdminListSyncRuns(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.PermissionDenied, "Permission denied"))
	resp = serve(handlers.AdminListSyncRuns, "GET", "/admin/sync/runs", nil, "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	c.sync.EXPECT().AdminSyncStats(gomock.Any(), gomock.Any()).Return(&syncpb.AdminSyncStatsResponse{Total: 4, Success: 3, Error: 1,
		SuccessRate: 0.75, ByErrorCode: []*syncpb.SyncStatsCount{{Key: code, Total: 1, Error: 1}}}, nil)
	resp = serve(handlers.AdminSyncStats, "GET", "/admin/sync/stats?from=2026-11-01T00:00:00Z", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	stats := decodeMap(t, resp)
	assert.Equal(t, 0.75, stats["success_rate"])
	assert.Equal(t, code, stats["by_error_code"].([]any)[0].(map[string]any)["key"])
	resp = serve(handlers.AdminSyncStats, "GET", "/admin/sync/stats?to=x", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestPortfolioSummaryHandlers(t *testing.T) {
	user, accountID := uuid.NewString(), uuid.New()
	c := setUIClients(t, user, accountID)
	xirr := "0.08"
	summary := &portfoliopb.AccountSummary{Id: accountID.String(), Name: "PEA", AccountType: "pea", MarketValue: "100",
		Twr: "0.1", Xirr: &xirr, PositionCount: 3, LastDate: "2026-12-08"}

	c.portfolio.EXPECT().GetAccountSummaries(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.GetAccountSummariesRequest)
		return req.GetGroupBy() == "account" && req.GetBrokerIds()[0] == "b1"
	}}).Return(&portfoliopb.GetAccountSummariesResponse{BaseCurrency: "EUR", GroupBy: "account",
		Summaries: []*portfoliopb.AccountSummary{summary}}, nil)
	resp := serve(handlers.GetPortfolioAccountSummaries, "GET", "/portfolio/accounts?broker_id=b1", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeMap(t, resp)
	item := body["items"].([]any)[0].(map[string]any)
	assert.Equal(t, "0.08", item["xirr"])
	assert.Equal(t, float64(3), item["position_count"])
	assert.Equal(t, []any{}, item["account_ids"])

	c.portfolio.EXPECT().GetAccountSummaries(gomock.Any(), &matcher{func(x any) bool {
		return x.(*portfoliopb.GetAccountSummariesRequest).GetGroupBy() == "broker"
	}}).Return(&portfoliopb.GetAccountSummariesResponse{GroupBy: "broker"}, nil)
	resp = serve(handlers.GetPortfolioBrokerSummaries, "GET", "/portfolio/brokers", nil, "")
	assert.Equal(t, "broker", decodeMap(t, resp)["group_by"])

	c.portfolio.EXPECT().GetAccountSummaries(gomock.Any(), gomock.Any()).Return(&portfoliopb.GetAccountSummariesResponse{
		Summaries: []*portfoliopb.AccountSummary{summary}}, nil)
	resp = serve(handlers.GetPortfolioAccountSummary, "GET", "/portfolio/accounts/x", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "PEA", decodeMap(t, resp)["name"])
	c.portfolio.EXPECT().GetAccountSummaries(gomock.Any(), gomock.Any()).Return(&portfoliopb.GetAccountSummariesResponse{}, nil)
	resp = serve(handlers.GetPortfolioAccountSummary, "GET", "/portfolio/accounts/x", nil, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// broker filter forwarded by the series
	c.portfolio.EXPECT().GetValueSeries(gomock.Any(), &matcher{func(x any) bool {
		return len(x.(*portfoliopb.GetValueSeriesRequest).GetBrokerIds()) == 2
	}}).Return(&portfoliopb.GetValueSeriesResponse{}, nil)
	resp = serve(handlers.GetPortfolioSeries, "GET", "/portfolio/series?broker_id=a&broker_id=b", nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func protoTransaction(user, account, broker string) *transactionpb.Transaction {
	runID := uuid.NewString()
	logo := "https://coin-images.coingecko.com/b.png"
	return &transactionpb.Transaction{Id: uuid.NewString(), UserId: user, BrokerId: broker, AccountId: account,
		AssetId: uuid.NewString(), Asset: &transactionpb.Asset{Symbol: "BTC", Name: "Bitcoin", LogoUrl: &logo},
		Date: timestamppb.New(time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)), TransactionType: transactionpb.TransactionType_SELL,
		Quantity: "2", Price: "300", PriceUnit: "150", Fee: "1", Currency: "EUR", FeeCurrency: "EUR", Source: "api",
		SyncRunId: &runID, Account: &transactionpb.AccountSummary{Id: account, Name: "Wallet", Type: "wallet"},
		Notes: func() *string { s := "=cmd"; return &s }()}
}

func TestTransactionDetailHandler(t *testing.T) {
	user, txID := uuid.NewString(), uuid.New()
	c := setUIClients(t, user, txID)
	account, broker := uuid.NewString(), uuid.NewString()
	tx := protoTransaction(user, account, broker)

	c.transaction.EXPECT().GetTransaction(gomock.Any(), gomock.Any()).Return(&transactionpb.GetTransactionResponse{Transaction: tx}, nil)
	c.broker.EXPECT().GetBroker(gomock.Any(), gomock.Any()).Return(&brokerpb.GetBrokerResponse{Broker: &brokerpb.Broker{Id: broker, Name: "Binance"}}, nil)
	c.sync.EXPECT().GetSyncRun(gomock.Any(), gomock.Any()).Return(&syncpb.SyncRunResponse{Run: &syncpb.SyncRun{Id: tx.GetSyncRunId(), Status: "success"}}, nil)
	c.portfolio.EXPECT().GetAssetPosition(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*portfoliopb.GetAssetPositionRequest)
		return req.GetAccountIds()[0] == account && req.GetAssetId() == tx.GetAssetId()
	}}).Return(&portfoliopb.GetAssetPositionResponse{Position: &portfoliopb.Position{Currency: "EUR"},
		History: []*portfoliopb.CostPoint{
			{Date: "2026-01-05", Quantity: "5", AverageCost: "100"},
			{Date: "2026-03-10", Quantity: "3", AverageCost: "100"},
			{Date: "2026-12-08", Quantity: "3", AverageCost: "100"},
		}}, nil)
	resp := serve(handlers.GetTransactionDetail, "GET", "/transaction/x/detail", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := decodeMap(t, resp)
	assert.Equal(t, "https://coin-images.coingecko.com/b.png", body["transaction"].(map[string]any)["asset"].(map[string]any)["logo_url"])
	assert.Equal(t, "Binance", body["transaction"].(map[string]any)["broker"].(map[string]any)["name"])
	origin := body["origin"].(map[string]any)
	assert.Equal(t, tx.GetSyncRunId(), origin["sync_run_id"])
	assert.Equal(t, "success", origin["sync_run"].(map[string]any)["status"])
	effect := body["effect"].(map[string]any)
	assert.Equal(t, "5", effect["quantity_before"])
	assert.Equal(t, "3", effect["quantity_after"])
	assert.Equal(t, "500", effect["cost_basis_before"])
	assert.Equal(t, "99", effect["realized_pnl"], "2 × (150 − 100) − 1")

	// effect and run left null on failure
	tx.SyncRunId = nil
	c.transaction.EXPECT().GetTransaction(gomock.Any(), gomock.Any()).Return(&transactionpb.GetTransactionResponse{Transaction: tx}, nil)
	c.broker.EXPECT().GetBroker(gomock.Any(), gomock.Any()).Return(&brokerpb.GetBrokerResponse{Broker: &brokerpb.Broker{Id: broker}}, nil)
	c.portfolio.EXPECT().GetAssetPosition(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Internal, "x"))
	resp = serve(handlers.GetTransactionDetail, "GET", "/transaction/x/detail", nil, "")
	body = decodeMap(t, resp)
	assert.Nil(t, body["effect"])
	assert.Nil(t, body["origin"].(map[string]any)["sync_run"])

	// another user's transaction is not found
	c.transaction.EXPECT().GetTransaction(gomock.Any(), gomock.Any()).Return(&transactionpb.GetTransactionResponse{
		Transaction: protoTransaction(uuid.NewString(), account, broker)}, nil)
	resp = serve(handlers.GetTransactionDetail, "GET", "/transaction/x/detail", nil, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestExportTransactionsOptions(t *testing.T) {
	user := uuid.NewString()
	c := setUIClients(t, user, uuid.New())
	account, broker := uuid.NewString(), uuid.NewString()
	list := func() {
		c.transaction.EXPECT().ListTransactions(gomock.Any(), gomock.Any()).Return(&transactionpb.ListTransactionsResponse{
			Transactions: []*transactionpb.Transaction{protoTransaction(user, account, broker)}, Total: 1}, nil)
		c.broker.EXPECT().ListBrokers(gomock.Any(), gomock.Any()).Return(&brokerpb.ListBrokersResponse{
			Brokers: []*brokerpb.Broker{{Id: broker, Name: "Binance"}}}, nil)
	}

	// French Excel CSV: ";" delimiter, "," decimals, chosen columns, no header, formulas neutralized
	resp := serveExport(t, c, list, "/transaction/export?format=csv&delimiter=%3B&decimal_separator=%2C&header=false&columns=asset_symbol,price_unit,notes")
	reader := csv.NewReader(resp.Body)
	reader.Comma = ';'
	rows, err := reader.ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, 1, "no header")
	assert.Equal(t, []string{"BTC", "150", "'=cmd"}, rows[0])

	// named delimiter
	resp = serveExport(t, c, list, "/transaction/export?format=csv&delimiter=semicolon&columns=quantity&header=false")
	body, _ := io.ReadAll(resp.Body)
	assert.Equal(t, "2\n", string(body))

	// compact preset with header, tab delimiter
	resp = serveExport(t, c, list, "/transaction/export?format=csv&preset=compact&delimiter=tab&lang=en")
	reader = csv.NewReader(resp.Body)
	reader.Comma = '\t'
	rows, err = reader.ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Len(t, rows[0], 9)

	// JSON
	resp = serveExport(t, c, list, "/transaction/export?format=json&columns=type,quantity")
	assert.Equal(t, "application/json; charset=utf-8", resp.Header.Get("Content-Type"))
	var items []map[string]string
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&items))
	assert.Equal(t, []map[string]string{{"type": "SELL", "quantity": "2"}}, items)

	// XLSX with a preset
	resp = serveExport(t, c, list, "/transaction/export?format=xlsx&preset=tax&header=false")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	for _, target := range []string{"format=pdf", "format=csv&preset=x", "format=csv&columns=password", "format=csv&columns=date,date",
		"format=csv&delimiter=x", "format=csv&decimal_separator=%3B", "format=csv&header=maybe", "format=csv&min_amount=abc",
		"format=csv&source=bank", "format=csv&sync_run_id=x", "format=csv&import_id=x"} {
		resp = serve(handlers.ExportTransactions, "GET", "/transaction/export?"+target, nil, "")
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, target)
	}
}

func serveExport(t *testing.T, _ uiClients, list func(), target string) *http.Response {
	t.Helper()
	list()
	resp := serve(handlers.ExportTransactions, "GET", target, nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode, target)
	return resp
}

func TestListTransactionsMultiFilters(t *testing.T) {
	user := uuid.NewString()
	c := setUIClients(t, user, uuid.New())
	syncRun := uuid.NewString()
	c.transaction.EXPECT().ListTransactions(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*transactionpb.ListTransactionsRequest)
		return len(req.GetAccountIds()) == 2 && len(req.GetCurrencies()) == 2 && req.GetCurrency() == "" &&
			len(req.GetSources()) == 2 && req.GetMinAmount() == "10" && req.GetMaxAmount() == "20.5" &&
			req.GetSyncRunId() == syncRun && len(req.GetTypes()) == 2
	}}).Return(&transactionpb.ListTransactionsResponse{}, nil)
	resp := serve(handlers.ListTransactions, "GET", "/transaction?account_id="+uuid.NewString()+","+uuid.NewString()+
		"&currency=EUR,USD&source=csv&source=api&min_amount=10&max_amount=20.5&sync_run_id="+syncRun+"&type=buy,sell", nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	// a single currency keeps the historical field
	c.transaction.EXPECT().ListTransactions(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*transactionpb.ListTransactionsRequest)
		return req.GetCurrency() == "EUR" && len(req.GetCurrencies()) == 0
	}}).Return(&transactionpb.ListTransactionsResponse{}, nil)
	resp = serve(handlers.ListTransactions, "GET", "/transaction?currency=EUR", nil, "")
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}
