package repositories

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/ledger"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// PostgresImportRepository is a postgres implementation of ImportRepository
type PostgresImportRepository struct {
	conn *sqlx.DB
}

// NewPostgresImportRepository returns a new instance of PostgresImportRepository
func NewPostgresImportRepository(dbClient *sqlx.DB) ImportRepository {
	return &PostgresImportRepository{conn: dbClient}
}

// assetKey identifies an asset to resolve
type assetKey struct {
	symbol string
	isin   string
}

// ResolveAsset finds an existing asset (see ledger.ResolveAsset)
func (r *PostgresImportRepository) ResolveAsset(symbol string, isin *string) (uuid.UUID, bool, error) {
	return ledger.ResolveAsset(r.conn, symbol, isin)
}

// ExistingExternalIDs returns the external ids already imported in an account
func (r *PostgresImportRepository) ExistingExternalIDs(accountID uuid.UUID, externalIDs []string) (map[string]bool, error) {
	result := map[string]bool{}
	if len(externalIDs) == 0 {
		return result, nil
	}
	var found []string
	err := r.conn.Select(&found, `SELECT external_id FROM transactions
		WHERE account_id = $1 AND external_id = ANY($2::text[])`, accountID, pq.Array(externalIDs))
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		result[id] = true
	}
	return result, nil
}

