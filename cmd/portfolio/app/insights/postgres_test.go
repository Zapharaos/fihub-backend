package insights

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/analysis"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sqlmock "github.com/zhashkevych/go-sqlxmock"
)

func newMock(t *testing.T) (Repository, sqlmock.Sqlmock) {
	db, mock, err := sqlmock.Newx()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return NewPostgres(db), mock
}

func TestPostgres_SettingsAndTargets(t *testing.T) {
	repo, mock := newMock(t)
	userID := uuid.New()
	mock.ExpectQuery("FROM analysis_settings").WillReturnError(sql.ErrNoRows)
	s, err := repo.Settings(context.Background(), userID)
	require.NoError(t, err)
	assert.Equal(t, analysis.DefaultSettings(), s)

	mock.ExpectExec("INSERT INTO analysis_settings").WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.SaveSettings(context.Background(), userID, s))

	mock.ExpectQuery("FROM allocation_targets").WillReturnRows(sqlmock.NewRows([]string{"dimension", "key", "target", "updated_at"}))
	targets, err := repo.Targets(context.Background(), userID)
	require.NoError(t, err)
	assert.Empty(t, targets)

	mock.ExpectQuery("FROM allocation_targets").WillReturnRows(sqlmock.NewRows([]string{"dimension", "key", "target", "updated_at"}).
		AddRow("asset_type", "stock", "0.5", time.Now()))
	targets, err = repo.Targets(context.Background(), userID)
	require.NoError(t, err)
	assert.Equal(t, []analysis.Target{{Dimension: "asset_type", Key: "stock", Target: 0.5}}, targets)
	assert.NoError(t, mock.ExpectationsWereMet())
}

func TestPostgres_Signals(t *testing.T) {
	repo, mock := newMock(t)
	userID := uuid.New()
	asset := uuid.NewString()
	mock.ExpectBegin()
	mock.ExpectExec("DELETE FROM analysis_signals").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO analysis_signals").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	require.NoError(t, repo.ReplaceSignals(context.Background(), userID, []analysis.Signal{{ID: uuid.NewString(),
		AssetID: &asset, Rule: analysis.RuleOverweight, Severity: analysis.SeverityWarning, Params: map[string]any{"weight": 0.2},
		Date: "2026-12-10", CreatedAt: "2026-12-10T10:00:00Z"}}))
	assert.NoError(t, mock.ExpectationsWereMet())
}
