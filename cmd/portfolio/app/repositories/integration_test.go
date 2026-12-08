package repositories

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPostgresIntegration runs against a migrated database (FIHUB_TEST_POSTGRES_DSN), e.g. in the migrations CI job.
// It covers the dirty marking triggers, the claim / release cycle and the snapshots storage.
func TestPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("FIHUB_TEST_POSTGRES_DSN")
	if dsn == "" || testing.Short() {
		t.Skip("FIHUB_TEST_POSTGRES_DSN not set")
	}
	db, err := sqlx.Connect("postgres", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	ctx := context.Background()

	userID, brokerID, accountID, assetID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	_, err = db.Exec(`INSERT INTO users (id, email, password, updated_at) VALUES ($1, $2, 'x', NOW())`, userID, userID.String()+"@test")
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO brokers (id, name, disabled) VALUES ($1, $2, false)`, brokerID, "Portfolio "+brokerID.String()[:8])
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO accounts (id, user_id, broker_id, name, type) VALUES ($1, $2, $3, 'CTO', 'cto')`, accountID, userID, brokerID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO assets (id, symbol, name, type, quote_currency) VALUES ($1, $2, 'ETF', 'etf', 'EUR')`,
		assetID, "P"+assetID.String()[:8])
	require.NoError(t, err)
	insertTx := func(date string, typ string, qty, price string) {
		_, err := db.Exec(`INSERT INTO transactions (id, user_id, broker_id, account_id, asset_id, date, transaction_type,
				quantity, price, price_unit, currency, fee, fee_currency, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 0, 'EUR', 0, 'EUR', 'manual')`,
			uuid.New(), userID, brokerID, accountID, assetID, date, typ, qty, price)
		require.NoError(t, err)
	}
	insertTx("2024-01-03T10:00:00Z", "BUY", "10", "1000")
	insertTx("2024-01-05T10:00:00Z", "SELL", "4", "480")

	repo := NewPostgres(db)
	pending, err := repo.Pending(ctx, userID)
	require.NoError(t, err)
	assert.True(t, pending, "marked by the transactions trigger")

	base, err := repo.BaseCurrency(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, "EUR", base)
	in, err := repo.Inputs(ctx, userID)
	require.NoError(t, err)
	require.Len(t, in.Txs, 2)
	require.Len(t, in.Assets, 1)
	assert.Equal(t, "EUR", in.Assets[0].QuoteCurrency)
	catalog, err := repo.Catalog(ctx, userID)
	require.NoError(t, err)
	assert.Empty(t, catalog.Txs)
	assert.Len(t, catalog.Accounts, 1)
	asset, found, err := repo.Asset(ctx, assetID)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, assetID, asset.ID)

	// claim every mark of the user (other users of the database may hold marks too)
	var claim *Claim
	for i := 0; i < 1000; i++ {
		c, err := repo.ClaimDirty(ctx, time.Minute)
		require.NoError(t, err)
		require.NotNil(t, c, "the mark of the user must be claimable")
		if c.UserID == userID {
			claim = c
			break
		}
		// another user: its claim stays live (until the lease expires) and is skipped by the next claim
	}
	require.NotNil(t, claim)
	assert.Equal(t, "2024-01-03", claim.From().Format(portfolio.DateLayout))
	again, err := repo.ClaimDirty(ctx, time.Minute)
	require.NoError(t, err)
	if again != nil {
		assert.NotEqual(t, userID, again.UserID, "a live claim is not claimed twice")
	}

	// closes: the trigger bumps the mark of the account while it is claimed
	_, err = db.Exec(`INSERT INTO asset_prices (asset_id, price_date, close, currency, source) VALUES ($1, '2024-01-04', 110, 'EUR', 'manual')`, assetID)
	require.NoError(t, err)
	closes, err := repo.Closes(ctx, []uuid.UUID{assetID}, time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Len(t, closes, 1)
	assert.True(t, decimal.NewFromInt(110).Equal(closes[0].Close))

	market := portfolio.NewMarketData()
	for _, c := range closes {
		market.AddClose(c.AssetID, c.Date, c.Close, c.Currency)
	}
	end := time.Date(2024, 1, 6, 0, 0, 0, 0, time.UTC)
	result := portfolio.Run(portfolio.Config{Base: base, Accounts: in.Accounts, Assets: in.Assets, Market: market}, in.Txs, claim.From(), end)
	require.NoError(t, repo.SaveSnapshots(ctx, userID, claim.From(), base, result))
	// idempotent
	require.NoError(t, repo.SaveSnapshots(ctx, userID, claim.From(), base, result))
	require.NoError(t, repo.ReleaseDirty(ctx, *claim))
	pending, err = repo.Pending(ctx, userID)
	require.NoError(t, err)
	assert.True(t, pending, "the mark changed by the price trigger is kept")

	first, err := repo.FirstSnapshotDate(ctx, userID)
	require.NoError(t, err)
	last, err := repo.LastSnapshotDate(ctx, userID)
	require.NoError(t, err)
	assert.Equal(t, "2024-01-03", first.Format(portfolio.DateLayout))
	assert.Equal(t, "2024-01-06", last.Format(portfolio.DateLayout))

	accounts, err := repo.AccountSnapshots(ctx, SnapshotFilter{UserID: userID, AccountIDs: []uuid.UUID{accountID}})
	require.NoError(t, err)
	require.Len(t, accounts, 4)
	assert.True(t, decimal.NewFromInt(1000).Equal(accounts[0].NetExternalFlow))
	assert.True(t, decimal.NewFromInt(80).Equal(accounts[2].RealizedPnl))
	positions, err := repo.PositionSnapshots(ctx, SnapshotFilter{UserID: userID, AssetID: assetID,
		From: time.Date(2024, 1, 4, 0, 0, 0, 0, time.UTC), To: time.Date(2024, 1, 5, 0, 0, 0, 0, time.UTC)})
	require.NoError(t, err)
	require.Len(t, positions, 2)
	assert.True(t, decimal.NewFromInt(1100).Equal(positions[0].MarketValueBase))
	assert.True(t, positions[0].Priced)
	latest, err := repo.LatestPositions(ctx, SnapshotFilter{UserID: userID, To: end})
	require.NoError(t, err)
	require.Len(t, latest, 1)
	assert.Equal(t, "2024-01-06", latest[0].Date.Format(portfolio.DateLayout))
	assert.True(t, decimal.NewFromInt(6).Equal(latest[0].Quantity))

	// roll forward and full refresh
	n, err := repo.RollForward(ctx, time.Date(2024, 1, 8, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, int64(1))
	require.NoError(t, repo.MarkUserDirty(ctx, userID))
	var from time.Time
	require.NoError(t, db.Get(&from, `SELECT from_date FROM portfolio_dirty WHERE account_id = $1`, accountID))
	assert.Equal(t, "2024-01-03", from.Format(portfolio.DateLayout))

	// account deletion cascades
	_, err = db.Exec(`DELETE FROM transactions WHERE account_id = $1`, accountID)
	require.NoError(t, err)
	_, err = db.Exec(`DELETE FROM accounts WHERE id = $1`, accountID)
	require.NoError(t, err)
	accounts, err = repo.AccountSnapshots(ctx, SnapshotFilter{UserID: userID})
	require.NoError(t, err)
	assert.Empty(t, accounts)
	pending, err = repo.Pending(ctx, userID)
	require.NoError(t, err)
	assert.False(t, pending)
	_, _ = db.Exec(`DELETE FROM assets WHERE id = $1`, assetID)
	_, _ = db.Exec(`DELETE FROM users WHERE id = $1`, userID)
}
