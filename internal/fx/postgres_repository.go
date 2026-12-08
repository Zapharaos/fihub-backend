package fx

import (
	"context"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/shopspring/decimal"
)

// PostgresRepository is a postgres implementation of Repository
type PostgresRepository struct {
	conn *sqlx.DB
}

// NewPostgresRepository returns a new instance of PostgresRepository
func NewPostgresRepository(dbClient *sqlx.DB) Repository {
	var repo Repository = &PostgresRepository{conn: dbClient}
	return repo
}

// GetRange returns the cached rates of the pair between start and end (inclusive), keyed by day
func (r *PostgresRepository) GetRange(ctx context.Context, from, to string, start, end time.Time) (map[string]decimal.Decimal, error) {
	var rows []struct {
		Date time.Time       `db:"rate_date"`
		Rate decimal.Decimal `db:"rate"`
	}
	err := r.conn.SelectContext(ctx, &rows, `SELECT rate_date, rate FROM exchange_rates
		WHERE from_currency = $1 AND to_currency = $2 AND rate_date BETWEEN $3 AND $4`,
		from, to, Day(start).Format(DateLayout), Day(end).Format(DateLayout))
	if err != nil {
		return nil, err
	}
	result := make(map[string]decimal.Decimal, len(rows))
	for _, row := range rows {
		result[row.Date.Format(DateLayout)] = row.Rate
	}
	return result, nil
}

// Upsert stores rates (a rate already cached is kept)
func (r *PostgresRepository) Upsert(ctx context.Context, rates []Rate, source string) error {
	if len(rates) == 0 {
		return nil
	}
	tx, err := r.conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, rate := range rates {
		_, err = tx.ExecContext(ctx, `INSERT INTO exchange_rates (rate_date, from_currency, to_currency, rate, source)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT (rate_date, from_currency, to_currency) DO NOTHING`,
			rate.Date.Format(DateLayout), rate.From, rate.To, rate.Rate.String(), source)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
