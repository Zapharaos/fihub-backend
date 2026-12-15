package repositories

import (
	"strings"

	"github.com/Zapharaos/fihub-backend/internal/ledger"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// transactionSelect selects a transaction with its embedded broker and asset
const transactionSelect = `SELECT t.id, t.user_id, t.broker_id, t.account_id, t.asset_id, t.date, t.transaction_type,
       t.quantity, t.price, t.price_unit, t.currency, t.fee, t.fee_currency,
       t.source, t.external_id, t.notes, t.created_at, t.updated_at, t.import_id, t.sync_run_id, i.filename AS import_filename,
       t.counterparty_name, t.counterparty_iban, t.bank_tx_code, t.bank_tx_description, t.merchant_category_code,
       t.remittance_info, t.type_source, t.paired_transaction_id, t.exclude_from_balance,
       b.id AS "broker.id", b.name AS "broker.name", b.image_id AS "broker.image_id", b.disabled AS "broker.disabled",
       a.id AS "asset.id", a.symbol AS "asset.symbol", a.name AS "asset.name", a.type AS "asset.type",
       a.isin AS "asset.isin", a.logo_url AS "asset.logo_url", a.country AS "asset.country", a.created_at AS "asset.created_at", a.updated_at AS "asset.updated_at",
       ac.id AS "account.id", ac.name AS "account.name", ac.type AS "account.type"
FROM transactions AS t
JOIN brokers AS b ON t.broker_id = b.id
JOIN accounts AS ac ON t.account_id = ac.id
JOIN assets AS a ON t.asset_id = a.id
LEFT JOIN imports AS i ON t.import_id = i.id`

// transactionSortSQL is the whitelist of ORDER BY clauses (keys validated by models.IsValidTransactionSort)
var transactionSortSQL = map[string]string{
	"date":      "t.date ASC, t.id ASC",
	"-date":     "t.date DESC, t.id DESC",
	"price":     "t.price ASC, t.date DESC, t.id DESC",
	"-price":    "t.price DESC, t.date DESC, t.id DESC",
	"quantity":  "t.quantity ASC, t.date DESC, t.id DESC",
	"-quantity": "t.quantity DESC, t.date DESC, t.id DESC",
	"asset":     "a.symbol ASC, t.date DESC, t.id DESC",
	"-asset":    "a.symbol DESC, t.date DESC, t.id DESC",
}

// PostgresRepository is a postgres interface for Repository
type PostgresRepository struct {
	conn *sqlx.DB
}

// NewPostgresRepository returns a new instance of PostgresRepository
func NewPostgresRepository(dbClient *sqlx.DB) Repository {
	r := PostgresRepository{
		conn: dbClient,
	}
	var repo Repository = &r
	return repo
}

// mapWriteError converts postgres constraint violations into business errors
func mapTransactionWriteError(err error) error {
	switch {
	case isPgError(err, pgUniqueViolation):
		return models.ErrTransactionDup
	case isPgError(err, pgForeignKeyViolation):
		return models.ErrAssetInvalid
	}
	return err
}

// defaultAsset fills an empty asset with the cash asset of the currency (as the bank imports do)
func (r PostgresRepository) defaultAsset(input *models.TransactionInput) error {
	if input.AssetID != uuid.Nil {
		return nil
	}
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	currency := input.Currency
	if input.AssetID, _, err = ledger.FindOrCreateAsset(tx, currency, nil, &currency, models.AssetCash); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Create use to create a Transaction
func (r PostgresRepository) Create(input models.TransactionInput) (uuid.UUID, error) {
	if err := r.defaultAsset(&input); err != nil {
		return uuid.Nil, err
	}
	query := `INSERT INTO transactions (id, user_id, broker_id, account_id, asset_id, date, transaction_type, quantity,
                          price, price_unit, currency, fee, fee_currency, source, external_id, notes, import_id, exclude_from_balance)
			  VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
			  RETURNING id`

	var id uuid.UUID
	err := r.conn.QueryRowx(query,
		uuid.New(), input.UserID, input.BrokerID, input.AccountID, input.AssetID, input.Date.UTC(), input.Type,
		input.Quantity, input.Price, input.PriceUnit.Decimal, input.Currency, input.Fee, input.FeeCurrency,
		input.Source, input.ExternalID, input.Notes, input.ImportID,
		input.ExcludeFromBalance,
	).Scan(&id)
	if err != nil {
		return uuid.Nil, mapTransactionWriteError(err)
	}
	return id, nil
}

// Get use to retrieve a Transaction by its id
func (r PostgresRepository) Get(transactionID uuid.UUID) (models.Transaction, bool, error) {
	rows, err := r.conn.Queryx(transactionSelect+` WHERE t.id = $1`, transactionID)
	if err != nil {
		return models.Transaction{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.Transaction](rows)
}

// Update use to update a Transaction (source and external_id are not modified)
func (r PostgresRepository) Update(input models.TransactionInput) error {
	if err := r.defaultAsset(&input); err != nil {
		return err
	}
	query := `UPDATE transactions
			  SET type_source = CASE WHEN transaction_type <> $5 THEN 'manual' ELSE type_source END,
			      paired_transaction_id = CASE WHEN transaction_type <> $5 THEN NULL ELSE paired_transaction_id END,
			      broker_id = $2,
			      asset_id = $3,
			      date = $4,
			      transaction_type = $5,
			      quantity = $6,
			      price = $7,
			      price_unit = $8,
			      currency = $9,
			      fee = $10,
			      fee_currency = $11,
			      notes = $12,
			      account_id = $13,
			      exclude_from_balance = $14,
			      updated_at = NOW()
			  WHERE id = $1`

	result, err := r.conn.Exec(query,
		input.ID, input.BrokerID, input.AssetID, input.Date.UTC(), input.Type,
		input.Quantity, input.Price, input.PriceUnit.Decimal, input.Currency, input.Fee, input.FeeCurrency,
		input.Notes, input.AccountID, input.ExcludeFromBalance,
	)
	if err != nil {
		return mapTransactionWriteError(err)
	}

	return utils.CheckRowAffected(result, 1)
}

// Delete use to delete a Transaction
func (r PostgresRepository) Delete(transaction models.Transaction) error {
	result, err := r.conn.Exec(`DELETE FROM transactions WHERE id = $1`, transaction.ID)
	if err != nil {
		return err
	}

	return utils.CheckRowAffected(result, 1)
}

// DeleteByBroker use to delete the transactions of a user for a broker
func (r PostgresRepository) DeleteByBroker(transaction models.Transaction) error {
	_, err := r.conn.Exec(`DELETE FROM transactions WHERE broker_id = $1 AND user_id = $2`,
		transaction.Broker.ID, transaction.UserID)
	return err
}

// Exists use to check if a Transaction exists
func (r PostgresRepository) Exists(transactionID uuid.UUID, userID uuid.UUID) (bool, error) {
	var exists bool
	err := r.conn.Get(&exists, `SELECT EXISTS(SELECT 1 FROM transactions WHERE id = $1 AND user_id = $2)`,
		transactionID, userID)
	if err != nil {
		return false, err
	}
	return exists, nil
}

// buildTransactionWhere builds a parameterized WHERE clause from a filter
func buildTransactionWhere(filter models.TransactionFilter, args *queryArgs) string {
	conditions := []string{"t.user_id = " + args.add(filter.UserID)}

	if len(filter.AccountIDs) > 0 {
		conditions = append(conditions, "t.account_id = ANY("+args.add(pq.Array(uuidStrings(filter.AccountIDs)))+"::uuid[])")
	}
	if len(filter.BrokerIDs) > 0 {
		conditions = append(conditions, "t.broker_id = ANY("+args.add(pq.Array(uuidStrings(filter.BrokerIDs)))+"::uuid[])")
	}
	if len(filter.AssetIDs) > 0 {
		conditions = append(conditions, "t.asset_id = ANY("+args.add(pq.Array(uuidStrings(filter.AssetIDs)))+"::uuid[])")
	}
	if len(filter.Types) > 0 {
		types := make([]string, len(filter.Types))
		for i, t := range filter.Types {
			types[i] = string(t)
		}
		conditions = append(conditions, "t.transaction_type = ANY("+args.add(pq.Array(types))+"::text[])")
	}
	if filter.Currency != "" {
		conditions = append(conditions, "t.currency = "+args.add(filter.Currency))
	}
	if len(filter.Currencies) > 0 {
		conditions = append(conditions, "t.currency = ANY("+args.add(pq.Array(filter.Currencies))+"::text[])")
	}
	if len(filter.Sources) > 0 {
		sources := make([]string, len(filter.Sources))
		for i, source := range filter.Sources {
			sources[i] = string(source)
		}
		conditions = append(conditions, "t.source = ANY("+args.add(pq.Array(sources))+"::text[])")
	}
	if filter.MinAmount != nil {
		conditions = append(conditions, "t.price >= "+args.add(*filter.MinAmount))
	}
	if filter.MaxAmount != nil {
		conditions = append(conditions, "t.price <= "+args.add(*filter.MaxAmount))
	}
	if filter.MinQuantity != nil {
		conditions = append(conditions, "t.quantity >= "+args.add(*filter.MinQuantity))
	}
	if filter.MaxQuantity != nil {
		conditions = append(conditions, "t.quantity <= "+args.add(*filter.MaxQuantity))
	}
	if filter.SyncRunID != uuid.Nil {
		conditions = append(conditions, "t.sync_run_id = "+args.add(filter.SyncRunID))
	}
	if filter.ImportID != uuid.Nil {
		conditions = append(conditions, "t.import_id = "+args.add(filter.ImportID))
	}
	if filter.From != nil {
		conditions = append(conditions, "t.date >= "+args.add(filter.From.UTC()))
	}
	if filter.To != nil {
		conditions = append(conditions, "t.date <= "+args.add(filter.To.UTC()))
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		p := args.add(likePattern(search))
		conditions = append(conditions, "(a.symbol ILIKE "+p+" OR a.name ILIKE "+p+" OR a.isin ILIKE "+p+
			" OR t.notes ILIKE "+p+" OR t.external_id ILIKE "+p+")")
	}

	return " WHERE " + strings.Join(conditions, " AND ")
}

func uuidStrings(ids []uuid.UUID) []string {
	result := make([]string, len(ids))
	for i, id := range ids {
		result[i] = id.String()
	}
	return result
}

// List retrieves a page of the user's transactions matching the filter, and the total count
func (r PostgresRepository) List(filter models.TransactionFilter) ([]models.Transaction, int64, error) {
	orderBy, ok := transactionSortSQL[filter.Sort]
	if !ok {
		if filter.Sort != "" {
			return nil, 0, models.ErrSortInvalid
		}
		orderBy = transactionSortSQL[models.DefaultTransactionSort]
	}

	args := &queryArgs{}
	where := buildTransactionWhere(filter, args)

	// Count
	var total int64
	countQuery := `SELECT COUNT(*) FROM transactions AS t JOIN assets AS a ON t.asset_id = a.id` + where
	if err := r.conn.Get(&total, countQuery, args.values...); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []models.Transaction{}, 0, nil
	}

	// Page
	query := transactionSelect + where + " ORDER BY " + orderBy +
		" LIMIT " + args.add(filter.PageSize) + " OFFSET " + args.add(models.Offset(filter.Page, filter.PageSize))
	rows, err := r.conn.Queryx(query, args.values...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	transactions, err := utils.ScanAllStruct[models.Transaction](rows)
	if err != nil {
		return nil, 0, err
	}
	return transactions, total, nil
}

// StatsRows retrieves, in a single query, the minimal projection of the user's transactions up to the filter end date,
// ordered chronologically (the history before the start date is required by the average cost method)
func (r PostgresRepository) StatsRows(filter models.TransactionStatsFilter) ([]models.TransactionStatsRow, error) {
	args := &queryArgs{}
	conditions := []string{"t.user_id = " + args.add(filter.UserID)}
	if len(filter.AccountIDs) > 0 {
		conditions = append(conditions, "t.account_id = ANY("+args.add(pq.Array(uuidStrings(filter.AccountIDs)))+"::uuid[])")
	}
	if len(filter.BrokerIDs) > 0 {
		conditions = append(conditions, "t.broker_id = ANY("+args.add(pq.Array(uuidStrings(filter.BrokerIDs)))+"::uuid[])")
	}
	if filter.To != nil {
		conditions = append(conditions, "t.date <= "+args.add(filter.To.UTC()))
	}

	query := `SELECT t.date, t.transaction_type, t.quantity, t.price, t.fee, t.currency, t.fee_currency,
       t.broker_id, b.name AS broker_name, t.asset_id, a.symbol AS asset_symbol, a.name AS asset_name, a.type AS asset_type
FROM transactions AS t
JOIN brokers AS b ON t.broker_id = b.id
JOIN accounts AS ac ON t.account_id = ac.id
JOIN assets AS a ON t.asset_id = a.id
WHERE ` + strings.Join(conditions, " AND ") + ` ORDER BY t.date ASC, t.created_at ASC, t.id ASC`

	rows, err := r.conn.Queryx(query, args.values...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanAllStruct[models.TransactionStatsRow](rows)
}

// CashFlowRows implements Repository
func (r PostgresRepository) CashFlowRows(filter models.CashFlowFilter) ([]models.TransactionStatsRow, int64, error) {
	var accounts int64
	if err := r.conn.Get(&accounts, `SELECT COUNT(*) FROM accounts WHERE user_id = $1 AND type = 'bank'`,
		filter.UserID); err != nil {
		return nil, 0, err
	}
	args := &queryArgs{}
	conditions := []string{"t.user_id = " + args.add(filter.UserID), "ac.type = 'bank'",
		"t.date >= " + args.add(filter.From.UTC()), "t.date <= " + args.add(filter.To.UTC())}
	if filter.AccountID != uuid.Nil {
		conditions = append(conditions, "t.account_id = "+args.add(filter.AccountID))
	}
	rows, err := r.conn.Queryx(`SELECT t.date, t.transaction_type, t.quantity, t.price, t.fee, t.currency, t.fee_currency,
       t.broker_id, t.asset_id, COALESCE(NULLIF(t.counterparty_name, ''), '') AS counterparty
FROM transactions AS t
JOIN accounts AS ac ON t.account_id = ac.id
WHERE `+strings.Join(conditions, " AND ")+` ORDER BY t.date ASC, t.created_at ASC, t.id ASC`, args.values...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	list, err := utils.ScanAllStruct[models.TransactionStatsRow](rows)
	return list, accounts, err
}
