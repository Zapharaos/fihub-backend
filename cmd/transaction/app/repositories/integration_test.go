package repositories

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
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

	newUser := func() uuid.UUID {
		id := uuid.New()
		_, err := db.Exec(`INSERT INTO users (id, email, password, updated_at) VALUES ($1, $2, 'x', NOW())`, id, id.String()+"@test")
		require.NoError(t, err)
		return id
	}
	owner, intruder := newUser(), newUser()
	brokerID := uuid.New()
	_, err = db.Exec(`INSERT INTO brokers (id, name, disabled) VALUES ($1, $2, false)`, brokerID, "Broker "+brokerID.String()[:8])
	require.NoError(t, err)
	disabledBroker := uuid.New()
	_, err = db.Exec(`INSERT INTO brokers (id, name, disabled) VALUES ($1, $2, true)`, disabledBroker, "Disabled "+disabledBroker.String()[:8])
	require.NoError(t, err)

	accounts := NewPostgresAccountRepository(db)
	imports := NewPostgresImportRepository(db)

	// Accounts
	accountID, err := accounts.Create(owner, models.AccountInput{BrokerID: brokerID, Name: "Main", Type: models.AccountTypeExchange, Currency: "EUR"})
	require.NoError(t, err)
	_, err = accounts.Create(owner, models.AccountInput{BrokerID: brokerID, Name: "Main", Type: models.AccountTypeExchange, Currency: "EUR"})
	assert.ErrorIs(t, err, models.ErrAccountExists)
	_, err = accounts.Create(owner, models.AccountInput{BrokerID: disabledBroker, Name: "Other", Type: models.AccountTypeBank, Currency: "EUR"})
	assert.ErrorIs(t, err, models.ErrBrokerInvalid)

	_, found, err := accounts.Get(intruder, accountID)
	require.NoError(t, err)
	assert.False(t, found, "IDOR: another user must not read the account")
	assert.ErrorIs(t, accounts.Update(intruder, accountID, models.AccountInput{Name: "x", Type: models.AccountTypeOther, Currency: "EUR"}), models.ErrAccountNotFound)
	assert.ErrorIs(t, accounts.Delete(intruder, accountID, true), models.ErrAccountNotFound)
	list, err := accounts.List(models.AccountFilter{UserID: intruder})
	require.NoError(t, err)
	assert.Empty(t, list)

	// Import preview + commit
	isin := "XS" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:10])
	preview := models.ImportPreview{
		ID: uuid.New(), AccountID: accountID, Preset: "generic", Filename: "f.csv", Format: "csv",
		ExpiresAt: time.Now().Add(time.Hour),
		Rows: []models.ImportRow{
			{Line: 2, Status: models.ImportRowNew, ExternalID: "ext-1", Transaction: &models.ImportTransaction{
				AccountID: accountID, Date: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), Type: models.BUY,
				Quantity: decimal.RequireFromString("1.5"), Price: decimal.RequireFromString("30"), PriceUnit: decimal.RequireFromString("20"),
				Currency: "EUR", Fee: decimal.Zero, FeeCurrency: "EUR", AssetSymbol: "ZZTEST" + brokerID.String()[:4], AssetISIN: &isin}},
			{Line: 3, Status: models.ImportRowNew, ExternalID: "ext-2", Transaction: &models.ImportTransaction{
				AccountID: accountID, Date: time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC), Type: models.SELL,
				Quantity: decimal.RequireFromString("1"), Price: decimal.RequireFromString("21"), PriceUnit: decimal.RequireFromString("21"),
				Currency: "EUR", Fee: decimal.Zero, FeeCurrency: "EUR", AssetSymbol: "ZZTEST" + brokerID.String()[:4], AssetISIN: &isin}},
			{Line: 4, Status: models.ImportRowError, Errors: []string{"date-invalid"}},
		},
	}
	require.NoError(t, imports.SavePreview(owner, preview))
	assetType := func(string) models.AssetType { return models.AssetOther }

	_, err = imports.Commit(intruder, preview.ID, nil, assetType)
	assert.ErrorIs(t, err, models.ErrImportNotFound, "IDOR: another user must not commit the preview")

	result, err := imports.Commit(owner, preview.ID, map[int]bool{}, assetType)
	require.NoError(t, err)
	assert.Equal(t, models.ImportResult{ID: preview.ID, Imported: 2, Errors: 1, AssetsCreated: 1}, result)
	_, err = imports.Commit(owner, preview.ID, nil, assetType)
	assert.ErrorIs(t, err, models.ErrImportAlreadyCommitted)

	existing, err := imports.ExistingExternalIDs(accountID, []string{"ext-1", "ext-3"})
	require.NoError(t, err)
	assert.Equal(t, map[string]bool{"ext-1": true}, existing)

	// Re-importing the same rows: duplicates at commit time
	again := preview
	again.ID = uuid.New()
	require.NoError(t, imports.SavePreview(owner, again))
	result, err = imports.Commit(owner, again.ID, map[int]bool{3: true}, assetType)
	require.NoError(t, err)
	assert.Equal(t, 0, result.Imported)
	assert.Equal(t, 1, result.Duplicates)
	assert.Equal(t, 1, result.Skipped)

	records, total, err := imports.List(owner, 1, 10)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Equal(t, "Main", records[0].AccountName)
	_, total, err = imports.List(intruder, 1, 10)
	require.NoError(t, err)
	assert.Zero(t, total)

	account, found, err := accounts.Get(owner, accountID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, int64(2), account.TransactionsCount)
	assert.ErrorIs(t, accounts.Delete(owner, accountID, false), models.ErrAccountNotEmpty)

	transactions, total, err := NewPostgresRepository(db).List(models.TransactionFilter{UserID: owner,
		AccountIDs: []uuid.UUID{accountID}, Page: 1, PageSize: 10, Sort: models.DefaultTransactionSort})
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Equal(t, "Main", transactions[0].Account.Name)
	assert.Equal(t, models.SourceCSV, transactions[0].Source)
	_, total, err = NewPostgresRepository(db).List(models.TransactionFilter{UserID: intruder,
		AccountIDs: []uuid.UUID{accountID}, Page: 1, PageSize: 10, Sort: models.DefaultTransactionSort})
	require.NoError(t, err)
	assert.Zero(t, total)

	// Cancelling the import
	_, err = imports.Delete(intruder, preview.ID)
	assert.ErrorIs(t, err, models.ErrImportNotFound)
	deleted, err := imports.Delete(owner, preview.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), deleted)

	// Credentials and cascade
	_, err = accounts.UpsertCredentials(StoredCredentials{AccountID: accountID, Kind: "api_key", EncryptedPayload: []byte{1},
		PayloadNonce: []byte{2}, EncryptedDEK: []byte{3}, DEKNonce: []byte{4}, KeyVersion: 1, Hint: "••••"})
	require.NoError(t, err)
	account, _, err = accounts.Get(owner, accountID)
	require.NoError(t, err)
	assert.True(t, account.HasCredentials)
	require.NoError(t, accounts.Delete(owner, accountID, true))
	_, found, err = accounts.GetCredentials(accountID)
	require.NoError(t, err)
	assert.False(t, found)
}
