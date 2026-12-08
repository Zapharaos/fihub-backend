package fx

import (
	"context"
	"errors"
	"testing"
	"time"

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
		mock.ExpectQuery("SELECT rate_date, rate FROM exchange_rates").
			WillReturnRows(sqlmock.NewRows([]string{"rate_date", "rate"}).AddRow(day, "1.1"))
		result, err := repo.GetRange(context.Background(), "EUR", "USD", day, day)
		assert.NoError(t, err)
		assert.True(t, decimal.RequireFromString("1.1").Equal(result["2026-03-01"]))
	})

	t.Run("error", func(t *testing.T) {
		mock.ExpectQuery("SELECT rate_date, rate FROM exchange_rates").WillReturnError(errors.New("boom"))
		result, err := repo.GetRange(context.Background(), "EUR", "USD", day, day)
		assert.Error(t, err)
		assert.Nil(t, result)
	})
}

func Test_PostgresRepository_Upsert(t *testing.T) {
	db, mock, err := sqlmock.Newx()
	assert.NoError(t, err)
	defer db.Close()
	repo := NewPostgresRepository(db)
	rates := []Rate{{Date: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), From: "EUR", To: "USD", Rate: decimal.RequireFromString("1.1")}}

	t.Run("empty", func(t *testing.T) {
		assert.NoError(t, repo.Upsert(context.Background(), nil, "src"))
	})

	t.Run("success", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO exchange_rates").WillReturnResult(sqlmock.NewResult(1, 1))
		mock.ExpectCommit()
		assert.NoError(t, repo.Upsert(context.Background(), rates, "src"))
	})

	t.Run("begin error", func(t *testing.T) {
		mock.ExpectBegin().WillReturnError(errors.New("boom"))
		assert.Error(t, repo.Upsert(context.Background(), rates, "src"))
	})

	t.Run("exec error", func(t *testing.T) {
		mock.ExpectBegin()
		mock.ExpectExec("INSERT INTO exchange_rates").WillReturnError(errors.New("boom"))
		mock.ExpectRollback()
		assert.Error(t, repo.Upsert(context.Background(), rates, "src"))
	})
}
