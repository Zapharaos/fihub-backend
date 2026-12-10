package repositories

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const assetSelect = `SELECT id, symbol, name, type, isin, quote_currency, exchange, price_source, price_source_id,
       last_price_date, logo_url, created_at, updated_at FROM assets`

// Postgres is the postgres implementation of Repository
type Postgres struct {
	conn *sqlx.DB
}

// NewPostgres returns a new postgres repository
func NewPostgres(conn *sqlx.DB) Repository {
	return &Postgres{conn: conn}
}

// GetAsset implements Repository
func (r *Postgres) GetAsset(ctx context.Context, assetID uuid.UUID) (models.Asset, bool, error) {
	var asset models.Asset
	err := r.conn.GetContext(ctx, &asset, assetSelect+` WHERE id = $1`, assetID)
	if errors.Is(err, sql.ErrNoRows) {
		return models.Asset{}, false, nil
	}
	if err != nil {
		return models.Asset{}, false, err
	}
	return asset, true, nil
}

// likePattern escapes the LIKE wildcards of a search and surrounds it with %
func likePattern(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s) + "%"
}

// SearchAssets implements Repository (exact symbol and isin matches first)
func (r *Postgres) SearchAssets(ctx context.Context, query string, limit int) ([]models.Asset, error) {
	assets := []models.Asset{}
	query = strings.TrimSpace(query)
	err := r.conn.SelectContext(ctx, &assets, assetSelect+`
		WHERE symbol ILIKE $1 OR name ILIKE $1 OR isin ILIKE $1
		ORDER BY (UPPER(symbol) = UPPER($2) OR isin = UPPER($2)) DESC, symbol ASC, name ASC LIMIT $3`,
		likePattern(query), query, limit)
	if err != nil {
		return nil, err
	}
	return assets, nil
}

// HeldAssets implements Repository
func (r *Postgres) HeldAssets(ctx context.Context) ([]HeldAsset, error) {
	assets := []HeldAsset{}
	err := r.conn.SelectContext(ctx, &assets, `SELECT a.id, a.price_source, a.price_source_id, a.quote_currency,
			MIN(t.date) AS first_date
		FROM assets a JOIN transactions t ON t.asset_id = a.id
		WHERE a.price_source IN ('yahoo', 'coingecko') AND a.price_source_id IS NOT NULL
		GROUP BY a.id, a.price_source, a.price_source_id, a.quote_currency
		UNION ALL
		-- benchmark indices (portfolio analysis) without transactions: 5 years of history
		SELECT a.id, a.price_source, a.price_source_id, a.quote_currency,
			(CURRENT_DATE - INTERVAL '5 years')::timestamptz AS first_date
		FROM assets a
		WHERE a.is_benchmark AND a.price_source IN ('yahoo', 'coingecko') AND a.price_source_id IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.asset_id = a.id)
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return assets, nil
}

// FirstTransactionDate implements Repository
func (r *Postgres) FirstTransactionDate(ctx context.Context, assetID uuid.UUID) (*time.Time, error) {
	var first sql.NullTime
	if err := r.conn.GetContext(ctx, &first, `SELECT MIN(date) FROM transactions WHERE asset_id = $1`, assetID); err != nil {
		return nil, err
	}
	if !first.Valid {
		return nil, nil
	}
	return &first.Time, nil
}

// HoldsAsset implements Repository
func (r *Postgres) HoldsAsset(ctx context.Context, userID, assetID uuid.UUID) (bool, error) {
	var holds bool
	err := r.conn.GetContext(ctx, &holds, `SELECT EXISTS(SELECT 1 FROM transactions WHERE user_id = $1 AND asset_id = $2)`,
		userID, assetID)
	return holds, err
}

// CurrencyPairs implements Repository: the currencies of the transactions and the quote currencies of the assets
// of every user, paired with the analysis currency of the user, from the first transaction in that currency
func (r *Postgres) CurrencyPairs(ctx context.Context) ([]CurrencyPair, error) {
	pairs := []CurrencyPair{}
	err := r.conn.SelectContext(ctx, &pairs, `SELECT c.currency AS from_currency, u.analysis_currency AS to_currency,
			MIN(c.first_date) AS first_date
		FROM (SELECT t.user_id, t.currency, MIN(t.date) AS first_date FROM transactions t GROUP BY t.user_id, t.currency
		      UNION ALL
		      SELECT t.user_id, a.quote_currency AS currency, MIN(t.date) AS first_date
		      FROM transactions t JOIN assets a ON a.id = t.asset_id
		      WHERE a.quote_currency IS NOT NULL
		      GROUP BY t.user_id, a.quote_currency) AS c
		JOIN users u ON u.id = c.user_id
		WHERE c.currency <> u.analysis_currency
		GROUP BY c.currency, u.analysis_currency
		ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	return pairs, nil
}

// AssetsWithoutLogo implements Repository
func (r *Postgres) AssetsWithoutLogo(ctx context.Context, source models.PriceSource, limit int) ([]models.Asset, error) {
	assets := []models.Asset{}
	err := r.conn.SelectContext(ctx, &assets, assetSelect+`
		WHERE price_source = $1 AND price_source_id IS NOT NULL AND logo_url IS NULL ORDER BY id LIMIT $2`, source, limit)
	if err != nil {
		return nil, err
	}
	return assets, nil
}

// SetLogo implements Repository
func (r *Postgres) SetLogo(ctx context.Context, assetID uuid.UUID, logoURL string) error {
	_, err := r.conn.ExecContext(ctx, `UPDATE assets SET logo_url = $2, updated_at = NOW() WHERE id = $1 AND logo_url IS NULL`,
		assetID, logoURL)
	return err
}

// ClaimPending implements Repository
func (r *Postgres) ClaimPending(ctx context.Context, limit int, lease time.Duration) ([]PendingAsset, error) {
	pending := []PendingAsset{}
	err := r.conn.SelectContext(ctx, &pending, `UPDATE pricing_pending SET claimed_at = NOW()
		WHERE asset_id IN (SELECT asset_id FROM pricing_pending
		                   WHERE claimed_at IS NULL OR claimed_at < NOW() - make_interval(secs => $2)
		                   ORDER BY updated_at LIMIT $1 FOR UPDATE SKIP LOCKED)
		RETURNING asset_id, version`, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	return pending, nil
}

// DonePending implements Repository (a mark bumped meanwhile is released for the next poll)
func (r *Postgres) DonePending(ctx context.Context, pending PendingAsset) error {
	res, err := r.conn.ExecContext(ctx, `DELETE FROM pricing_pending WHERE asset_id = $1 AND version = $2`,
		pending.AssetID, pending.Version)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = r.conn.ExecContext(ctx, `UPDATE pricing_pending SET claimed_at = NULL WHERE asset_id = $1`, pending.AssetID)
	}
	return err
}

// LastRun implements Repository
func (r *Postgres) LastRun(ctx context.Context, name string) (*time.Time, error) {
	var at time.Time
	err := r.conn.GetContext(ctx, &at, `SELECT last_run_at FROM pricing_runs WHERE name = $1`, name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &at, nil
}

// SetLastRun implements Repository
func (r *Postgres) SetLastRun(ctx context.Context, name string, at time.Time) error {
	_, err := r.conn.ExecContext(ctx, `INSERT INTO pricing_runs (name, last_run_at) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET last_run_at = GREATEST(pricing_runs.last_run_at, EXCLUDED.last_run_at)`, name, at)
	return err
}
