package handlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestImportProfile: brokers matched by name, existing accounts reused, transactions only created in new accounts
func TestImportProfile(t *testing.T) {
	ctrl := gomock.NewController(t)
	userID := uuid.New().String()
	brokerID, assetID := uuid.New(), uuid.New()
	tc := setUserClients(ctrl, userID, uuid.Nil)
	bc := mocks.NewMockBrokerServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc), clients.WithBrokerClient(bc)))

	bc.EXPECT().ListBrokers(gomock.Any(), gomock.Any()).Return(&brokerpb.ListBrokersResponse{
		Brokers: []*brokerpb.Broker{{Id: brokerID.String(), Name: "Boursorama"}}}, nil).Times(2)
	bc.EXPECT().ListUserBrokers(gomock.Any(), gomock.Any()).Return(&brokerpb.ListUserBrokersResponse{}, nil)
	bc.EXPECT().CreateBrokerUser(gomock.Any(), gomock.Any()).Return(&brokerpb.CreateBrokerUserResponse{}, nil)
	tc.EXPECT().CreateAsset(gomock.Any(), gomock.Any()).Return(&transactionpb.CreateAssetResponse{
		Asset: &transactionpb.Asset{Id: assetID.String(), Symbol: "CW8"}}, nil)
	tc.EXPECT().ListAccounts(gomock.Any(), gomock.Any()).Return(&transactionpb.ListAccountsResponse{
		Accounts: []*transactionpb.Account{{Id: uuid.New().String(), BrokerId: brokerID.String(), Name: "PEA"}}}, nil)
	newAccount := uuid.New()
	tc.EXPECT().CreateAccount(gomock.Any(), gomock.Any()).Return(&transactionpb.AccountResponse{
		Account: &transactionpb.Account{Id: newAccount.String(), BrokerId: brokerID.String(), Name: "CTO"}}, nil)
	tc.EXPECT().CreateTransaction(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ any, req *transactionpb.CreateTransactionRequest, _ ...any) (*transactionpb.CreateTransactionResponse, error) {
			assert.Equal(t, newAccount.String(), req.GetInput().GetAccountId())
			assert.Equal(t, assetID.String(), req.GetInput().GetAssetId())
			return &transactionpb.CreateTransactionResponse{}, nil
		})

	oldPEA, oldCTO, oldAsset := uuid.New(), uuid.New(), uuid.New()
	body := `{"version":1,"brokers":[{"id":"` + uuid.New().String() + `","name":"boursorama"}],
		"assets":[{"id":"` + oldAsset.String() + `","symbol":"CW8","name":"MSCI World","type":"etf"}],
		"accounts":[{"id":"` + oldPEA.String() + `","broker":"Boursorama","name":"pea","type":"pea"},
		            {"id":"` + oldCTO.String() + `","broker":"Boursorama","name":"CTO","type":"cto"}],
		"transactions":[{"account_id":"` + oldPEA.String() + `","asset_id":"` + oldAsset.String() + `","date":"2024-01-02T00:00:00Z","transaction_type":"BUY","quantity":"1","price":"10","fee":"0"},
		                {"account_id":"` + oldCTO.String() + `","asset_id":"` + oldAsset.String() + `","date":"2024-01-02T00:00:00Z","transaction_type":"BUY","quantity":"1","price":"10","fee":"0"}]}`
	response := serve(handlers.ImportProfile, http.MethodPost, "/api/v1/import/profile", strings.NewReader(body), "application/json")
	require.Equal(t, http.StatusOK, response.StatusCode)

	var result handlers.ProfileImportResult
	require.NoError(t, json.NewDecoder(response.Body).Decode(&result))
	assert.Equal(t, handlers.ProfileImportResult{BrokersAdded: 1, AccountsCreated: 1, AccountsExisting: 1, AssetsCreated: 1,
		TransactionsCreated: 1, TransactionsSkipped: 1, Errors: []string{}}, result)
}

func TestImportProfileInvalid(t *testing.T) {
	ctrl := gomock.NewController(t)
	setUserClients(ctrl, uuid.New().String(), uuid.Nil)
	for _, body := range []string{`{"version":2}`, `not json`} {
		response := serve(handlers.ImportProfile, http.MethodPost, "/api/v1/import/profile", strings.NewReader(body), "application/json")
		assert.Equal(t, http.StatusBadRequest, response.StatusCode, body)
	}
}

