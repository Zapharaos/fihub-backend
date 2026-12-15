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

var twoFactorColumns = []string{"user_id", "ciphertext", "nonce", "encrypted_dek", "dek_nonce", "key_version", "last_used_step", "created_at", "enabled_at"}

// TestPostgresRepository_TwoFactor tests the two-factor methods
func TestPostgresRepository_TwoFactor(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := repositories.NewPostgresRepository(sqlxMock.DB)
	userID, now := uuid.New(), time.Now()

	// Get
	sqlxMock.Mock.ExpectQuery("FROM user_two_factor").WillReturnRows(
		sqlxmock.NewRows(twoFactorColumns).AddRow(userID, []byte("c"), []byte("n"), []byte("d"), []byte("dn"), 1, 42, now, now))
	tf, found, err := repository.GetTwoFactor(userID)
	assert.NoError(t, err)
	assert.True(t, found)
	assert.True(t, tf.Enabled())
	assert.EqualValues(t, 42, tf.LastUsedStep)

	sqlxMock.Mock.ExpectQuery("FROM user_two_factor").WillReturnRows(sqlxmock.NewRows(twoFactorColumns))
	_, found, err = repository.GetTwoFactor(userID)
	assert.NoError(t, err)
	assert.False(t, found)

	// Save pending: an enabled configuration is not overwritten
	sqlxMock.Mock.ExpectExec("INSERT INTO user_two_factor").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.SavePendingTwoFactor(models.TwoFactor{UserID: userID}))
	sqlxMock.Mock.ExpectExec("INSERT INTO user_two_factor").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.ErrorIs(t, repository.SavePendingTwoFactor(models.TwoFactor{UserID: userID}), repositories.ErrTwoFactorAlreadyEnabled)

	// Enable: update then replace the recovery codes, in one transaction
	sqlxMock.Mock.ExpectBegin()
	sqlxMock.Mock.ExpectExec("UPDATE user_two_factor SET enabled_at").WillReturnResult(sqlxmock.NewResult(0, 1))
	sqlxMock.Mock.ExpectExec("DELETE FROM user_recovery_codes").WillReturnResult(sqlxmock.NewResult(0, 0))
	sqlxMock.Mock.ExpectExec("INSERT INTO user_recovery_codes").WillReturnResult(sqlxmock.NewResult(0, 1))
	sqlxMock.Mock.ExpectExec("INSERT INTO user_recovery_codes").WillReturnResult(sqlxmock.NewResult(0, 1))
	sqlxMock.Mock.ExpectCommit()
	assert.NoError(t, repository.EnableTwoFactor(userID, 10, []string{"h1", "h2"}))

	// Enable without pending setup rolls back
	sqlxMock.Mock.ExpectBegin()
	sqlxMock.Mock.ExpectExec("UPDATE user_two_factor SET enabled_at").WillReturnResult(sqlxmock.NewResult(0, 0))
	sqlxMock.Mock.ExpectRollback()
	assert.ErrorIs(t, repository.EnableTwoFactor(userID, 10, nil), repositories.ErrTwoFactorNotFound)

	// Step consumption (replay protection)
	sqlxMock.Mock.ExpectExec("UPDATE user_two_factor SET last_used_step").WillReturnResult(sqlxmock.NewResult(0, 1))
	ok, err := repository.ConsumeTwoFactorStep(userID, 11)
	assert.NoError(t, err)
	assert.True(t, ok)
	sqlxMock.Mock.ExpectExec("UPDATE user_two_factor SET last_used_step").WillReturnResult(sqlxmock.NewResult(0, 0))
	ok, _ = repository.ConsumeTwoFactorStep(userID, 11)
	assert.False(t, ok)

	// Recovery codes
	sqlxMock.Mock.ExpectExec("UPDATE user_recovery_codes SET used_at").WillReturnResult(sqlxmock.NewResult(0, 1))
	ok, err = repository.ConsumeRecoveryCode(userID, "h1")
	assert.NoError(t, err)
	assert.True(t, ok)
	sqlxMock.Mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(9))
	count, err := repository.CountRecoveryCodes(userID)
	assert.NoError(t, err)
	assert.Equal(t, 9, count)

	sqlxMock.Mock.ExpectBegin()
	sqlxMock.Mock.ExpectExec("DELETE FROM user_recovery_codes").WillReturnError(errors.New("error"))
	sqlxMock.Mock.ExpectRollback()
	assert.Error(t, repository.ReplaceRecoveryCodes(userID, []string{"h"}))

	// Delete
	sqlxMock.Mock.ExpectBegin()
	sqlxMock.Mock.ExpectExec("DELETE FROM user_recovery_codes").WillReturnResult(sqlxmock.NewResult(0, 10))
	sqlxMock.Mock.ExpectExec("DELETE FROM user_two_factor").WillReturnResult(sqlxmock.NewResult(0, 1))
	sqlxMock.Mock.ExpectCommit()
	assert.NoError(t, repository.DeleteTwoFactor(userID))

	assert.NoError(t, sqlxMock.Mock.ExpectationsWereMet())
}
