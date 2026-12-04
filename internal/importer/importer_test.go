package importer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
)

func readFixture(t *testing.T, name string) Table {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	table, err := ReadTable(name, data)
	require.NoError(t, err)
	return table
}

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func convertFixture(t *testing.T, name, expectedPreset string) []Row {
	t.Helper()
	table := readFixture(t, name)
	preset, ok := DetectPreset(table.Headers)
	require.True(t, ok, "preset not detected")
	require.Equal(t, expectedPreset, preset.Info.ID)
	return Convert(table, preset, Options{DefaultCurrency: "EUR"})
}

func TestBinanceTrades(t *testing.T) {
	rows := convertFixture(t, "binance_trades.csv", PresetBinanceTrades)
	require.Len(t, rows, 3)

	r := rows[0]
	assert.Equal(t, 2, r.Line)
	assert.Empty(t, r.Errors)
	n := r.Transaction
	assert.Equal(t, time.Date(2024, 1, 15, 10, 23, 45, 0, time.UTC), n.Date)
	assert.Equal(t, models.BUY, n.Type)
	assert.Equal(t, "BTC", n.AssetSymbol)
	assert.True(t, dec("0.0012").Equal(n.Quantity))
	assert.True(t, dec("50.4006").Equal(n.Price))
	assert.True(t, dec("42000.5").Equal(n.PriceUnit.Decimal))
	assert.Equal(t, "USDT", n.Currency)
	assert.Equal(t, "BTC", n.FeeCurrency)
	assert.Len(t, r.ExternalID, 64)

	assert.Equal(t, models.SELL, rows[1].Transaction.Type)
	assert.Equal(t, "BNB", rows[1].Transaction.FeeCurrency)
	assert.Equal(t, []string{ErrCodeType}, rows[2].Errors)
}

func TestBinanceTradesLegacy(t *testing.T) {
	rows := convertFixture(t, "binance_trades_legacy.csv", PresetBinanceTrades)
	require.Len(t, rows, 1)
	n := rows[0].Transaction
	assert.Empty(t, rows[0].Errors)
	assert.Equal(t, "BNB", n.AssetSymbol)
	assert.Equal(t, "BTC", n.Currency)
	assert.True(t, dec("2").Equal(n.Quantity))
	assert.True(t, dec("0.0098").Equal(n.Price))
	assert.Equal(t, "BNB", n.FeeCurrency)
}

func TestBinanceTransactions(t *testing.T) {
	rows := convertFixture(t, "binance_transactions.csv", PresetBinanceTransactions)
	require.Len(t, rows, 7)
	types := []models.TransactionType{models.DEPOSIT, models.BUY, models.SELL, models.FEE, models.StakingReward, models.StakingReward}
	for i, typ := range types {
		assert.Empty(t, rows[i].Errors, "line %d", rows[i].Line)
		assert.Equal(t, typ, rows[i].Transaction.Type, "line %d", rows[i].Line)
	}
	assert.True(t, dec("420.5").Equal(rows[2].Transaction.Quantity))
	// identical rows get distinct, stable ids
	assert.NotEqual(t, rows[4].ExternalID, rows[5].ExternalID)
	again := convertFixture(t, "binance_transactions.csv", PresetBinanceTransactions)
	for i := range rows {
		assert.Equal(t, rows[i].ExternalID, again[i].ExternalID)
	}
	assert.Contains(t, rows[6].Errors, ErrCodeType)
}

func TestLedgerLive(t *testing.T) {
	rows := convertFixture(t, "ledger_live.csv", PresetLedgerLive)
	require.Len(t, rows, 3)
	n := rows[0].Transaction
	assert.Empty(t, rows[0].Errors)
	assert.Equal(t, models.TransferIn, n.Type)
	assert.Equal(t, "BTC", n.AssetSymbol)
	assert.True(t, dec("2500.12").Equal(n.Price))
	assert.Equal(t, "EUR", n.Currency)
	assert.Equal(t, "abc123:IN:BTC", rows[0].ExternalID)
	assert.Equal(t, models.TransferOut, rows[1].Transaction.Type)
	assert.Equal(t, "ETH", rows[1].Transaction.FeeCurrency)
	assert.Contains(t, rows[2].Errors, ErrCodeNotConfirmed)
}

