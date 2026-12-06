package handlers_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func setSyncClient(t *testing.T, user string, accountID uuid.UUID) *mocks.MockSyncServiceClient {
	ctrl := gomock.NewController(t)
	m := mocks.NewMockApiUtils(ctrl)
	m.EXPECT().GetUserIDFromContext(gomock.Any()).Return(user, true).AnyTimes()
	m.EXPECT().ParseParamUUID(gomock.Any(), gomock.Any(), "id").Return(accountID, true).AnyTimes()
	handlers.ReplaceGlobals(m)
	sc := mocks.NewMockSyncServiceClient(ctrl)
	clients.ReplaceGlobals(clients.NewClients(clients.WithSyncClient(sc)))
	return sc
}

func TestSyncHandlers(t *testing.T) {
	user, accountID := uuid.NewString(), uuid.New()
	sc := setSyncClient(t, user, accountID)

	sc.EXPECT().ListProviders(gomock.Any(), gomock.Any()).Return(&syncpb.ListProvidersResponse{Providers: []*syncpb.Provider{
		{Id: "bitcoin", Name: "Bitcoin", AccountTypes: []string{"wallet"}, Config: &syncpb.ProviderConfig{NeedsAddresses: true}, Available: true},
	}}, nil)
	resp := serve(handlers.ListSyncProviders, "GET", "/sync/providers", nil, "")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var providers []map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&providers))
	assert.Equal(t, map[string]any{"needs_credentials": false, "needs_addresses": true}, providers[0]["config"])

	sc.EXPECT().GetSyncSettings(gomock.Any(), gomock.Any()).Return(&syncpb.SyncSettingsResponse{Config: &syncpb.SyncConfig{}}, nil)
	resp = serve(handlers.GetAccountSync, "GET", "/account/x/sync", nil, "")
	var settings map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&settings))
	assert.Nil(t, settings["provider"])
	assert.Nil(t, settings["last_run"])
	assert.Equal(t, false, settings["running"])

	sc.EXPECT().SetSyncSettings(gomock.Any(), &matcher{func(x any) bool {
		req := x.(*syncpb.SetSyncSettingsRequest)
		return req.GetUserId() == user && req.GetProvider() == "bitcoin" && req.GetAutoSync() && len(req.GetConfig().GetAddresses()) == 1
	}}).Return(nil, status.Error(codes.InvalidArgument, "address-invalid"))
	resp = serve(handlers.SetAccountSync, "PUT", "/account/x/sync", strings.NewReader(`{"provider":"bitcoin","config":{"addresses":["x"]},"auto_sync":true}`), "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	sc.EXPECT().TriggerSync(gomock.Any(), gomock.Any()).Return(&syncpb.SyncRunResponse{Run: &syncpb.SyncRun{Id: uuid.NewString(), Status: "queued", Trigger: "manual"}}, nil)
	resp = serve(handlers.RunAccountSync, "POST", "/account/x/sync/run", nil, "")
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	sc.EXPECT().TriggerSync(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Aborted, "sync-already-running"))
	resp = serve(handlers.RunAccountSync, "POST", "/account/x/sync/run", nil, "")
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	sc.EXPECT().TriggerSync(gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.FailedPrecondition, "sync-not-configured"))
	resp = serve(handlers.RunAccountSync, "POST", "/account/x/sync/run", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	sc.EXPECT().TestSync(gomock.Any(), gomock.Any()).Return(&syncpb.TestSyncResponse{Ok: true}, nil)
	resp = serve(handlers.TestAccountSync, "POST", "/account/x/sync/test", nil, "")
	var ok map[string]bool
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&ok))
	assert.True(t, ok["ok"])

	resp = serve(handlers.ListAccountSyncRuns, "GET", "/account/x/sync/runs?page_size=1000", nil, "")
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	sc.EXPECT().ListSyncRuns(gomock.Any(), gomock.Any()).Return(&syncpb.ListSyncRunsResponse{Page: 1, PageSize: 20}, nil)
	resp = serve(handlers.ListAccountSyncRuns, "GET", "/account/x/sync/runs", nil, "")
	var page map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&page))
	assert.Equal(t, []any{}, page["items"])

	sc.EXPECT().DisableSync(gomock.Any(), gomock.Any()).Return(&syncpb.DisableSyncResponse{}, nil)
	resp = serve(handlers.DeleteAccountSync, "DELETE", "/account/x/sync", nil, "")
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	sc.EXPECT().ListBalances(gomock.Any(), gomock.Any()).Return(&syncpb.ListBalancesResponse{Balances: []*syncpb.Balance{
		{Asset: &syncpb.BalanceAsset{Id: uuid.NewString(), Symbol: "BTC"}, Quantity: "0.5", Source: "bitcoin"}}}, nil)
	resp = serve(handlers.ListAccountBalances, "GET", "/account/x/balances", nil, "")
	var balances []map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&balances))
	assert.Equal(t, "0.5", balances[0]["quantity"])
}
