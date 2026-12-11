package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/bankclass"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/enablebanking"
	"github.com/Zapharaos/fihub-backend/internal/ledger"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

// StoredProviderCredentials are the encrypted bring-your-own-key credentials of a user for a provider
type StoredProviderCredentials struct {
	UserID           uuid.UUID `db:"user_id"`
	Provider         string    `db:"provider"`
	ApplicationID    string    `db:"application_id"`
	Environment      string    `db:"environment"`
	EncryptedPayload []byte    `db:"encrypted_payload"`
	PayloadNonce     []byte    `db:"payload_nonce"`
	EncryptedDEK     []byte    `db:"encrypted_dek"`
	DEKNonce         []byte    `db:"dek_nonce"`
	KeyVersion       int       `db:"key_version"`
	Hint             string    `db:"hint"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// Envelope returns the encrypted private key
func (c StoredProviderCredentials) Envelope() crypto.Envelope {
	return crypto.Envelope{Ciphertext: c.EncryptedPayload, Nonce: c.PayloadNonce, EncryptedDEK: c.EncryptedDEK,
		DEKNonce: c.DEKNonce, KeyVersion: c.KeyVersion}
}

// BankConnectionRecord is a stored bank connection (the session id is encrypted)
type BankConnectionRecord struct {
	ID                    uuid.UUID  `db:"id"`
	UserID                uuid.UUID  `db:"user_id"`
	Provider              string     `db:"provider"`
	ASPSPName             string     `db:"aspsp_name"`
	ASPSPCountry          string     `db:"aspsp_country"`
	SessionPayload        []byte     `db:"session_payload"`
	SessionNonce          []byte     `db:"session_nonce"`
	SessionDEK            []byte     `db:"session_dek"`
	SessionDEKNonce       []byte     `db:"session_dek_nonce"`
	SessionKeyVersion     *int       `db:"session_key_version"`
	Status                string     `db:"status"`
	ValidUntil            *time.Time `db:"valid_until"`
	AuthState             *string    `db:"auth_state"`
	AuthStateExpiresAt    *time.Time `db:"auth_state_expires_at"`
	LastSyncedAt          *time.Time `db:"last_synced_at"`
	LastError             *string    `db:"last_error"`
	LastNotifiedThreshold *int       `db:"last_notified_threshold"`
	CreatedAt             time.Time  `db:"created_at"`
	UpdatedAt             time.Time  `db:"updated_at"`
	AccountsCount         int        `db:"accounts_count"`
}

// HasSession tells whether a session is stored
func (r BankConnectionRecord) HasSession() bool {
	return len(r.SessionPayload) > 0 && r.SessionKeyVersion != nil
}

// SessionEnvelope returns the encrypted session id
func (r BankConnectionRecord) SessionEnvelope() crypto.Envelope {
	env := crypto.Envelope{Ciphertext: r.SessionPayload, Nonce: r.SessionNonce, EncryptedDEK: r.SessionDEK, DEKNonce: r.SessionDEKNonce}
	if r.SessionKeyVersion != nil {
		env.KeyVersion = *r.SessionKeyVersion
	}
	return env
}

// ToModel converts the record to its public view
func (r BankConnectionRecord) ToModel() models.BankConnection {
	return models.BankConnection{
		ID: r.ID, ASPSPName: r.ASPSPName, ASPSPCountry: r.ASPSPCountry, Status: r.Status, ValidUntil: r.ValidUntil,
		LastSyncedAt: r.LastSyncedAt, LastError: r.LastError, CreatedAt: r.CreatedAt, AccountsCount: r.AccountsCount,
	}
}

// BankAccountLink is an account authorized in a session
type BankAccountLink struct {
	UID      string
	IBAN     string
	Name     string
	Currency string
}

// BankLinkedAccount is a fihub account fed by a bank connection
type BankLinkedAccount struct {
	ID       uuid.UUID `db:"id"`
	UserID   uuid.UUID `db:"user_id"`
	BrokerID uuid.UUID `db:"broker_id"`
	UID      string    `db:"uid"`
	Currency string    `db:"currency"`
}

// BankBalance is the balance of an account
type BankBalance struct {
	Amount   decimal.Decimal
	Currency string
	AsOf     time.Time
}

// BankImport is the synchronized data of an account
type BankImport struct {
	Account      BankLinkedAccount
	Transactions []enablebanking.MappedTransaction
	Balance      *BankBalance
	// SyncRunID is the synchronization run of the import (traceability of the inserted transactions), optional
	SyncRunID *uuid.UUID
}

// BankSyncRunResult is the outcome of the synchronization of an account (recorded in sync_runs)
type BankSyncRunResult struct {
	Status      models.SyncRunStatus
	Imported    int
	Duplicates  int
	ErrorCode   *string
	ErrorDetail *string
}

// BankRepository is the storage of the bank connections. Methods taking a user id are scoped by it.
type BankRepository interface {
	UpsertProviderCredentials(c StoredProviderCredentials) (time.Time, error)
	GetProviderCredentials(userID uuid.UUID, provider string) (StoredProviderCredentials, bool, error)
	DeleteProviderCredentials(userID uuid.UUID, provider string) error

	CreateConnection(c BankConnectionRecord) error
	// GetConnection returns a connection (any user when userID is uuid.Nil)
	GetConnection(userID, id uuid.UUID) (BankConnectionRecord, bool, error)
	// ConsumeState returns the connection of a valid authorization state and clears it (single use)
	ConsumeState(state string, now time.Time) (BankConnectionRecord, bool, error)
	ListConnections(userID uuid.UUID) ([]BankConnectionRecord, error)
	ListConnectionsByStatus(statuses []string) ([]BankConnectionRecord, error)
	SetAuthState(userID, id uuid.UUID, state string, expiresAt time.Time) error
	// ActivateConnection stores a new session (status active, notifications reset)
	ActivateConnection(id uuid.UUID, session crypto.Envelope, validUntil time.Time) error
	UpdateStatus(id uuid.UUID, status string, lastError *string) error
	// SetExpiryStatus stores the status computed by the expiry check and the last notified threshold
	SetExpiryStatus(id uuid.UUID, status string, threshold *int) error
	MarkSynced(id uuid.UUID, at time.Time) error
	// DeleteConnection deletes a connection; its accounts are kept (archived when archiveAccounts)
	DeleteConnection(userID, id uuid.UUID, archiveAccounts bool) error

	// LinkAccounts creates or relinks (by uid, then IBAN) the accounts of a session
	LinkAccounts(userID, connectionID uuid.UUID, aspspName string, links []BankAccountLink) ([]BankLinkedAccount, error)
	ConnectionAccounts(connectionID uuid.UUID) ([]BankLinkedAccount, error)
	// ImportBankData stores the transactions (deduplicated on the external id) and the balance of an account
	ImportBankData(data BankImport) (imported, duplicates int, err error)
	// ReclassifyBankTransactions recomputes the type of the automatically classified bank transactions of a user
	// (interest, fees, internal transfers); the types edited by the user are kept. Returns the updated count.
	ReclassifyBankTransactions(userID uuid.UUID) (int, error)
	// BankUsers returns the users owning bank transactions
	BankUsers() ([]uuid.UUID, error)
	// StartSyncRun records a running synchronization of an account in the sync history (ok false: another run
	// of the account is already active, nothing recorded)
	StartSyncRun(accountID uuid.UUID, trigger models.SyncTrigger, at time.Time) (runID uuid.UUID, ok bool, err error)
	// FinishSyncRun stores the outcome of a run started by StartSyncRun
	FinishSyncRun(runID uuid.UUID, at time.Time, result BankSyncRunResult) error

	// UserContact returns the email of a user and whether the consent emails are enabled
	UserContact(userID uuid.UUID) (email string, enabled bool, err error)
	// TryAdvisoryLock takes a session advisory lock; release must be called when ok
	TryAdvisoryLock(ctx context.Context, key int64) (release func(), ok bool, err error)
}

var (
	_globalBankRepositoryMu sync.RWMutex
	_globalBankRepository   BankRepository
)

// Banks is used to access the global bank repository singleton
func Banks() BankRepository {
	_globalBankRepositoryMu.RLock()
	defer _globalBankRepositoryMu.RUnlock()
	return _globalBankRepository
}

// ReplaceBankGlobals affect a new repository to the global bank repository singleton
func ReplaceBankGlobals(repository BankRepository) func() {
	_globalBankRepositoryMu.Lock()
	defer _globalBankRepositoryMu.Unlock()
	prev := _globalBankRepository
	_globalBankRepository = repository
	return func() { ReplaceBankGlobals(prev) }
}

// PostgresBankRepository is a postgres implementation of BankRepository
type PostgresBankRepository struct {
	conn *sqlx.DB
}

// NewPostgresBankRepository returns a new instance of PostgresBankRepository
func NewPostgresBankRepository(dbClient *sqlx.DB) BankRepository {
	return &PostgresBankRepository{conn: dbClient}
}

const bankConnectionSelect = `SELECT bc.id, bc.user_id, bc.provider, bc.aspsp_name, bc.aspsp_country, bc.session_payload,
       bc.session_nonce, bc.session_dek, bc.session_dek_nonce, bc.session_key_version, bc.status, bc.valid_until,
       bc.auth_state, bc.auth_state_expires_at, bc.last_synced_at, bc.last_error, bc.last_notified_threshold,
       bc.created_at, bc.updated_at,
       (SELECT COUNT(*) FROM accounts a WHERE a.bank_connection_id = bc.id) AS accounts_count
FROM bank_connections AS bc`

// UpsertProviderCredentials stores the encrypted credentials of a user
func (r *PostgresBankRepository) UpsertProviderCredentials(c StoredProviderCredentials) (time.Time, error) {
	var updatedAt time.Time
	err := r.conn.QueryRowx(`INSERT INTO provider_credentials
			(user_id, provider, application_id, environment, encrypted_payload, payload_nonce, encrypted_dek, dek_nonce,
			 key_version, hint)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (user_id, provider) DO UPDATE
		SET application_id = EXCLUDED.application_id, environment = EXCLUDED.environment,
		    encrypted_payload = EXCLUDED.encrypted_payload, payload_nonce = EXCLUDED.payload_nonce,
		    encrypted_dek = EXCLUDED.encrypted_dek, dek_nonce = EXCLUDED.dek_nonce, key_version = EXCLUDED.key_version,
		    hint = EXCLUDED.hint, updated_at = NOW()
		RETURNING updated_at`,
		c.UserID, c.Provider, c.ApplicationID, c.Environment, c.EncryptedPayload, c.PayloadNonce, c.EncryptedDEK,
		c.DEKNonce, c.KeyVersion, c.Hint,
	).Scan(&updatedAt)
	return updatedAt, err
}

// GetProviderCredentials returns the encrypted credentials of a user
func (r *PostgresBankRepository) GetProviderCredentials(userID uuid.UUID, provider string) (StoredProviderCredentials, bool, error) {
	var c StoredProviderCredentials
	err := r.conn.Get(&c, `SELECT user_id, provider, application_id, environment, encrypted_payload, payload_nonce,
		encrypted_dek, dek_nonce, key_version, hint, created_at, updated_at
		FROM provider_credentials WHERE user_id = $1 AND provider = $2`, userID, provider)
	if errors.Is(err, sql.ErrNoRows) {
		return StoredProviderCredentials{}, false, nil
	}
	if err != nil {
		return StoredProviderCredentials{}, false, err
	}
	return c, true, nil
}

// DeleteProviderCredentials deletes the credentials of a user
func (r *PostgresBankRepository) DeleteProviderCredentials(userID uuid.UUID, provider string) error {
	_, err := r.conn.Exec(`DELETE FROM provider_credentials WHERE user_id = $1 AND provider = $2`, userID, provider)
	return err
}

// CreateConnection creates a pending connection
func (r *PostgresBankRepository) CreateConnection(c BankConnectionRecord) error {
	_, err := r.conn.Exec(`INSERT INTO bank_connections (id, user_id, provider, aspsp_name, aspsp_country, status,
			auth_state, auth_state_expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		c.ID, c.UserID, c.Provider, c.ASPSPName, c.ASPSPCountry, c.Status, c.AuthState, c.AuthStateExpiresAt)
	return err
}

