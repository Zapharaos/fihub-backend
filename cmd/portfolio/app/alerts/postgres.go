package alerts

import (
	"context"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Postgres is the postgres implementation of Repository
type Postgres struct {
	conn *sqlx.DB
}

// NewPostgres returns a new postgres repository
func NewPostgres(conn *sqlx.DB) Repository {
	return &Postgres{conn: conn}
}

func dayString(t time.Time) string {
	return t.Format(portfolio.DateLayout)
}

// Preferences implements Repository
func (r *Postgres) Preferences(ctx context.Context, userIDs []uuid.UUID) ([]Preferences, error) {
	ids := make([]string, len(userIDs))
	for i, id := range userIDs {
		ids[i] = id.String()
	}
	var prefs []Preferences
	err := r.conn.SelectContext(ctx, &prefs, `SELECT id, alert_move_threshold, alert_strong_move, alert_sync_broken,
		alert_missing_price, alert_consent_expiring FROM users WHERE id = ANY($1::uuid[])`, pq.Array(ids))
	return prefs, err
}

// PortfolioDays implements Repository
func (r *Postgres) PortfolioDays(ctx context.Context, userID uuid.UUID, from time.Time) ([]PortfolioDay, error) {
	var days []PortfolioDay
	err := r.conn.SelectContext(ctx, &days, `SELECT snapshot_date, SUM(market_value + cash) AS value,
		SUM(net_external_flow) AS flow, MAX(base_currency) AS currency
		FROM account_snapshots WHERE user_id = $1 AND snapshot_date >= $2
		GROUP BY snapshot_date ORDER BY snapshot_date`, userID, dayString(from))
	return days, err
}

// PriceMoves implements Repository (one row per asset and day: the price is the same in every account)
func (r *Postgres) PriceMoves(ctx context.Context, userID uuid.UUID, from time.Time) ([]PriceMove, error) {
	var moves []PriceMove
	err := r.conn.SelectContext(ctx, &moves, `SELECT DISTINCT ON (p.asset_id, p.snapshot_date)
			p.snapshot_date, p.asset_id, a.symbol, a.name, p.price, prev.price AS prev_price, p.price_currency
		FROM position_snapshots p
		JOIN position_snapshots prev ON prev.account_id = p.account_id AND prev.asset_id = p.asset_id
			AND prev.snapshot_date = p.snapshot_date - 1
		JOIN assets a ON a.id = p.asset_id
		WHERE p.user_id = $1 AND p.snapshot_date >= $2 AND p.priced AND prev.priced
			AND p.quantity > 0 AND prev.quantity > 0 AND prev.price > 0 AND p.price_currency = prev.price_currency
		ORDER BY p.asset_id, p.snapshot_date`, userID, dayString(from))
	return moves, err
}

// BrokenSyncs implements Repository: the failed runs counted are the ones finished after the last success
func (r *Postgres) BrokenSyncs(ctx context.Context, failures int, before time.Time) ([]BrokenSync, error) {
	var list []BrokenSync
	err := r.conn.SelectContext(ctx, &list, `SELECT b.user_id, b.account_id, b.account_name, b.last_success_at, b.last_error_code, b.failures
		FROM (
			SELECT a.user_id, a.id AS account_id, a.name AS account_name, s.last_success_at, s.last_error_code,
				(SELECT COUNT(*) FROM sync_runs f WHERE f.account_id = a.id AND f.status = 'error'
					AND f.finished_at > COALESCE((SELECT MAX(o.finished_at) FROM sync_runs o
						WHERE o.account_id = a.id AND o.status = 'success'), '-infinity'::timestamptz)) AS failures,
				COALESCE(s.last_success_at, a.created_at) AS since
			FROM accounts a LEFT JOIN sync_state s ON s.account_id = a.id
			WHERE a.auto_sync AND a.sync_provider IS NOT NULL AND NOT a.archived) b
		WHERE b.failures >= $1 OR b.since < $2
		ORDER BY b.user_id, b.account_id`, failures, before)
	if err != nil {
		return nil, err
	}
	return list, nil
}

// MissingPrices implements Repository: the held assets are the positions of the last snapshot day of each user
func (r *Postgres) MissingPrices(ctx context.Context, before time.Time) ([]MissingPrice, error) {
	var list []MissingPrice
	err := r.conn.SelectContext(ctx, &list, `WITH last AS (
			SELECT user_id, MAX(snapshot_date) AS d FROM account_snapshots GROUP BY user_id
		), held AS (
			SELECT DISTINCT p.user_id, p.asset_id FROM position_snapshots p
			JOIN last l ON l.user_id = p.user_id AND p.snapshot_date = l.d
			WHERE p.quantity > 0
		)
		SELECT h.user_id, h.asset_id, a.symbol, a.name, a.price_source, c.last_close
		FROM held h
		JOIN assets a ON a.id = h.asset_id
		LEFT JOIN LATERAL (SELECT MAX(ap.price_date) AS last_close FROM asset_prices ap WHERE ap.asset_id = h.asset_id) c ON TRUE
		WHERE a.price_source IN ('yahoo', 'coingecko') AND (c.last_close IS NULL OR c.last_close < $1)
		ORDER BY h.user_id, h.asset_id`, dayString(before))
	return list, err
}

// MarkSent implements Repository
func (r *Postgres) MarkSent(ctx context.Context, userID uuid.UUID, kind Kind, target string, d time.Time) (bool, error) {
	result, err := r.conn.ExecContext(ctx, `INSERT INTO alerts_sent (user_id, kind, target, alert_date)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, userID, string(kind), target, dayString(d))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// RecapUsers implements RecapRepository
func (r *Postgres) RecapUsers(ctx context.Context) ([]RecapPreferences, error) {
	var list []RecapPreferences
	err := r.conn.SelectContext(ctx, &list, `SELECT id, recap_daily, recap_weekly, recap_monthly, recap_yearly FROM users
		WHERE recap_daily OR recap_weekly OR recap_monthly OR recap_yearly`)
	return list, err
}

// AssetMoves implements RecapRepository (one row per asset: the price is the same in every account)
func (r *Postgres) AssetMoves(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]AssetMove, error) {
	var moves []AssetMove
	err := r.conn.SelectContext(ctx, &moves, `SELECT DISTINCT ON (e.asset_id)
			e.asset_id, a.symbol, a.name, s.price AS start_price, e.price AS end_price
		FROM position_snapshots e
		JOIN position_snapshots s ON s.account_id = e.account_id AND s.asset_id = e.asset_id AND s.snapshot_date = $2
		JOIN assets a ON a.id = e.asset_id
		WHERE e.user_id = $1 AND e.snapshot_date = $3 AND e.priced AND s.priced
			AND e.quantity > 0 AND s.quantity > 0 AND s.price > 0 AND e.price_currency = s.price_currency
		ORDER BY e.asset_id`, userID, dayString(from), dayString(to))
	return moves, err
}
