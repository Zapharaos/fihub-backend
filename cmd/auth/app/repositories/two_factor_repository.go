package repositories

import (
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const twoFactorColumns = `user_id, ciphertext, nonce, encrypted_dek, dek_nonce, key_version, last_used_step, created_at, enabled_at`

// GetTwoFactor returns the TOTP configuration of a user (pending or enabled)
func (r *PostgresRepository) GetTwoFactor(userID uuid.UUID) (models.TwoFactor, bool, error) {
	rows, err := r.conn.Queryx(`SELECT `+twoFactorColumns+` FROM user_two_factor WHERE user_id = $1`, userID)
	if err != nil {
		return models.TwoFactor{}, false, err
	}
	defer func() { _ = rows.Close() }()
	return utils.ScanFirstStruct[models.TwoFactor](rows)
}

// SavePendingTwoFactor stores (or replaces) a pending secret. An enabled configuration is never overwritten.
func (r *PostgresRepository) SavePendingTwoFactor(tf models.TwoFactor) error {
	result, err := r.conn.NamedExec(`
		INSERT INTO user_two_factor (user_id, ciphertext, nonce, encrypted_dek, dek_nonce, key_version, last_used_step, created_at, enabled_at)
		VALUES (:user_id, :ciphertext, :nonce, :encrypted_dek, :dek_nonce, :key_version, 0, NOW(), NULL)
		ON CONFLICT (user_id) DO UPDATE SET
			ciphertext = EXCLUDED.ciphertext, nonce = EXCLUDED.nonce, encrypted_dek = EXCLUDED.encrypted_dek,
			dek_nonce = EXCLUDED.dek_nonce, key_version = EXCLUDED.key_version, last_used_step = 0, created_at = NOW()
		WHERE user_two_factor.enabled_at IS NULL`, tf)
	if err != nil {
		return err
	}
	return noRowAsNotFound(result, ErrTwoFactorAlreadyEnabled)
}

// EnableTwoFactor confirms a pending configuration and stores its recovery codes, atomically
func (r *PostgresRepository) EnableTwoFactor(userID uuid.UUID, step int64, recoveryCodeHashes []string) error {
	return r.inTx(func(tx *sqlx.Tx) error {
		result, err := tx.Exec(`UPDATE user_two_factor SET enabled_at = NOW(), last_used_step = $2
								WHERE user_id = $1 AND enabled_at IS NULL`, userID, step)
		if err != nil {
			return err
		}
		if err = noRowAsNotFound(result, ErrTwoFactorNotFound); err != nil {
			return err
		}
		return replaceRecoveryCodes(tx, userID, recoveryCodeHashes)
	})
}

// ConsumeTwoFactorStep records the time step of an accepted code. It returns false when that step (or a later one)
// was already used: the conditional update makes the replay protection safe under concurrent requests.
func (r *PostgresRepository) ConsumeTwoFactorStep(userID uuid.UUID, step int64) (bool, error) {
	result, err := r.conn.Exec(`UPDATE user_two_factor SET last_used_step = $2
								WHERE user_id = $1 AND last_used_step < $2`, userID, step)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

// DeleteTwoFactor disables two-factor authentication and removes the recovery codes
func (r *PostgresRepository) DeleteTwoFactor(userID uuid.UUID) error {
	return r.inTx(func(tx *sqlx.Tx) error {
		if _, err := tx.Exec(`DELETE FROM user_recovery_codes WHERE user_id = $1`, userID); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM user_two_factor WHERE user_id = $1`, userID)
		return err
	})
}

// ReplaceRecoveryCodes invalidates every recovery code of a user and stores new ones
func (r *PostgresRepository) ReplaceRecoveryCodes(userID uuid.UUID, hashes []string) error {
	return r.inTx(func(tx *sqlx.Tx) error {
		return replaceRecoveryCodes(tx, userID, hashes)
	})
}

// ConsumeRecoveryCode marks an unused recovery code as used. It returns false when no such code is available.
func (r *PostgresRepository) ConsumeRecoveryCode(userID uuid.UUID, hash string) (bool, error) {
	result, err := r.conn.Exec(`UPDATE user_recovery_codes SET used_at = NOW()
								WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`, userID, hash)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}

// CountRecoveryCodes returns the number of unused recovery codes of a user
func (r *PostgresRepository) CountRecoveryCodes(userID uuid.UUID) (int, error) {
	var count int
	err := r.conn.Get(&count, `SELECT COUNT(*) FROM user_recovery_codes WHERE user_id = $1 AND used_at IS NULL`, userID)
	return count, err
}

func replaceRecoveryCodes(tx *sqlx.Tx, userID uuid.UUID, hashes []string) error {
	if _, err := tx.Exec(`DELETE FROM user_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for _, hash := range hashes {
		if _, err := tx.Exec(`INSERT INTO user_recovery_codes (user_id, code_hash) VALUES ($1, $2)`, userID, hash); err != nil {
			return err
		}
	}
	return nil
}

// inTx runs fn in a transaction, committed when fn succeeds
func (r *PostgresRepository) inTx(fn func(tx *sqlx.Tx) error) error {
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