func (r *PostgresBankRepository) getOne(query string, args ...any) (BankConnectionRecord, bool, error) {
	var c BankConnectionRecord
	err := r.conn.Get(&c, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return BankConnectionRecord{}, false, nil
	}
	if err != nil {
		return BankConnectionRecord{}, false, err
	}
	return c, true, nil
}

// GetConnection returns a connection (any user when userID is uuid.Nil)
func (r *PostgresBankRepository) GetConnection(userID, id uuid.UUID) (BankConnectionRecord, bool, error) {
	if userID == uuid.Nil {
		return r.getOne(bankConnectionSelect+` WHERE bc.id = $1`, id)
	}
	return r.getOne(bankConnectionSelect+` WHERE bc.id = $1 AND bc.user_id = $2`, id, userID)
}

// ConsumeState clears a valid authorization state and returns its connection
func (r *PostgresBankRepository) ConsumeState(state string, now time.Time) (BankConnectionRecord, bool, error) {
	var id uuid.UUID
	err := r.conn.Get(&id, `UPDATE bank_connections SET auth_state = NULL, auth_state_expires_at = NULL, updated_at = NOW()
		WHERE auth_state = $1 AND auth_state_expires_at > $2 RETURNING id`, state, now.UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return BankConnectionRecord{}, false, nil
	}
	if err != nil {
		return BankConnectionRecord{}, false, err
	}
	return r.GetConnection(uuid.Nil, id)
}

