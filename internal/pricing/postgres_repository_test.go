package pricing

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	sqlmock "github.com/zhashkevych/go-sqlxmock"
)

func Test_PostgresRepository_GetRange(t *testing.T) {
	db, mock, err := sqlmock.Newx()
	assert.NoError(t, err)
	defer db.Close()
	repo := NewPostgresRepository(db)
	day := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	t.Run("success", func(t *testing.T) {
		mock.ExpectQuery("SELECT price_date, close FROM asset_prices").
			WillReturnRows(sqlmock.NewRows([]string{"price_date", "close"}).AddRow(day, "12.5"))
		result, err := repo.GetRange(context.Background(), uuid.New(), day, day)
		assert.NoError(t, err)
		assert.True(t, decimal.RequireFromString("12.5").Equal(result["2026-03-01"]))
	})

	t.Run("error", func(t *testing.T) {
		mock.ExpectQuery("SELECT price_date, close FROM asset_prices").WillReturnError(errors.New("boom"))
		result, err := repo.GetRange(context.Background(), uuid.New(), day, day)
		assert.Error(t, err)
		assert.Nil(t, result)
	})
}

func Test_PostgresRepository_LastBefore(t *testing.T) {
	db, mock, err := sqlmock.Newx()
	assert.NoError(t, err)
	defer db.Close()
	repo := NewPostgresRepository(db)
	day := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	mock.ExpectQuery("SELECT close FROM asset_prices").WillReturnRows(sqlmock.NewRows([]string{"close"}).AddRow("3"))
	value, found, err := repo.LastBefore(context.Background(), uuid.New(), day)
	assert.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "3", value.String())

	mock.ExpectQuery("SELECT close FROM asset_prices").WillReturnError(sql.ErrNoRows)
	_, found, err = repo.LastBefore(context.Background(), uuid.New(), day)
	assert.NoError(t, err)
	assert.False(t, found)

	mock.ExpectQuery("SELECT close FROM asset_prices").WillReturnError(errors.New("boom"))
	_, _, err = repo.LastBefore(context.Background(), uuid.New(), day)
	assert.Error(t, err)
}

func Test_PostgresRepository_Insert(t *testing.T) {
	db, mock, err := sqlmock.Newx()
	assert.NoError(t, err)
	defer db.Close()
	repo := NewPostgresRepository(db)
	prices := []Price{{AssetID: uuid.New(), Date: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		Close: decimal.RequireFromString("1.1"), Currency: "EUR", Source: models.PriceSourceYahoo}}

	t.Run("empty", func(t *testing.T) {
		assert.NoError(t, repo.Insert(context.Background(), nil))
	})

	t.Run("success", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO asset_prices").WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec("UPDATE assets SET last_price_date").WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectCommit()
		assert.NoError(t, repo.Insert(context.Background(), prices))
	})

	t.Run("begin error", func(t *testing.T) {
		mock.ExpectBegin().WillReturnError(errors.New("boom"))
		assert.Error(t, repo.Insert(context.Background(), prices))
	})

	t.Run("insert error", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO asset_prices").WillReturnError(errors.New("boom"))
		mock.ExpectRollback()
		assert.Error(t, repo.Insert(context.Background(), prices))
	})

	t.Run("update error", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO asset_prices").WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectExec("UPDATE assets SET last_price_date").WillReturnError(errors.New("boom"))
		mock.ExpectRollback()
		assert.Error(t, repo.Insert(context.Background(), prices))
	})
}

func Test_PostgresRepository_Upsert(t *testing.T) {
	db, mock, err := sqlmock.Newx()
	assert.NoError(t, err)
	defer db.Close()
	repo := NewPostgresRepository(db)
	price := Price{AssetID: uuid.New(), Date: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		Close: decimal.RequireFromString("100"), Currency: "EUR", Source: models.PriceSourceManual}

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO asset_prices .* DO UPDATE").WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectExec("UPDATE assets SET last_price_date").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	assert.NoError(t, repo.Upsert(context.Background(), price))

	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO asset_prices").WillReturnError(errors.New("boom"))
	mock.ExpectRollback()
	assert.Error(t, repo.Upsert(context.Background(), price))

	mock.ExpectBegin().WillReturnError(errors.New("boom"))
	assert.Error(t, repo.Upsert(context.Background(), price))
}

func Test_PostgresRepository_Delete(t *testing.T) {
	db, mock, err := sqlmock.Newx()
	assert.NoError(t, err)
	defer db.Close()
	repo := NewPostgresRepository(db)
	day := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM asset_prices").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("UPDATE assets SET last_price_date").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	deleted, err := repo.Delete(context.Background(), uuid.New(), day)
	assert.NoError(t, err)
	assert.True(t, deleted)

	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM asset_prices").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	deleted, err = repo.Delete(context.Background(), uuid.New(), day)
	assert.NoError(t, err)
	assert.False(t, deleted)

	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM asset_prices").WillReturnError(errors.New("boom"))
	mock.ExpectRollback()
	_, err = repo.Delete(context.Background(), uuid.New(), day)
	assert.Error(t, err)
}
