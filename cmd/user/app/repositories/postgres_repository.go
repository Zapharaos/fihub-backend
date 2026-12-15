package repositories

import (
	"errors"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"golang.org/x/crypto/bcrypt"
	"time"
)

// userColumns are the columns selected to build a models.User
const userColumns = `u.id, u.email, u.created_at, u.updated_at, u.first_name, u.last_name, u.analysis_currency, u.hide_amounts,
			  u.alert_move_threshold, u.alert_strong_move, u.alert_sync_broken, u.alert_missing_price, u.alert_consent_expiring, u.recap_daily, u.recap_weekly, u.recap_monthly, u.recap_yearly, u.date_format,
			  EXISTS (SELECT 1 FROM user_avatars a WHERE a.user_id = u.id) AS has_avatar,
			  (SELECT a.updated_at FROM user_avatars a WHERE a.user_id = u.id) AS avatar_updated_at`

// PostgresRepository is a postgres interface for Repository
type PostgresRepository struct {
	conn *sqlx.DB
}

// NewPostgresRepository returns a new instance of PostgresRepository
func NewPostgresRepository(dbClient *sqlx.DB) Repository {
	r := PostgresRepository{
		conn: dbClient,
	}
	var repo Repository = &r
	return repo
}

// Create method used to create a User
func (r *PostgresRepository) Create(user models.UserWithPassword) (uuid.UUID, error) {

	// UUID
	userID := uuid.New()

	// Hash password before saving
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(user.Password), bcrypt.DefaultCost)
	if err != nil {
		return uuid.UUID{}, err
	}

	// Get timestamps
	creationTS := time.Now().Truncate(1 * time.Millisecond).UTC()
	updateTS := creationTS

	// Prepare query
	query := `INSERT INTO Users (ID, email, password, first_name, last_name, created_at, updated_at)
				VALUES (:ID, :email, :password, :first_name, :last_name, :created_at, :updated_at)`
	params := map[string]interface{}{
		"ID":         userID,
		"email":      user.Email,
		"password":   hashedPassword,
		"first_name": user.FirstName,
		"last_name":  user.LastName,
		"created_at": creationTS,
		"updated_at": updateTS,
	}

	// Execute query
	_, err = r.conn.NamedQuery(query, params)
	if err != nil {
		return uuid.UUID{}, err
	}

	return userID, nil
}

