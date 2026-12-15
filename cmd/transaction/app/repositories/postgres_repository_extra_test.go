package repositories_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	sqlxmock "github.com/zhashkevych/go-sqlxmock"
)

var transactionColumns = []string{
	"id", "user_id", "broker_id", "asset_id", "date", "transaction_type",
	"quantity", "price", "price_unit", "currency", "fee", "fee_currency",
	"source", "external_id", "notes", "created_at", "updated_at",
	"broker.id", "broker.name", "broker.image_id", "broker.disabled",
	"asset.id", "asset.symbol", "asset.name", "asset.type", "asset.isin", "asset.created_at", "asset.updated_at",
}

// transactionRows returns n mocked transaction rows
func transactionRows(n int) *sqlxmock.Rows {
	rows := sqlxmock.NewRows(transactionColumns)
	for i := 0; i < n; i++ {
		brokerID, assetID := uuid.New(), uuid.New()
		rows.AddRow(uuid.New(), uuid.New(), brokerID, assetID, time.Now(), "BUY",
			"0.00012345", "19.5", "39", "EUR", "0", "EUR",
			"manual", nil, "notes", time.Now(), time.Now(),
			brokerID, "broker", uuid.New(), false,
			assetID, "BTC", "Bitcoin", "crypto", nil, time.Now(), time.Now())
	}
	return rows
}

func newMockRepositories(t *testing.T) *test.Sqlx {
	sqlxMock := &test.Sqlx{}
	sqlxMock.CreateFullTestSqlx(t)
	repositories.ReplaceGlobals(repositories.NewPostgresRepository(sqlxMock.DB))
	repositories.ReplaceAssetGlobals(repositories.NewPostgresAssetRepository(sqlxMock.DB))
	return sqlxMock
}

func pqErr(code string) error {
	if code == "23505" {
		return &pq.Error{Code: "23505"}
	}
	return &pq.Error{Code: "23503"}
}

func TestPostgresRepository_CreateErrors(t *testing.T) {
	sqlxMock := newMockRepositories(t)
	defer sqlxMock.CleanTestSqlx()

	sqlxMock.Mock.ExpectQuery("INSERT INTO transactions").WillReturnError(pqErr("23505"))
	_, err := repositories.R().Create(models.TransactionInput{AssetID: uuid.New()})
	assert.Equal(t, models.ErrTransactionDup, err)

	sqlxMock.Mock.ExpectQuery("INSERT INTO transactions").WillReturnError(pqErr("23503"))
	_, err = repositories.R().Create(models.TransactionInput{AssetID: uuid.New()})
	assert.Equal(t, models.ErrAssetInvalid, err)

	sqlxMock.Mock.ExpectExec("UPDATE transactions").WillReturnError(pqErr("23505"))
	assert.Equal(t, models.ErrTransactionDup, repositories.R().Update(models.TransactionInput{AssetID: uuid.New()}))
}

func TestPostgresRepository_Get_Decimals(t *testing.T) {
	sqlxMock := newMockRepositories(t)
	defer sqlxMock.CleanTestSqlx()

	sqlxMock.Mock.ExpectQuery("SELECT").WillReturnRows(transactionRows(1))
	transaction, found, err := repositories.R().Get(uuid.New())
	assert.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "0.00012345", transaction.Quantity.String())
	assert.Equal(t, "BTC", transaction.Asset.Symbol)
	assert.Equal(t, "broker", transaction.Broker.Name)
	assert.Equal(t, "notes", *transaction.Notes)
	assert.Nil(t, transaction.ExternalID)
}

