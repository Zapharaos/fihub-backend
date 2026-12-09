package alerts

import (
	"context"
	"errors"
	"testing"
	"time"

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

// TestPostgres_MarkSent tests the deduplication of the alerts
func TestPostgres_MarkSent(t *testing.T) {
	repo, mock := newMock(t)
	userID := uuid.New()
	d := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

	mock.ExpectExec("INSERT INTO alerts_sent").WithArgs(userID, "strong_move", "portfolio", "2026-12-08").
		WillReturnResult(sqlmock.NewResult(0, 1))
	fresh, err := repo.MarkSent(context.Background(), userID, KindStrongMove, TargetPortfolio, d)
	require.NoError(t, err)
	assert.True(t, fresh)

	mock.ExpectExec("INSERT INTO alerts_sent").WillReturnResult(sqlmock.NewResult(0, 0))
	fresh, err = repo.MarkSent(context.Background(), userID, KindStrongMove, TargetPortfolio, d)
	require.NoError(t, err)
	assert.False(t, fresh, "already sent")

	mock.ExpectExec("INSERT INTO alerts_sent").WillReturnError(errors.New("boom"))
	_, err = repo.MarkSent(context.Background(), userID, KindStrongMove, TargetPortfolio, d)
	assert.Error(t, err)
}

// TestPostgres_Preferences tests the read of the alert preferences
func TestPostgres_Preferences(t *testing.T) {
	repo, mock := newMock(t)
	userID := uuid.New()
	mock.ExpectQuery("SELECT id, alert_move_threshold").WillReturnRows(sqlmock.NewRows([]string{"id", "alert_move_threshold",
		"alert_strong_move", "alert_sync_broken", "alert_missing_price", "alert_consent_expiring"}).
		AddRow(userID, "7.50", true, false, true, true))
	prefs, err := repo.Preferences(context.Background(), []uuid.UUID{userID})
	require.NoError(t, err)
	require.Len(t, prefs, 1)
	assert.Equal(t, 7.5, prefs[0].MoveThreshold)
	assert.False(t, prefs[0].SyncBroken)
}

// TestPostgres_BrokenSyncs tests that the query only projects the columns mapped by BrokenSync
// (selecting the helper "since" column made sqlx fail with "missing destination name since")
func TestPostgres_BrokenSyncs(t *testing.T) {
	repo, mock := newMock(t)
	userID, accountID := uuid.New(), uuid.New()
	mock.ExpectQuery(`SELECT b\.user_id, b\.account_id, b\.account_name, b\.last_success_at, b\.last_error_code, b\.failures\s+FROM`).
		WithArgs(3, sqlmock.AnyArg()).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "account_id", "account_name", "last_success_at", "last_error_code", "failures"}).
			AddRow(userID, accountID, "Binance", nil, nil, 4))

	list, err := repo.BrokenSyncs(context.Background(), 3, time.Now())
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, accountID, list[0].AccountID)
	assert.Equal(t, 4, list[0].Failures)
	assert.NoError(t, mock.ExpectationsWereMet())
}