func TestTradeRepublic(t *testing.T) {
	rows := convertFixture(t, "trade_republic.csv", PresetTradeRepublic)
	require.Len(t, rows, 3)
	n := rows[0].Transaction
	assert.Empty(t, rows[0].Errors)
	assert.Equal(t, models.BUY, n.Type)
	assert.Equal(t, "US0378331005", n.AssetSymbol)
	require.NotNil(t, n.AssetISIN)
	assert.Equal(t, "Apple Inc.", *n.AssetName)
	assert.True(t, dec("2.5").Equal(n.Quantity))
	assert.True(t, dec("401").Equal(n.Price))
	assert.True(t, dec("160.40").Equal(n.PriceUnit.Decimal))
	assert.True(t, dec("1").Equal(n.Fee))
	assert.Equal(t, "tr-1", rows[0].ExternalID)
	assert.Equal(t, models.DIVIDEND, rows[1].Transaction.Type)
	assert.Empty(t, rows[2].Errors)
	assert.Equal(t, models.DEPOSIT, rows[2].Transaction.Type)
	assert.Equal(t, "EUR", rows[2].Transaction.AssetSymbol)
}

func TestGenericWindows1252Semicolon(t *testing.T) {
	table := readFixture(t, "generic_cp1252.csv")
	assert.Equal(t, FormatCSV, table.Format)
	assert.Equal(t, "Opération", table.Headers[1])
	_, detected := DetectPreset(table.Headers)
	assert.False(t, detected)

	mapping := &models.ImportMapping{
		Date: "Date", Type: "Opération", AssetSymbol: "Valeur", AssetISIN: "ISIN", Quantity: "Quantité",
		PriceUnit: "Prix unitaire", Fee: "Frais", Currency: "Devise", Notes: "Note",
		DateFormat: "02/01/2006", DecimalSeparator: ",",
		TypeValues: map[string]models.TransactionType{"Achat": models.BUY, "Vente": models.SELL},
	}
	require.NoError(t, ValidateMapping(mapping, table.Headers))
	preset, _ := GetPreset(PresetGeneric)
	rows := Convert(table, preset, Options{Mapping: mapping, DefaultCurrency: "USD"})
	require.Len(t, rows, 4)

	n := rows[0].Transaction
	assert.Empty(t, rows[0].Errors)
	assert.Equal(t, time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC), n.Date)
	assert.True(t, dec("1350.75").Equal(n.Price))
	assert.True(t, dec("450.25").Equal(n.PriceUnit.Decimal))
	assert.True(t, dec("1.5").Equal(n.Fee))
	assert.Equal(t, "Première ligne", *n.Notes)
	assert.Equal(t, models.SELL, rows[1].Transaction.Type)
	assert.Equal(t, []string{ErrCodeType}, rows[2].Errors)
	assert.ElementsMatch(t, []string{ErrCodeDate, ErrCodeQuantity, ErrCodeAsset}, rows[3].Errors)
}

func TestGenericBOMAndEmptyLines(t *testing.T) {
	table := readFixture(t, "generic_bom.csv")
	assert.Equal(t, "date", table.Headers[0])
	assert.Equal(t, []int{2, 4}, table.Lines)

	mapping := &models.ImportMapping{Date: "date", Type: "type", AssetSymbol: "symbol", Quantity: "qty", Price: "total"}
	require.NoError(t, ValidateMapping(mapping, table.Headers))
	preset, _ := GetPreset(PresetGeneric)
	rows := Convert(table, preset, Options{Mapping: mapping, DefaultCurrency: "USD"})
	assert.Empty(t, rows[0].Errors)
	assert.Equal(t, "USD", rows[0].Transaction.Currency)
	assert.True(t, dec("150").Equal(rows[0].Transaction.PriceUnit.Decimal))
}

