package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

func TestTransactionTypeIsValid(t *testing.T) {
	for _, tt := range TransactionTypes {
		ok, err := tt.IsValid()
		assert.True(t, ok, tt)
		assert.NoError(t, err)
	}
	ok, err := TransactionType("INVALID").IsValid()
	assert.False(t, ok)
	assert.Equal(t, errTypeInvalid, err)
}

func TestTransactionSourceIsValid(t *testing.T) {
	assert.True(t, SourceManual.IsValid())
	assert.True(t, SourceCSV.IsValid())
	assert.True(t, SourceAPI.IsValid())
	assert.False(t, TransactionSource("other").IsValid())
}

func TestIsValidCurrency(t *testing.T) {
	for _, c := range []string{"EUR", "USD", "USDT", "BTC", "1INCH"} {
		assert.True(t, IsValidCurrency(c), c)
	}
	for _, c := range []string{"", "E", "eur", "EU R", "ABCDEFGHIJK"} {
		assert.False(t, IsValidCurrency(c), c)
	}
	assert.Equal(t, "EUR", NormalizeCurrency(" eur "))
}

func TestIsValidTransactionSort(t *testing.T) {
	for _, s := range []string{"date", "-date", "price", "-price", "quantity", "-quantity", "asset", "-asset"} {
		assert.True(t, IsValidTransactionSort(s), s)
	}
	for _, s := range []string{"", "id", "--date", "date;DROP", "fee"} {
		assert.False(t, IsValidTransactionSort(s), s)
	}
}

func TestComputePriceUnit(t *testing.T) {
	assert.True(t, decimal.RequireFromString("39").Equal(ComputePriceUnit(decimal.RequireFromString("19.5"), decimal.RequireFromString("0.5"))))
	assert.True(t, decimal.Zero.Equal(ComputePriceUnit(decimal.RequireFromString("10"), decimal.Zero)))
	assert.True(t, decimal.Zero.Equal(ComputePriceUnit(decimal.RequireFromString("10"), decimal.RequireFromString("-1"))))
}

func validInput() TransactionInput {
	return TransactionInput{
		AccountID: uuid.New(),
		AssetID:   uuid.New(),
		Date:      time.Now().AddDate(0, 0, -1),
		Type:      BUY,
		Quantity:  decimal.RequireFromString("0.5"),
		Price:     decimal.RequireFromString("19.5"),
		Fee:       decimal.Zero,
	}
}

func TestTransactionInputNormalize(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	empty := "  "
	input := validInput()
	input.Date = time.Date(2026, 12, 4, 1, 0, 0, 0, loc)
	input.Currency = "usd"
	input.Notes = &empty
	input.ExternalID = &empty
	input.Normalize()

	assert.Equal(t, time.UTC, input.Date.Location())
	assert.Equal(t, 3, input.Date.Day())
	assert.Equal(t, "USD", input.Currency)
	assert.Equal(t, "USD", input.FeeCurrency)
	assert.Equal(t, SourceManual, input.Source)
	assert.True(t, input.PriceUnit.Valid)
	assert.Equal(t, "39", input.PriceUnit.Decimal.String())
	assert.Nil(t, input.Notes)
	assert.Nil(t, input.ExternalID)

	// defaults and provided price unit
	input = validInput()
	input.FeeCurrency = "btc"
	input.PriceUnit = decimal.NewNullDecimal(decimal.RequireFromString("40"))
	input.Normalize()
	assert.Equal(t, DefaultCurrency, input.Currency)
	assert.Equal(t, "BTC", input.FeeCurrency)
	assert.Equal(t, "40", input.PriceUnit.Decimal.String())

	// zero quantity
	input = validInput()
	input.Type = DIVIDEND
	input.Quantity = decimal.Zero
	input.Normalize()
	assert.True(t, input.PriceUnit.Decimal.IsZero())
}

func TestTransactionInputIsValid(t *testing.T) {
	long := strings.Repeat("é", NotesMaxLength+1)
	longID := strings.Repeat("a", ExternalIDMaxLength+1)
	neg := decimal.RequireFromString("-1")

	tests := []struct {
		name   string
		mutate func(i *TransactionInput)
		err    error
	}{
		{"valid", func(i *TransactionInput) {}, nil},
		{"valid zero quantity", func(i *TransactionInput) { i.Type = INTEREST; i.Quantity = decimal.Zero }, nil},
		{"account", func(i *TransactionInput) { i.AccountID = uuid.Nil }, ErrAccountRequired},
		{"no asset (cash of the currency)", func(i *TransactionInput) { i.AssetID = uuid.Nil }, nil},
		{"date zero", func(i *TransactionInput) { i.Date = time.Time{} }, errDateInvalid},
		{"date future", func(i *TransactionInput) { i.Date = time.Now().Add(DateFutureTolerance + time.Hour) }, errDateInvalid},
		{"time ahead of UTC (local wall clock)", func(i *TransactionInput) { i.Date = time.Now().Add(2 * time.Hour) }, nil},
		{"type", func(i *TransactionInput) { i.Type = "NOPE" }, errTypeInvalid},
		{"quantity", func(i *TransactionInput) { i.Quantity = neg }, errQuantityInvalid},
		{"reverse split", func(i *TransactionInput) { i.Type = SPLIT; i.Quantity = neg }, nil},
		{"split zero quantity", func(i *TransactionInput) { i.Type = SPLIT; i.Quantity = decimal.Zero }, errQuantityInvalid},
		{"price", func(i *TransactionInput) { i.Price = neg }, errPriceInvalid},
		{"price unit", func(i *TransactionInput) { i.PriceUnit = decimal.NewNullDecimal(neg) }, errPriceInvalid},
		{"fee", func(i *TransactionInput) { i.Fee = neg }, errFeeInvalid},
		{"currency", func(i *TransactionInput) { i.Currency = "€" }, errCurrencyInvalid},
		{"fee currency", func(i *TransactionInput) { i.FeeCurrency = "e" }, errCurrencyInvalid},
		{"source", func(i *TransactionInput) { i.Source = "x" }, errSourceInvalid},
		{"external id", func(i *TransactionInput) { i.ExternalID = &longID }, errExternalIDInvalid},
		{"notes", func(i *TransactionInput) { i.Notes = &long }, errNotesInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validInput()
			input.Normalize()
			tt.mutate(&input)
			ok, err := input.IsValid()
			assert.Equal(t, tt.err == nil, ok)
			assert.Equal(t, tt.err, err)
		})
	}
}

func TestTransactionJSON(t *testing.T) {
	// Decimal amounts are strings in JSON, both ways
	var input TransactionInput
	err := json.Unmarshal([]byte(`{"quantity":"0.00012345","price":"19.5","fee":"0","price_unit":null,"date":"2026-12-04T00:00:00Z"}`), &input)
	assert.NoError(t, err)
	assert.Equal(t, "0.00012345", input.Quantity.String())
	assert.False(t, input.PriceUnit.Valid)
	assert.Equal(t, time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC), input.Date)

	b, err := json.Marshal(Transaction{Quantity: decimal.RequireFromString("0.00000001"), Price: decimal.RequireFromString("1e3")})
	assert.NoError(t, err)
	assert.Contains(t, string(b), `"quantity":"0.00000001"`)
	assert.Contains(t, string(b), `"price":"1000"`)
}
