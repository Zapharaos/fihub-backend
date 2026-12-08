package repositories_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/user/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	sqlxmock "github.com/zhashkevych/go-sqlxmock"
)

// TestUserPostgresRepository_Preferences tests the UpdatePreferences method
func TestUserPostgresRepository_Preferences(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := repositories.NewPostgresRepository(sqlxMock.DB)

	currency, hide := "USD", true
	prefs := models.UserPreferences{AnalysisCurrency: &currency, HideAmounts: &hide}

	sqlxMock.Mock.ExpectExec("UPDATE Users").WillReturnError(errors.New("error"))
	assert.Error(t, repository.UpdatePreferences(uuid.New(), prefs))

	sqlxMock.Mock.ExpectExec("UPDATE Users").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.UpdatePreferences(uuid.New(), prefs))

	sqlxMock.Mock.ExpectExec("UPDATE Users").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.Error(t, repository.UpdatePreferences(uuid.New(), prefs), "an unknown user is an error")
}

// TestUserPostgresRepository_Avatar tests the avatar methods
func TestUserPostgresRepository_Avatar(t *testing.T) {
	var sqlxMock test.Sqlx
	sqlxMock.CreateFullTestSqlx(t)
	defer sqlxMock.CleanTestSqlx()
	repository := repositories.NewPostgresRepository(sqlxMock.DB)
	userID := uuid.New()

	sqlxMock.Mock.ExpectExec("INSERT INTO user_avatars").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repository.SetAvatar(userID, "image/png", []byte{1}))

	sqlxMock.Mock.ExpectExec("INSERT INTO user_avatars").WillReturnError(errors.New("error"))
	assert.Error(t, repository.SetAvatar(userID, "image/png", []byte{1}))

	rows := sqlxmock.NewRows([]string{"mime_type", "data", "updated_at"}).AddRow("image/png", []byte{1, 2}, time.Now())
	sqlxMock.Mock.ExpectQuery("SELECT a.mime_type").WillReturnRows(rows)
	avatar, found, err := repository.GetAvatar(userID)
	assert.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "image/png", avatar.MimeType)
	assert.Equal(t, []byte{1, 2}, avatar.Data)

	sqlxMock.Mock.ExpectQuery("SELECT a.mime_type").WillReturnRows(sqlxmock.NewRows([]string{"mime_type", "data", "updated_at"}))
	_, found, err = repository.GetAvatar(userID)
	assert.NoError(t, err)
	assert.False(t, found)

	sqlxMock.Mock.ExpectExec("DELETE FROM user_avatars").WillReturnResult(sqlxmock.NewResult(0, 0))
	assert.NoError(t, repository.DeleteAvatar(userID), "deleting a missing avatar is a no-op")
}
