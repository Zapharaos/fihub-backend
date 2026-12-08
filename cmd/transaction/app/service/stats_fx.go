package service

import (
	"context"
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

// statsConversion reports what the conversion did
type statsConversion struct {
	converted bool  // at least one amount was converted
	missing   int64 // rows left out because no rate was available for their currency
}

// availableStatsCurrencies returns the sorted currencies found in the rows
func availableStatsCurrencies(rows []models.TransactionStatsRow) []string {
	_, available := selectStatsCurrency(rows, "")
	return available
}

// ConvertStatsRows expresses every row in the target currency, at the exchange rate of the day of each row.
// Rows whose currency has no rate are left out (and counted): nothing is ever valued at an invented rate.
// A fee in another currency than the operation is converted at its own rate (dropped when no rate exists).
func ConvertStatsRows(ctx context.Context, rows []models.TransactionStatsRow, target string, rates fx.Service) ([]models.TransactionStatsRow, statsConversion) {
	var conversion statsConversion

	// Days needed for each foreign currency
	daysByCurrency := map[string][]time.Time{}
	need := func(currency string, date time.Time) {
		if currency != "" && currency != target {
			daysByCurrency[currency] = append(daysByCurrency[currency], date)
		}
	}
	for _, row := range rows {
		need(row.Currency, row.Date)
		if row.FeeCurrency != "" && row.Fee.IsPositive() {
			need(row.FeeCurrency, row.Date)
		}
	}

	// One lookup per currency (sorted for determinism)
	currencies := make([]string, 0, len(daysByCurrency))
	for currency := range daysByCurrency {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)
	table := map[string]map[string]decimal.Decimal{}
	for _, currency := range currencies {
		if rates == nil {
			break
		}
		found, err := rates.Rates(ctx, currency, target, daysByCurrency[currency])
		if err != nil {
			zap.L().Warn("Cannot resolve the exchange rates", zap.String("from", currency), zap.String("to", target), zap.Error(err))
			continue
		}
		table[currency] = found
	}
	rateOf := func(currency string, date time.Time) (decimal.Decimal, bool) {
		if currency == target {
			return decimal.NewFromInt(1), true
		}
		rate, ok := table[currency][fx.Day(date).Format(fx.DateLayout)]
		return rate, ok
	}

	converted := make([]models.TransactionStatsRow, 0, len(rows))
	for _, row := range rows {
		rate, ok := rateOf(row.Currency, row.Date)
		if !ok {
			conversion.missing++
			continue
		}
		if row.Currency != target {
			conversion.converted = true
			row.Price = row.Price.Mul(rate)
		}

		feeCurrency := row.FeeCurrency
		if feeCurrency == "" {
			feeCurrency = row.Currency
		}
		switch {
		case feeCurrency == row.Currency:
			if row.Currency != target {
				row.Fee = row.Fee.Mul(rate)
			}
		default:
			if feeRate, ok := rateOf(feeCurrency, row.Date); ok {
				row.Fee = row.Fee.Mul(feeRate)
			} else {
				row.Fee = decimal.Zero
			}
		}
		row.Currency, row.FeeCurrency = target, target
		converted = append(converted, row)
	}
	return converted, conversion
}
