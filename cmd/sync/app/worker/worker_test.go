package worker

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/sync/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/credentials"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// fakeConnector returns the configured result or errors (one per call, then the result)
type fakeConnector struct {
	id      string
	errs    []error
	result  connector.Result
	configs []connector.Config
	since   []time.Time
}

func (f *fakeConnector) Provider() string { return f.id }

func (f *fakeConnector) Validate(ctx context.Context, cfg connector.Config) error { return nil }

func (f *fakeConnector) Fetch(ctx context.Context, cfg connector.Config, since time.Time) (connector.Result, error) {
	f.configs = append(f.configs, cfg)
	f.since = append(f.since, since)
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return connector.Result{}, err
	}
	return f.result, nil
}

type fixture struct {
	repo    *repositories.Memory
	engine  *Engine
	conn    *fakeConnector
	account repositories.Account
	now     time.Time
}

func newFixture(t *testing.T, provider string, needsCredentials bool) *fixture {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	repo := repositories.NewMemory()
	repo.Now = func() time.Time { return now }
	t.Cleanup(repositories.ReplaceGlobals(repo))

	conn := &fakeConnector{id: provider}
	registry := connector.NewRegistry(connector.ProviderInfo{
		SyncProvider: models.SyncProvider{ID: provider, AccountTypes: []models.AccountType{models.AccountTypeWallet, models.AccountTypeExchange},
			Config: models.SyncProviderConfig{NeedsCredentials: needsCredentials}},
		Connector: conn,
	})
	engine := New(registry, Config{})
	engine.Now = func() time.Time { return now }

	cfg, _ := json.Marshal(models.SyncConfig{Addresses: []string{"addr"}})
	account := repositories.Account{ID: uuid.New(), UserID: uuid.New(), BrokerID: uuid.New(), Type: models.AccountTypeWallet,
		Currency: "EUR", SyncProvider: &provider, SyncConfig: cfg, AutoSync: true}
	repo.Accounts[account.ID] = account
	return &fixture{repo: repo, engine: engine, conn: conn, account: account, now: now}
}

func (f *fixture) runOnce(t *testing.T) models.SyncRun {
	require.True(t, f.engine.ClaimAndRun(context.Background()))
	last, err := f.repo.LastRun(f.account.ID)
	require.NoError(t, err)
	return *last
}

func TestRetryDelay(t *testing.T) {
	transient := connector.Transient(connector.CodeNetwork, "")
	for attempt, want := range map[int]time.Duration{1: time.Minute, 2: 5 * time.Minute, 3: 30 * time.Minute} {
		d, ok := RetryDelay(transient, attempt)
		assert.True(t, ok)
		assert.Equal(t, want, d)
	}
	_, ok := RetryDelay(transient, 4)
	assert.False(t, ok)
	_, ok = RetryDelay(connector.Permanent(connector.CodeCredentialsInvalid, ""), 1)
	assert.False(t, ok)
	_, ok = RetryDelay(nil, 1)
	assert.False(t, ok)
}

func TestSanitize(t *testing.T) {
	date := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	long := string(make([]byte, 600))
	txs := Sanitize([]connector.NormalizedTx{
		{ExternalID: "a", Date: date, Type: models.TransferIn, AssetSymbol: " btc ", Quantity: decimal.NewFromInt(-1), FeeCurrency: "BTC", Notes: &long},
		{ExternalID: "a", Date: date, Type: models.TransferIn, AssetSymbol: "BTC"}, // duplicate
		{ExternalID: "", Date: date, Type: models.TransferIn, AssetSymbol: "BTC"},  // no id
		{ExternalID: "b", Date: date, Type: "UNKNOWN", AssetSymbol: "BTC"},         // invalid type
		{ExternalID: "c", Type: models.BUY, AssetSymbol: "BTC"},                    // no date
		{ExternalID: "d", Date: date, Type: models.BUY, AssetSymbol: "X", Currency: "TOO-LONG-CURRENCY", Price: decimal.NewFromInt(5), Fee: decimal.NewFromInt(1), FeeCurrency: "?"},
	}, "EUR")
	require.Len(t, txs, 2)
	assert.Equal(t, "BTC", txs[0].AssetSymbol)
	assert.Equal(t, "1", txs[0].Quantity.String())
	assert.Equal(t, "EUR", txs[0].Currency)
	assert.Len(t, []rune(*txs[0].Notes), models.NotesMaxLength)
	assert.Equal(t, "EUR", txs[1].Currency)
	assert.True(t, txs[1].Price.IsZero())
	assert.Equal(t, "EUR", txs[1].FeeCurrency)
	assert.True(t, txs[1].Fee.IsZero())
}