func TestPostgresRepository_List(t *testing.T) {
	from := time.Now().AddDate(-1, 0, 0)
	to := time.Now()
	fullFilter := models.TransactionFilter{
		UserID:    uuid.New(),
		BrokerIDs: []uuid.UUID{uuid.New()},
		AssetIDs:  []uuid.UUID{uuid.New()},
		Types:     []models.TransactionType{models.BUY, models.SELL},
		Currency:  "EUR",
		From:      &from,
		To:        &to,
		Search:    "50%_off",
		Sort:      "-price",
		Page:      2,
		PageSize:  10,
	}
	minAmount, maxAmount := decimal.NewFromInt(10), decimal.NewFromInt(1000)
	originFilter := models.TransactionFilter{
		UserID:     uuid.New(),
		Currencies: []string{"EUR", "USD"},
		Sources:    []models.TransactionSource{models.SourceCSV, models.SourceAPI},
		MinAmount:  &minAmount,
		MaxAmount:  &maxAmount,
		SyncRunID:  uuid.New(),
		ImportID:   uuid.New(),
		Page:       1,
		PageSize:   10,
	}

	tests := []struct {
		name        string
		filter      models.TransactionFilter
		mockSetup   func(m sqlxmock.Sqlmock)
		expectErr   error
		expectCount int
		expectTotal int64
	}{
		{
			name:      "invalid sort",
			filter:    models.TransactionFilter{Sort: "id; DROP TABLE"},
			mockSetup: func(m sqlxmock.Sqlmock) {},
			expectErr: models.ErrSortInvalid,
		},
		{
			name:   "count error",
			filter: models.TransactionFilter{Page: 1, PageSize: 25},
			mockSetup: func(m sqlxmock.Sqlmock) {
				m.ExpectQuery("SELECT COUNT").WillReturnError(errors.New("error"))
			},
			expectErr: errors.New("error"),
		},
		{
			name:   "empty",
			filter: models.TransactionFilter{Page: 1, PageSize: 25},
			mockSetup: func(m sqlxmock.Sqlmock) {
				m.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(0))
			},
		},
		{
			name:   "page error",
			filter: models.TransactionFilter{Page: 1, PageSize: 25},
			mockSetup: func(m sqlxmock.Sqlmock) {
				m.ExpectQuery("SELECT COUNT").WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(3))
				m.ExpectQuery("ORDER BY t.date DESC").WillReturnError(errors.New("error"))
			},
			expectErr: errors.New("error"),
		},
		{
			name:   "full filter",
			filter: fullFilter,
			mockSetup: func(m sqlxmock.Sqlmock) {
				where := `WHERE t.user_id = \$1 AND t.broker_id = ANY\(\$2::uuid\[\]\) AND t.asset_id = ANY\(\$3::uuid\[\]\) AND t.transaction_type = ANY\(\$4::text\[\]\) AND t.currency = \$5 AND t.date >= \$6 AND t.date <= \$7 AND \(a.symbol ILIKE \$8 OR a.name ILIKE \$8 OR a.isin ILIKE \$8 OR t.notes ILIKE \$8 OR t.external_id ILIKE \$8\)`
				m.ExpectQuery("SELECT COUNT.*"+where).
					WithArgs(fullFilter.UserID, sqlxmock.AnyArg(), sqlxmock.AnyArg(), sqlxmock.AnyArg(), "EUR", sqlxmock.AnyArg(), sqlxmock.AnyArg(), `%50\%\_off%`).
					WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(12))
				m.ExpectQuery(where + ` ORDER BY t.price DESC, t.date DESC, t.id DESC LIMIT \$9 OFFSET \$10`).
					WillReturnRows(transactionRows(2))
			},
			expectCount: 2,
			expectTotal: 12,
		},
		{
			name:   "multi-value, amount and origin filters",
			filter: originFilter,
			mockSetup: func(m sqlxmock.Sqlmock) {
				where := `WHERE t.user_id = \$1 AND t.currency = ANY\(\$2::text\[\]\) AND t.source = ANY\(\$3::text\[\]\) AND t.price >= \$4 AND t.price <= \$5 AND t.sync_run_id = \$6 AND t.import_id = \$7`
				m.ExpectQuery("SELECT COUNT.*"+where).
					WithArgs(originFilter.UserID, sqlxmock.AnyArg(), sqlxmock.AnyArg(), sqlxmock.AnyArg(), sqlxmock.AnyArg(),
						originFilter.SyncRunID, originFilter.ImportID).
					WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(1))
				m.ExpectQuery(`LEFT JOIN imports AS i ON t.import_id = i.id ` + where).
					WillReturnRows(transactionRows(1))
			},
			expectCount: 1,
			expectTotal: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sqlxMock := newMockRepositories(t)
			defer sqlxMock.CleanTestSqlx()
			tt.mockSetup(sqlxMock.Mock)

			transactions, total, err := repositories.R().List(tt.filter)
			if tt.expectErr != nil {
				assert.EqualError(t, err, tt.expectErr.Error())
				return
			}
			assert.NoError(t, err)
			assert.Len(t, transactions, tt.expectCount)
			assert.Equal(t, tt.expectTotal, total)
			assert.NoError(t, sqlxMock.Mock.ExpectationsWereMet())
		})
	}
}