// Get use to retrieve a User by ID
func (r *PostgresRepository) Get(userID uuid.UUID) (models.User, bool, error) {

	// Prepare query
	query := `SELECT ` + userColumns + `
			  FROM Users as u
			  WHERE u.ID = :ID`
	params := map[string]interface{}{
		"ID": userID,
	}

	// Execute query
	rows, err := r.conn.NamedQuery(query, params)
	if err != nil {
		return models.User{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.User](rows)
}

// GetByEmail use to retrieve a User by email
func (r *PostgresRepository) GetByEmail(email string) (models.User, bool, error) {

	// Prepare query
	query := `SELECT ` + userColumns + `
			  FROM Users as u
			  WHERE lower(u.email) = lower(:email)`
	params := map[string]interface{}{
		"email": email,
	}

	// Execute query
	rows, err := r.conn.NamedQuery(query, params)
	if err != nil {
		return models.User{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.User](rows)
}

// Exists checks if a User with requested email exists in the repository
func (r *PostgresRepository) Exists(email string) (bool, error) {
	// Prepare query
	query := `SELECT *
			  FROM Users as u
			  WHERE lower(u.email) = lower(:email)`
	params := map[string]interface{}{
		"email": email,
	}

	// Execute query
	rows, err := r.conn.NamedQuery(query, params)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()

	return rows.Next(), nil
}

// Authenticate returns a User from the repository by its login and password
func (r *PostgresRepository) Authenticate(email string, password string) (models.User, bool, error) {
	// Prepare query
	query := `SELECT ` + userColumns + `, u.password
			  FROM Users as u
			  WHERE lower(u.email) = lower(:email)`
	params := map[string]interface{}{
		"email": email,
	}

	// Execute query
	rows, err := r.conn.NamedQuery(query, params)
	if err != nil {
		return models.User{}, false, err
	}
	defer func() { _ = rows.Close() }()

	// Retrieve User
	userWithPassword, ok, err := utils.ScanFirstStruct[models.UserWithPassword](rows)
	if err != nil {
		return models.User{}, false, err
	}
	if !ok {
		return models.User{}, false, errors.New("no User Found, invalid credentials")
	}

	err = bcrypt.CompareHashAndPassword([]byte(userWithPassword.Password), []byte(password))
	if err == nil {
		return userWithPassword.User, true, nil
	}

	return models.User{}, false, errors.New("no User Found, invalid credentials")
}

// Update method used to update a User
func (r *PostgresRepository) Update(user models.User) error {

	// Prepare query
	query := `UPDATE Users as u
			  SET email = :email, first_name = :first_name, last_name = :last_name, updated_at = :updated_at
			  WHERE u.ID = :ID`
	params := map[string]interface{}{
		"ID":         user.ID,
		"email":      user.Email,
		"first_name": user.FirstName,
		"last_name":  user.LastName,
		"updated_at": time.Now().Truncate(1 * time.Millisecond).UTC(),
	}

	// Execute query
	result, err := r.conn.NamedExec(query, params)
	if err != nil {
		return err
	}

	return utils.CheckRowAffected(result, 1)
}

// UpdateWithPassword method used to update a User with password
func (r *PostgresRepository) UpdateWithPassword(user models.UserWithPassword) error {

	// Hash password before saving
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(user.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	// Prepare query
	query := `UPDATE Users as u
			  SET password = :password, updated_at = :updated_at
			  WHERE u.ID = :ID`
	params := map[string]interface{}{
		"ID":         user.ID,
		"password":   hashedPassword,
		"updated_at": time.Now().Truncate(1 * time.Millisecond).UTC(),
	}

	// Execute query
	result, err := r.conn.NamedExec(query, params)
	if err != nil {
		return err
	}

	return utils.CheckRowAffected(result, 1)
}

// Delete method used to delete a User
func (r *PostgresRepository) Delete(userID uuid.UUID) error {

	// Prepare query
	query := `DELETE FROM Users as u
			  WHERE u.ID = :ID`
	params := map[string]interface{}{
		"ID": userID,
	}

	// Execute query
	result, err := r.conn.NamedExec(query, params)
	if err != nil {
		return err
	}

	return utils.CheckRowAffected(result, 1)
}

// List method used to list all Users
func (r *PostgresRepository) List() (models.Users, error) {
	// Prepare query
	query := `SELECT ` + userColumns + `
			  FROM Users as u`

	// Execute query
	rows, err := r.conn.Queryx(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanAllStruct[models.User](rows)
}

// UpdatePreferences updates the preferences of a User (nil fields are left unchanged)
func (r *PostgresRepository) UpdatePreferences(userID uuid.UUID, prefs models.UserPreferences) error {
	query := `UPDATE Users as u
			  SET analysis_currency = COALESCE(CAST(:analysis_currency AS varchar), u.analysis_currency),
			      hide_amounts = COALESCE(CAST(:hide_amounts AS boolean), u.hide_amounts),
			      alert_move_threshold = COALESCE(CAST(:alert_move_threshold AS numeric), u.alert_move_threshold),
			      alert_strong_move = COALESCE(CAST(:alert_strong_move AS boolean), u.alert_strong_move),
			      alert_sync_broken = COALESCE(CAST(:alert_sync_broken AS boolean), u.alert_sync_broken),
			      alert_missing_price = COALESCE(CAST(:alert_missing_price AS boolean), u.alert_missing_price),
			      alert_consent_expiring = COALESCE(CAST(:alert_consent_expiring AS boolean), u.alert_consent_expiring),
			      recap_daily = COALESCE(CAST(:recap_daily AS boolean), u.recap_daily),
			      recap_weekly = COALESCE(CAST(:recap_weekly AS boolean), u.recap_weekly),
			      recap_monthly = COALESCE(CAST(:recap_monthly AS boolean), u.recap_monthly),
			      recap_yearly = COALESCE(CAST(:recap_yearly AS boolean), u.recap_yearly),
			      date_format = COALESCE(CAST(:date_format AS varchar), u.date_format),
			      updated_at = :updated_at
			  WHERE u.ID = :ID`
	params := map[string]interface{}{
		"date_format":            prefs.DateFormat,
		"ID":                     userID,
		"analysis_currency":      prefs.AnalysisCurrency,
		"hide_amounts":           prefs.HideAmounts,
		"alert_move_threshold":   prefs.AlertMoveThreshold,
		"alert_strong_move":      prefs.AlertStrongMove,
		"alert_sync_broken":      prefs.AlertSyncBroken,
		"alert_missing_price":    prefs.AlertMissingPrice,
		"alert_consent_expiring": prefs.AlertConsentExpiring,
		"recap_daily":            prefs.RecapDaily,
		"recap_weekly":           prefs.RecapWeekly,
		"recap_monthly":          prefs.RecapMonthly,
		"recap_yearly":           prefs.RecapYearly,
		"updated_at":             time.Now().Truncate(1 * time.Millisecond).UTC(),
	}

	result, err := r.conn.NamedExec(query, params)
	if err != nil {
		return err
	}

	return utils.CheckRowAffected(result, 1)
}

// SetAvatar stores (or replaces) the profile picture of a User
func (r *PostgresRepository) SetAvatar(userID uuid.UUID, mimeType string, data []byte) error {
	query := `INSERT INTO user_avatars (user_id, mime_type, data, updated_at)
			  VALUES (:user_id, :mime_type, :data, :updated_at)
			  ON CONFLICT (user_id) DO UPDATE
			  SET mime_type = EXCLUDED.mime_type, data = EXCLUDED.data, updated_at = EXCLUDED.updated_at`
	params := map[string]interface{}{
		"user_id":    userID,
		"mime_type":  mimeType,
		"data":       data,
		"updated_at": time.Now().Truncate(1 * time.Millisecond).UTC(),
	}

	result, err := r.conn.NamedExec(query, params)
	if err != nil {
		return err
	}

	return utils.CheckRowAffected(result, 1)
}

// GetAvatar retrieves the profile picture of a User
func (r *PostgresRepository) GetAvatar(userID uuid.UUID) (models.UserAvatar, bool, error) {
	query := `SELECT a.mime_type, a.data, a.updated_at
			  FROM user_avatars as a
			  WHERE a.user_id = :ID`
	params := map[string]interface{}{
		"ID": userID,
	}

	rows, err := r.conn.NamedQuery(query, params)
	if err != nil {
		return models.UserAvatar{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.UserAvatar](rows)
}

// DeleteAvatar removes the profile picture of a User (idempotent)
func (r *PostgresRepository) DeleteAvatar(userID uuid.UUID) error {
	query := `DELETE FROM user_avatars WHERE user_id = :ID`
	params := map[string]interface{}{
		"ID": userID,
	}

	_, err := r.conn.NamedExec(query, params)
	return err
}
