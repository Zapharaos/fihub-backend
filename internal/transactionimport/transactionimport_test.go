package transactionimport

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

const exportCSV = "date,type,broker,asset symbol,asset name,isin,quantity,price_unit,price,currency,fee,fee_currency,source,notes\n" +
	"2024-01-15T10:30:00Z,BUY,Degiro,AAPL,Apple Inc.,US0378331005,2,100,200,USD,1.5,EUR,manual,first\n" +
	"2024-02-01,SELL,Degiro,AAPL,Apple Inc.,,1,,110,USD,,,csv,\n"

func TestRead_CSV(t *testing.T) {
	sheet, err := Read([]byte(exportCSV), "export.csv")
	require.NoError(t, err)
	assert.Len(t, sheet.Headers, 14)
	assert.Len(t, sheet.Rows, 2)

	// French spreadsheets: semicolon separator, BOM and blank rows
	sheet, err = Read([]byte("\xEF\xBB\xBFdate;type;broker;asset;price\n15/01/2024;achat;Degiro;AAPL;1 149,99\n;;;;\n"), "x.txt")
	require.NoError(t, err)
	assert.Equal(t, []string{"date", "type", "broker", "asset", "price"}, sheet.Headers)
	assert.Len(t, sheet.Rows, 1)
}

func TestRead_Errors(t *testing.T) {
	_, err := Read([]byte("a"), "file.pdf")
	assert.ErrorIs(t, err, ErrUnsupportedFormat)
	_, err = Read(nil, "file.csv")
	assert.ErrorIs(t, err, ErrEmptyFile)
	_, err = Read([]byte("a,b\n\xff\xfe,1\n"), "file.csv")
	assert.ErrorIs(t, err, ErrNotUTF8)
	_, err = Read([]byte("not an xlsx"), "file.xlsx")
	assert.ErrorIs(t, err, ErrUnsupportedFormat)

	var big bytes.Buffer
	big.WriteString("a\n")
	for i := 0; i <= MaxRows; i++ {
		fmt.Fprintf(&big, "%d\n", i+1)
	}
	_, err = Read(big.Bytes(), "file.csv")
	assert.ErrorIs(t, err, ErrTooManyRows)
}

func TestRead_XLSX(t *testing.T) {
	f := excelize.NewFile()
	sheetName := f.GetSheetName(0)
	require.NoError(t, f.SetSheetRow(sheetName, "A1", &[]any{"date", "type", "broker", "asset_symbol", "quantity", "price"}))
	require.NoError(t, f.SetSheetRow(sheetName, "A2", &[]any{45306.5, "BUY", "Degiro", "AAPL", 2, 12.5}))
	buffer, err := f.WriteToBuffer()
	require.NoError(t, err)

	sheet, err := Read(buffer.Bytes(), "file.XLSX")
	require.NoError(t, err)
	require.Len(t, sheet.Rows, 1)

	rows := ParseRows(sheet, MapColumns(sheet.Headers))
	require.Len(t, rows, 1)
	assert.Empty(t, rows[0].Errors)
	assert.Equal(t, "2024-01-15T12:00:00Z", rows[0].Date)
}

func TestMapColumns(t *testing.T) {
	sheet, _ := Read([]byte(exportCSV), "export.csv")
	mapping := MapColumns(sheet.Headers)
	assert.Empty(t, mapping.Missing)
	assert.Equal(t, FieldAssetSymbol, mapping.ByIndex[3])
	assert.Equal(t, Field(""), mapping.Columns[12].Field, "source is not importable")

	// French labels and synonyms
	mapping = MapColumns([]string{"Date", "Opération", "Courtier", "Symbole", "Quantité", "Prix", "Frais", "Devise", "Prix"})
	assert.Empty(t, mapping.Missing)
	assert.Equal(t, Field(""), mapping.Columns[8].Field, "the first column matching a field wins")

	// Missing required columns
	mapping = MapColumns([]string{"date", "foo"})
	assert.ElementsMatch(t, []Field{FieldType, FieldBroker, FieldPrice, FieldAssetSymbol}, mapping.Missing)

	// The ISIN identifies the asset
	mapping = MapColumns([]string{"date", "type", "broker", "price", "isin"})
	assert.Empty(t, mapping.Missing)
}

func TestParseRows(t *testing.T) {
	sheet, _ := Read([]byte(exportCSV), "export.csv")
	rows := ParseRows(sheet, MapColumns(sheet.Headers))
	require.Len(t, rows, 2)

	first := rows[0]
	assert.Empty(t, first.Errors)
	assert.Equal(t, 2, first.Line)
	assert.Equal(t, models.BUY, first.Input.Type)
	assert.Equal(t, "Degiro", first.BrokerName)
	assert.Equal(t, "AAPL", first.Asset.Symbol)
	assert.Equal(t, "US0378331005", first.Asset.ISIN)
	assert.Equal(t, "200", first.Input.Price.String())
	assert.Equal(t, "100", first.Input.PriceUnit.Decimal.String())
	assert.Equal(t, "USD", first.Input.Currency)
	assert.Equal(t, "EUR", first.Input.FeeCurrency)
	assert.Equal(t, models.SourceCSV, first.Input.Source)
	assert.Equal(t, "first", *first.Input.Notes)
	assert.True(t, first.Input.Date.Equal(time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)))

	second := rows[1]
	assert.Empty(t, second.Errors)
	assert.Equal(t, "USD", second.Input.FeeCurrency, "the fee currency defaults to the currency")
	assert.Equal(t, "110", second.Input.PriceUnit.Decimal.String(), "the unit price is computed")
}