var assetColumns = []string{"id", "symbol", "name", "type", "isin", "quote_currency", "exchange", "price_source",
	"price_source_id", "last_price_date", "created_at", "updated_at"}

func assetRows(n int) *sqlxmock.Rows {
	rows := sqlxmock.NewRows(assetColumns)
	for i := 0; i < n; i++ {
		rows.AddRow(uuid.New(), "AAPL", "Apple", "stock", "US0378331005", "USD", "NMS", "yahoo", "AAPL", time.Now(),
			time.Now(), time.Now())
	}
	return rows
}

func TestPostgresAssetRepository(t *testing.T) {
	sqlxMock := newMockRepositories(t)
	defer sqlxMock.CleanTestSqlx()
	m := sqlxMock.Mock
	input := models.AssetInput{Symbol: "AAPL", Name: "Apple", Type: models.AssetStock}

	// Create
	m.ExpectQuery("INSERT INTO assets").WillReturnRows(sqlxmock.NewRows([]string{"id"}).AddRow(uuid.New()))
	id, err := repositories.A().Create(input)
	assert.NoError(t, err)
	assert.NotEqual(t, uuid.Nil, id)
	m.ExpectQuery("INSERT INTO assets").WillReturnError(pqErr("23505"))
	_, err = repositories.A().Create(input)
	assert.Equal(t, models.ErrAssetExists, err)
	m.ExpectQuery("INSERT INTO assets").WillReturnError(errors.New("error"))
	_, err = repositories.A().Create(input)
	assert.Error(t, err)

	// Get
	m.ExpectQuery("SELECT (.+) FROM assets WHERE id").WillReturnRows(assetRows(1))
	asset, found, err := repositories.A().Get(uuid.New())
	assert.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "US0378331005", *asset.ISIN)
	m.ExpectQuery("SELECT (.+) FROM assets WHERE id").WillReturnError(errors.New("error"))
	_, _, err = repositories.A().Get(uuid.New())
	assert.Error(t, err)

	// Update
	m.ExpectExec("UPDATE assets").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repositories.A().Update(uuid.New(), input))
	m.ExpectExec("UPDATE assets").WillReturnError(pqErr("23505"))
	assert.Equal(t, models.ErrAssetExists, repositories.A().Update(uuid.New(), input))
	m.ExpectExec("UPDATE assets").WillReturnError(errors.New("error"))
	assert.Error(t, repositories.A().Update(uuid.New(), input))

	// SetPriceMapping (only an asset without mapping)
	m.ExpectExec("UPDATE assets SET quote_currency .* price_source = 'none'").WillReturnResult(sqlxmock.NewResult(0, 1))
	updated, err := repositories.A().SetPriceMapping(uuid.New(), input)
	assert.NoError(t, err)
	assert.True(t, updated)
	m.ExpectExec("UPDATE assets SET quote_currency").WillReturnResult(sqlxmock.NewResult(0, 0))
	updated, err = repositories.A().SetPriceMapping(uuid.New(), input)
	assert.NoError(t, err)
	assert.False(t, updated)
	m.ExpectExec("UPDATE assets SET quote_currency").WillReturnError(errors.New("error"))
	_, err = repositories.A().SetPriceMapping(uuid.New(), input)
	assert.Error(t, err)

	// Delete
	m.ExpectExec("DELETE FROM assets").WillReturnResult(sqlxmock.NewResult(0, 1))
	assert.NoError(t, repositories.A().Delete(uuid.New()))
	m.ExpectExec("DELETE FROM assets").WillReturnError(pqErr("23503"))
	assert.Equal(t, models.ErrAssetInUse, repositories.A().Delete(uuid.New()))
	m.ExpectExec("DELETE FROM assets").WillReturnError(errors.New("error"))
	assert.Error(t, repositories.A().Delete(uuid.New()))

	// List
	m.ExpectQuery(`SELECT COUNT\(\*\) FROM assets WHERE \(symbol ILIKE \$1 OR name ILIKE \$1 OR isin ILIKE \$1\) AND type = \$2`).
		WithArgs("%app%", models.AssetStock).
		WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(1))
	m.ExpectQuery(`ORDER BY symbol ASC, name ASC, id ASC LIMIT \$3 OFFSET \$4`).WillReturnRows(assetRows(1))
	assets, total, err := repositories.A().List(models.AssetFilter{Search: "app", Type: models.AssetStock, Page: 1, PageSize: 20})
	assert.NoError(t, err)
	assert.Len(t, assets, 1)
	assert.Equal(t, int64(1), total)

	m.ExpectQuery(`SELECT COUNT\(\*\) FROM assets$`).WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(0))
	assets, total, err = repositories.A().List(models.AssetFilter{Page: 1, PageSize: 20})
	assert.NoError(t, err)
	assert.Empty(t, assets)
	assert.Zero(t, total)

	m.ExpectQuery(`SELECT COUNT`).WillReturnError(errors.New("error"))
	_, _, err = repositories.A().List(models.AssetFilter{Page: 1, PageSize: 20})
	assert.Error(t, err)

	m.ExpectQuery(`SELECT COUNT`).WillReturnRows(sqlxmock.NewRows([]string{"count"}).AddRow(1))
	m.ExpectQuery(`ORDER BY`).WillReturnError(errors.New("error"))
	_, _, err = repositories.A().List(models.AssetFilter{Page: 1, PageSize: 20})
	assert.Error(t, err)

	assert.NoError(t, m.ExpectationsWereMet())
}