func TestRunSuccessStoresStateAndUsesIt(t *testing.T) {
	f := newFixture(t, "bitcoin", false)
	date := f.now.Add(-time.Hour)
	f.conn.result = connector.Result{
		Transactions: []connector.NormalizedTx{
			{ExternalID: "x1", Date: date, Type: models.TransferIn, AssetSymbol: "BTC", Quantity: decimal.NewFromInt(1)},
			{ExternalID: "x2", Date: date, Type: models.TransferOut, AssetSymbol: "BTC", Quantity: decimal.NewFromInt(1)},
		},
		Balances: []connector.Balance{{AssetSymbol: "BTC", Quantity: decimal.Zero, AsOf: f.now}},
		Cursor:   "c1",
	}
	_, err := f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	run := f.runOnce(t)
	assert.Equal(t, models.SyncRunSuccess, run.Status)
	assert.Equal(t, 2, run.Imported)
	assert.Equal(t, 1, run.Attempt)
	assert.True(t, f.conn.since[0].IsZero(), "first run: whole history")
	assert.Equal(t, []string{"addr"}, f.conn.configs[0].Addresses)
	assert.Nil(t, f.conn.configs[0].Credentials)

	// second run: duplicates, cursor and since (last success - overlap) given to the connector
	_, err = f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	run = f.runOnce(t)
	assert.Equal(t, 0, run.Imported)
	assert.Equal(t, 2, run.Duplicates)
	assert.Equal(t, "c1", f.conn.configs[1].Cursor)
	assert.Equal(t, f.now.Add(-24*time.Hour), f.conn.since[1])
}

func TestTransientErrorsAreRetriedWithBackoffThenFail(t *testing.T) {
	f := newFixture(t, "bitcoin", false)
	transient := connector.Transient(connector.CodeRateLimited, "rate limit reached")
	f.conn.errs = []error{transient, transient, transient, transient}
	_, err := f.repo.Enqueue(f.account.ID, models.SyncTriggerSchedule)
	require.NoError(t, err)

	for i, delay := range Backoff {
		run := f.runOnce(t)
		assert.Equal(t, models.SyncRunQueued, run.Status, "attempt %d", i+1)
		assert.Equal(t, i+1, run.Attempt)
		assert.Equal(t, f.now.Add(delay), run.NextAttempt)
		require.NotNil(t, run.ErrorCode)
		assert.Equal(t, connector.CodeRateLimited, *run.ErrorCode)
		// not runnable before its next attempt
		assert.False(t, f.engine.ClaimAndRun(context.Background()))
		_, err := f.repo.Expedite(run.ID)
		require.NoError(t, err)
	}
	run := f.runOnce(t)
	assert.Equal(t, models.SyncRunError, run.Status)
	assert.Equal(t, len(Backoff)+1, run.Attempt)
	state, _ := f.repo.GetState(f.account.ID)
	assert.Equal(t, connector.CodeRateLimited, *state.LastErrorCode)
}

func TestPermanentErrorsAreNotRetried(t *testing.T) {
	f := newFixture(t, "binance", true)
	f.account.Type = models.AccountTypeExchange
	f.repo.Accounts[f.account.ID] = f.account
	_, err := f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)

	// no credentials stored: credentials-required without calling the provider
	run := f.runOnce(t)
	assert.Equal(t, models.SyncRunError, run.Status)
	assert.Equal(t, models.ErrSyncCredentialsRequired.Error(), *run.ErrorCode)
	assert.Empty(t, f.conn.configs)

	// stored credentials are decrypted for the connector; its permanent error is not retried
	key, err := crypto.GenerateKey()
	require.NoError(t, err)
	keyring, err := crypto.NewKeyring(1, map[int][]byte{1: key})
	require.NoError(t, err)
	t.Cleanup(crypto.ReplaceGlobals(keyring))
	env, err := credentials.Seal(f.account.ID, models.CredentialsInput{Kind: "api_key", APIKey: "the-key", APISecret: "the-secret"})
	require.NoError(t, err)
	f.repo.Credentials[f.account.ID] = repositories.StoredCredentials{Kind: "api_key", Envelope: env}
	f.conn.errs = []error{connector.Permanent(connector.CodeKeyNotReadOnly, "the api key allows trading or withdrawals")}

	_, err = f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	run = f.runOnce(t)
	assert.Equal(t, models.SyncRunError, run.Status)
	assert.Equal(t, connector.CodeKeyNotReadOnly, *run.ErrorCode)
	assert.NotContains(t, *run.ErrorDetail, "the-secret")
	require.Len(t, f.conn.configs, 1)
	assert.Equal(t, "the-key", f.conn.configs[0].Credentials.APIKey)
	assert.Equal(t, "the-secret", f.conn.configs[0].Credentials.APISecret)

	// credentials sealed for another account cannot be decrypted
	f.repo.Credentials[f.account.ID] = repositories.StoredCredentials{Kind: "api_key", Envelope: func() crypto.Envelope {
		e, _ := credentials.Seal(uuid.New(), models.CredentialsInput{APIKey: "k", APISecret: "s"})
		return e
	}()}
	_, err = f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	run = f.runOnce(t)
	assert.Equal(t, connector.CodeCredentialsInvalid, *run.ErrorCode)
}

