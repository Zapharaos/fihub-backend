package repositories

import (
	"database/sql"
	"errors"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// accountSelect selects an account with its broker, credentials flag and transactions count.
// Every query is scoped by the owner (user_id).
const accountSelect = `SELECT ac.id, ac.user_id, ac.broker_id, ac.name, ac.type, ac.currency, ac.external_ref, ac.archived,
       ac.opened_at, ac.track_cash, ac.bank_connection_id, ac.created_at, ac.updated_at,
       EXISTS(SELECT 1 FROM account_credentials c WHERE c.account_id = ac.id) AS has_credentials,
       (SELECT COUNT(*) FROM transactions t WHERE t.account_id = ac.id) AS transactions_count,
       ac.sync_provider, ac.auto_sync,
       (SELECT s.last_success_at FROM sync_state s WHERE s.account_id = ac.id) AS last_sync_at,
       (SELECT r.status FROM sync_runs r WHERE r.account_id = ac.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1) AS last_sync_status,
       b.id AS "broker.id", b.name AS "broker.name", b.image_id AS "broker.image_id", b.disabled AS "broker.disabled"
FROM accounts AS ac
JOIN brokers AS b ON ac.broker_id = b.id`

// PostgresAccountRepository is a postgres implementation of AccountRepository
type PostgresAccountRepository struct {
	conn *sqlx.DB
}

// NewPostgresAccountRepository returns a new instance of PostgresAccountRepository
func NewPostgresAccountRepository(dbClient *sqlx.DB) AccountRepository {
	return &PostgresAccountRepository{conn: dbClient}
}

func mapAccountWriteError(err error) error {
	switch {
	case isPgError(err, pgUniqueViolation):
		return models.ErrAccountExists
	case isPgError(err, pgForeignKeyViolation):
		return models.ErrBrokerInvalid
	}
	return err
}

// Create creates an account for a user
func (r *PostgresAccountRepository) Create(userID uuid.UUID, input models.AccountInput) (uuid.UUID, error) {
	var id uuid.UUID
	// any enabled broker (no user_brokers link required)
	err := r.conn.QueryRowx(`INSERT INTO accounts (id, user_id, broker_id, name, type, currency, external_ref, archived,
			opened_at, track_cash)
		SELECT $1, $2, b.id, $4, $5, $6, $7, $8, $9, $10 FROM brokers b WHERE b.id = $3 AND b.disabled = FALSE
		RETURNING id`,
		uuid.New(), userID, input.BrokerID, input.Name, input.Type, input.Currency, input.ExternalRef, input.Archived,
		input.OpenedAt, input.TrackCash,
	).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, models.ErrBrokerInvalid
	}
	if err != nil {
		return uuid.Nil, mapAccountWriteError(err)
	}
	return id, nil
}

// Get returns an account of a user
func (r *PostgresAccountRepository) Get(userID, accountID uuid.UUID) (models.Account, bool, error) {
	rows, err := r.conn.Queryx(accountSelect+` WHERE ac.id = $1 AND ac.user_id = $2`, accountID, userID)
	if err != nil {
		return models.Account{}, false, err
	}
	defer func() { _ = rows.Close() }()
	return utils.ScanFirstStruct[models.Account](rows)
}

