package service

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func cfRow(date string, typ models.TransactionType, price, currency, party string) models.TransactionStatsRow {
	d, _ := time.Parse(time.DateOnly, date)
	return models.TransactionStatsRow{Date: d, Type: typ, Quantity: decimal.RequireFromString(price),
		Price: decimal.RequireFromString(price), Currency: currency, FeeCurrency: currency, Counterparty: party}
}

func TestComputeCashFlow(t *testing.T) {
	filter := models.CashFlowFilter{From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To: time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)}
	rows := []models.TransactionStatsRow{
		cfRow("2026-01-05", models.DEPOSIT, "2000", "EUR", "Employer"),
		cfRow("2026-01-10", models.WITHDRAWAL, "300.50", "EUR", "Supermarket"),
		cfRow("2026-01-12", models.TransferOut, "500", "EUR", ""),
		cfRow("2026-01-12", models.TransferIn, "500", "EUR", ""),
		cfRow("2026-01-31", models.INTEREST, "4.20", "EUR", ""),
		cfRow("2026-03-01", models.FEE, "2", "EUR", "Bank"),
		cfRow("2026-03-02", models.WITHDRAWAL, "100", "EUR", "supermarket"),
		cfRow("2026-03-03", models.DEPOSIT, "50", "USD", "Other currency"),
	}
	flow := ComputeCashFlow(rows, filter, "")
	assert.Equal(t, "EUR", flow.Currency)
	require.Len(t, flow.Months, 3, "continuous months, empty February included")
	assert.Equal(t, models.CashFlowMonth{Month: "2026-01", Income: "2004.2", Expenses: "300.5", Net: "1703.7",
		Interest: "4.2", Fees: "0"}, flow.Months[0])
	assert.Equal(t, models.CashFlowMonth{Month: "2026-02", Income: "0", Expenses: "0", Net: "0", Interest: "0", Fees: "0"},
		flow.Months[1])
	assert.Equal(t, models.CashFlowMonth{Month: "2026-03", Income: "0", Expenses: "102", Net: "-102", Interest: "0", Fees: "2"},
		flow.Months[2])
	assert.Equal(t, "2004.2", flow.Totals.Income)
	assert.Equal(t, "402.5", flow.Totals.Expenses)
	assert.Equal(t, "1601.7", flow.Totals.Net)
	assert.Equal(t, int64(2), flow.TransferCount, "internal transfers are left out")
	require.Len(t, flow.TopCounterparties, 3)
	assert.Equal(t, models.CashFlowCounterparty{Name: "Employer", Income: "2000", Expenses: "0", Count: 1}, flow.TopCounterparties[0])
	assert.Equal(t, models.CashFlowCounterparty{Name: "Supermarket", Income: "0", Expenses: "400.5", Count: 2},
		flow.TopCounterparties[1], "case-insensitive grouping")
}

func TestComputeCashFlow_RequestedCurrency(t *testing.T) {
	filter := models.CashFlowFilter{From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)}
	flow := ComputeCashFlow([]models.TransactionStatsRow{cfRow("2026-01-05", models.DEPOSIT, "10", "USD", "")}, filter, "USD")
	assert.Equal(t, "10", flow.Totals.Income)
	flow = ComputeCashFlow(nil, filter, "")
	assert.Equal(t, "EUR", flow.Currency)
	assert.Len(t, flow.Months, 1)
	assert.Empty(t, flow.TopCounterparties)
}

func TestParseCashFlowRequest(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	user := uuid.New().String()
	f, c, err := parseCashFlowRequest(&transactionpb.GetCashFlowRequest{UserId: user, Currency: "usd"}, now)
	require.NoError(t, err)
	assert.Equal(t, "USD", c)
	assert.Equal(t, time.Date(2025, 7, 1, 0, 0, 0, 0, time.UTC), f.From, "12 months by default")
	assert.Equal(t, uuid.Nil, f.AccountID)

	bad := "x"
	_, _, err = parseCashFlowRequest(&transactionpb.GetCashFlowRequest{UserId: user, AccountId: &bad}, now)
	assert.Error(t, err)
	_, _, err = parseCashFlowRequest(&transactionpb.GetCashFlowRequest{UserId: user,
		From: timestamppb.New(now), To: timestamppb.New(now.AddDate(0, -1, 0))}, now)
	assert.Error(t, err)
	_, _, err = parseCashFlowRequest(&transactionpb.GetCashFlowRequest{UserId: "nope"}, now)
	assert.Error(t, err)
}