func TestPostgresRepository_StatsRows(t *testing.T) {
	to := time.Now()
	columns := []string{"date", "transaction_type", "quantity", "price", "fee", "currency", "fee_currency",
		"broker_id", "broker_name", "asset_id", "asset_symbol", "asset_name", "asset_type"}

	tests := []struct {
		name      string
		filter    models.TransactionStatsFilter
		mockSetup func(m sqlxmock.Sqlmock)
		expectErr bool
		expectLen int
	}{
		{
			name:   "query error",
			filter: models.TransactionStatsFilter{UserID: uuid.New()},
			mockSetup: func(m sqlxmock.Sqlmock) {
				m.ExpectQuery("SELECT t.date").WillReturnError(errors.New("error"))
			},
			expectErr: true,
		},
		{
			name:   "success with filters",
			filter: models.TransactionStatsFilter{UserID: uuid.New(), BrokerIDs: []uuid.UUID{uuid.New()}, To: &to},
			mockSetup: func(m sqlxmock.Sqlmock) {
				rows := sqlxmock.NewRows(columns).
					AddRow(time.Now(), "BUY", "0.5", "19.5", "0.1", "EUR", "EUR", uuid.New(), "broker", uuid.New(), "BTC", "Bitcoin", "crypto").
					AddRow(time.Now(), "SELL", "0.25", "12", "0", "EUR", "EUR", uuid.New(), "broker", uuid.New(), "BTC", "Bitcoin", "crypto")
				m.ExpectQuery("t.broker_id = ANY.*t.date <=.*ORDER BY t.date ASC").WillReturnRows(rows)
			},
			expectLen: 2,
		},
		{
			name:   "success without rows",
			filter: models.TransactionStatsFilter{UserID: uuid.New()},
			mockSetup: func(m sqlxmock.Sqlmock) {
				m.ExpectQuery("SELECT t.date").WillReturnRows(sqlxmock.NewRows(columns))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sqlxMock := newMockRepositories(t)
			defer sqlxMock.CleanTestSqlx()
			tt.mockSetup(sqlxMock.Mock)

			rows, err := repositories.R().StatsRows(tt.filter)
			if tt.expectErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
			assert.Len(t, rows, tt.expectLen)
			if tt.expectLen > 0 {
				assert.Equal(t, "0.5", rows[0].Quantity.String())
				assert.Equal(t, models.SELL, rows[1].Type)
				assert.Equal(t, "BTC", rows[0].AssetSymbol)
				assert.Equal(t, "broker", rows[0].BrokerName)
			}
			assert.NoError(t, sqlxMock.Mock.ExpectationsWereMet())
		})
	}
}
