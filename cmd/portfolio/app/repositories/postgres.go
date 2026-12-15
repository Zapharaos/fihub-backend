package repositories

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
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
	return portfolio.Day(t).Format(portfolio.DateLayout)
}

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// BaseCurrency implements Repository
func (r *Postgres) BaseCurrency(ctx context.Context, userID uuid.UUID) (string, error) {
	var currency string
	err := r.conn.GetContext(ctx, &currency, `SELECT analysis_currency FROM users WHERE id = $1`, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return models.DefaultCurrency, nil
	}
	return currency, err
}

type accountRow struct {
	ID         uuid.UUID          `db:"id"`
	Name       string             `db:"name"`
	Type       models.AccountType `db:"type"`
	Currency   string             `db:"currency"`
	TrackCash  bool               `db:"track_cash"`
	OpenedAt   *time.Time         `db:"opened_at"`
	BrokerID   uuid.UUID          `db:"broker_id"`
	BrokerName string             `db:"broker_name"`
}

type assetRow struct {
	ID            uuid.UUID        `db:"id"`
	Symbol        string           `db:"symbol"`
	Name          string           `db:"name"`
	Type          models.AssetType `db:"type"`
	QuoteCurrency string           `db:"quote_currency"`
	Country       string           `db:"country"`
}

func (a assetRow) asset() portfolio.Asset {
	return portfolio.Asset{ID: a.ID, Symbol: a.Symbol, Name: a.Name, Type: a.Type, QuoteCurrency: a.QuoteCurrency,
		Country: a.Country}
}

type txRow struct {
	ID          uuid.UUID              `db:"id"`
	AccountID   uuid.UUID              `db:"account_id"`
	AssetID     uuid.UUID              `db:"asset_id"`
	Date        time.Time              `db:"date"`
	Type        models.TransactionType `db:"transaction_type"`
	Quantity    decimal.Decimal        `db:"quantity"`
	Price       decimal.Decimal        `db:"price"`
	PriceUnit   decimal.Decimal        `db:"price_unit"`
	Currency    string                 `db:"currency"`
	Fee         decimal.Decimal        `db:"fee"`
	FeeCurrency string                 `db:"fee_currency"`
}

const assetColumns = `a.id, a.symbol, a.name, a.type, COALESCE(a.quote_currency, '') AS quote_currency,
	COALESCE(a.country, '') AS country`

// Catalog implements Repository
func (r *Postgres) Catalog(ctx context.Context, userID uuid.UUID) (Inputs, error) {
	return r.load(ctx, userID, false)
}

// Inputs implements Repository
func (r *Postgres) Inputs(ctx context.Context, userID uuid.UUID) (Inputs, error) {
	return r.load(ctx, userID, true)
}

func (r *Postgres) load(ctx context.Context, userID uuid.UUID, withTxs bool) (Inputs, error) {
	var accounts []accountRow
	if err := r.conn.SelectContext(ctx, &accounts, `SELECT ac.id, ac.name, ac.type, ac.currency, ac.track_cash,
		ac.opened_at, ac.broker_id, b.name AS broker_name
		FROM accounts ac JOIN brokers b ON b.id = ac.broker_id WHERE ac.user_id = $1 ORDER BY ac.id`, userID); err != nil {
		return Inputs{}, err
	}
	var assets []assetRow
	if err := r.conn.SelectContext(ctx, &assets, `SELECT `+assetColumns+` FROM assets a
		WHERE a.id IN (SELECT DISTINCT asset_id FROM transactions WHERE user_id = $1) ORDER BY a.id`, userID); err != nil {
		return Inputs{}, err
	}
	var txs []txRow
	if withTxs {
		if err := r.conn.SelectContext(ctx, &txs, `SELECT id, account_id, asset_id, date, transaction_type, quantity,
				price, price_unit, currency, fee, fee_currency
			FROM transactions WHERE user_id = $1 AND NOT exclude_from_balance ORDER BY date, id`, userID); err != nil {
			return Inputs{}, err
		}
	}
	in := Inputs{
		Accounts: make([]portfolio.Account, 0, len(accounts)),
		Assets:   make([]portfolio.Asset, 0, len(assets)),
		Txs:      make([]portfolio.Tx, 0, len(txs)),
	}
	for _, a := range accounts {
		in.Accounts = append(in.Accounts, portfolio.Account{ID: a.ID, Name: a.Name, Type: a.Type, Currency: a.Currency,
			TrackCash: a.TrackCash, OpenedAt: a.OpenedAt, BrokerID: a.BrokerID, BrokerName: a.BrokerName})
	}
	for _, a := range assets {
		in.Assets = append(in.Assets, a.asset())
	}
	for _, t := range txs {
		in.Txs = append(in.Txs, portfolio.Tx{ID: t.ID, AccountID: t.AccountID, AssetID: t.AssetID, Date: t.Date.UTC(),
			Type: t.Type.Base(), Quantity: t.Quantity, Price: t.Price, PriceUnit: t.PriceUnit, Currency: t.Currency,
			Fee: t.Fee, FeeCurrency: t.FeeCurrency})
	}
	return in, nil
}

