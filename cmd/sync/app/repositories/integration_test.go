package repositories

import (
	"os"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPostgresIntegration runs against a migrated database (FIHUB_TEST_POSTGRES_DSN), e.g. in the migrations CI job.
func TestPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("FIHUB_TEST_POSTGRES_DSN")
	if dsn == "" || testing.Short() {
		t.Skip("FIHUB_TEST_POSTGRES_DSN not set")
	}
	db, err := sqlx.Connect("postgres", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	userID, brokerID, accountID := uuid.New(), uuid.New(), uuid.New()
	_, err = db.Exec(`INSERT INTO users (id, email, password, updated_at) VALUES ($1, $2, 'x', NOW())`, userID, userID.String()+"@test")
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO brokers (id, name, disabled) VALUES ($1, $2, false)`, brokerID, "Sync "+brokerID.String()[:8])
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO accounts (id, user_id, broker_id, name, type) VALUES ($1, $2, $3, 'Wallet', 'wallet')`, accountID, userID, brokerID)
	require.NoError(t, err)

	repo := NewPostgres(db)
	_, found, err := repo.GetAccount(uuid.New(), accountID)
	require.NoError(t, err)
	assert.False(t, found, "scoped by user")

	require.NoError(t, repo.SaveSettings(accountID, "bitcoin", []byte(`{"addresses":["a"]}`), true))
	account, found, err := repo.GetAccount(userID, accountID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "bitcoin", *account.SyncProvider)
	assert.True(t, account.AutoSync)

	// scheduler: due once, a single active run per account
	n, err := repo.ScheduleDue(time.Hour)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	n, err = repo.ScheduleDue(time.Hour)
	require.NoError(t, err)
	assert.Zero(t, n)
	_, err = repo.Enqueue(accountID, models.SyncTriggerManual)
	assert.ErrorIs(t, err, models.ErrSyncAlreadyRunning)

	run, err := repo.ClaimNext()
	require.NoError(t, err)
	require.NotNil(t, run)
	assert.Equal(t, models.SyncRunRunning, run.Status)
	assert.Equal(t, 1, run.Attempt)

	date := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	name := "Bitcoin"
	completion := Completion{
		Run: *run, Account: account, Provider: "bitcoin", Cursor: "cursor", StartedAt: *run.StartedAt,
		Transactions: []connector.NormalizedTx{
			{ExternalID: "btc:1", Date: date, Type: models.TransferIn, AssetSymbol: "SYNCTESTBTC", AssetName: &name,
				Quantity: decimal.RequireFromString("1.5"), Currency: "EUR", FeeCurrency: "SYNCTESTBTC"},
		},
		Balances: []connector.Balance{{AssetSymbol: "SYNCTESTBTC", Quantity: decimal.RequireFromString("1.5"), AsOf: date}},
	}
	imported, duplicates, err := repo.Complete(completion)
	require.NoError(t, err)
	assert.Equal(t, 1, imported)
	assert.Zero(t, duplicates)
	var source string
	require.NoError(t, db.Get(&source, `SELECT source FROM transactions WHERE account_id = $1 AND external_id = 'btc:1'`, accountID))
	assert.Equal(t, "api", source)

	_, _, err = repo.Complete(completion)
	assert.ErrorIs(t, err, errRunNotRunning, "a finished run cannot complete twice")

	state, err := repo.GetState(accountID)
	require.NoError(t, err)
	require.NotNil(t, state.LastSuccessAt)
	assert.Equal(t, "cursor", *state.Cursor)
	balances, err := repo.ListBalances(accountID)
	require.NoError(t, err)
	require.Len(t, balances, 1)
	assert.Equal(t, "SYNCTESTBTC", balances[0].Asset.Symbol)
	assert.Equal(t, "bitcoin", balances[0].Source)

	// second run: duplicate transaction, unchanged balance (no new row), asset gone -> zero
	run2, err := repo.Enqueue(accountID, models.SyncTriggerManual)
	require.NoError(t, err)
	claimed, err := repo.ClaimNext()
	require.NoError(t, err)
	require.Equal(t, run2.ID, claimed.ID)
	completion.Run = *claimed
	completion.Balances = nil
	imported, duplicates, err = repo.Complete(completion)
	require.NoError(t, err)
	assert.Zero(t, imported)
	assert.Equal(t, 1, duplicates)
	balances, err = repo.ListBalances(accountID)
	require.NoError(t, err)
	assert.Empty(t, balances)
	var rows int
	require.NoError(t, db.Get(&rows, `SELECT COUNT(*) FROM account_balances WHERE account_id = $1`, accountID))
	assert.Equal(t, 2, rows)

	// retry and failure
	run3, err := repo.Enqueue(accountID, models.SyncTriggerManual)
	require.NoError(t, err)
	_, err = repo.ClaimNext()
	require.NoError(t, err)
	require.NoError(t, repo.Retry(run3.ID, "network-error", "detail", time.Now().Add(time.Hour)))
	none, err := repo.ClaimNext()
	require.NoError(t, err)
	assert.Nil(t, none, "not runnable before next_attempt_at")
	expedited, err := repo.Expedite(run3.ID)
	require.NoError(t, err)
	assert.Equal(t, models.SyncRunQueued, expedited.Status)
	_, err = repo.ClaimNext()
	require.NoError(t, err)
	require.NoError(t, repo.Fail(run3.ID, accountID, "credentials-invalid", "detail"))
	state, err = repo.GetState(accountID)
	require.NoError(t, err)
	assert.Equal(t, "credentials-invalid", *state.LastErrorCode)

	runs, total, err := repo.ListRuns(accountID, 1, 2)
	require.NoError(t, err)
	assert.EqualValues(t, 3, total)
	require.Len(t, runs, 2)
	assert.Equal(t, run3.ID, runs[0].ID)
	last, err := repo.LastRun(accountID)
	require.NoError(t, err)
	assert.Equal(t, models.SyncRunError, last.Status)

	// stale running run: requeued
	_, err = repo.Enqueue(accountID, models.SyncTriggerManual)
	require.NoError(t, err)
	_, err = repo.ClaimNext()
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE sync_runs SET started_at = NOW() - INTERVAL '3 hours' WHERE account_id = $1 AND status = 'running'`, accountID)
	require.NoError(t, err)
	n, err = repo.RecoverStale(time.Hour, 4, time.Now())
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	active, err := repo.ActiveRun(accountID)
	require.NoError(t, err)
	assert.Equal(t, models.SyncRunQueued, active.Status)

	// disable: queued runs deleted, settings cleared, transactions kept
	require.NoError(t, repo.DisableSync(accountID))
	active, err = repo.ActiveRun(accountID)
	require.NoError(t, err)
	assert.Nil(t, active)
	account, _, err = repo.GetAccountByID(accountID)
	require.NoError(t, err)
	assert.Nil(t, account.SyncProvider)
	var count int
	require.NoError(t, db.Get(&count, `SELECT COUNT(*) FROM transactions WHERE account_id = $1`, accountID))
	assert.Equal(t, 1, count)
}
