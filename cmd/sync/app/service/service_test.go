package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/sync/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/sync/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const btcAddress = "bc1qar0srrr7xfkvy5l643lydnw9re59gtzzwf5mdq"

type validator struct{ err error }

func (v *validator) Provider() string                                 { return "bitcoin" }
func (v *validator) Validate(context.Context, connector.Config) error { return v.err }
func (v *validator) Fetch(context.Context, connector.Config, time.Time) (connector.Result, error) {
	return connector.Result{}, nil
}

func setup(t *testing.T, etherscanKey string) (*Service, *repositories.Memory, uuid.UUID) {
	repo := repositories.NewMemory()
	t.Cleanup(repositories.ReplaceGlobals(repo))
	registry := NewRegistry(ProvidersConfig{EtherscanAPIKey: etherscanKey, BinanceBaseURL: "http://127.0.0.1:1", EsploraBaseURL: "http://127.0.0.1:1", EtherscanBaseURL: "http://127.0.0.1:1"})
	return &Service{Engine: worker.New(registry, worker.Config{})}, repo, uuid.New()
}

func addAccount(repo *repositories.Memory, user uuid.UUID, t models.AccountType) uuid.UUID {
	id := uuid.New()
	repo.Accounts[id] = repositories.Account{ID: id, UserID: user, Type: t, Currency: "EUR", SyncConfig: []byte("{}")}
	return id
}

func code(t *testing.T, err error) (codes.Code, string) {
	t.Helper()
	s, ok := status.FromError(err)
	require.True(t, ok)
	return s.Code(), s.Message()
}

func TestListProviders(t *testing.T) {
	s, _, _ := setup(t, "")
	resp, err := s.ListProviders(context.Background(), &syncpb.ListProvidersRequest{})
	require.NoError(t, err)
	available := map[string]bool{}
	for _, p := range resp.GetProviders() {
		available[p.GetId()] = p.GetAvailable()
	}
	assert.Equal(t, map[string]bool{"binance": true, "bitcoin": true, "ethereum": false}, available)

	s, _, _ = setup(t, "key")
	resp, _ = s.ListProviders(context.Background(), &syncpb.ListProvidersRequest{})
	assert.True(t, resp.GetProviders()[2].GetAvailable())
	assert.True(t, resp.GetProviders()[2].GetConfig().GetNeedsAddresses())
	assert.True(t, resp.GetProviders()[0].GetConfig().GetNeedsCredentials())
}

func TestSetSyncSettingsValidation(t *testing.T) {
	s, repo, user := setup(t, "")
	wallet := addAccount(repo, user, models.AccountTypeWallet)
	exchange := addAccount(repo, user, models.AccountTypeExchange)
	bank := addAccount(repo, user, models.AccountTypeBank)
	ctx := context.Background()
	set := func(account uuid.UUID, provider string, addresses ...string) error {
		_, err := s.SetSyncSettings(ctx, &syncpb.SetSyncSettingsRequest{UserId: user.String(), AccountId: account.String(),
			Provider: provider, Config: &syncpb.SyncConfig{Addresses: addresses}})
		return err
	}
	cases := []struct {
		err     error
		code    codes.Code
		message string
	}{
		{set(wallet, "binance"), codes.InvalidArgument, "provider-invalid"},          // wrong account type
		{set(wallet, "nope", btcAddress), codes.InvalidArgument, "provider-invalid"}, // unknown
		{set(wallet, "ethereum", "0x5aaeb6053f3e94c9b9a09f33669435e7ef1beaed"), codes.InvalidArgument, "provider-unavailable"},
		{set(bank, "bank"), codes.InvalidArgument, "provider-invalid"}, // the stub bank provider is gone
		{set(wallet, "bitcoin", "not-an-address"), codes.InvalidArgument, "address-invalid"},
		{set(wallet, "bitcoin"), codes.InvalidArgument, "address-invalid"},
		{set(exchange, "binance"), codes.InvalidArgument, "credentials-required"},
		{set(uuid.New(), "bitcoin", btcAddress), codes.NotFound, "account-not-found"},
	}
	for i, c := range cases {
		gotCode, gotMessage := code(t, c.err)
		assert.Equal(t, c.code, gotCode, i)
		assert.Equal(t, c.message, gotMessage, i)
	}

	// another user's account is not found
	_, err := s.GetSyncSettings(ctx, &syncpb.GetSyncSettingsRequest{UserId: uuid.NewString(), AccountId: wallet.String()})
	c, _ := code(t, err)
	assert.Equal(t, codes.NotFound, c)
}

