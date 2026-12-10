package repositories

import (
	"strings"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const assetSelect = `SELECT id, symbol, name, type, isin, quote_currency, exchange, price_source, price_source_id,
       last_price_date, logo_url, country, created_at, updated_at FROM assets`

// logoValue returns the logo to store (nil: none)
func logoValue(logo *string) *string {
	if logo == nil || *logo == "" {
		return nil
	}
	return logo
}

// PostgresAssetRepository is a postgres implementation of AssetRepository
type PostgresAssetRepository struct {
	conn *sqlx.DB
}

// NewPostgresAssetRepository returns a new instance of PostgresAssetRepository
func NewPostgresAssetRepository(dbClient *sqlx.DB) AssetRepository {
	return &PostgresAssetRepository{conn: dbClient}
}

// Create creates an Asset (asset-exists on symbol/isin conflict)
func (r PostgresAssetRepository) Create(input models.AssetInput) (uuid.UUID, error) {
	var id uuid.UUID
	err := r.conn.QueryRowx(`INSERT INTO assets (id, symbol, name, type, isin, quote_currency, exchange, price_source,
			price_source_id, logo_url, country) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
		uuid.New(), input.Symbol, input.Name, input.Type, input.ISIN, input.QuoteCurrency, input.Exchange,
		priceSource(input.PriceSource), input.PriceSourceID, logoValue(input.LogoURL), logoValue(input.Country)).Scan(&id)
	if err != nil {
		if isPgError(err, pgUniqueViolation) {
			return uuid.Nil, models.ErrAssetExists
		}
		return uuid.Nil, err
	}
	return id, nil
}

// Get retrieves an Asset by its id
func (r PostgresAssetRepository) Get(assetID uuid.UUID) (models.Asset, bool, error) {
	rows, err := r.conn.Queryx(assetSelect+` WHERE id = $1`, assetID)
	if err != nil {
		return models.Asset{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.Asset](rows)
}

// Update updates an Asset (asset-exists on symbol/isin conflict). A nil logo keeps the current one, an empty
// logo clears it.
func (r PostgresAssetRepository) Update(assetID uuid.UUID, input models.AssetInput) error {
	result, err := r.conn.Exec(`UPDATE assets SET symbol = $2, name = $3, type = $4, isin = $5, quote_currency = $6,
		exchange = $7, price_source = $8, price_source_id = $9,
		logo_url = CASE WHEN $10::boolean THEN $11 ELSE logo_url END,
		country = CASE WHEN $12::boolean THEN $13 ELSE country END, updated_at = NOW() WHERE id = $1`,
		assetID, input.Symbol, input.Name, input.Type, input.ISIN, input.QuoteCurrency, input.Exchange,
		priceSource(input.PriceSource), input.PriceSourceID, input.LogoURL != nil, logoValue(input.LogoURL),
		input.Country != nil, logoValue(input.Country))
	if err != nil {
		if isPgError(err, pgUniqueViolation) {
			return models.ErrAssetExists
		}
		return err
	}
	return utils.CheckRowAffected(result, 1)
}

// SetPriceMapping sets the price mapping of an asset which has none yet (returns false when the asset
// is unknown or already mapped)
func (r PostgresAssetRepository) SetPriceMapping(assetID uuid.UUID, input models.AssetInput) (bool, error) {
	result, err := r.conn.Exec(`UPDATE assets SET quote_currency = $2, exchange = COALESCE($3, exchange), price_source = $4,
		price_source_id = $5, updated_at = NOW() WHERE id = $1 AND price_source = 'none'`,
		assetID, input.QuoteCurrency, input.Exchange, priceSource(input.PriceSource), input.PriceSourceID)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// priceSource defaults an empty price source to none
func priceSource(source models.PriceSource) models.PriceSource {
	if source == "" {
		return models.PriceSourceNone
	}
	return source
}

// Delete deletes an Asset (asset-in-use when referenced by transactions)
func (r PostgresAssetRepository) Delete(assetID uuid.UUID) error {
	result, err := r.conn.Exec(`DELETE FROM assets WHERE id = $1`, assetID)
	if err != nil {
		if isPgError(err, pgForeignKeyViolation) {
			return models.ErrAssetInUse
		}
		return err
	}
	return utils.CheckRowAffected(result, 1)
}

// List retrieves a page of assets matching the filter (case-insensitive search on symbol, name and isin)
func (r PostgresAssetRepository) List(filter models.AssetFilter) ([]models.Asset, int64, error) {
	args := &queryArgs{}
	var conditions []string
	if search := strings.TrimSpace(filter.Search); search != "" {
		p := args.add(likePattern(search))
		conditions = append(conditions, "(symbol ILIKE "+p+" OR name ILIKE "+p+" OR isin ILIKE "+p+")")
	}
	if filter.Type != "" {
		conditions = append(conditions, "type = "+args.add(filter.Type))
	}
	where := ""
	if len(conditions) > 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}

	var total int64
	if err := r.conn.Get(&total, `SELECT COUNT(*) FROM assets`+where, args.values...); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []models.Asset{}, 0, nil
	}

	query := assetSelect + where + " ORDER BY symbol ASC, name ASC, id ASC" +
		" LIMIT " + args.add(filter.PageSize) + " OFFSET " + args.add(models.Offset(filter.Page, filter.PageSize))
	rows, err := r.conn.Queryx(query, args.values...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	assets, err := utils.ScanAllStruct[models.Asset](rows)
	if err != nil {
		return nil, 0, err
	}
	return assets, total, nil
}

// FindDuplicate retrieves the asset conflicting with the input (same symbol and isin, or same isin)
func (r PostgresAssetRepository) FindDuplicate(input models.AssetInput) (models.Asset, bool, error) {
	rows, err := r.conn.Queryx(assetSelect+` WHERE (symbol = $1 AND COALESCE(isin, '') = COALESCE($2::text, ''))
		OR ($2::text IS NOT NULL AND isin = $2::text) ORDER BY created_at LIMIT 1`, input.Symbol, input.ISIN)
	if err != nil {
		return models.Asset{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.Asset](rows)
}

// SetAlias sets the custom name of an asset for a user (an empty alias removes it). It returns false when the
// asset is unknown.
func (r PostgresAssetRepository) SetAlias(userID, assetID uuid.UUID, alias string) (bool, error) {
	if alias == "" {
		_, err := r.conn.Exec(`DELETE FROM asset_aliases WHERE user_id = $1 AND asset_id = $2`, userID, assetID)
		return err == nil, err
	}
	result, err := r.conn.Exec(`INSERT INTO asset_aliases (user_id, asset_id, alias)
		SELECT $1, id, $3 FROM assets WHERE id = $2
		ON CONFLICT (user_id, asset_id) DO UPDATE SET alias = EXCLUDED.alias, updated_at = NOW()`, userID, assetID, alias)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// ListAliases returns the assets a user gave a custom name to, with their alias, ordered by alias
func (r PostgresAssetRepository) ListAliases(userID uuid.UUID) ([]models.Asset, error) {
	rows, err := r.conn.Queryx(`SELECT a.id, a.symbol, a.name, a.type, a.isin, a.quote_currency, a.exchange,
       a.price_source, a.price_source_id, a.last_price_date, a.logo_url, a.country, a.created_at, a.updated_at,
       al.alias FROM asset_aliases al JOIN assets a ON a.id = al.asset_id WHERE al.user_id = $1
       ORDER BY al.alias ASC, a.id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	return utils.ScanAllStruct[models.Asset](rows)
}
