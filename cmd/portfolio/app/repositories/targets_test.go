package repositories_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/test"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sqlxmock "github.com/zhashkevych/go-sqlxmock"
)

var targetColumns = []string{"dimension", "key", "target", "updated_at"}

func target(dimension, key, value string) repositories.AllocationTarget {
	return repositories.AllocationTarget{Dimension: dimension, Key: key, Target: decimal.RequireFromString(value)}
}

// TestNormalizeTargets tests the validation of a set of targets
func TestNormalizeTargets(t *testing.T) {
	assetID := uuid.New()
	tests := []struct {
		name    string
		in      []repositories.AllocationTarget
		wantErr bool
		keys    []string
	}{
		{"empty", nil, false, []string{}},
		{"normalized keys", []repositories.AllocationTarget{target("country", " fr", "0.5"), target("currency", "eur", "1"),
			target("asset_type", "Stock", "0.6"), target("asset", assetID.String(), "0.1")}, false,
			[]string{"FR", "EUR", "stock", assetID.String()}},
		{"sum per dimension = 1", []repositories.AllocationTarget{target("country", "FR", "0.5"), target("country", "US", "0.5")}, false, []string{"FR", "US"}},
		{"sum > 1", []repositories.AllocationTarget{target("country", "FR", "0.6"), target("country", "US", "0.5")}, true, nil},
		{"unknown dimension", []repositories.AllocationTarget{target("sector", "tech", "0.1")}, true, nil},
		{"negative", []repositories.AllocationTarget{target("country", "FR", "-0.1")}, true, nil},
		{"above 1", []repositories.AllocationTarget{target("country", "FR", "1.1")}, true, nil},
		{"empty key", []repositories.AllocationTarget{target("country", " ", "0.1")}, true, nil},
		{"duplicate", []repositories.AllocationTarget{target("country", "FR", "0.1"), target("country", "fr", "0.1")}, true, nil},
		{"invalid asset id", []repositories.AllocationTarget{target("asset", "nope", "0.1")}, true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := repositories.NormalizeTargets(tt.in)
			if tt.wantErr {
				assert.ErrorIs(t, err, repositories.ErrTargetsInvalid)
				return
			}
			require.NoError(t, err)
			keys := []string{}
			for _, o := range out {
				keys = append(keys, o.Key)
			}
			assert.Equal(t, tt.keys, keys)
		})
	}
}

// TestTargetsPostgres tests the postgres targets repository
func TestTargetsPostgres(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := repositories.NewTargetsPostgres(sqlxMock.DB)
	ctx, userID, now := context.Background(), uuid.New(), time.Now()

	// List
	rows := sqlxmock.NewRows(targetColumns).AddRow("asset_type", "stock", "0.6", now).AddRow("country", "FR", "0.4", now)
	sqlxMock.Mock.ExpectQuery("FROM allocation_targets").WithArgs(userID).WillReturnRows(rows)
	targets, err := repository.ListTargets(ctx, userID)
	require.NoError(t, err)
	require.Len(t, targets, 2)
	assert.True(t, targets[0].Target.Equal(decimal.RequireFromString("0.6")))
	assert.Equal(t, "FR", targets[1].Key)
	sqlxMock.Mock.ExpectQuery("FROM allocation_targets").WillReturnError(errors.New("error"))
	_, err = repository.ListTargets(ctx, userID)
	assert.Error(t, err)

	// Replace
	sqlxMock.Mock.ExpectBegin()
	sqlxMock.Mock.ExpectExec("DELETE FROM allocation_targets").WithArgs(userID).WillReturnResult(sqlxmock.NewResult(0, 3))
	sqlxMock.Mock.ExpectExec("INSERT INTO allocation_targets").WillReturnResult(sqlxmock.NewResult(0, 1))
	sqlxMock.Mock.ExpectExec("INSERT INTO allocation_targets").WillReturnResult(sqlxmock.NewResult(0, 1))
	sqlxMock.Mock.ExpectCommit()
	assert.NoError(t, repository.ReplaceTargets(ctx, userID, []repositories.AllocationTarget{target("asset_type", "stock", "0.6"), target("country", "fr", "0.4")}))

	// Replace with nothing clears the set
	sqlxMock.Mock.ExpectBegin()
	sqlxMock.Mock.ExpectExec("DELETE FROM allocation_targets").WillReturnResult(sqlxmock.NewResult(0, 2))
	sqlxMock.Mock.ExpectCommit()
	assert.NoError(t, repository.ReplaceTargets(ctx, userID, nil))

	// Insert error: rolled back
	sqlxMock.Mock.ExpectBegin()
	sqlxMock.Mock.ExpectExec("DELETE FROM allocation_targets").WillReturnResult(sqlxmock.NewResult(0, 0))
	sqlxMock.Mock.ExpectExec("INSERT INTO allocation_targets").WillReturnError(errors.New("error"))
	sqlxMock.Mock.ExpectRollback()
	assert.Error(t, repository.ReplaceTargets(ctx, userID, []repositories.AllocationTarget{target("country", "FR", "1")}))

	// Invalid set: no query
	assert.ErrorIs(t, repository.ReplaceTargets(ctx, userID, []repositories.AllocationTarget{target("country", "FR", "2")}), repositories.ErrTargetsInvalid)

	assert.NoError(t, sqlxMock.Mock.ExpectationsWereMet())
}

// TestTargetsMemory tests the in-memory targets repository and the global singleton
func TestTargetsMemory(t *testing.T) {
	m := repositories.NewTargetsMemory()
	restore := repositories.ReplaceTargetsGlobals(m)
	defer restore()
	assert.Equal(t, m, repositories.TargetsR())
	ctx, userID := context.Background(), uuid.New()
	require.NoError(t, m.ReplaceTargets(ctx, userID, []repositories.AllocationTarget{target("country", "fr", "0.3")}))
	got, err := m.ListTargets(ctx, userID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "FR", got[0].Key)
	assert.ErrorIs(t, m.ReplaceTargets(ctx, userID, []repositories.AllocationTarget{target("x", "y", "0.1")}), repositories.ErrTargetsInvalid)
}