func TestSettingsLifecycle(t *testing.T) {
	s, repo, user := setup(t, "")
	wallet := addAccount(repo, user, models.AccountTypeWallet)
	ctx := context.Background()
	ids := &syncpb.GetSyncSettingsRequest{UserId: user.String(), AccountId: wallet.String()}

	got, err := s.GetSyncSettings(ctx, ids)
	require.NoError(t, err)
	assert.Nil(t, got.Provider)
	assert.False(t, got.GetRunning())

	// not configured: no run, no test
	_, err = s.TriggerSync(ctx, &syncpb.TriggerSyncRequest{UserId: user.String(), AccountId: wallet.String()})
	c, m := code(t, err)
	assert.Equal(t, codes.FailedPrecondition, c)
	assert.Equal(t, "sync-not-configured", m)
	_, err = s.TestSync(ctx, &syncpb.TestSyncRequest{UserId: user.String(), AccountId: wallet.String()})
	_, m = code(t, err)
	assert.Equal(t, "sync-not-configured", m)

	got, err = s.SetSyncSettings(ctx, &syncpb.SetSyncSettingsRequest{UserId: user.String(), AccountId: wallet.String(),
		Provider: "Bitcoin", Config: &syncpb.SyncConfig{Addresses: []string{" " + btcAddress, btcAddress}}, AutoSync: true})
	require.NoError(t, err)
	assert.Equal(t, "bitcoin", got.GetProvider())
	assert.Equal(t, []string{btcAddress}, got.GetConfig().GetAddresses())
	assert.True(t, got.GetAutoSync())
	var stored models.SyncConfig
	require.NoError(t, json.Unmarshal(repo.Accounts[wallet].SyncConfig, &stored))
	assert.Equal(t, []string{btcAddress}, stored.Addresses)

	// manual run, then conflict while running
	run, err := s.TriggerSync(ctx, &syncpb.TriggerSyncRequest{UserId: user.String(), AccountId: wallet.String()})
	require.NoError(t, err)
	assert.Equal(t, "queued", run.GetRun().GetStatus())
	assert.Equal(t, "manual", run.GetRun().GetTrigger())
	again, err := s.TriggerSync(ctx, &syncpb.TriggerSyncRequest{UserId: user.String(), AccountId: wallet.String()})
	require.NoError(t, err, "a queued run is expedited")
	assert.Equal(t, run.GetRun().GetId(), again.GetRun().GetId())
	_, err = repo.ClaimNext()
	require.NoError(t, err)
	_, err = s.TriggerSync(ctx, &syncpb.TriggerSyncRequest{UserId: user.String(), AccountId: wallet.String()})
	c, m = code(t, err)
	assert.Equal(t, codes.Aborted, c)
	assert.Equal(t, "sync-already-running", m)

	got, err = s.GetSyncSettings(ctx, ids)
	require.NoError(t, err)
	assert.True(t, got.GetRunning())
	assert.Equal(t, "running", got.GetLastRun().GetStatus())

	runs, err := s.ListSyncRuns(ctx, &syncpb.ListSyncRunsRequest{UserId: user.String(), AccountId: wallet.String()})
	require.NoError(t, err)
	assert.EqualValues(t, 1, runs.GetTotal())
	assert.EqualValues(t, models.DefaultSyncRunPageSize, runs.GetPageSize())
	_, err = s.ListSyncRuns(ctx, &syncpb.ListSyncRunsRequest{UserId: user.String(), AccountId: wallet.String(), PageSize: 1000})
	c, _ = code(t, err)
	assert.Equal(t, codes.InvalidArgument, c)

	// balances
	repo.SetBalance(wallet, models.AccountBalance{Asset: models.Asset{ID: uuid.New(), Symbol: "BTC"}, Quantity: decimal.RequireFromString("0.5"), AsOf: time.Now(), Source: "bitcoin"})
	balances, err := s.ListBalances(ctx, &syncpb.ListBalancesRequest{UserId: user.String(), AccountId: wallet.String()})
	require.NoError(t, err)
	require.Len(t, balances.GetBalances(), 1)
	assert.Equal(t, "0.5", balances.GetBalances()[0].GetQuantity())

	// disable: settings cleared
	_, err = s.DisableSync(ctx, &syncpb.DisableSyncRequest{UserId: user.String(), AccountId: wallet.String()})
	require.NoError(t, err)
	got, err = s.GetSyncSettings(ctx, ids)
	require.NoError(t, err)
	assert.Nil(t, got.Provider)
	assert.False(t, got.GetAutoSync())
}