// Closes implements Repository
func (r *Postgres) Closes(ctx context.Context, assetIDs []uuid.UUID, from time.Time) ([]Close, error) {
	closes := []Close{}
	if len(assetIDs) == 0 {
		return closes, nil
	}
	err := r.conn.SelectContext(ctx, &closes, `SELECT asset_id, price_date, close, currency FROM asset_prices
		WHERE asset_id = ANY($1::uuid[]) AND price_date >= $2 ORDER BY asset_id, price_date`,
		pq.Array(uuidStrings(assetIDs)), dayString(from))
	return closes, err
}

// Asset implements Repository
func (r *Postgres) Asset(ctx context.Context, assetID uuid.UUID) (portfolio.Asset, bool, error) {
	var a assetRow
	err := r.conn.GetContext(ctx, &a, `SELECT `+assetColumns+` FROM assets a WHERE a.id = $1`, assetID)
	if errors.Is(err, sql.ErrNoRows) {
		return portfolio.Asset{}, false, nil
	}
	if err != nil {
		return portfolio.Asset{}, false, err
	}
	return a.asset(), true, nil
}

const markConflict = `ON CONFLICT (account_id) DO UPDATE
	SET from_date = LEAST(portfolio_dirty.from_date, EXCLUDED.from_date),
	    version = portfolio_dirty.version + 1, updated_at = NOW()`

// ClaimDirty implements Repository: the user with the oldest pending mark, unless another worker holds a live
// claim on that user (FOR UPDATE SKIP LOCKED between concurrent workers)
func (r *Postgres) ClaimDirty(ctx context.Context, lease time.Duration) (*Claim, error) {
	var marks []DirtyMark
	err := r.conn.SelectContext(ctx, &marks, `WITH target AS (
			SELECT d.user_id FROM portfolio_dirty d
			WHERE (d.claimed_at IS NULL OR d.claimed_at < NOW() - make_interval(secs => $1))
			  AND NOT EXISTS (SELECT 1 FROM portfolio_dirty c WHERE c.user_id = d.user_id
			                  AND c.claimed_at >= NOW() - make_interval(secs => $1))
			ORDER BY d.updated_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		UPDATE portfolio_dirty d SET claimed_at = NOW() FROM target
		WHERE d.user_id = target.user_id
		RETURNING d.account_id, d.user_id, d.from_date, d.version`, lease.Seconds())
	if err != nil {
		return nil, err
	}
	if len(marks) == 0 {
		return nil, nil
	}
	return &Claim{UserID: marks[0].UserID, Marks: marks}, nil
}

