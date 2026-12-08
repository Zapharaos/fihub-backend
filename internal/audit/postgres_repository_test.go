package audit_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/audit"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	sqlxmock "github.com/zhashkevych/go-sqlxmock"
	"go.uber.org/mock/gomock"
)

var eventColumns = []string{"id", "user_id", "user_email", "user_name", "email_hash", "event_type", "resource_type",
	"resource_id", "status", "ip_address", "user_agent", "country_code", "metadata", "occurred_at"}

func TestHashEmail(t *testing.T) {
	assert.Equal(t, "", audit.HashEmail("  "))
	assert.Equal(t, audit.HashEmail("john@example.com"), audit.HashEmail(" John@Example.com "))
	assert.Len(t, audit.HashEmail("a"), 64)
}

func TestPostgresRepository(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := audit.NewPostgresRepository(sqlxMock.DB)
	userID, now := uuid.New(), time.Now()

	// Create
	sqlxMock.Mock.ExpectExec("INSERT INTO audit_events").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.Create(models.AuditEvent{EventType: models.AuditLogout, UserID: &userID}))
	sqlxMock.Mock.ExpectExec("INSERT INTO audit_events").WillReturnError(errors.New("error"))
	assert.Error(t, repository.Create(models.AuditEvent{EventType: models.AuditLogout}))

	// List with every filter
	from, to := now.Add(-time.Hour), now
	sqlxMock.Mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(1))
	sqlxMock.Mock.ExpectQuery("e.user_id = \\$1 AND e.event_type = ANY\\(\\$2\\) AND e.status = \\$3 AND e.occurred_at >= \\$4 AND e.occurred_at <= \\$5 AND .*ILIKE \\$6").
		WillReturnRows(sqlxmock.NewRows(eventColumns).AddRow(uuid.New(), userID, "a@b.c", "A B", "", "login_success",
			"session", "", "success", "1.1.1.1", "agent", "FR", []byte(`{}`), now))
	events, total, err := repository.List(models.AuditEventFilter{
		UserID: &userID, Types: []string{"login_success"}, Status: "success", From: &from, To: &to, Search: "50%_", Page: 1, PageSize: 25,
	})
	assert.NoError(t, err)
	assert.Equal(t, int64(1), total)
	assert.Len(t, events, 1)
	assert.Equal(t, "FR", events[0].CountryCode)

	// List without filter
	sqlxMock.Mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(0))
	sqlxMock.Mock.ExpectQuery("FROM audit_events AS e LEFT JOIN users").WillReturnRows(sqlxmock.NewRows(eventColumns))
	events, total, err = repository.List(models.AuditEventFilter{Page: 1, PageSize: 25})
	assert.NoError(t, err)
	assert.Equal(t, int64(0), total)
	assert.Empty(t, events)

	// Suspicious logins
	sqlxMock.Mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(0))
	sqlxMock.Mock.ExpectQuery("ANY").WillReturnRows(sqlxmock.NewRows(eventColumns))
	_, _, err = repository.ListSuspiciousLogins(nil, nil, 1, 25)
	assert.NoError(t, err)

	// Count by country
	sqlxMock.Mock.ExpectQuery("GROUP BY country_code").
		WillReturnRows(sqlxmock.NewRows([]string{"country_code", "count", "suspicious_count"}).AddRow("FR", 3, 1))
	stats, err := repository.CountLoginsByCountry(nil)
	assert.NoError(t, err)
	assert.Equal(t, []models.LoginCountryStats{{CountryCode: "FR", Count: 3, SuspiciousCount: 1}}, stats)
	sqlxMock.Mock.ExpectQuery("user_id = \\$1").WillReturnRows(sqlxmock.NewRows([]string{"country_code", "count", "suspicious_count"}))
	_, err = repository.CountLoginsByCountry(&userID)
	assert.NoError(t, err)

	// Purge
	sqlxMock.Mock.ExpectExec("DELETE FROM audit_events").WillReturnResult(sqlxmock.NewResult(0, 4))
	removed, err := repository.DeleteOlderThan(now)
	assert.NoError(t, err)
	assert.Equal(t, int64(4), removed)

	assert.NoError(t, sqlxMock.Mock.ExpectationsWereMet())
}

func TestLog(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuditRepository(ctrl)
	restore := audit.ReplaceGlobals(repository)
	defer restore()

	repository.EXPECT().Create(gomock.Any()).Return(nil)
	audit.Log(models.AuditEvent{EventType: models.AuditLogout})

	// A failure is swallowed
	repository.EXPECT().Create(gomock.Any()).Return(errors.New("error"))
	audit.Log(models.AuditEvent{EventType: models.AuditLogout})

	// No repository
	audit.ReplaceGlobals(nil)
	assert.NotPanics(t, func() { audit.Log(models.AuditEvent{}) })
}

func TestStartRetention(t *testing.T) {
	ctrl := gomock.NewController(t)
	repository := mocks.NewAuditRepository(ctrl)
	defer audit.ReplaceGlobals(repository)()

	purged := make(chan time.Time, 4)
	repository.EXPECT().DeleteOlderThan(gomock.Any()).DoAndReturn(func(before time.Time) (int64, error) {
		purged <- before
		return 1, nil
	}).AnyTimes()

	stop := audit.StartRetention(30, time.Hour)
	defer stop()
	before := <-purged
	assert.WithinDuration(t, time.Now().AddDate(0, 0, -30), before, time.Minute)
}