func TestTestSync(t *testing.T) {
	s, repo, user := setup(t, "")
	v := &validator{}
	s.Engine.Registry = connector.NewRegistry(
		connector.ProviderInfo{SyncProvider: models.SyncProvider{ID: "bitcoin", AccountTypes: []models.AccountType{models.AccountTypeWallet}}, Connector: v},
		connector.ProviderInfo{SyncProvider: models.SyncProvider{ID: "binance", AccountTypes: []models.AccountType{models.AccountTypeExchange},
			Config: models.SyncProviderConfig{NeedsCredentials: true}}, Connector: v},
	)
	wallet := addAccount(repo, user, models.AccountTypeWallet)
	provider := "bitcoin"
	a := repo.Accounts[wallet]
	a.SyncProvider = &provider
	repo.Accounts[wallet] = a
	req := &syncpb.TestSyncRequest{UserId: user.String(), AccountId: wallet.String()}

	resp, err := s.TestSync(context.Background(), req)
	require.NoError(t, err)
	assert.True(t, resp.GetOk())

	v.err = connector.Permanent(connector.CodeAddressInvalid, "detail never exposed")
	_, err = s.TestSync(context.Background(), req)
	c, m := code(t, err)
	assert.Equal(t, codes.InvalidArgument, c)
	assert.Equal(t, "address-invalid", m)

	// binance without decryptable credentials
	exchange := addAccount(repo, user, models.AccountTypeExchange)
	binance := "binance"
	a = repo.Accounts[exchange]
	a.SyncProvider = &binance
	repo.Accounts[exchange] = a
	_, err = s.TestSync(context.Background(), &syncpb.TestSyncRequest{UserId: user.String(), AccountId: exchange.String()})
	_, m = code(t, err)
	assert.Equal(t, "credentials-required", m)
	repo.Credentials[exchange] = repositories.StoredCredentials{Kind: "api_key", Envelope: crypto.Envelope{KeyVersion: 1}}
	_, err = s.TestSync(context.Background(), &syncpb.TestSyncRequest{UserId: user.String(), AccountId: exchange.String()})
	_, m = code(t, err)
	assert.Equal(t, "credentials-invalid", m)
}

func TestNormalizeConfig(t *testing.T) {
	cfg, err := NormalizeConfig("ethereum", models.SyncConfig{Addresses: []string{"0x5aAeb6053F3E94C9b9A09f33669435E7Ef1BeAed"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"0x5aaeb6053f3e94c9b9a09f33669435e7ef1beaed"}, cfg.Addresses)
	assert.Equal(t, []string{"ethereum"}, cfg.Chains)
	_, err = NormalizeConfig("ethereum", models.SyncConfig{Addresses: []string{"0x5aaeb6053f3e94c9b9a09f33669435e7ef1beaed"}, Chains: []string{"solana"}})
	assert.ErrorIs(t, err, models.ErrSyncChainInvalid)
	cfg, err = NormalizeConfig("binance", models.SyncConfig{Addresses: []string{"x"}})
	require.NoError(t, err)
	assert.Empty(t, cfg.Addresses)
}
