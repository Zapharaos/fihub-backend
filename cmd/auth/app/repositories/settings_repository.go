package repositories

import (
	"database/sql"
	"errors"
)

// GetSetting returns an instance setting (app_settings)
func (r *PostgresRepository) GetSetting(key string) (string, bool, error) {
	var value string
	err := r.conn.Get(&value, `SELECT value FROM app_settings WHERE key = $1`, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SetSetting creates or replaces an instance setting
func (r *PostgresRepository) SetSetting(key, value string) error {
	_, err := r.conn.Exec(`INSERT INTO app_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()`, key, value)
	return err
}