func TestValidateMapping(t *testing.T) {
	hdrs := []string{"date", "symbol", "qty"}
	valid := models.ImportMapping{Date: "date", AssetSymbol: "symbol", Quantity: "qty", DefaultType: models.BUY}
	assert.NoError(t, ValidateMapping(&valid, hdrs))

	invalid := []func(m *models.ImportMapping){
		func(m *models.ImportMapping) { m.Date = "" },
		func(m *models.ImportMapping) { m.DefaultType = "" },
		func(m *models.ImportMapping) { m.DefaultType = "NOPE" },
		func(m *models.ImportMapping) { m.Notes = "missing column" },
		func(m *models.ImportMapping) { m.DecimalSeparator = ";" },
		func(m *models.ImportMapping) { m.DefaultCurrency = "euro!" },
		func(m *models.ImportMapping) { m.TypeValues = map[string]models.TransactionType{"x": "NOPE"} },
	}
	for i, alter := range invalid {
		m := valid
		alter(&m)
		assert.ErrorIs(t, ValidateMapping(&m, hdrs), models.ErrImportMappingInvalid, "case %d", i)
	}
	assert.ErrorIs(t, ValidateMapping(nil, hdrs), models.ErrImportMappingInvalid)
}

func TestXLSX(t *testing.T) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	sheet := f.GetSheetName(0)
	require.NoError(t, f.SetSheetRow(sheet, "A1", &[]interface{}{"Date(UTC)", "Pair", "Side", "Price", "Executed", "Amount", "Fee"}))
	require.NoError(t, f.SetSheetRow(sheet, "A3", &[]interface{}{"2024-01-15 10:23:45", "BTCUSDT", "BUY", "42000", "0.001BTC", "42USDT", "0.042USDT"}))
	// a formula is never evaluated: its cached value (none here) is read as is
	require.NoError(t, f.SetCellFormula(sheet, "D4", "=1+1"))
	buf, err := f.WriteToBuffer()
	require.NoError(t, err)

	table, err := ReadTable("trades.xlsx", buf.Bytes())
	require.NoError(t, err)
	assert.Equal(t, FormatXLSX, table.Format)
	require.Len(t, table.Rows, 1)
	assert.Equal(t, []int{3}, table.Lines)

	// detection by content (zip signature) even with another extension
	table, err = ReadTable("trades.bin", buf.Bytes())
	require.NoError(t, err)
	assert.Equal(t, FormatXLSX, table.Format)

	_, err = ReadTable("broken.xlsx", []byte("PK\x03\x04garbage"))
	assert.ErrorIs(t, err, models.ErrImportFileInvalid)
}

func TestReadTableLimits(t *testing.T) {
	_, err := ReadTable("big.csv", make([]byte, models.ImportMaxFileSize+1))
	assert.ErrorIs(t, err, models.ErrImportFileTooLarge)

	var b strings.Builder
	b.WriteString("a,b\n")
	for i := 0; i <= models.ImportMaxRows; i++ {
		b.WriteString("1,2\n")
	}
	_, err = ReadTable("rows.csv", []byte(b.String()))
	assert.ErrorIs(t, err, models.ErrImportTooManyRows)

	_, err = ReadTable("empty.csv", []byte("\n\n"))
	assert.ErrorIs(t, err, models.ErrImportFileInvalid)

	_, err = ReadTable("binary.csv", []byte{0x00, 0x01, 0x02})
	assert.ErrorIs(t, err, models.ErrImportFileInvalid)
}

func TestDetectSeparator(t *testing.T) {
	assert.Equal(t, '\t', detectSeparator([]byte("a\tb\tc\n1,2\t3")))
	assert.Equal(t, ';', detectSeparator([]byte(`"a,b";c;d`)))
	assert.Equal(t, ',', detectSeparator([]byte("single")))
	assert.False(t, bytes.HasPrefix([]byte("x"), utf8BOM))
}