// ListConnections returns the connections of a user, latest first
func (r *PostgresBankRepository) ListConnections(userID uuid.UUID) ([]BankConnectionRecord, error) {
	list := []BankConnectionRecord{}
	err := r.conn.Select(&list, bankConnectionSelect+` WHERE bc.user_id = $1 ORDER BY bc.created_at DESC, bc.id`, userID)
	return list, err
}

// ListConnectionsByStatus returns the connections of every user in the given statuses
func (r *PostgresBankRepository) ListConnectionsByStatus(statuses []string) ([]BankConnectionRecord, error) {
	list := []BankConnectionRecord{}
	err := r.conn.Select(&list, bankConnectionSelect+` WHERE bc.status = ANY($1) ORDER BY bc.created_at, bc.id`, pq.Array(statuses))
	return list, err
}

func expectOne(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return models.ErrBankConnectionNotFound
	}
	return nil
}

// SetAuthState stores a new authorization state (renewal)
func (r *PostgresBankRepository) SetAuthState(userID, id uuid.UUID, state string, expiresAt time.Time) error {
	return expectOne(r.conn.Exec(`UPDATE bank_connections SET auth_state = $3, auth_state_expires_at = $4, updated_at = NOW()
		WHERE id = $1 AND user_id = $2`, id, userID, state, expiresAt.UTC()))
}