func TestDisabledProviderFails(t *testing.T) {
	f := newFixture(t, "bitcoin", false)
	_, err := f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	a := f.repo.Accounts[f.account.ID]
	a.SyncProvider = nil
	f.repo.Accounts[f.account.ID] = a
	run := f.runOnce(t)
	assert.Equal(t, models.ErrSyncNotConfigured.Error(), *run.ErrorCode)
}

func TestScheduleEnqueuesDueAccountsOnce(t *testing.T) {
	f := newFixture(t, "bitcoin", false)
	manual := f.account
	manual.ID, manual.AutoSync = uuid.New(), false
	f.repo.Accounts[manual.ID] = manual

	f.engine.Schedule()
	f.engine.Schedule() // a single active run per account
	runs, total, _ := f.repo.ListRuns(f.account.ID, 1, 10)
	assert.EqualValues(t, 1, total)
	assert.Equal(t, models.SyncTriggerSchedule, runs[0].Trigger)
	_, total, _ = f.repo.ListRuns(manual.ID, 1, 10)
	assert.Zero(t, total)

	// after a recent success: not due
	f.runOnce(t)
	f.engine.Schedule()
	_, total, _ = f.repo.ListRuns(f.account.ID, 1, 10)
	assert.EqualValues(t, 1, total)

	// interval elapsed: due again
	later := f.now.Add(7 * time.Hour)
	f.repo.Now = func() time.Time { return later }
	f.engine.Now = f.repo.Now
	f.engine.Schedule()
	_, total, _ = f.repo.ListRuns(f.account.ID, 1, 10)
	assert.EqualValues(t, 2, total)
}

func TestScheduleRecoversStaleRuns(t *testing.T) {
	f := newFixture(t, "bitcoin", false)
	_, err := f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	claimed, err := f.repo.ClaimNext()
	require.NoError(t, err)
	require.NotNil(t, claimed)

	later := f.now.Add(f.engine.Config.RunTimeout + 10*time.Minute)
	f.repo.Now = func() time.Time { return later }
	f.engine.Now = f.repo.Now
	f.engine.Schedule()
	run, _ := f.repo.LastRun(f.account.ID)
	assert.Equal(t, models.SyncRunQueued, run.Status)
	assert.Equal(t, "timeout", *run.ErrorCode)
}

func TestStartStopsWithTheContext(t *testing.T) {
	f := newFixture(t, "bitcoin", false)
	f.engine.Config.PollInterval = time.Millisecond
	_, err := f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	wait := f.engine.Start(ctx)
	require.Eventually(t, func() bool {
		run, _ := f.repo.LastRun(f.account.ID)
		return run.Status == models.SyncRunSuccess
	}, 2*time.Second, 5*time.Millisecond)
	cancel()
	wait()
}

// TestRunNotifiesTheOwner tests the notifications of the final outcomes (a success without new transaction is silent)
func TestRunNotifiesTheOwner(t *testing.T) {
	f := newFixture(t, "bitcoin", false)
	f.account.Name = "Cold wallet"
	f.repo.Accounts[f.account.ID] = f.account
	ctrl := gomock.NewController(t)
	notifier := mocks.NewNotificationRepository(ctrl)
	notifier.EXPECT().ListRules(gomock.Any()).Return(nil, nil).AnyTimes()
	t.Cleanup(notifications.ReplaceGlobals(notifier))

	date := f.now.Add(-time.Hour)
	f.conn.result = connector.Result{Transactions: []connector.NormalizedTx{
		{ExternalID: "n1", Date: date, Type: models.TransferIn, AssetSymbol: "BTC", Quantity: decimal.NewFromInt(1)},
	}}
	notifier.EXPECT().Create(f.account.UserID, models.NotificationSyncCompleted,
		map[string]string{"imported": "1", "account_name": "Cold wallet"}).Return(nil)
	_, err := f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	f.runOnce(t)

	// nothing new: no notification
	_, err = f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	f.runOnce(t)

	// permanent failure
	f.conn.errs = []error{connector.Permanent(connector.CodeKeyNotReadOnly, "trading allowed")}
	notifier.EXPECT().Create(f.account.UserID, models.NotificationSyncFailed,
		map[string]string{"error_code": connector.CodeKeyNotReadOnly, "account_name": "Cold wallet"}).Return(nil)
	_, err = f.repo.Enqueue(f.account.ID, models.SyncTriggerManual)
	require.NoError(t, err)
	f.runOnce(t)
}
