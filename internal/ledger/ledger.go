// Package ledger holds the SQL insertion path shared by the file imports (transaction service) and the
// automatic synchronization (sync service): asset resolution / creation and transaction insertion with
// deduplication on (account_id, external_id).
//
// Every write to the transactions table (this path, the manual transactions, the deletions) marks the accounts
// concerned in portfolio_dirty through database triggers (migration 20261211100000_portfolio), so that the
// portfolio service recomputes their snapshots from the earliest day changed.
package ledger

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/shopspring/decimal"
)

// AssetMaxNameLength is the maximum length of an asset name
const AssetMaxNameLength = 255

// ResolveAsset finds an existing asset: by ISIN when given, otherwise (or as a fallback) by symbol
// among assets without ISIN, then by symbol alone when no ISIN was given.
func ResolveAsset(q sqlx.Queryer, symbol string, isin *string) (uuid.UUID, bool, error) {
	var id uuid.UUID
	type query struct{ query, arg string }
	queries := make([]query, 0, 3)
	if isin != nil && *isin != "" {
		queries = append(queries, query{`SELECT id FROM assets WHERE isin = $1`, *isin})
	}
	queries = append(queries, query{`SELECT id FROM assets WHERE symbol = $1 AND isin IS NULL`, symbol})
	if isin == nil || *isin == "" {
		queries = append(queries, query{`SELECT id FROM assets WHERE symbol = $1 ORDER BY created_at, id LIMIT 1`, symbol})
	}
	for _, q2 := range queries {
		err := sqlx.Get(q, &id, q2.query, q2.arg)
		if err == nil {
			return id, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return uuid.Nil, false, err
		}
	}
	return uuid.Nil, false, nil
}

// FindOrCreateAsset resolves an asset, creating it (with assetType) when missing.
// It returns whether the asset was created.
func FindOrCreateAsset(tx *sqlx.Tx, symbol string, isin, name *string, assetType models.AssetType) (uuid.UUID, bool, error) {
	id, found, err := ResolveAsset(tx, symbol, isin)
	if err != nil || found {
		return id, false, err
	}
	assetName := symbol
	if name != nil && strings.TrimSpace(*name) != "" {
		assetName = strings.TrimSpace(*name)
	}
	var validISIN *string
	if isin != nil && len(*isin) == 12 {
		validISIN = isin
	}
	var country *string
	if validISIN != nil {
		country = models.CountryFromISIN(assetType, validISIN)
	}
	err = tx.Get(&id, `INSERT INTO assets (symbol, name, type, isin, country) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING RETURNING id`, symbol, Truncate(assetName, AssetMaxNameLength), assetType, validISIN, country)
	if errors.Is(err, sql.ErrNoRows) {
		// created concurrently: resolve again
		id, found, err = ResolveAsset(tx, symbol, validISIN)
		if err == nil && !found {
			err = models.ErrAssetInvalid
		}
		return id, false, err
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	return id, true, nil
}

// Entry is a transaction to insert
type Entry struct {
	UserID      uuid.UUID
	BrokerID    uuid.UUID
	AccountID   uuid.UUID
	AssetID     uuid.UUID
	Date        time.Time
	Type        models.TransactionType
	Quantity    decimal.Decimal
	Price       decimal.Decimal
	PriceUnit   decimal.Decimal
	Currency    string
	Fee         decimal.Decimal
	FeeCurrency string
	Source      models.TransactionSource
	ExternalID  string
	Notes       *string
	ImportID    *uuid.UUID
	// SyncRunID is the synchronization run inserting the transaction (nil for the imports)
	SyncRunID *uuid.UUID
	// Bank holds the details of a bank transaction (nil otherwise)
	Bank *BankDetails
}

// BankDetails are the details of a bank transaction kept apart from the notes (empty values are stored as NULL)
type BankDetails struct {
	CounterpartyName     string
	CounterpartyIBAN     string
	BankTxCode           string
	BankTxDescription    string
	MerchantCategoryCode string
	Remittance           string
	Credit               bool
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// InsertTransaction inserts a transaction, ignoring it when its external id already exists in the account.
// It returns whether the transaction was inserted (false: duplicate).
func InsertTransaction(tx *sqlx.Tx, e Entry) (bool, error) {
	var b struct{ counterpartyName, counterpartyIBAN, code, description, mcc, remittance, creditDebit *string }
	if d := e.Bank; d != nil {
		b.counterpartyName, b.counterpartyIBAN = nullable(d.CounterpartyName), nullable(d.CounterpartyIBAN)
		b.code, b.description, b.mcc = nullable(d.BankTxCode), nullable(d.BankTxDescription), nullable(d.MerchantCategoryCode)
		b.remittance = nullable(d.Remittance)
		b.creditDebit = nullable("DBIT")
		if d.Credit {
			b.creditDebit = nullable("CRDT")
		}
	}
	inserted, err := tx.Exec(`INSERT INTO transactions (id, user_id, broker_id, account_id, asset_id, date,
			transaction_type, quantity, price, price_unit, currency, fee, fee_currency, source, external_id, notes, import_id,
			sync_run_id, counterparty_name, counterparty_iban, bank_tx_code, bank_tx_description, merchant_category_code,
			remittance_info, credit_debit)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23,
			$24, $25)
		ON CONFLICT (account_id, external_id) WHERE external_id IS NOT NULL DO NOTHING`,
		uuid.New(), e.UserID, e.BrokerID, e.AccountID, e.AssetID, e.Date.UTC(), e.Type, e.Quantity, e.Price,
		e.PriceUnit, e.Currency, e.Fee, e.FeeCurrency, e.Source, e.ExternalID, e.Notes, e.ImportID, e.SyncRunID,
		b.counterpartyName, b.counterpartyIBAN, b.code, b.description, b.mcc, b.remittance, b.creditDebit)
	if err != nil {
		return false, err
	}
	affected, err := inserted.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// Truncate cuts s to max runes
func Truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