// ActivateConnection stores a new session
func (r *PostgresBankRepository) ActivateConnection(id uuid.UUID, session crypto.Envelope, validUntil time.Time) error {
	return expectOne(r.conn.Exec(`UPDATE bank_connections
		SET session_payload = $2, session_nonce = $3, session_dek = $4, session_dek_nonce = $5, session_key_version = $6,
		    valid_until = $7, status = 'active', last_error = NULL, last_notified_threshold = NULL, updated_at = NOW()
		WHERE id = $1`,
		id, session.Ciphertext, session.Nonce, session.EncryptedDEK, session.DEKNonce, session.KeyVersion, validUntil.UTC()))
}

// UpdateStatus changes the status and the last error of a connection
func (r *PostgresBankRepository) UpdateStatus(id uuid.UUID, status string, lastError *string) error {
	if lastError != nil {
		e := ledger.Truncate(*lastError, 200)
		lastError = &e
	}
	return expectOne(r.conn.Exec(`UPDATE bank_connections SET status = $2, last_error = $3, updated_at = NOW() WHERE id = $1`,
		id, status, lastError))
}

// SetExpiryStatus stores the status computed by the expiry check
func (r *PostgresBankRepository) SetExpiryStatus(id uuid.UUID, status string, threshold *int) error {
	return expectOne(r.conn.Exec(`UPDATE bank_connections SET status = $2, last_notified_threshold = $3, updated_at = NOW()
		WHERE id = $1`, id, status, threshold))
}