func TestParseDecimal(t *testing.T) {
	cases := map[string]struct {
		in, sep, out string
	}{
		"dot":              {"1234.56", DecimalAuto, "1234.56"},
		"comma":            {"1234,56", DecimalAuto, "1234.56"},
		"eu thousands":     {"1.234,56", DecimalAuto, "1234.56"},
		"us thousands":     {"1,234.56", DecimalAuto, "1234.56"},
		"comma thousands":  {"1,234", DecimalAuto, "1234"},
		"leading zero":     {"0,123", DecimalAuto, "0.123"},
		"spaces and euro":  {"1 234,5 €", DecimalAuto, "1234.5"},
		"nbsp":             {"1 234.5", DecimalAuto, "1234.5"},
		"negative parens":  {"(12.5)", DecimalAuto, "-12.5"},
		"forced comma":     {"1.234", DecimalComma, "1234"},
		"forced dot":       {"1,234", DecimalDot, "1234"},
		"negative":         {"-0.5", DecimalDot, "-0.5"},
		"many decimals":    {"0.00012345", DecimalDot, "0.00012345"},
		"thousands groups": {"1,234,567", DecimalAuto, "1234567"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d, err := ParseDecimal(c.in, c.sep)
			require.NoError(t, err)
			assert.True(t, dec(c.out).Equal(d), "%s != %s", d, c.out)
		})
	}
	for _, bad := range []string{"", "abc", "1e5", "1.2.3,4,5x"} {
		_, err := ParseDecimal(bad, DecimalAuto)
		assert.Error(t, err, bad)
	}

	d, unit, err := SplitAmountUnit("45.60 usdt", DecimalDot)
	require.NoError(t, err)
	assert.True(t, dec("45.6").Equal(d))
	assert.Equal(t, "USDT", unit)
	_, _, err = SplitAmountUnit("BTC", DecimalDot)
	assert.Error(t, err)
}

func TestParseDate(t *testing.T) {
	utc := func(y int, m time.Month, d, h, min, s int) time.Time {
		return time.Date(y, m, d, h, min, s, 0, time.UTC)
	}
	cases := map[string]time.Time{
		"2024-01-15T10:23:45Z":      utc(2024, 1, 15, 10, 23, 45),
		"2024-01-15T11:23:45+01:00": utc(2024, 1, 15, 10, 23, 45),
		"2024-01-15 10:23:45":       utc(2024, 1, 15, 10, 23, 45),
		"2024-01-15":                utc(2024, 1, 15, 0, 0, 0),
		"15/01/2024":                utc(2024, 1, 15, 0, 0, 0),
		"03/04/2024":                utc(2024, 4, 3, 0, 0, 0), // day first
		"15.01.2024 10:23":          utc(2024, 1, 15, 10, 23, 0),
		"1705314225":                utc(2024, 1, 15, 10, 23, 45),
		"1705314225000":             utc(2024, 1, 15, 10, 23, 45),
	}
	for in, expected := range cases {
		got, err := ParseDate(in, DateAuto)
		require.NoError(t, err, in)
		assert.True(t, expected.Equal(got), "%s: %s", in, got)
	}
	got, err := ParseDate("01/15/2024", "01/02/2006")
	require.NoError(t, err)
	assert.Equal(t, utc(2024, 1, 15, 0, 0, 0), got)
	for _, bad := range []string{"", "yesterday", "42"} {
		_, err := ParseDate(bad, DateAuto)
		assert.Error(t, err, bad)
	}
	_, err = ParseDate("2024-01-15", "02/01/2006")
	assert.Error(t, err)
}

func TestPresetsRegistry(t *testing.T) {
	infos := Presets()
	ids := make([]string, len(infos))
	for i, p := range infos {
		ids[i] = p.ID
		assert.NotEmpty(t, p.Columns)
		assert.NotEmpty(t, p.Formats)
		if p.ID != PresetGeneric {
			assert.False(t, p.Validated, "%s was not validated on a real file", p.ID)
		}
	}
	assert.ElementsMatch(t, []string{PresetGeneric, PresetBinanceTrades, PresetBinanceTransactions, PresetLedgerLive, PresetTradeRepublic}, ids)
	_, ok := GetPreset("unknown")
	assert.False(t, ok)
	p, ok := GetPreset(PresetLedgerLive)
	require.True(t, ok)
	assert.Equal(t, models.AssetCrypto, p.AssetType)
}

func TestFutureDateRejected(t *testing.T) {
	table := Table{Headers: []string{"d", "s", "q"}, Rows: [][]string{{time.Now().Add(48 * time.Hour).Format("2006-01-02"), "X", "1"}}, Lines: []int{2}}
	preset, _ := GetPreset(PresetGeneric)
	rows := Convert(table, preset, Options{Mapping: &models.ImportMapping{Date: "d", AssetSymbol: "s", Quantity: "q", DefaultType: models.BUY}, DefaultCurrency: "EUR"})
	assert.Equal(t, []string{ErrCodeDate}, rows[0].Errors)
}
