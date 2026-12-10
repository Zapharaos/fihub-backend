package insights

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/analysis"
	"github.com/Zapharaos/fihub-backend/internal/models"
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

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// Settings implements Repository
func (r *Postgres) Settings(ctx context.Context, userID uuid.UUID) (analysis.Settings, error) {
	var s analysis.Settings
	err := r.conn.GetContext(ctx, &s, `SELECT underperf_threshold, overweight_threshold, drawdown_threshold,
		duplicate_correlation, outperf_threshold, idle_cash_threshold, notify_critical
		FROM analysis_settings WHERE user_id = $1`, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return analysis.DefaultSettings(), nil
	}
	return s, err
}

// SaveSettings implements Repository
func (r *Postgres) SaveSettings(ctx context.Context, userID uuid.UUID, s analysis.Settings) error {
	_, err := r.conn.ExecContext(ctx, `INSERT INTO analysis_settings (user_id, underperf_threshold, overweight_threshold,
			drawdown_threshold, duplicate_correlation, outperf_threshold, idle_cash_threshold, notify_critical, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
		ON CONFLICT (user_id) DO UPDATE SET underperf_threshold = EXCLUDED.underperf_threshold,
			overweight_threshold = EXCLUDED.overweight_threshold, drawdown_threshold = EXCLUDED.drawdown_threshold,
			duplicate_correlation = EXCLUDED.duplicate_correlation, outperf_threshold = EXCLUDED.outperf_threshold,
			idle_cash_threshold = EXCLUDED.idle_cash_threshold, notify_critical = EXCLUDED.notify_critical,
			updated_at = NOW()`,
		userID, s.UnderperfThreshold, s.OverweightThreshold, s.DrawdownThreshold, s.DuplicateCorrelation,
		s.OutperfThreshold, s.IdleCashThreshold, s.NotifyCritical)
	return err
}

type indexRow struct {
	ID            uuid.UUID        `db:"id"`
	Symbol        string           `db:"symbol"`
	Name          string           `db:"name"`
	Type          models.AssetType `db:"type"`
	QuoteCurrency string           `db:"quote_currency"`
	Country       string           `db:"country"`
}

// BenchmarkIndices implements Repository
func (r *Postgres) BenchmarkIndices(ctx context.Context) ([]portfolio.Asset, error) {
	var rows []indexRow
	if err := r.conn.SelectContext(ctx, &rows, `SELECT id, symbol, name, type, COALESCE(quote_currency, '') AS quote_currency,
		COALESCE(country, '') AS country FROM assets WHERE is_benchmark ORDER BY name`); err != nil {
		return nil, err
	}
	out := make([]portfolio.Asset, 0, len(rows))
	for _, a := range rows {
		out = append(out, portfolio.Asset{ID: a.ID, Symbol: a.Symbol, Name: a.Name, Type: a.Type,
			QuoteCurrency: a.QuoteCurrency, Country: a.Country})
	}
	return out, nil
}