// Update updates an account of a user (the broker is immutable)
func (r *PostgresAccountRepository) Update(userID, accountID uuid.UUID, input models.AccountInput) error {
	result, err := r.conn.Exec(`UPDATE accounts
		SET name = $3, type = $4, currency = $5, external_ref = $6, archived = $7, opened_at = $8, track_cash = $9,
		    updated_at = NOW()
		WHERE id = $1 AND user_id = $2`,
		accountID, userID, input.Name, input.Type, input.Currency, input.ExternalRef, input.Archived, input.OpenedAt,
		input.TrackCash)
	if err != nil {
		return mapAccountWriteError(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return models.ErrAccountNotFound
	}
	return nil
}

// Delete deletes an account of a user. It fails with models.ErrAccountNotEmpty when the account has
// transactions, unless cascade is true (its transactions, imports and credentials are then deleted).
func (r *PostgresAccountRepository) Delete(userID, accountID uuid.UUID, cascade bool) (err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var lockedID uuid.UUID
	err = tx.Get(&lockedID, `SELECT id FROM accounts WHERE id = $1 AND user_id = $2 FOR UPDATE`, accountID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		err = models.ErrAccountNotFound
		return err
	}
	if err != nil {
		return err
	}

	var count int64
	if err = tx.Get(&count, `SELECT COUNT(*) FROM transactions WHERE account_id = $1`, accountID); err != nil {
		return err
	}
	if count > 0 && !cascade {
		return models.ErrAccountNotEmpty
	}
	if _, err = tx.Exec(`DELETE FROM transactions WHERE account_id = $1 AND user_id = $2`, accountID, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM accounts WHERE id = $1 AND user_id = $2`, accountID, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// List returns the accounts of a user, by name
func (r *PostgresAccountRepository) List(filter models.AccountFilter) ([]models.Account, error) {
	args := &queryArgs{}
	where := " WHERE ac.user_id = " + args.add(filter.UserID)
	if filter.Archived != nil {
		where += " AND ac.archived = " + args.add(*filter.Archived)
	}
	if filter.BrokerID != uuid.Nil {
		where += " AND ac.broker_id = " + args.add(filter.BrokerID)
	}
	rows, err := r.conn.Queryx(accountSelect+where+" ORDER BY ac.archived ASC, ac.name ASC, ac.id ASC", args.values...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	accounts, err := utils.ScanAllStruct[models.Account](rows)
	if err != nil {
		return nil, err
	}
	if accounts == nil {
		accounts = []models.Account{}
	}
	return accounts, nil
}

// StoredCredentials are the encrypted credentials of an account
type StoredCredentials struct {
	AccountID        uuid.UUID `db:"account_id"`
	Kind             string    `db:"kind"`
	EncryptedPayload []byte    `db:"encrypted_payload"`
	PayloadNonce     []byte    `db:"payload_nonce"`
	EncryptedDEK     []byte    `db:"encrypted_dek"`
	DEKNonce         []byte    `db:"dek_nonce"`
	KeyVersion       int       `db:"key_version"`
	Hint             string    `db:"hint"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// UpsertCredentials stores the encrypted credentials of an account (ownership is checked by the caller)
func (r *PostgresAccountRepository) UpsertCredentials(c StoredCredentials) (time.Time, error) {
	var updatedAt time.Time
	err := r.conn.QueryRowx(`INSERT INTO account_credentials
			(account_id, kind, encrypted_payload, payload_nonce, encrypted_dek, dek_nonce, key_version, hint)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (account_id) DO UPDATE
		SET kind = EXCLUDED.kind, encrypted_payload = EXCLUDED.encrypted_payload,
		    payload_nonce = EXCLUDED.payload_nonce, encrypted_dek = EXCLUDED.encrypted_dek,
		    dek_nonce = EXCLUDED.dek_nonce, key_version = EXCLUDED.key_version, hint = EXCLUDED.hint,
		    updated_at = NOW()
		RETURNING updated_at`,
		c.AccountID, c.Kind, c.EncryptedPayload, c.PayloadNonce, c.EncryptedDEK, c.DEKNonce, c.KeyVersion, c.Hint,
	).Scan(&updatedAt)
	return updatedAt, err
}

// GetCredentials returns the encrypted credentials of an account
func (r *PostgresAccountRepository) GetCredentials(accountID uuid.UUID) (StoredCredentials, bool, error) {
	var c StoredCredentials
	err := r.conn.Get(&c, `SELECT account_id, kind, encrypted_payload, payload_nonce, encrypted_dek, dek_nonce,
		key_version, hint, created_at, updated_at FROM account_credentials WHERE account_id = $1`, accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredCredentials{}, false, nil
	}
	if err != nil {
		return StoredCredentials{}, false, err
	}
	return c, true, nil
}

// DeleteCredentials deletes the credentials of an account
func (r *PostgresAccountRepository) DeleteCredentials(accountID uuid.UUID) error {
	_, err := r.conn.Exec(`DELETE FROM account_credentials WHERE account_id = $1`, accountID)
	return err
}
