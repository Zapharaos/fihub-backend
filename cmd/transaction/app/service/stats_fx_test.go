package service

import (
	"context"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

// fakeRates serves fixed rates by currency and day
type fakeRates map[string]map[string]string

func (f fakeRates) Rates(_ context.Context, from, _ string, days []time.Time) (map[string]decimal.Decimal, error) {
	result := map[string]decimal.Decimal{}
	for _, d := range days {
		key := fx.Day(d).Format(fx.DateLayout)
		if rate, ok := f[from][key]; ok {
			result[key] = decimal.RequireFromString(rate)
		}
	}
	return result, nil
}

func fxRow(date, currency, price, fee, feeCurrency string) models.TransactionStatsRow {
	d, _ := time.Parse(fx.DateLayout, date)
	return models.TransactionStatsRow{
		Date: d, Type: models.BUY, Quantity: decimal.NewFromInt(1), Price: decimal.RequireFromString(price),
		Fee: decimal.RequireFromString(fee), Currency: currency, FeeCurrency: feeCurrency,
		BrokerID: uuid.New(), AssetID: uuid.New(), AssetSymbol: "X",
	}
}

// TestConvertStatsRows tests the conversion at the daily rate of each transaction
func TestConvertStatsRows(t *testing.T) {
	rates := fakeRates{"USD": {"2025-01-03": "0.9", "2025-02-03": "0.5"}, "GBP": {"2025-01-03": "1.2"}}
	rows := []models.TransactionStatsRow{
		fxRow("2025-01-03", "EUR", "100", "1", "EUR"), // already in the target currency
		fxRow("2025-01-03", "USD", "100", "2", "USD"), // converted, fee at the same rate
		fxRow("2025-02-03", "USD", "100", "0", "USD"), // another day, another rate
		fxRow("2025-01-03", "EUR", "10", "1", "GBP"),  // fee in another currency, converted at its own rate
		fxRow("2025-01-03", "BTC", "5", "0", "BTC"),   // no rate : left out
		fxRow("2025-01-03", "EUR", "10", "1", "DOGE"), // fee without rate : dropped, row kept
	}

	converted, conversion := ConvertStatsRows(context.Background(), rows, "EUR", rates)

	assert.True(t, conversion.converted)
	assert.Equal(t, int64(1), conversion.missing)
	assert.Len(t, converted, 5)
	for _, row := range converted {
		assert.Equal(t, "EUR", row.Currency)
		assert.Equal(t, "EUR", row.FeeCurrency)
	}
	assert.Equal(t, "100", converted[0].Price.String())
	assert.Equal(t, "90", converted[1].Price.String())
	assert.Equal(t, "1.8", converted[1].Fee.String())
	assert.Equal(t, "50", converted[2].Price.String())
	assert.Equal(t, "1.2", converted[3].Fee.String())
	assert.Equal(t, "0", converted[4].Fee.String())
}

// TestConvertStatsRows_NoRateSource tests that foreign rows are left out without exchange rates
func TestConvertStatsRows_NoRateSource(t *testing.T) {
	rows := []models.TransactionStatsRow{fxRow("2025-01-03", "EUR", "100", "0", "EUR"), fxRow("2025-01-03", "USD", "100", "0", "USD")}
	converted, conversion := ConvertStatsRows(context.Background(), rows, "EUR", nil)
	assert.Len(t, converted, 1)
	assert.False(t, conversion.converted)
	assert.Equal(t, int64(1), conversion.missing)
}

// TestConvertStatsRows_Totals tests the statistics computed on converted rows
func TestConvertStatsRows_Totals(t *testing.T) {
	rates := fakeRates{"USD": {"2025-01-03": "0.9"}}
	rows := []models.TransactionStatsRow{
		fxRow("2025-01-03", "EUR", "100", "0", "EUR"),
		fxRow("2025-01-03", "USD", "100", "0", "USD"),
	}
	converted, _ := ConvertStatsRows(context.Background(), rows, "EUR", rates)
	stats := ComputeTransactionStats(converted, models.TransactionStatsFilter{}, "EUR", time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC))
	assert.Equal(t, "190", stats.Totals.TotalInvested)
	assert.Equal(t, "EUR", stats.Currency)
}