func TestParseRows_Errors(t *testing.T) {
	csvData := "date,type,broker,asset_symbol,quantity,price,currency\n" +
		"not a date,BUY,Degiro,AAPL,1,10,EUR\n" + // date
		"2024-01-01,hold,Degiro,AAPL,1,10,EUR\n" + // type
		"2024-01-01,BUY,,AAPL,1,10,EUR\n" + // broker
		"2024-01-01,BUY,Degiro,,1,10,EUR\n" + // asset
		"2024-01-01,BUY,Degiro,AAPL,abc,10,EUR\n" + // quantity
		"2024-01-01,BUY,Degiro,AAPL,1,,EUR\n" + // price
		"2024-01-01,BUY,Degiro,AAPL,0,10,EUR\n" + // buy without quantity
		"2024-01-01,BUY,Degiro,AAPL,1,-10,EUR\n" + // negative price
		"2024-01-01,BUY,Degiro,AAPL,1,10,E\n" + // currency
		"2999-01-01,BUY,Degiro,AAPL,1,10,EUR\n" + // future
		"2024-01-01,DIVIDEND,Degiro,AAPL,,5,EUR\n" // valid without quantity
	sheet, err := Read([]byte(csvData), "x.csv")
	require.NoError(t, err)
	rows := ParseRows(sheet, MapColumns(sheet.Headers))

	expected := []RowError{
		{FieldDate, "date-invalid"}, {FieldType, "type-invalid"}, {FieldBroker, "broker-required"},
		{FieldAssetSymbol, "asset-required"}, {FieldQuantity, "amount-invalid"}, {FieldPrice, "amount-invalid"},
		{FieldQuantity, "quantity-invalid"}, {FieldPrice, "price-invalid"}, {FieldCurrency, "currency-invalid"},
		{FieldDate, "date-invalid"},
	}
	require.Len(t, rows, len(expected)+1)
	for i, e := range expected {
		assert.Equal(t, []RowError{e}, rows[i].Errors, "row %d", i+2)
	}
	assert.Empty(t, rows[len(expected)].Errors)
}

func TestParseDecimal(t *testing.T) {
	tests := map[string]string{
		"1149.99": "1149.99", "1149,99": "1149.99", "1 149,99 €": "1149.99", "1,149.99": "1149.99", "1.149,99": "1149.99",
		"$1,149.99": "1149.99", "-5": "-5", "1,149": "1149", "1.149.000": "1149000", "0,00012345": "0.00012345", "1e-8": "0.00000001",
	}
	for raw, want := range tests {
		got, err := parseDecimal(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got.String(), raw)
	}
	for _, raw := range []string{"", "-", "abc", "1.2.3,4,5"} {
		_, err := parseDecimal(raw)
		assert.Error(t, err, raw)
	}
}

func TestParseDate(t *testing.T) {
	tests := map[string]time.Time{
		"2024-01-15":                time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC),
		"2024-01-15T10:30:00Z":      time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC),
		"2024-01-15 10:30:00":       time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC),
		"15/01/2024":                time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC),
		"15/01/2024 08:15":          time.Date(2024, 1, 15, 8, 15, 0, 0, time.UTC),
		"15.01.2024":                time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC),
		"45306":                     time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC),
		"2024-01-15T10:30:00+02:00": time.Date(2024, 1, 15, 8, 30, 0, 0, time.UTC),
	}
	for raw, want := range tests {
		got, err := parseDate(raw)
		require.NoError(t, err, raw)
		assert.True(t, got.Equal(want), "%s: %s", raw, got)
	}
	got, err := parseDate("  ")
	assert.NoError(t, err)
	assert.True(t, got.IsZero())
	for _, raw := range []string{"yesterday", "2024", "32/01/2024", "1"} {
		_, err := parseDate(raw)
		assert.Error(t, err, raw)
	}
}

func TestExternalID(t *testing.T) {
	csvData := "date,type,broker,asset_symbol,quantity,price\n" +
		"2024-01-01,BUY,Degiro,AAPL,1,10\n2024-01-01,BUY,Degiro,AAPL,1,10\n2024-01-02,BUY,Degiro,AAPL,1,10\n"
	sheet, _ := Read([]byte(csvData), "x.csv")
	rows := ParseRows(sheet, MapColumns(sheet.Headers))
	brokerID := uuid.New()

	a, b, c := ExternalIDFor(rows[0], brokerID), ExternalIDFor(rows[1], brokerID), ExternalIDFor(rows[2], brokerID)
	assert.Equal(t, 0, rows[0].Occurrence)
	assert.Equal(t, 1, rows[1].Occurrence)
	assert.NotEqual(t, a, b, "identical rows of a file are distinct transactions")
	assert.NotEqual(t, a, c)
	assert.Contains(t, a, "csv:")

	// Importing the same file again yields the same ids (duplicates)
	again := ParseRows(sheet, MapColumns(sheet.Headers))
	assert.Equal(t, a, ExternalIDFor(again[0], brokerID))
	assert.NotEqual(t, a, ExternalIDFor(again[0], uuid.New()), "the id depends on the broker")

	// An explicit external id wins
	withID := rows[0]
	withID.ExternalID = "order-42"
	assert.Equal(t, "order-42", ExternalIDFor(withID, brokerID))
}

func TestParseDecimal_LeadingZeroIsDecimal(t *testing.T) {
	for raw, want := range map[string]string{"0,125": "0.125", "-0,125": "-0.125", "1,125": "1125", "12,5": "12.5"} {
		got, err := parseDecimal(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, got.String(), raw)
	}
}
