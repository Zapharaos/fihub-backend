package compute

import (
	"context"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRates returns a constant rate for every pair and day requested
type fakeRates struct {
	requested []string
}

func (f *fakeRates) Rates(_ context.Context, from, to string, days []time.Time) (map[string]decimal.Decimal, error) {
	f.requested = append(f.requested, from+"/"+to)
	out := map[string]decimal.Decimal{}
	for _, d := range days {
		out[d.Format(portfolio.DateLayout)] = decimal.RequireFromString("0.5")
	}
	return out, nil
}

func TestRun(t *testing.T) {
	repo := repositories.NewMemory()
	user, account, stock, usdt := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	day := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	repo.Data[user] = repositories.Inputs{
		Accounts: []portfolio.Account{{ID: account, Type: models.AccountTypeExchange}},
		Assets: []portfolio.Asset{{ID: stock, Symbol: "AAPL", Type: models.AssetStock, QuoteCurrency: "USD"},
			{ID: usdt, Symbol: "USDT", Type: models.AssetCrypto}},
		Txs: []portfolio.Tx{
			{ID: uuid.New(), AccountID: account, AssetID: stock, Date: day, Type: models.BUY,
				Quantity: decimal.NewFromInt(1), Price: decimal.NewFromInt(100), Currency: "USD"},
			{ID: uuid.New(), AccountID: account, AssetID: usdt, Date: day, Type: models.BUY,
				Quantity: decimal.NewFromInt(10), Price: decimal.NewFromInt(10), Currency: "USD"},
			{ID: uuid.New(), AccountID: account, AssetID: stock, Date: day.Add(time.Hour), Type: models.BUY,
				Quantity: decimal.RequireFromString("0.1"), Price: decimal.NewFromInt(10), Currency: "USDT"},
		},
	}
	repo.CloseRows = []repositories.Close{{AssetID: usdt, Date: day, Close: decimal.NewFromInt(1), Currency: "USD"}}
	rates := &fakeRates{}
	result, inputs, err := Run(context.Background(), repo, rates, user, "EUR", day, day)
	require.NoError(t, err)
	assert.Len(t, inputs.Txs, 3)
	assert.Equal(t, []string{"USD/EUR"}, rates.requested, "only the fiat currencies are requested")
	require.Len(t, result.Accounts, 1)
	// AAPL (no close): 1.1 units at the last unit price 100 USDT, USDT at 1 USD, USD at 0.5 = 55; USDT: 10 at 1 USD = 5
	assert.True(t, decimal.NewFromInt(60).Equal(result.Accounts[0].MarketValue), result.Accounts[0].MarketValue.String())
	assert.Empty(t, result.Warnings, "USDT amounts are converted through the USDT close: %v", result.Warnings)

	// no transaction
	result, _, err = Run(context.Background(), repo, rates, uuid.New(), "EUR", day, day)
	require.NoError(t, err)
	assert.Empty(t, result.Accounts)
	assert.True(t, FirstDay(nil).IsZero())
}
