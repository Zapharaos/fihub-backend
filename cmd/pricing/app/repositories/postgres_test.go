package repositories

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sqlmock "github.com/zhashkevych/go-sqlxmock"
)

var assetColumns = []string{"id", "symbol", "name", "type", "isin", "quote_currency", "exchange", "price_source",
	"price_source_id", "last_price_date", "created_at", "updated_at"}

func newMock(t *testing.T) (Repository, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.Newx()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return NewPostgres(db), mock
}

func TestPostgres_GetAsset(t *testing.T) {
	repo, mock := newMock(t)
	id := uuid.New()
	now := time.Now()

	mock.ExpectQuery("SELECT id, symbol").WillReturnRows(sqlmock.NewRows(assetColumns).
		AddRow(id, "CW8", "Amundi", "etf", nil, "EUR", "PAR", "yahoo", "CW8.PA", now, now, now))
	asset, found, err := repo.GetAsset(context.Background(), id)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "CW8.PA", *asset.PriceSourceID)

	mock.ExpectQuery("SELECT id, symbol").WillReturnError(sql.ErrNoRows)
	_, found, err = repo.GetAsset(context.Background(), id)
	assert.NoError(t, err)
	assert.False(t, found)

	mock.ExpectQuery("SELECT id, symbol").WillReturnError(errors.New("boom"))
	_, _, err = repo.GetAsset(context.Background(), id)
	assert.Error(t, err)
}

func TestPostgres_SearchAssets(t *testing.T) {
	repo, mock := newMock(t)
	now := time.Now()
	mock.ExpectQuery("SELECT id, symbol.* ILIKE").WithArgs(`%50\%%`, "50%", 5).WillReturnRows(sqlmock.NewRows(assetColumns).
		AddRow(uuid.New(), "BTC", "Bitcoin", "crypto", nil, nil, nil, "none", nil, nil, now, now))
	assets, err := repo.SearchAssets(context.Background(), " 50% ", 5)
	require.NoError(t, err)
	assert.Len(t, assets, 1)

	mock.ExpectQuery("SELECT id, symbol").WillReturnError(errors.New("boom"))
	_, err = repo.SearchAssets(context.Background(), "x", 5)
	assert.Error(t, err)
}

func TestPostgres_HeldAssets(t *testing.T) {
	repo, mock := newMock(t)
	mock.ExpectQuery("SELECT a.id, a.price_source").WillReturnRows(sqlmock.NewRows(
		[]string{"id", "price_source", "price_source_id", "quote_currency", "first_date"}).
		AddRow(uuid.New(), "coingecko", "bitcoin", "EUR", time.Now()))
	assets, err := repo.HeldAssets(context.Background())
	require.NoError(t, err)
	require.Len(t, assets, 1)
	assert.Equal(t, "bitcoin", assets[0].SourceID())

	mock.ExpectQuery("SELECT a.id").WillReturnError(errors.New("boom"))
	_, err = repo.HeldAssets(context.Background())
	assert.Error(t, err)
}

func TestPostgres_FirstTransactionDate(t *testing.T) {
	repo, mock := newMock(t)
	now := time.Now()
	mock.ExpectQuery("SELECT MIN\\(date\\) FROM transactions").WillReturnRows(sqlmock.NewRows([]string{"min"}).AddRow(now))
	first, err := repo.FirstTransactionDate(context.Background(), uuid.New())
	require.NoError(t, err)
	require.NotNil(t, first)

	mock.ExpectQuery("SELECT MIN\\(date\\)").WillReturnRows(sqlmock.NewRows([]string{"min"}).AddRow(nil))
	first, err = repo.FirstTransactionDate(context.Background(), uuid.New())
	assert.NoError(t, err)
	assert.Nil(t, first)

	mock.ExpectQuery("SELECT MIN\\(date\\)").WillReturnError(errors.New("boom"))
	_, err = repo.FirstTransactionDate(context.Background(), uuid.New())
	assert.Error(t, err)
}

func TestPostgres_HoldsAsset(t *testing.T) {
	repo, mock := newMock(t)
	mock.ExpectQuery("SELECT EXISTS").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	holds, err := repo.HoldsAsset(context.Background(), uuid.New(), uuid.New())
	assert.NoError(t, err)
	assert.True(t, holds)
}

func TestPostgres_CurrencyPairs(t *testing.T) {
	repo, mock := newMock(t)
	mock.ExpectQuery("SELECT c.currency AS from_currency").WillReturnRows(sqlmock.NewRows(
		[]string{"from_currency", "to_currency", "first_date"}).AddRow("USD", "EUR", time.Now()))
	pairs, err := repo.CurrencyPairs(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []string{"USD", "EUR"}, []string{pairs[0].From, pairs[0].To})

	mock.ExpectQuery("SELECT c.currency").WillReturnError(errors.New("boom"))
	_, err = repo.CurrencyPairs(context.Background())
	assert.Error(t, err)
}

func TestGlobals(t *testing.T) {
	memory := NewMemory()
	restore := ReplaceGlobals(memory)
	defer restore()
	assert.Equal(t, memory, R())
}

func TestPostgres_Pending(t *testing.T) {
	repo, mock := newMock(t)
	ctx := context.Background()
	id := uuid.New()

	mock.ExpectQuery("UPDATE pricing_pending SET claimed_at.*SKIP LOCKED").WithArgs(20, float64(900)).
		WillReturnRows(sqlmock.NewRows([]string{"asset_id", "version"}).AddRow(id, 3))
	pending, err := repo.ClaimPending(ctx, 20, 15*time.Minute)
	require.NoError(t, err)
	assert.Equal(t, []PendingAsset{{AssetID: id, Version: 3}}, pending)

	mock.ExpectQuery("UPDATE pricing_pending").WillReturnError(errors.New("boom"))
	_, err = repo.ClaimPending(ctx, 20, time.Minute)
	assert.Error(t, err)

	mock.ExpectExec("DELETE FROM pricing_pending").WithArgs(id, int64(3)).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.DonePending(ctx, pending[0]))

	// Marked again meanwhile: released
	mock.ExpectExec("DELETE FROM pricing_pending").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("UPDATE pricing_pending SET claimed_at = NULL").WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.DonePending(ctx, pending[0]))

	mock.ExpectExec("DELETE FROM pricing_pending").WillReturnError(errors.New("boom"))
	assert.Error(t, repo.DonePending(ctx, pending[0]))
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestPostgres_Runs(t *testing.T) {
	repo, mock := newMock(t)
	ctx := context.Background()
	now := time.Now().UTC()

	mock.ExpectQuery("SELECT last_run_at FROM pricing_runs").WithArgs("daily_refresh").WillReturnError(sql.ErrNoRows)
	last, err := repo.LastRun(ctx, "daily_refresh")
	require.NoError(t, err)
	assert.Nil(t, last)

	mock.ExpectQuery("SELECT last_run_at").WillReturnRows(sqlmock.NewRows([]string{"last_run_at"}).AddRow(now))
	last, err = repo.LastRun(ctx, "daily_refresh")
	require.NoError(t, err)
	assert.Equal(t, now, *last)

	mock.ExpectQuery("SELECT last_run_at").WillReturnError(errors.New("boom"))
	_, err = repo.LastRun(ctx, "daily_refresh")
	assert.Error(t, err)

	mock.ExpectExec("INSERT INTO pricing_runs.*GREATEST").WithArgs("daily_refresh", now).WillReturnResult(sqlmock.NewResult(0, 1))
	assert.NoError(t, repo.SetLastRun(ctx, "daily_refresh", now))
	assert.NoError(t, mock.ExpectationsWereMet())
}
