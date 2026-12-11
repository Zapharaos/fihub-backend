package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/enablebanking"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// syncRun is a run recorded by the fake repository
type syncRun struct {
	accountID uuid.UUID
	trigger   models.SyncTrigger
	result    *repositories.BankSyncRunResult
	imported  []uuid.UUID // run id of each ImportBankData call
}

// fakeSyncBanks covers the synchronization of a connection and its sync runs
type fakeSyncBanks struct {
	fakeBanks
	creds    repositories.StoredProviderCredentials
	accounts []repositories.BankLinkedAccount
	runs     map[uuid.UUID]*syncRun
	active   map[uuid.UUID]bool // accounts with an active run before the synchronization
	synced   bool
}

func (f *fakeSyncBanks) GetConnection(_, id uuid.UUID) (repositories.BankConnectionRecord, bool, error) {
	c, ok := f.connections[id]
	return c, ok, nil
}
func (f *fakeSyncBanks) GetProviderCredentials(uuid.UUID, string) (repositories.StoredProviderCredentials, bool, error) {
	return f.creds, true, nil
}
func (f *fakeSyncBanks) ConnectionAccounts(uuid.UUID) ([]repositories.BankLinkedAccount, error) {
	return f.accounts, nil
}
func (f *fakeSyncBanks) ImportBankData(data repositories.BankImport) (int, int, error) {
	if data.SyncRunID != nil {
		run := f.runs[*data.SyncRunID]
		run.imported = append(run.imported, *data.SyncRunID)
	}
	return len(data.Transactions), 1, nil
}
func (f *fakeSyncBanks) MarkSynced(uuid.UUID, time.Time) error         { f.synced = true; return nil }
func (f *fakeSyncBanks) UpdateStatus(uuid.UUID, string, *string) error { return nil }
func (f *fakeSyncBanks) StartSyncRun(accountID uuid.UUID, trigger models.SyncTrigger, _ time.Time) (uuid.UUID, bool, error) {
	if f.active[accountID] {
		return uuid.Nil, false, nil
	}
	id := uuid.New()
	f.runs[id] = &syncRun{accountID: accountID, trigger: trigger}
	return id, true, nil
}
func (f *fakeSyncBanks) FinishSyncRun(runID uuid.UUID, _ time.Time, result repositories.BankSyncRunResult) error {
	f.runs[runID].result = &result
	return nil
}

func (f *fakeSyncBanks) byAccount() map[uuid.UUID]*syncRun {
	out := map[uuid.UUID]*syncRun{}
	for _, r := range f.runs {
		out[r.accountID] = r
	}
	return out
}

// fakeBankProvider returns one transaction per account; failing accounts return an API error
type fakeBankProvider struct {
	BankProvider
	failing map[string]bool
}

func (p *fakeBankProvider) Transactions(_ context.Context, _ enablebanking.Credentials, uid string, _ time.Time) ([]enablebanking.Transaction, error) {
	if p.failing[uid] {
		return nil, &enablebanking.APIError{Status: 500, Code: "ASPSP_ERROR"}
	}
	return []enablebanking.Transaction{{EntryReference: uid + "-1", TransactionAmount: enablebanking.AmountType{Amount: "10.00", Currency: "EUR"},
		CreditDebitIndicator: "CRDT", Status: "BOOK", BookingDate: "2025-01-02"}}, nil
}
func (p *fakeBankProvider) Balances(context.Context, enablebanking.Credentials, string) ([]enablebanking.Balance, error) {
	return nil, nil
}

func newSyncFixture(t *testing.T, uids ...string) (*fakeSyncBanks, uuid.UUID) {
	t.Helper()
	userID, connID := uuid.New(), uuid.New()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	env, err := crypto.K().Encrypt(pemKey, credentialsAAD(userID))
	require.NoError(t, err)
	session, err := crypto.K().Encrypt([]byte("session"), sessionAAD(connID))
	require.NoError(t, err)
	version := session.KeyVersion
	repo := &fakeSyncBanks{
		fakeBanks: fakeBanks{connections: map[uuid.UUID]repositories.BankConnectionRecord{connID: {
			ID: connID, UserID: userID, Status: models.BankStatusActive, SessionPayload: session.Ciphertext,
			SessionNonce: session.Nonce, SessionDEK: session.EncryptedDEK, SessionDEKNonce: session.DEKNonce, SessionKeyVersion: &version,
		}}},
		creds: repositories.StoredProviderCredentials{UserID: userID, ApplicationID: "app", EncryptedPayload: env.Ciphertext,
			PayloadNonce: env.Nonce, EncryptedDEK: env.EncryptedDEK, DEKNonce: env.DEKNonce, KeyVersion: env.KeyVersion},
		runs:   map[uuid.UUID]*syncRun{},
		active: map[uuid.UUID]bool{},
	}
	for _, uid := range uids {
		repo.accounts = append(repo.accounts, repositories.BankLinkedAccount{ID: uuid.New(), UserID: userID, UID: uid, Currency: "EUR"})
	}
	return repo, connID
}

