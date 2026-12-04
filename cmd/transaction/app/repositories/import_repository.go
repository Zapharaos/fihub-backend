package repositories

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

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

// resolveAsset finds an existing asset: by ISIN when given, otherwise (or as a fallback) by symbol
// among assets without ISIN, then by symbol alone when no ISIN was given.
func resolveAsset(q sqlx.Queryer, symbol string, isin *string) (uuid.UUID, bool, error) {
	var id uuid.UUID
	queries := make([]struct {
		query string
		arg   string
	}, 0, 3)
	if isin != nil && *isin != "" {
		queries = append(queries, struct{ query, arg string }{`SELECT id FROM assets WHERE isin = $1`, *isin})
	}
	queries = append(queries, struct{ query, arg string }{`SELECT id FROM assets WHERE symbol = $1 AND isin IS NULL`, symbol})
	if isin == nil || *isin == "" {
		queries = append(queries, struct{ query, arg string }{`SELECT id FROM assets WHERE symbol = $1 ORDER BY created_at, id LIMIT 1`, symbol})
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

// ResolveAsset finds an existing asset (see resolveAsset)
func (r *PostgresImportRepository) ResolveAsset(symbol string, isin *string) (uuid.UUID, bool, error) {
	return resolveAsset(r.conn, symbol, isin)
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
			assetID, created, err = findOrCreateAsset(tx, t, assetType)
			if err != nil {
				return result, err
			}
			if created {
				result.AssetsCreated++
			}
			assets[key] = assetID
		}

		var inserted sql.Result
		inserted, err = tx.Exec(`INSERT INTO transactions (id, user_id, broker_id, account_id, asset_id, date,
				transaction_type, quantity, price, price_unit, currency, fee, fee_currency, source, external_id, notes, import_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			ON CONFLICT (account_id, external_id) WHERE external_id IS NOT NULL DO NOTHING`,
			uuid.New(), userID, p.BrokerID, p.AccountID, assetID, t.Date.UTC(), t.Type, t.Quantity, t.Price,
			t.PriceUnit, t.Currency, t.Fee, t.FeeCurrency, models.SourceCSV, row.ExternalID, t.Notes, importID)
		if err != nil {
			return result, err
		}
		var affected int64
		if affected, err = inserted.RowsAffected(); err != nil {
			return result, err
		}
		if affected == 0 {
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

// findOrCreateAsset resolves the asset of an imported transaction, creating it when missing
func findOrCreateAsset(tx *sqlx.Tx, t *models.ImportTransaction, assetType models.AssetType) (uuid.UUID, bool, error) {
	id, found, err := resolveAsset(tx, t.AssetSymbol, t.AssetISIN)
	if err != nil || found {
		return id, false, err
	}
	name := t.AssetSymbol
	if t.AssetName != nil && strings.TrimSpace(*t.AssetName) != "" {
		name = strings.TrimSpace(*t.AssetName)
	}
	var isin *string
	if t.AssetISIN != nil && len(*t.AssetISIN) == 12 {
		isin = t.AssetISIN
	}
	err = tx.Get(&id, `INSERT INTO assets (symbol, name, type, isin) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING RETURNING id`, t.AssetSymbol, truncate(name, 255), assetType, isin)
	if errors.Is(err, sql.ErrNoRows) {
		// created concurrently: resolve again
		id, found, err = resolveAsset(tx, t.AssetSymbol, isin)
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

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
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