// SavePreview stores a preview (valid until expiresAt) and purges the expired previews
func (r *PostgresImportRepository) SavePreview(userID uuid.UUID, preview models.ImportPreview) error {
	rows, err := json.Marshal(preview.Rows)
	if err != nil {
		return err
	}
	if _, err := r.conn.Exec(`DELETE FROM imports WHERE committed_at IS NULL AND expires_at < NOW()`); err != nil {
		return err
	}
	_, err = r.conn.Exec(`INSERT INTO imports (id, user_id, account_id, filename, preset, format, preview, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		preview.ID, userID, preview.AccountID, preview.Filename, preview.Preset, preview.Format, rows, preview.ExpiresAt.UTC())
	return err
}

type pendingImport struct {
	AccountID   uuid.UUID    `db:"account_id"`
	Preview     []byte       `db:"preview"`
	ExpiresAt   time.Time    `db:"expires_at"`
	CommittedAt sql.NullTime `db:"committed_at"`
	BrokerID    uuid.UUID    `db:"broker_id"`
	Preset      string       `db:"preset"`
}

// Commit inserts the new rows of a preview in a single SQL transaction: missing assets are created
// (type given by assetTypeOf for the import preset), transactions are inserted with source "csv", their external id and the import id.
// Rows whose line is in skip are skipped. A second commit fails with models.ErrImportAlreadyCommitted.
func (r *PostgresImportRepository) Commit(userID, importID uuid.UUID, skip map[int]bool, assetTypeOf func(preset string) models.AssetType) (result models.ImportResult, err error) {
	result.ID = importID

	tx, err := r.conn.Beginx()
	if err != nil {
		return result, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	// Lock the import (scoped by user) to serialize concurrent commits
	var p pendingImport
	err = tx.Get(&p, `SELECT i.account_id, i.preview, i.expires_at, i.committed_at, ac.broker_id, i.preset
		FROM imports i JOIN accounts ac ON ac.id = i.account_id AND ac.user_id = i.user_id
		WHERE i.id = $1 AND i.user_id = $2 FOR UPDATE OF i`, importID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		err = models.ErrImportNotFound
		return result, err
	}
	if err != nil {
		return result, err
	}
	if p.CommittedAt.Valid {
		err = models.ErrImportAlreadyCommitted
		return result, err
	}
	if time.Now().After(p.ExpiresAt) || p.Preview == nil {
		err = models.ErrImportNotFound
		return result, err
	}

	var rows []models.ImportRow
	if err = json.Unmarshal(p.Preview, &rows); err != nil {
		return result, err
	}
	assetType := assetTypeOf(p.Preset)

	assets := map[assetKey]uuid.UUID{}
	for _, row := range rows {
		switch {
		case row.Status == models.ImportRowError || row.Transaction == nil:
			result.Errors++
			continue
		case row.Status == models.ImportRowDuplicate:
			result.Duplicates++
			continue
		case skip[row.Line]:
			result.Skipped++
			continue
		}
		t := row.Transaction

		key := assetKey{symbol: t.AssetSymbol}
		if t.AssetISIN != nil {
			key.isin = *t.AssetISIN
		}
		assetID, known := assets[key]
		if !known {
			var created bool
			assetID, created, err = ledger.FindOrCreateAsset(tx, t.AssetSymbol, t.AssetISIN, t.AssetName, assetType)
			if err != nil {
				return result, err
			}
			if created {
				result.AssetsCreated++
			}
			assets[key] = assetID
		}

		var inserted bool
		inserted, err = ledger.InsertTransaction(tx, ledger.Entry{
			UserID: userID, BrokerID: p.BrokerID, AccountID: p.AccountID, AssetID: assetID, Date: t.Date, Type: t.Type,
			Quantity: t.Quantity, Price: t.Price, PriceUnit: t.PriceUnit, Currency: t.Currency, Fee: t.Fee,
			FeeCurrency: t.FeeCurrency, Source: models.SourceCSV, ExternalID: row.ExternalID, Notes: t.Notes, ImportID: &importID,
		})
		if err != nil {
			return result, err
		}
		if !inserted {
			// imported meanwhile (another import of the same rows)
			result.Duplicates++
			continue
		}
		result.Imported++
	}

	_, err = tx.Exec(`UPDATE imports
		SET committed_at = NOW(), preview = NULL, imported = $2, skipped = $3, duplicates = $4, errors = $5, assets_created = $6
		WHERE id = $1`, importID, result.Imported, result.Skipped, result.Duplicates, result.Errors, result.AssetsCreated)
	if err != nil {
		return result, err
	}
	err = tx.Commit()
	return result, err
}

// List returns a page of the committed imports of a user
func (r *PostgresImportRepository) List(userID uuid.UUID, page, pageSize int) ([]models.ImportRecord, int64, error) {
	var total int64
	if err := r.conn.Get(&total, `SELECT COUNT(*) FROM imports WHERE user_id = $1 AND committed_at IS NOT NULL`, userID); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []models.ImportRecord{}, 0, nil
	}
	rows, err := r.conn.Queryx(`SELECT i.id, i.account_id, ac.name AS account_name, i.filename, i.preset, i.imported,
			i.skipped, i.duplicates, i.errors, i.created_at
		FROM imports i JOIN accounts ac ON ac.id = i.account_id
		WHERE i.user_id = $1 AND i.committed_at IS NOT NULL
		ORDER BY i.created_at DESC, i.id DESC LIMIT $2 OFFSET $3`, userID, pageSize, models.Offset(page, pageSize))
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	records, err := utils.ScanAllStruct[models.ImportRecord](rows)
	if err != nil {
		return nil, 0, err
	}
	return records, total, nil
}

// Delete cancels an import of a user: its transactions and the import record are deleted.
// It returns the number of deleted transactions.
func (r *PostgresImportRepository) Delete(userID, importID uuid.UUID) (deleted int64, err error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var lockedID uuid.UUID
	err = tx.Get(&lockedID, `SELECT id FROM imports WHERE id = $1 AND user_id = $2 FOR UPDATE`, importID, userID)
	if errors.Is(err, sql.ErrNoRows) {
		err = models.ErrImportNotFound
		return 0, err
	}
	if err != nil {
		return 0, err
	}

	result, err := tx.Exec(`DELETE FROM transactions WHERE import_id = $1 AND user_id = $2`, importID, userID)
	if err != nil {
		return 0, err
	}
	if deleted, err = result.RowsAffected(); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`DELETE FROM imports WHERE id = $1 AND user_id = $2`, importID, userID); err != nil {
		return 0, err
	}
	err = tx.Commit()
	return deleted, err
}