// MarkSynced stores the date of the last successful synchronization
func (r *PostgresBankRepository) MarkSynced(id uuid.UUID, at time.Time) error {
	return expectOne(r.conn.Exec(`UPDATE bank_connections SET last_synced_at = $2, last_error = NULL, updated_at = NOW()
		WHERE id = $1`, id, at.UTC()))
}

// DeleteConnection deletes a connection (accounts are unlinked by the foreign key, archived on demand)
func (r *PostgresBankRepository) DeleteConnection(userID, id uuid.UUID, archiveAccounts bool) (err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if archiveAccounts {
		if _, err = tx.Exec(`UPDATE accounts SET archived = TRUE, updated_at = NOW()
			WHERE bank_connection_id = $1 AND user_id = $2`, id, userID); err != nil {
			return err
		}
	}
	if err = expectOne(tx.Exec(`DELETE FROM bank_connections WHERE id = $1 AND user_id = $2`, id, userID)); err != nil {
		return err
	}
	return tx.Commit()
}

const linkedAccountSelect = `SELECT id, user_id, broker_id, COALESCE(external_ref, '') AS uid, currency FROM accounts`

// accountName builds the name of a new bank account (unique per user, suffixed when needed)
func accountName(aspspName string, link BankAccountLink, attempt int) string {
	name := strings.TrimSpace(link.Name)
	if name == "" {
		name = aspspName
	}
	if iban := strings.ReplaceAll(link.IBAN, " ", ""); len(iban) >= 4 {
		name += " ••" + iban[len(iban)-4:]
	}
	name = ledger.Truncate(name, models.AccountNameMaxLength-5)
	if attempt > 0 {
		name += fmt.Sprintf(" (%d)", attempt+1)
	}
	return name
}

