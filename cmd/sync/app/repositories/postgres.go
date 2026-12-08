package repositories

import (
	"database/sql"
	"errors"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/ledger"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

const pgUniqueViolation = "23505"

// errRunNotRunning is returned by Complete when the run was recovered meanwhile (stale)
var errRunNotRunning = errors.New("sync run is not running anymore")

const accountColumns = `id, user_id, name, broker_id, type, currency, archived, sync_provider, sync_config, auto_sync`

const runColumns = `id, account_id, status, trigger, started_at, finished_at, imported, duplicates, error_code,
	error_detail, attempt, next_attempt_at, created_at`

// Postgres is the postgres implementation of Repository
type Postgres struct {
	conn *sqlx.DB
}

// NewPostgres returns a new postgres repository
func NewPostgres(conn *sqlx.DB) Repository {
	return &Postgres{conn: conn}
}

func getOne[T any](q sqlx.Queryer, query string, args ...any) (T, bool, error) {
	var v T
	err := sqlx.Get(q, &v, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return v, false, nil
	}
	if err != nil {
		return v, false, err
	}
	return v, true, nil
}

// GetAccount returns an account of a user
func (r *Postgres) GetAccount(userID, accountID uuid.UUID) (Account, bool, error) {
	return getOne[Account](r.conn, `SELECT `+accountColumns+` FROM accounts WHERE id = $1 AND user_id = $2`, accountID, userID)
}

// GetAccountByID returns an account
func (r *Postgres) GetAccountByID(accountID uuid.UUID) (Account, bool, error) {
	return getOne[Account](r.conn, `SELECT `+accountColumns+` FROM accounts WHERE id = $1`, accountID)
}

// HasCredentials reports whether an account has credentials
func (r *Postgres) HasCredentials(accountID uuid.UUID) (bool, error) {
	var exists bool
	err := r.conn.Get(&exists, `SELECT EXISTS(SELECT 1 FROM account_credentials WHERE account_id = $1)`, accountID)
	return exists, err
}

// GetCredentials returns the encrypted credentials of an account
func (r *Postgres) GetCredentials(accountID uuid.UUID) (StoredCredentials, bool, error) {
	type row struct {
		Kind             string `db:"kind"`
		EncryptedPayload []byte `db:"encrypted_payload"`
		PayloadNonce     []byte `db:"payload_nonce"`
		EncryptedDEK     []byte `db:"encrypted_dek"`
		DEKNonce         []byte `db:"dek_nonce"`
		KeyVersion       int    `db:"key_version"`
	}
	c, found, err := getOne[row](r.conn, `SELECT kind, encrypted_payload, payload_nonce, encrypted_dek, dek_nonce, key_version
		FROM account_credentials WHERE account_id = $1`, accountID)
	if err != nil || !found {
		return StoredCredentials{}, found, err
	}
	return StoredCredentials{Kind: c.Kind, Envelope: crypto.Envelope{
		Ciphertext: c.EncryptedPayload, Nonce: c.PayloadNonce, EncryptedDEK: c.EncryptedDEK, DEKNonce: c.DEKNonce, KeyVersion: c.KeyVersion,
	}}, true, nil
}

// SaveSettings stores the synchronization settings of an account
func (r *Postgres) SaveSettings(accountID uuid.UUID, provider string, config []byte, autoSync bool) error {
	_, err := r.conn.Exec(`WITH old AS (SELECT sync_provider, sync_config FROM accounts WHERE id = $1 FOR UPDATE),
		     upd AS (UPDATE accounts SET sync_provider = $2, sync_config = $3::jsonb, auto_sync = $4, updated_at = NOW() WHERE id = $1)
		UPDATE sync_state SET cursor = NULL, last_success_at = NULL, updated_at = NOW()
		WHERE account_id = $1
		  AND EXISTS (SELECT 1 FROM old WHERE old.sync_provider IS DISTINCT FROM $2 OR old.sync_config <> $3::jsonb)`,
		accountID, provider, string(config), autoSync)
	return err
}

// DisableSync clears the settings of an account and deletes its queued runs
func (r *Postgres) DisableSync(accountID uuid.UUID) (err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.Exec(`UPDATE accounts SET sync_provider = NULL, sync_config = '{}', auto_sync = FALSE, updated_at = NOW()
		WHERE id = $1`, accountID); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM sync_runs WHERE account_id = $1 AND status = 'queued'`, accountID); err != nil {
		return err
	}
	return tx.Commit()
}

// GetState returns the synchronization state of an account (empty when none)
func (r *Postgres) GetState(accountID uuid.UUID) (State, error) {
	s, _, err := getOne[State](r.conn, `SELECT last_success_at, cursor, last_error_code FROM sync_state WHERE account_id = $1`, accountID)
	return s, err
}

func (r *Postgres) runQuery(query string, args ...any) (*models.SyncRun, error) {
	run, found, err := getOne[models.SyncRun](r.conn, query, args...)
	if err != nil || !found {
		return nil, err
	}
	return &run, nil
}

// LastRun returns the latest run of an account (nil when none)
func (r *Postgres) LastRun(accountID uuid.UUID) (*models.SyncRun, error) {
	return r.runQuery(`SELECT `+runColumns+` FROM sync_runs WHERE account_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`, accountID)
}

// ActiveRun returns the queued or running run of an account (nil when none)
func (r *Postgres) ActiveRun(accountID uuid.UUID) (*models.SyncRun, error) {
	return r.runQuery(`SELECT `+runColumns+` FROM sync_runs WHERE account_id = $1 AND status IN ('queued', 'running')`, accountID)
}

// ListRuns returns a page of the runs of an account, latest first
func (r *Postgres) ListRuns(accountID uuid.UUID, page, pageSize int) ([]models.SyncRun, int64, error) {
	var total int64
	if err := r.conn.Get(&total, `SELECT COUNT(*) FROM sync_runs WHERE account_id = $1`, accountID); err != nil {
		return nil, 0, err
	}
	runs := []models.SyncRun{}
	if total == 0 {
		return runs, 0, nil
	}
	err := r.conn.Select(&runs, `SELECT `+runColumns+` FROM sync_runs WHERE account_id = $1
		ORDER BY created_at DESC, id DESC LIMIT $2 OFFSET $3`, accountID, pageSize, models.Offset(page, pageSize))
	return runs, total, err
}

// ListBalances returns the latest non zero balance of every asset of an account
func (r *Postgres) ListBalances(accountID uuid.UUID) ([]models.AccountBalance, error) {
	type row struct {
		Quantity       decimal.Decimal  `db:"quantity"`
		AsOf           time.Time        `db:"as_of"`
		Source         string           `db:"source"`
		AssetID        uuid.UUID        `db:"asset_id"`
		AssetSymbol    string           `db:"symbol"`
		AssetName      string           `db:"name"`
		AssetType      models.AssetType `db:"type"`
		AssetISIN      *string          `db:"isin"`
		AssetCreatedAt time.Time        `db:"created_at"`
		AssetUpdatedAt time.Time        `db:"updated_at"`
	}
	var rows []row
	err := r.conn.Select(&rows, `SELECT b.quantity, b.as_of, b.source, a.id AS asset_id, a.symbol, a.name, a.type, a.isin,
			a.created_at, a.updated_at
		FROM (SELECT DISTINCT ON (asset_id) asset_id, quantity, as_of, source
		      FROM account_balances WHERE account_id = $1
		      ORDER BY asset_id, as_of DESC, created_at DESC) b
		JOIN assets a ON a.id = b.asset_id
		WHERE b.quantity <> 0
		ORDER BY a.symbol, a.id`, accountID)
	if err != nil {
		return nil, err
	}
	result := make([]models.AccountBalance, len(rows))
	for i, b := range rows {
		result[i] = models.AccountBalance{
			Asset: models.Asset{ID: b.AssetID, Symbol: b.AssetSymbol, Name: b.AssetName, Type: b.AssetType, ISIN: b.AssetISIN,
				CreatedAt: b.AssetCreatedAt, UpdatedAt: b.AssetUpdatedAt},
			Quantity: b.Quantity,
			AsOf:     b.AsOf.UTC(),
			Source:   b.Source,
		}
	}
	return result, nil
}

// Enqueue creates a queued run
func (r *Postgres) Enqueue(accountID uuid.UUID, trigger models.SyncTrigger) (models.SyncRun, error) {
	var run models.SyncRun
	err := r.conn.Get(&run, `INSERT INTO sync_runs (account_id, trigger, status) VALUES ($1, $2, 'queued') RETURNING `+runColumns,
		accountID, trigger)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && string(pqErr.Code) == pgUniqueViolation {
		return run, models.ErrSyncAlreadyRunning
	}
	return run, err
}

// Expedite makes a queued run runnable now
func (r *Postgres) Expedite(runID uuid.UUID) (models.SyncRun, error) {
	var run models.SyncRun
	err := r.conn.Get(&run, `UPDATE sync_runs SET next_attempt_at = NOW() WHERE id = $1 AND status = 'queued' RETURNING `+runColumns, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return run, models.ErrSyncAlreadyRunning
	}
	return run, err
}

// ClaimNext marks the next runnable run as running
func (r *Postgres) ClaimNext() (*models.SyncRun, error) {
	return r.runQuery(`UPDATE sync_runs SET status = 'running', started_at = NOW(), finished_at = NULL, attempt = attempt + 1
		WHERE id = (SELECT id FROM sync_runs WHERE status = 'queued' AND next_attempt_at <= NOW()
		            ORDER BY next_attempt_at, created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING ` + runColumns)
}

// Complete stores the result of a successful run in one SQL transaction
func (r *Postgres) Complete(c Completion) (imported, duplicates int, err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var lockedID uuid.UUID
	err = tx.Get(&lockedID, `SELECT id FROM sync_runs WHERE id = $1 AND status = 'running' FOR UPDATE`, c.Run.ID)
	if errors.Is(err, sql.ErrNoRows) {
		err = errRunNotRunning
		return 0, 0, err
	}
	if err != nil {
		return 0, 0, err
	}

	assets := map[string]uuid.UUID{}
	assetID := func(symbol string, name *string) (uuid.UUID, error) {
		if id, ok := assets[symbol]; ok {
			return id, nil
		}
		id, _, err := ledger.FindOrCreateAsset(tx, symbol, nil, name, models.AssetCrypto)
		if err == nil {
			assets[symbol] = id
		}
		return id, err
	}

	for _, t := range c.Transactions {
		var id uuid.UUID
		if id, err = assetID(t.AssetSymbol, t.AssetName); err != nil {
			return 0, 0, err
		}
		var inserted bool
		inserted, err = ledger.InsertTransaction(tx, ledger.Entry{
			UserID: c.Account.UserID, BrokerID: c.Account.BrokerID, AccountID: c.Account.ID, AssetID: id,
			Date: t.Date, Type: t.Type, Quantity: t.Quantity, Price: t.Price, PriceUnit: t.PriceUnit,
			Currency: t.Currency, Fee: t.Fee, FeeCurrency: t.FeeCurrency, Source: models.SourceAPI,
			ExternalID: t.ExternalID, Notes: t.Notes,
		})
		if err != nil {
			return 0, 0, err
		}
		if inserted {
			imported++
		} else {
			duplicates++
		}
	}

	// balances: a row per changed value; assets no longer reported drop to zero
	type latestRow struct {
		AssetID  uuid.UUID       `db:"asset_id"`
		Quantity decimal.Decimal `db:"quantity"`
	}
	var latest []latestRow
	if err = tx.Select(&latest, `SELECT DISTINCT ON (asset_id) asset_id, quantity FROM account_balances
		WHERE account_id = $1 ORDER BY asset_id, as_of DESC, created_at DESC`, c.Account.ID); err != nil {
		return 0, 0, err
	}
	previous := make(map[uuid.UUID]decimal.Decimal, len(latest))
	for _, l := range latest {
		previous[l.AssetID] = l.Quantity
	}
	now := time.Now().UTC()
	insertBalance := func(id uuid.UUID, q decimal.Decimal, asOf time.Time) error {
		_, err := tx.Exec(`INSERT INTO account_balances (account_id, asset_id, quantity, as_of, source) VALUES ($1, $2, $3, $4, $5)`,
			c.Account.ID, id, q, asOf.UTC(), c.Provider)
		return err
	}
	reported := map[uuid.UUID]bool{}
	for _, b := range c.Balances {
		var id uuid.UUID
		if id, err = assetID(b.AssetSymbol, b.AssetName); err != nil {
			return 0, 0, err
		}
		reported[id] = true
		if prev, ok := previous[id]; ok && prev.Equal(b.Quantity) {
			continue
		}
		asOf := b.AsOf
		if asOf.IsZero() {
			asOf = now
		}
		if err = insertBalance(id, b.Quantity, asOf); err != nil {
			return 0, 0, err
		}
	}
	for id, q := range previous {
		if !reported[id] && !q.IsZero() {
			if err = insertBalance(id, decimal.Zero, now); err != nil {
				return 0, 0, err
			}
		}
	}

	var cursor *string
	if c.Cursor != "" {
		cursor = &c.Cursor
	}
	if _, err = tx.Exec(`INSERT INTO sync_state (account_id, last_success_at, cursor, last_error_code, updated_at)
		VALUES ($1, $2, $3, NULL, NOW())
		ON CONFLICT (account_id) DO UPDATE
		SET last_success_at = EXCLUDED.last_success_at, cursor = EXCLUDED.cursor, last_error_code = NULL, updated_at = NOW()`,
		c.Account.ID, c.StartedAt.UTC(), cursor); err != nil {
		return 0, 0, err
	}
	if _, err = tx.Exec(`UPDATE sync_runs SET status = 'success', finished_at = NOW(), imported = $2, duplicates = $3,
		error_code = NULL, error_detail = NULL WHERE id = $1`, c.Run.ID, imported, duplicates); err != nil {
		return 0, 0, err
	}
	err = tx.Commit()
	return imported, duplicates, err
}

// Retry puts a failed run back in the queue
func (r *Postgres) Retry(runID uuid.UUID, code, detail string, at time.Time) error {
	_, err := r.conn.Exec(`UPDATE sync_runs SET status = 'queued', next_attempt_at = $2, error_code = $3, error_detail = $4
		WHERE id = $1 AND status = 'running'`, runID, at.UTC(), code, ledger.Truncate(detail, 500))
	return err
}

// Fail marks a run as failed and records the error in the account state
func (r *Postgres) Fail(runID, accountID uuid.UUID, code, detail string) (err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.Exec(`UPDATE sync_runs SET status = 'error', finished_at = NOW(), error_code = $2, error_detail = $3
		WHERE id = $1`, runID, code, ledger.Truncate(detail, 500)); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO sync_state (account_id, last_error_code, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (account_id) DO UPDATE SET last_error_code = EXCLUDED.last_error_code, updated_at = NOW()`,
		accountID, code); err != nil {
		return err
	}
	return tx.Commit()
}

// ScheduleDue enqueues the scheduled runs
func (r *Postgres) ScheduleDue(interval time.Duration) (int64, error) {
	result, err := r.conn.Exec(`INSERT INTO sync_runs (account_id, trigger, status)
		SELECT a.id, 'schedule', 'queued'
		FROM accounts a
		LEFT JOIN sync_state s ON s.account_id = a.id
		WHERE a.auto_sync AND a.sync_provider IS NOT NULL AND NOT a.archived
		  AND (s.last_success_at IS NULL OR s.last_success_at < NOW() - make_interval(secs => $1))
		  AND NOT EXISTS (SELECT 1 FROM sync_runs r
		                  WHERE r.account_id = a.id
		                    AND (r.status IN ('queued', 'running') OR r.created_at > NOW() - make_interval(secs => $1)))
		ON CONFLICT (account_id) WHERE status IN ('queued', 'running') DO NOTHING`, interval.Seconds())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// RecoverStale requeues (or fails after maxAttempts) the runs running for longer than timeout
func (r *Postgres) RecoverStale(timeout time.Duration, maxAttempts int, retryAt time.Time) (int64, error) {
	result, err := r.conn.Exec(`UPDATE sync_runs
		SET status = CASE WHEN attempt >= $2 THEN 'error' ELSE 'queued' END,
		    finished_at = CASE WHEN attempt >= $2 THEN NOW() END,
		    next_attempt_at = $3, error_code = 'timeout', error_detail = 'the run did not finish in time'
		WHERE status = 'running' AND started_at < NOW() - make_interval(secs => $1)`,
		timeout.Seconds(), maxAttempts, retryAt.UTC())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