// ReleaseDirty implements Repository
func (r *Postgres) ReleaseDirty(ctx context.Context, claim Claim) error {
	tx, err := r.conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, m := range claim.Marks {
		if _, err = tx.ExecContext(ctx, `DELETE FROM portfolio_dirty WHERE account_id = $1 AND version = $2`,
			m.AccountID, m.Version); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE portfolio_dirty SET claimed_at = NULL WHERE user_id = $1`, claim.UserID); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkUserDirty implements Repository
func (r *Postgres) MarkUserDirty(ctx context.Context, userID uuid.UUID) error {
	_, err := r.conn.ExecContext(ctx, `INSERT INTO portfolio_dirty (account_id, user_id, from_date)
		SELECT account_id, user_id, MIN((date AT TIME ZONE 'UTC')::date) FROM transactions WHERE user_id = $1
		GROUP BY account_id, user_id `+markConflict, userID)
	return err
}

// RollForward implements Repository
func (r *Postgres) RollForward(ctx context.Context, day time.Time) (int64, error) {
	result, err := r.conn.ExecContext(ctx, `INSERT INTO portfolio_dirty (account_id, user_id, from_date)
		SELECT account_id, user_id, MAX(snapshot_date) + 1 FROM account_snapshots
		GROUP BY account_id, user_id HAVING MAX(snapshot_date) < $1 `+markConflict, dayString(day))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Pending implements Repository
func (r *Postgres) Pending(ctx context.Context, userID uuid.UUID) (bool, error) {
	var pending bool
	err := r.conn.GetContext(ctx, &pending, `SELECT EXISTS(SELECT 1 FROM portfolio_dirty WHERE user_id = $1)`, userID)
	return pending, err
}

// ComputedAt implements Repository
func (r *Postgres) ComputedAt(ctx context.Context, userID uuid.UUID) (*time.Time, error) {
	var at *time.Time
	err := r.conn.GetContext(ctx, &at, `SELECT MAX(computed_at) FROM account_snapshots WHERE user_id = $1`, userID)
	if at != nil {
		utc := at.UTC()
		at = &utc
	}
	return at, err
}

var positionColumns = []string{"user_id", "account_id", "asset_id", "snapshot_date", "quantity", "currency", "cost_basis",
	"average_cost", "cost_basis_base", "average_cost_base", "price", "price_currency", "priced", "market_value",
	"market_value_base", "unrealized_pnl", "realized_pnl", "income", "fees"}

var accountColumns = []string{"user_id", "account_id", "snapshot_date", "base_currency", "market_value", "cash",
	"cash_by_currency", "cost_basis", "net_external_flow", "income", "dividends", "interest", "staking", "fees", "realized_pnl"}

// SaveSnapshots implements Repository (bulk insert with COPY)
func (r *Postgres) SaveSnapshots(ctx context.Context, userID uuid.UUID, from time.Time, base string, result portfolio.Result) error {
	tx, err := r.conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	day := dayString(from)
	if _, err = tx.ExecContext(ctx, `DELETE FROM position_snapshots WHERE user_id = $1 AND snapshot_date >= $2`, userID, day); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM account_snapshots WHERE user_id = $1 AND snapshot_date >= $2`, userID, day); err != nil {
		return err
	}

	if len(result.Positions) > 0 {
		stmt, err := tx.PrepareContext(ctx, copyQuery("position_snapshots", positionColumns))
		if err != nil {
			return err
		}
		for _, p := range result.Positions {
			if _, err = stmt.ExecContext(ctx, userID, p.AccountID, p.AssetID, dayString(p.Date), p.Quantity.String(),
				p.Currency, p.CostBasis.String(), p.AverageCost.String(), p.CostBasisBase.String(),
				p.AverageCostBase.String(), p.Price.String(), p.PriceCurrency, p.Priced, p.MarketValue.String(),
				p.MarketValueBase.String(), p.UnrealizedBase.String(), p.RealizedBase.String(), p.IncomeBase.String(),
				p.FeesBase.String()); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if _, err = stmt.ExecContext(ctx); err != nil {
			_ = stmt.Close()
			return err
		}
		if err = stmt.Close(); err != nil {
			return err
		}
	}

	if len(result.Accounts) > 0 {
		stmt, err := tx.PrepareContext(ctx, copyQuery("account_snapshots", accountColumns))
		if err != nil {
			return err
		}
		for _, a := range result.Accounts {
			cash := map[string]string{}
			for ccy, amount := range a.CashByCurrency {
				cash[ccy] = amount.String()
			}
			cashJSON, _ := json.Marshal(cash)
			if _, err = stmt.ExecContext(ctx, userID, a.AccountID, dayString(a.Date), base, a.MarketValue.String(),
				a.Cash.String(), string(cashJSON), a.CostBasis.String(), a.NetExternalFlow.String(), a.Income.String(),
				a.Dividends.String(), a.Interest.String(), a.Staking.String(), a.Fees.String(),
				a.RealizedPnl.String()); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if _, err = stmt.ExecContext(ctx); err != nil {
			_ = stmt.Close()
			return err
		}
		if err = stmt.Close(); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Postgres) snapshotDate(ctx context.Context, aggregate string, userID uuid.UUID) (*time.Time, error) {
	var day sql.NullTime
	if err := r.conn.GetContext(ctx, &day, `SELECT `+aggregate+`(snapshot_date) FROM account_snapshots WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	if !day.Valid {
		return nil, nil
	}
	d := portfolio.Day(day.Time)
	return &d, nil
}

// LastSnapshotDate implements Repository
func (r *Postgres) LastSnapshotDate(ctx context.Context, userID uuid.UUID) (*time.Time, error) {
	return r.snapshotDate(ctx, "MAX", userID)
}

// FirstSnapshotDate implements Repository
func (r *Postgres) FirstSnapshotDate(ctx context.Context, userID uuid.UUID) (*time.Time, error) {
	return r.snapshotDate(ctx, "MIN", userID)
}

// where builds the conditions of a snapshot filter
func (f SnapshotFilter) where(args *[]interface{}, withAsset bool) string {
	*args = append(*args, f.UserID)
	conditions := []string{"user_id = $1"}
	if len(f.AccountIDs) > 0 {
		*args = append(*args, pq.Array(uuidStrings(f.AccountIDs)))
		conditions = append(conditions, fmt.Sprintf("account_id = ANY($%d::uuid[])", len(*args)))
	}
	if withAsset && f.AssetID != uuid.Nil {
		*args = append(*args, f.AssetID)
		conditions = append(conditions, fmt.Sprintf("asset_id = $%d", len(*args)))
	}
	if !f.From.IsZero() {
		*args = append(*args, dayString(f.From))
		conditions = append(conditions, fmt.Sprintf("snapshot_date >= $%d", len(*args)))
	}
	if !f.To.IsZero() {
		*args = append(*args, dayString(f.To))
		conditions = append(conditions, fmt.Sprintf("snapshot_date <= $%d", len(*args)))
	}
	return strings.Join(conditions, " AND ")
}

type accountSnapshotRow struct {
	Date            time.Time       `db:"snapshot_date"`
	AccountID       uuid.UUID       `db:"account_id"`
	MarketValue     decimal.Decimal `db:"market_value"`
	Cash            decimal.Decimal `db:"cash"`
	CashByCurrency  []byte          `db:"cash_by_currency"`
	CostBasis       decimal.Decimal `db:"cost_basis"`
	NetExternalFlow decimal.Decimal `db:"net_external_flow"`
	Income          decimal.Decimal `db:"income"`
	Dividends       decimal.Decimal `db:"dividends"`
	Interest        decimal.Decimal `db:"interest"`
	Staking         decimal.Decimal `db:"staking"`
	Fees            decimal.Decimal `db:"fees"`
	RealizedPnl     decimal.Decimal `db:"realized_pnl"`
}

// AccountSnapshots implements Repository
func (r *Postgres) AccountSnapshots(ctx context.Context, filter SnapshotFilter) ([]portfolio.AccountSnapshot, error) {
	var args []interface{}
	where := filter.where(&args, false)
	var rows []accountSnapshotRow
	if err := r.conn.SelectContext(ctx, &rows, `SELECT snapshot_date, account_id, market_value, cash, cash_by_currency,
			cost_basis, net_external_flow, income, dividends, interest, staking, fees, realized_pnl
		FROM account_snapshots WHERE `+where+` ORDER BY snapshot_date, account_id`, args...); err != nil {
		return nil, err
	}
	out := make([]portfolio.AccountSnapshot, 0, len(rows))
	for _, row := range rows {
		cash := map[string]decimal.Decimal{}
		var raw map[string]string
		if len(row.CashByCurrency) > 0 && json.Unmarshal(row.CashByCurrency, &raw) == nil {
			for ccy, v := range raw {
				if amount, err := decimal.NewFromString(v); err == nil {
					cash[ccy] = amount
				}
			}
		}
		out = append(out, portfolio.AccountSnapshot{Date: portfolio.Day(row.Date), AccountID: row.AccountID,
			MarketValue: row.MarketValue, Cash: row.Cash, CashByCurrency: cash, CostBasis: row.CostBasis,
			NetExternalFlow: row.NetExternalFlow, Income: row.Income, Dividends: row.Dividends, Interest: row.Interest,
			Staking: row.Staking, Fees: row.Fees, RealizedPnl: row.RealizedPnl})
	}
	return out, nil
}

type positionSnapshotRow struct {
	Date            time.Time       `db:"snapshot_date"`
	AccountID       uuid.UUID       `db:"account_id"`
	AssetID         uuid.UUID       `db:"asset_id"`
	Quantity        decimal.Decimal `db:"quantity"`
	Currency        string          `db:"currency"`
	CostBasis       decimal.Decimal `db:"cost_basis"`
	AverageCost     decimal.Decimal `db:"average_cost"`
	CostBasisBase   decimal.Decimal `db:"cost_basis_base"`
	AverageCostBase decimal.Decimal `db:"average_cost_base"`
	Price           decimal.Decimal `db:"price"`
	PriceCurrency   string          `db:"price_currency"`
	Priced          bool            `db:"priced"`
	MarketValue     decimal.Decimal `db:"market_value"`
	MarketValueBase decimal.Decimal `db:"market_value_base"`
	Unrealized      decimal.Decimal `db:"unrealized_pnl"`
	Realized        decimal.Decimal `db:"realized_pnl"`
	Income          decimal.Decimal `db:"income"`
	Fees            decimal.Decimal `db:"fees"`
}

const positionSelect = `SELECT snapshot_date, account_id, asset_id, quantity, currency, cost_basis, average_cost,
	cost_basis_base, average_cost_base, price, price_currency, priced, market_value, market_value_base,
	unrealized_pnl, realized_pnl, income, fees FROM position_snapshots`

func positionSnapshots(rows []positionSnapshotRow) []portfolio.PositionSnapshot {
	out := make([]portfolio.PositionSnapshot, 0, len(rows))
	for _, p := range rows {
		out = append(out, portfolio.PositionSnapshot{Date: portfolio.Day(p.Date), AccountID: p.AccountID, AssetID: p.AssetID,
			Quantity: p.Quantity, Currency: p.Currency, CostBasis: p.CostBasis, AverageCost: p.AverageCost,
			CostBasisBase: p.CostBasisBase, AverageCostBase: p.AverageCostBase, Price: p.Price,
			PriceCurrency: p.PriceCurrency, Priced: p.Priced, MarketValue: p.MarketValue,
			MarketValueBase: p.MarketValueBase, UnrealizedBase: p.Unrealized, RealizedBase: p.Realized,
			IncomeBase: p.Income, FeesBase: p.Fees})
	}
	return out
}

// PositionSnapshots implements Repository
func (r *Postgres) PositionSnapshots(ctx context.Context, filter SnapshotFilter) ([]portfolio.PositionSnapshot, error) {
	var args []interface{}
	where := filter.where(&args, true)
	var rows []positionSnapshotRow
	if err := r.conn.SelectContext(ctx, &rows, positionSelect+` WHERE `+where+
		` ORDER BY snapshot_date, account_id, asset_id`, args...); err != nil {
		return nil, err
	}
	return positionSnapshots(rows), nil
}

// LatestPositions implements Repository
func (r *Postgres) LatestPositions(ctx context.Context, filter SnapshotFilter) ([]portfolio.PositionSnapshot, error) {
	var args []interface{}
	where := filter.where(&args, true)
	var rows []positionSnapshotRow
	if err := r.conn.SelectContext(ctx, &rows, `SELECT DISTINCT ON (account_id, asset_id) * FROM (`+positionSelect+
		` WHERE `+where+`) p ORDER BY account_id, asset_id, snapshot_date DESC`, args...); err != nil {
		return nil, err
	}
	return positionSnapshots(rows), nil
}

// copyQuery builds the COPY ... FROM STDIN statement used with lib/pq bulk inserts
func copyQuery(table string, columns []string) string {
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = pq.QuoteIdentifier(c)
	}
	return "COPY " + pq.QuoteIdentifier(table) + " (" + strings.Join(quoted, ", ") + ") FROM STDIN"
}