// LinkAccounts creates or relinks the accounts of a session
func (r *PostgresBankRepository) LinkAccounts(userID, connectionID uuid.UUID, aspspName string, links []BankAccountLink) (linked []BankLinkedAccount, err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	// the bank is the broker of its accounts
	var brokerID uuid.UUID
	if err = tx.Get(&brokerID, `INSERT INTO brokers (name) VALUES ($1)
		ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`, ledger.Truncate(aspspName, 100)); err != nil {
		return nil, err
	}

	for _, link := range links {
		iban := strings.ToUpper(strings.ReplaceAll(link.IBAN, " ", ""))
		var ibanArg *string
		if iban != "" {
			ibanArg = &iban
		}
		currency := models.NormalizeCurrency(link.Currency)
		if currency == "" {
			currency = models.DefaultCurrency
		}

		// relink: same uid, else same IBAN, among the accounts of the connection first, then of the user
		var id uuid.UUID
		err = tx.Get(&id, `SELECT id FROM accounts WHERE user_id = $1 AND type = 'bank'
			AND (external_ref = $2 OR ($3::varchar IS NOT NULL AND iban = $3))
			ORDER BY (bank_connection_id = $4) DESC NULLS LAST, created_at LIMIT 1`, userID, link.UID, ibanArg, connectionID)
		switch {
		case err == nil:
			if _, err = tx.Exec(`UPDATE accounts SET external_ref = $2, iban = COALESCE($3, iban), bank_connection_id = $4,
				archived = FALSE, updated_at = NOW() WHERE id = $1`, id, link.UID, ibanArg, connectionID); err != nil {
				return nil, err
			}
		case errors.Is(err, sql.ErrNoRows):
			err = nil
			created := false
			for attempt := 0; attempt < 10 && !created; attempt++ {
				id = uuid.New()
				_, err = tx.Exec(`SAVEPOINT link_account`)
				if err != nil {
					return nil, err
				}
				_, err = tx.Exec(`INSERT INTO accounts (id, user_id, broker_id, name, type, currency, external_ref, iban,
						bank_connection_id)
					VALUES ($1, $2, $3, $4, 'bank', $5, $6, $7, $8)`,
					id, userID, brokerID, accountName(aspspName, link, attempt), currency, link.UID, ibanArg, connectionID)
				if err != nil && isPgError(err, pgUniqueViolation) {
					if _, err = tx.Exec(`ROLLBACK TO SAVEPOINT link_account`); err != nil {
						return nil, err
					}
					continue
				}
				if err != nil {
					return nil, err
				}
				created = true
			}
			if !created {
				err = models.ErrAccountExists
				return nil, err
			}
		default:
			return nil, err
		}

		var account BankLinkedAccount
		if err = tx.Get(&account, linkedAccountSelect+` WHERE id = $1`, id); err != nil {
			return nil, err
		}
		linked = append(linked, account)
	}
	return linked, tx.Commit()
}

// ConnectionAccounts returns the accounts of a connection
func (r *PostgresBankRepository) ConnectionAccounts(connectionID uuid.UUID) ([]BankLinkedAccount, error) {
	list := []BankLinkedAccount{}
	err := r.conn.Select(&list, linkedAccountSelect+` WHERE bank_connection_id = $1 AND external_ref IS NOT NULL ORDER BY created_at`, connectionID)
	return list, err
}