func TestSyncConnection_RecordsSuccessRuns(t *testing.T) {
	repo, connID := newSyncFixture(t, "a", "b")
	defer repositories.ReplaceBankGlobals(repo)()
	m := NewBankManager(&fakeBankProvider{}, BankConfig{})

	imported, duplicates, err := m.SyncConnectionWithTrigger(context.Background(), uuid.Nil, connID, models.SyncTriggerSchedule)
	require.NoError(t, err)
	assert.Equal(t, 2, imported)
	assert.Equal(t, 2, duplicates)
	assert.True(t, repo.synced)

	runs := repo.byAccount()
	require.Len(t, runs, 2)
	for _, account := range repo.accounts {
		run := runs[account.ID]
		require.NotNil(t, run.result)
		assert.Equal(t, models.SyncTriggerSchedule, run.trigger)
		assert.Equal(t, models.SyncRunSuccess, run.result.Status)
		assert.Equal(t, 1, run.result.Imported)
		assert.Equal(t, 1, run.result.Duplicates)
		assert.Nil(t, run.result.ErrorCode)
		assert.Len(t, run.imported, 1, "the imported transactions reference the run")
	}
}

func TestSyncConnection_RecordsErrorRuns(t *testing.T) {
	repo, connID := newSyncFixture(t, "ok", "ko", "never")
	defer repositories.ReplaceBankGlobals(repo)()
	m := NewBankManager(&fakeBankProvider{failing: map[string]bool{"ko": true}}, BankConfig{})

	_, _, err := m.SyncConnection(context.Background(), uuid.Nil, connID)
	require.Error(t, err)
	assert.False(t, repo.synced)

	runs := repo.byAccount()
	require.Len(t, runs, 3)
	ok, ko, never := runs[repo.accounts[0].ID], runs[repo.accounts[1].ID], runs[repo.accounts[2].ID]
	assert.Equal(t, models.SyncTriggerManual, ok.trigger)
	assert.Equal(t, models.SyncRunSuccess, ok.result.Status)
	for _, run := range []*syncRun{ko, never} {
		assert.Equal(t, models.SyncRunError, run.result.Status)
		require.NotNil(t, run.result.ErrorCode)
		assert.Equal(t, models.ErrBankProviderUnavailable.Error(), *run.result.ErrorCode)
	}
}

func TestSyncConnection_ExpiredSessionAndActiveRun(t *testing.T) {
	repo, connID := newSyncFixture(t, "a", "busy")
	c := repo.connections[connID]
	c.Status = models.BankStatusExpired
	repo.connections[connID] = c
	repo.active[repo.accounts[1].ID] = true
	defer repositories.ReplaceBankGlobals(repo)()
	m := NewBankManager(&fakeBankProvider{}, BankConfig{})

	_, _, err := m.SyncConnectionWithTrigger(context.Background(), uuid.Nil, connID, models.SyncTriggerInitial)
	require.Error(t, err)
	runs := repo.byAccount()
	require.Len(t, runs, 1, "no run is recorded while another run of the account is active")
	run := runs[repo.accounts[0].ID]
	assert.Equal(t, models.SyncTriggerInitial, run.trigger)
	assert.Equal(t, models.SyncRunError, run.result.Status)
	assert.Equal(t, models.ErrBankSessionExpired.Error(), *run.result.ErrorCode)
}

func TestRunError(t *testing.T) {
	code, detail := runError(bankError(models.ErrBankSessionExpired, ""))
	assert.Equal(t, models.ErrBankSessionExpired.Error(), code)
	assert.Equal(t, code, detail)
	code, detail = runError(bankError(assert.AnError, "Failed to store transactions"))
	assert.Equal(t, "internal", code)
	assert.Equal(t, "Failed to store transactions", detail)
}

func (f *fakeSyncBanks) ReclassifyBankTransactions(uuid.UUID) (int, error) { return 0, nil }
