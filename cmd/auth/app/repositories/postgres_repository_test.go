package repositories_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	sqlxmock "github.com/zhashkevych/go-sqlxmock"
)

var sessionColumns = []string{"id", "user_id", "user_agent", "ip_address", "country_code", "created_at", "last_seen_at", "expires_at", "revoked_at"}
var tokenColumns = []string{"id", "user_id", "name", "token_hash", "created_at", "expires_at", "last_used_at", "revoked_at"}

// TestPostgresRepository_Sessions tests the session methods
func TestPostgresRepository_Sessions(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := repositories.NewPostgresRepository(sqlxMock.DB)
	userID, sessionID, now := uuid.New(), uuid.New(), time.Now()

	// Create
	sqlxMock.Mock.ExpectExec("INSERT INTO user_sessions").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.CreateSession(models.Session{ID: sessionID, UserID: userID}))
	sqlxMock.Mock.ExpectExec("INSERT INTO user_sessions").WillReturnError(errors.New("error"))
	assert.Error(t, repository.CreateSession(models.Session{ID: sessionID, UserID: userID}))

	// Get
	rows := sqlxmock.NewRows(sessionColumns).AddRow(sessionID, userID, "agent", "1.1.1.1", "FR", now, now, now.Add(time.Hour), nil)
	sqlxMock.Mock.ExpectQuery("FROM user_sessions").WillReturnRows(rows)
	session, found, err := repository.GetSession(sessionID)
	assert.NoError(t, err)
	assert.True(t, found)
	assert.True(t, session.IsActive(now))
	assert.Equal(t, "FR", session.CountryCode)
	sqlxMock.Mock.ExpectQuery("FROM user_sessions").WillReturnRows(sqlxmock.NewRows(sessionColumns))
	_, found, _ = repository.GetSession(sessionID)
	assert.False(t, found)

	// Known device
	sqlxMock.Mock.ExpectQuery("COUNT").WillReturnRows(sqlxmock.NewRows([]string{"total", "match"}).AddRow(3, 0))
	hasSessions, known, err := repository.DeviceKnown(userID, "agent")
	assert.NoError(t, err)
	assert.True(t, hasSessions)
	assert.False(t, known)

	// Last session country
	sqlxMock.Mock.ExpectQuery("country_code <> ").WillReturnRows(sqlxmock.NewRows([]string{"country_code"}).AddRow("FR"))
	country, err := repository.LastSessionCountry(userID)
	assert.NoError(t, err)
	assert.Equal(t, "FR", country)
	sqlxMock.Mock.ExpectQuery("country_code <> ").WillReturnRows(sqlxmock.NewRows([]string{"country_code"}))
	country, err = repository.LastSessionCountry(userID)
	assert.NoError(t, err)
	assert.Equal(t, "", country)

	// List
	rows = sqlxmock.NewRows(sessionColumns).AddRow(sessionID, userID, "agent", "1.1.1.1", "FR", now, now, now.Add(time.Hour), nil)
	sqlxMock.Mock.ExpectQuery("revoked_at IS NULL").WillReturnRows(rows)
	sessions, err := repository.ListSessions(userID)
	assert.NoError(t, err)
	assert.Len(t, sessions, 1)

	// Revoke : unknown or already revoked sessions are not found
	sqlxMock.Mock.ExpectExec("UPDATE user_sessions").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.RevokeSession(userID, sessionID))
	sqlxMock.Mock.ExpectExec("UPDATE user_sessions").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.ErrorIs(t, repository.RevokeSession(userID, sessionID), models.ErrSessionNotFound)

	// Revoke the others
	sqlxMock.Mock.ExpectExec("UPDATE user_sessions").WillReturnResult(sqlxmock.NewResult(0, 2))
	revoked, err := repository.RevokeOtherSessions(userID, sessionID)
	assert.NoError(t, err)
	assert.Equal(t, int64(2), revoked)

	// Touch
	sqlxMock.Mock.ExpectExec("UPDATE user_sessions").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.NoError(t, repository.TouchSession(sessionID))
}

// TestPostgresRepository_MCPTokens tests the token methods
func TestPostgresRepository_MCPTokens(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := repositories.NewPostgresRepository(sqlxMock.DB)
	userID, id, now := uuid.New(), uuid.New(), time.Now()

	sqlxMock.Mock.ExpectExec("INSERT INTO mcp_tokens").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.CreateMCPToken(models.MCPToken{ID: id, UserID: userID, Name: "n", TokenHash: "h"}))

	rows := sqlxmock.NewRows(tokenColumns).AddRow(id, userID, "n", "h", now, nil, nil, nil)
	sqlxMock.Mock.ExpectQuery("WHERE t.token_hash").WillReturnRows(rows)
	token, found, err := repository.GetMCPTokenByHash("h")
	assert.NoError(t, err)
	assert.True(t, found)
	assert.True(t, token.IsActive(now))

	rows = sqlxmock.NewRows(tokenColumns).AddRow(id, userID, "n", "h", now, nil, nil, nil)
	sqlxMock.Mock.ExpectQuery("WHERE t.user_id").WillReturnRows(rows)
	tokens, err := repository.ListMCPTokens(userID)
	assert.NoError(t, err)
	assert.Len(t, tokens, 1)

	sqlxMock.Mock.ExpectExec("UPDATE mcp_tokens").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.RevokeMCPToken(userID, id))
	sqlxMock.Mock.ExpectExec("UPDATE mcp_tokens").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.ErrorIs(t, repository.RevokeMCPToken(userID, id), models.ErrMCPTokenNotFound)

	sqlxMock.Mock.ExpectExec("UPDATE mcp_tokens").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.TouchMCPToken(id))
}