// ImportBankData stores the transactions and the balance of an account in a single SQL transaction
func (r *PostgresBankRepository) ImportBankData(data BankImport) (imported, duplicates int, err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	assets := map[string]uuid.UUID{}
	cash := func(currency string) (uuid.UUID, error) {
		if id, ok := assets[currency]; ok {
			return id, nil
		}
		id, _, err := ledger.FindOrCreateAsset(tx, currency, nil, &currency, models.AssetCash)
		if err == nil {
			assets[currency] = id
		}
		return id, err
	}

	for _, t := range data.Transactions {
		var assetID uuid.UUID
		if assetID, err = cash(t.Currency); err != nil {
			return 0, 0, err
		}
		kind := bankclass.Classify(bankclass.Input{Credit: t.Credit, Code: t.BankTxCode, Description: t.BankTxDescription,
			MCC: t.MerchantCategoryCode, Counterparty: t.CounterpartyName, Remittance: t.Remittance})
		var notes *string
		if t.Notes != "" {
			n := t.Notes
			notes = &n
		}
		var inserted bool
		inserted, err = ledger.InsertTransaction(tx, ledger.Entry{
			UserID: data.Account.UserID, BrokerID: data.Account.BrokerID, AccountID: data.Account.ID, AssetID: assetID,
			Date: t.Date, Type: kind, Quantity: t.Amount, Price: t.Amount, PriceUnit: decimal.NewFromInt(1),
			Currency: t.Currency, Fee: decimal.Zero, FeeCurrency: t.Currency, Source: models.SourceAPI,
			ExternalID: t.ExternalID, Notes: notes, SyncRunID: data.SyncRunID,
			Bank: &ledger.BankDetails{CounterpartyName: t.CounterpartyName, CounterpartyIBAN: t.CounterpartyIBAN,
				BankTxCode: t.BankTxCode, BankTxDescription: t.BankTxDescription,
				MerchantCategoryCode: t.MerchantCategoryCode, Remittance: t.Remittance, Credit: t.Credit},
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

	if b := data.Balance; b != nil && b.Currency != "" {
		var assetID uuid.UUID
		if assetID, err = cash(b.Currency); err != nil {
			return 0, 0, err
		}
		asOf := b.AsOf
		if asOf.IsZero() {
			asOf = time.Now().UTC()
		}
		if _, err = tx.Exec(`INSERT INTO account_balances (account_id, asset_id, quantity, as_of, source)
			SELECT $1, $2, $3, $4, $5
			WHERE NOT EXISTS (SELECT 1 FROM (SELECT quantity FROM account_balances WHERE account_id = $1 AND asset_id = $2
				ORDER BY as_of DESC, created_at DESC LIMIT 1) last WHERE last.quantity = $3)`,
			data.Account.ID, assetID, b.Amount, asOf.UTC(), models.BankProviderEnableBanking); err != nil {
			return 0, 0, err
		}
	}
	return imported, duplicates, tx.Commit()
}

// StartSyncRun inserts a running sync run (attempt 1); the unique active run index skips it when one is active
func (r *PostgresBankRepository) StartSyncRun(accountID uuid.UUID, trigger models.SyncTrigger, at time.Time) (uuid.UUID, bool, error) {
	var id uuid.UUID
	err := r.conn.Get(&id, `INSERT INTO sync_runs (account_id, status, trigger, started_at, attempt, next_attempt_at, created_at)
		VALUES ($1, 'running', $2, $3, 1, $3, $3)
		ON CONFLICT (account_id) WHERE status IN ('queued', 'running') DO NOTHING
		RETURNING id`, accountID, string(trigger), at.UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	return id, err == nil, err
}

// FinishSyncRun stores the outcome of a running sync run
func (r *PostgresBankRepository) FinishSyncRun(runID uuid.UUID, at time.Time, result BankSyncRunResult) error {
	var detail *string
	if result.ErrorDetail != nil {
		d := ledger.Truncate(*result.ErrorDetail, 500)
		detail = &d
	}
	// the sync state of the account (last success / last error) follows the run, as for the provider runs
	return expectOne(r.conn.Exec(`WITH run AS (
			UPDATE sync_runs SET status = $2, finished_at = $3, imported = $4, duplicates = $5, error_code = $6, error_detail = $7
			WHERE id = $1 AND status = 'running' RETURNING account_id)
		INSERT INTO sync_state (account_id, last_success_at, last_error_code, updated_at)
		SELECT account_id, CASE WHEN $2 = 'success' THEN $3::timestamptz END, $6, NOW() FROM run
		ON CONFLICT (account_id) DO UPDATE
		SET last_success_at = COALESCE(EXCLUDED.last_success_at, sync_state.last_success_at),
		    last_error_code = EXCLUDED.last_error_code, updated_at = NOW()`,
		runID, string(result.Status), at.UTC(), result.Imported, result.Duplicates, result.ErrorCode, detail))
}

// UserContact returns the email of a user and the consent alert preference
func (r *PostgresBankRepository) UserContact(userID uuid.UUID) (string, bool, error) {
	var row struct {
		Email   string `db:"email"`
		Enabled bool   `db:"alert_consent_expiring"`
	}
	err := r.conn.Get(&row, `SELECT email, alert_consent_expiring FROM users WHERE id = $1`, userID)
	return row.Email, row.Enabled, err
}

// TryAdvisoryLock takes a session level advisory lock on a dedicated connection
func (r *PostgresBankRepository) TryAdvisoryLock(ctx context.Context, key int64) (func(), bool, error) {
	conn, err := r.conn.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	var ok bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock($1)`, key).Scan(&ok); err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	if !ok {
		_ = conn.Close()
		return nil, false, nil
	}
	return func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
		_ = conn.Close()
	}, true, nil
}