// Overrides implements Repository
func (r *Postgres) Overrides(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	var rows []struct {
		AssetID     uuid.UUID `db:"asset_id"`
		BenchmarkID uuid.UUID `db:"benchmark_asset_id"`
	}
	if err := r.conn.SelectContext(ctx, &rows, `SELECT asset_id, benchmark_asset_id FROM asset_benchmarks
		WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]uuid.UUID, len(rows))
	for _, row := range rows {
		out[row.AssetID] = row.BenchmarkID
	}
	return out, nil
}

// SetOverride implements Repository
func (r *Postgres) SetOverride(ctx context.Context, userID, assetID uuid.UUID, benchmark *uuid.UUID) error {
	if benchmark == nil {
		_, err := r.conn.ExecContext(ctx, `DELETE FROM asset_benchmarks WHERE user_id = $1 AND asset_id = $2`, userID, assetID)
		return err
	}
	_, err := r.conn.ExecContext(ctx, `INSERT INTO asset_benchmarks (user_id, asset_id, benchmark_asset_id, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (user_id, asset_id) DO UPDATE SET benchmark_asset_id = EXCLUDED.benchmark_asset_id, updated_at = NOW()`,
		userID, assetID, *benchmark)
	return err
}

// Targets implements Repository (read through the allocation targets repository)
func (r *Postgres) Targets(ctx context.Context, userID uuid.UUID) ([]analysis.Target, error) {
	rows, err := repositories.NewTargetsPostgres(r.conn).ListTargets(ctx, userID)
	if err != nil {
		return nil, err
	}
	targets := make([]analysis.Target, 0, len(rows))
	for _, t := range rows {
		targets = append(targets, analysis.Target{Dimension: t.Dimension, Key: t.Key, Target: t.Target.InexactFloat64()})
	}
	return targets, nil
}

// PriceStatuses implements Repository
func (r *Postgres) PriceStatuses(ctx context.Context, assetIDs []uuid.UUID) ([]analysis.PriceStatus, error) {
	if len(assetIDs) == 0 {
		return nil, nil
	}
	var rows []struct {
		ID            string     `db:"id"`
		Symbol        string     `db:"symbol"`
		Name          string     `db:"name"`
		PriceSource   string     `db:"price_source"`
		LastPriceDate *time.Time `db:"last_price_date"`
	}
	if err := r.conn.SelectContext(ctx, &rows, `SELECT a.id::text AS id, a.symbol, a.name, a.price_source,
			(SELECT MAX(p.price_date) FROM asset_prices p WHERE p.asset_id = a.id) AS last_price_date
		FROM assets a WHERE a.id = ANY($1::uuid[])`, pq.Array(uuidStrings(assetIDs))); err != nil {
		return nil, err
	}
	out := make([]analysis.PriceStatus, 0, len(rows))
	for _, row := range rows {
		out = append(out, analysis.PriceStatus{AssetID: row.ID, Symbol: row.Symbol, Name: row.Name,
			PriceSource: row.PriceSource, LastPriceDate: row.LastPriceDate})
	}
	return out, nil
}

type signalRow struct {
	ID         uuid.UUID  `db:"id"`
	AssetID    *uuid.UUID `db:"asset_id"`
	AccountID  *uuid.UUID `db:"account_id"`
	Rule       string     `db:"rule"`
	Severity   string     `db:"severity"`
	TitleKey   string     `db:"title_key"`
	Params     []byte     `db:"params"`
	SignalDate time.Time  `db:"signal_date"`
	CreatedAt  time.Time  `db:"created_at"`
}

func optString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func optUUID(s *string) *uuid.UUID {
	if s == nil {
		return nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil
	}
	return &id
}

// Signals implements Repository
func (r *Postgres) Signals(ctx context.Context, userID uuid.UUID) ([]analysis.Signal, error) {
	var rows []signalRow
	if err := r.conn.SelectContext(ctx, &rows, `SELECT id, asset_id, account_id, rule, severity, title_key, params,
		signal_date, created_at FROM analysis_signals WHERE user_id = $1 ORDER BY created_at, id`, userID); err != nil {
		return nil, err
	}
	out := make([]analysis.Signal, 0, len(rows))
	for _, row := range rows {
		params := map[string]any{}
		_ = json.Unmarshal(row.Params, &params)
		out = append(out, analysis.Signal{ID: row.ID.String(), AssetID: optString(row.AssetID),
			AccountID: optString(row.AccountID), Rule: row.Rule, Severity: row.Severity, TitleKey: row.TitleKey,
			Params: params, Date: row.SignalDate.Format(portfolio.DateLayout),
			CreatedAt: row.CreatedAt.UTC().Format(time.RFC3339)})
	}
	return out, nil
}

// ReplaceSignals implements Repository
func (r *Postgres) ReplaceSignals(ctx context.Context, userID uuid.UUID, signals []analysis.Signal) error {
	tx, err := r.conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM analysis_signals WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for _, s := range signals {
		params, err := json.Marshal(s.Params)
		if err != nil {
			return err
		}
		created, err := time.Parse(time.RFC3339, s.CreatedAt)
		if err != nil {
			created = time.Now()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO analysis_signals (id, user_id, asset_id, account_id, rule, severity,
				title_key, params, signal_date, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			s.ID, userID, optUUID(s.AssetID), optUUID(s.AccountID), s.Rule, s.Severity, s.TitleKey, params, s.Date, created); err != nil {
			return err
		}
	}
	return tx.Commit()
}