// profileExportMocks: one broker, one account with transactions on two assets
func profileExportMocks(t *testing.T) (brokerID, accountID, assetA, assetB uuid.UUID) {
	ctrl := gomock.NewController(t)
	brokerID, accountID, assetA, assetB = uuid.New(), uuid.New(), uuid.New(), uuid.New()
	tc := setUserClients(ctrl, uuid.New().String(), uuid.Nil)
	bc := mocks.NewMockBrokerServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc), clients.WithBrokerClient(bc)))
	broker := &brokerpb.Broker{Id: brokerID.String(), Name: "Boursorama"}
	bc.EXPECT().ListBrokers(gomock.Any(), gomock.Any()).Return(&brokerpb.ListBrokersResponse{Brokers: []*brokerpb.Broker{broker}}, nil).AnyTimes()
	bc.EXPECT().ListUserBrokers(gomock.Any(), gomock.Any()).Return(&brokerpb.ListUserBrokersResponse{
		UserBrokers: []*brokerpb.BrokerUser{{UserId: uuid.New().String(), Broker: broker}}}, nil).AnyTimes()
	tc.EXPECT().ListAccounts(gomock.Any(), gomock.Any()).Return(&transactionpb.ListAccountsResponse{
		Accounts: []*transactionpb.Account{{Id: accountID.String(), BrokerId: brokerID.String(), Name: "PEA", Type: "pea"}}}, nil).AnyTimes()
	tc.EXPECT().ListTransactions(gomock.Any(), gomock.Any()).Return(&transactionpb.ListTransactionsResponse{Transactions: []*transactionpb.Transaction{
		{Id: uuid.New().String(), AccountId: accountID.String(), BrokerId: brokerID.String(), AssetId: assetA.String(), Date: timestamppb.Now(), Quantity: "1"},
		{Id: uuid.New().String(), AccountId: accountID.String(), BrokerId: brokerID.String(), AssetId: assetB.String(), Date: timestamppb.Now(), Quantity: "2"},
	}}, nil).AnyTimes()
	tc.EXPECT().GetAsset(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ any, req *transactionpb.GetAssetRequest, _ ...any) (*transactionpb.GetAssetResponse, error) {
			return &transactionpb.GetAssetResponse{Asset: &transactionpb.Asset{Id: req.GetId(), Symbol: "S-" + req.GetId()[:4]}}, nil
		}).AnyTimes()
	return
}

func TestExportProfileAssetFilter(t *testing.T) {
	_, accountID, assetA, _ := profileExportMocks(t)
	response := serve(handlers.ExportProfile, http.MethodGet, "/api/v1/export/profile?asset_id="+assetA.String(), nil, "")
	require.Equal(t, http.StatusOK, response.StatusCode)
	var bundle handlers.ProfileExport
	require.NoError(t, json.NewDecoder(response.Body).Decode(&bundle))
	require.Len(t, bundle.Accounts, 1)
	assert.Equal(t, accountID, bundle.Accounts[0].ID)
	require.Len(t, bundle.Assets, 1)
	assert.Equal(t, assetA, bundle.Assets[0].ID)
	assert.Len(t, bundle.Transactions, 1)
	assert.Len(t, bundle.Brokers, 1)
}

// TestExportPositions: filtered on the assets, CSV with the account names and comma decimals
func TestExportPositions(t *testing.T) {
	ctrl := gomock.NewController(t)
	tc := setUserClients(ctrl, uuid.New().String(), uuid.Nil)
	pc := mocks.NewMockPortfolioServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc), clients.WithPortfolioClient(pc)))
	accountID, kept := uuid.New().String(), uuid.New().String()
	pc.EXPECT().GetPositions(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ any, req *portfoliopb.GetPositionsRequest, _ ...any) (*portfoliopb.GetPositionsResponse, error) {
			assert.Equal(t, []string{accountID}, req.GetAccountIds())
			return &portfoliopb.GetPositionsResponse{Date: "2026-12-15", Positions: []*portfoliopb.Position{
				{AssetId: kept, Symbol: "CW8", Quantity: "1.5", MarketValue: "180.25",
					Accounts: []*portfoliopb.PositionAccount{{AccountName: "PEA"}, {AccountName: "CTO"}}},
				{AssetId: uuid.New().String(), Symbol: "BTC", Quantity: "0.1", MarketValue: "9000"},
			}}, nil
		})
	target := "/api/v1/export/positions?format=csv&delimiter=semicolon&decimal_separator=comma&columns=asset_symbol,accounts,quantity,market_value" +
		"&account_id=" + accountID + "&asset_id=" + kept
	response := serve(handlers.ExportPositions, http.MethodGet, target, nil, "")
	require.Equal(t, http.StatusOK, response.StatusCode)
	assert.Equal(t, `attachment; filename="fihub_positions_PEA-CTO_CW8_2026-12-15.csv"; filename*=UTF-8''fihub_positions_PEA-CTO_CW8_2026-12-15.csv`, response.Header.Get("Content-Disposition"))
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	require.Len(t, lines, 2) // header + the kept asset
	assert.Equal(t, "CW8;PEA, CTO;1,5;180,25", strings.TrimSpace(lines[1]))
}

func TestGetExportTree(t *testing.T) {
	brokerID, accountID, assetA, assetB := profileExportMocks(t)
	response := serve(handlers.GetExportTree, http.MethodGet, "/api/v1/export/tree", nil, "")
	require.Equal(t, http.StatusOK, response.StatusCode)
	var tree []handlers.ExportTreeBroker
	require.NoError(t, json.NewDecoder(response.Body).Decode(&tree))
	require.Len(t, tree, 1)
	assert.Equal(t, brokerID, tree[0].ID)
	require.Len(t, tree[0].Accounts, 1)
	assert.Equal(t, accountID, tree[0].Accounts[0].ID)
	require.Len(t, tree[0].Accounts[0].Assets, 2)
	assert.Equal(t, []uuid.UUID{assetA, assetB}, []uuid.UUID{tree[0].Accounts[0].Assets[0].ID, tree[0].Accounts[0].Assets[1].ID})
}

// TestExportPositionsWithTransactions: one JSON object with both tables, CSV refused
func TestExportPositionsWithTransactions(t *testing.T) {
	ctrl := gomock.NewController(t)
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(uuid.New().String(), true).AnyTimes()
	handlers.ReplaceGlobals(m)
	brokerID, accountID := uuid.NewString(), uuid.NewString()
	tc := mocks.NewMockTransactionServiceClient(ctrl)
	tc.EXPECT().ListTransactions(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ any, req *transactionpb.ListTransactionsRequest, _ ...any) (*transactionpb.ListTransactionsResponse, error) {
			assert.Equal(t, []string{accountID}, req.GetAccountIds())
			return &transactionpb.ListTransactionsResponse{Transactions: sampleProtoTransactions(brokerID), Total: 2}, nil
		})
	bc := mocks.NewMockBrokerServiceClient(ctrl)
	bc.EXPECT().ListBrokers(gomock.Any(), gomock.Any()).Return(&brokerpb.ListBrokersResponse{Brokers: []*brokerpb.Broker{{Id: brokerID, Name: "Broker"}}}, nil)
	pc := mocks.NewMockPortfolioServiceClient(ctrl)
	pc.EXPECT().GetPositions(gomock.Any(), gomock.Any()).Return(&portfoliopb.GetPositionsResponse{
		Date: "2026-12-15", Positions: []*portfoliopb.Position{{AssetId: uuid.NewString(), Symbol: "CW8", Quantity: "1.5"}},
	}, nil).Times(2)
	clients.ReplaceGlobals(clients.NewClients(clients.WithTransactionClient(tc), clients.WithBrokerClient(bc), clients.WithPortfolioClient(pc)))

	base := "/api/v1/export/positions?transactions=true&tx_preset=compact&columns=asset_symbol,quantity&account_id=" + accountID
	response := serve(handlers.ExportPositions, http.MethodGet, base+"&format=json", nil, "")
	require.Equal(t, http.StatusOK, response.StatusCode)
	var body struct {
		Positions    []map[string]string `json:"positions"`
		Transactions []map[string]string `json:"transactions"`
	}
	require.NoError(t, json.NewDecoder(response.Body).Decode(&body))
	assert.Equal(t, []map[string]string{{"asset_symbol": "CW8", "quantity": "1.5"}}, body.Positions)
	require.Len(t, body.Transactions, 2)
	assert.Len(t, body.Transactions[0], 9) // compact preset

	response = serve(handlers.ExportPositions, http.MethodGet, base+"&format=csv", nil, "")
	assert.Equal(t, http.StatusBadRequest, response.StatusCode)
}
