package importer

import (
	"strings"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
)

// Preset identifiers
const (
	PresetAuto                = "auto"
	PresetGeneric             = "generic"
	PresetBinanceTrades       = "binance_trades"
	PresetBinanceTransactions = "binance_transactions"
	PresetLedgerLive          = "ledger_live"
	PresetTradeRepublic       = "trade_republic"
)

// Row error codes
const (
	ErrCodeDate            = "date-invalid"
	ErrCodeQuantity        = "quantity-invalid"
	ErrCodePrice           = "price-invalid"
	ErrCodeFee             = "fee-invalid"
	ErrCodeType            = "type-unknown"
	ErrCodeAsset           = "asset-missing"
	ErrCodeCurrency        = "currency-invalid"
	ErrCodeISIN            = "isin-invalid"
	ErrCodeNotConfirmed    = "operation-not-confirmed"
	ErrCodeNotes           = "notes-invalid"
	ErrCodeExternalID      = "external-id-invalid"
	ErrCodeDuplicateInFile = "duplicate-in-file"
)

// Preset converts the rows of a known export format
type Preset struct {
	Info models.ImportPresetInfo
	// AssetType is the type of the assets created by an import with this preset
	AssetType models.AssetType
	// detect reports whether the file headers match the preset
	detect func(h headers) bool
	// convert converts a row to a normalized transaction, returning the row error codes
	convert func(r record, opts Options) (Normalized, []string)
}

// Options are the conversion options of a file
type Options struct {
	// Mapping is required by the generic preset
	Mapping *models.ImportMapping
	// DefaultCurrency is used when a row has no currency (the account currency)
	DefaultCurrency string
}

var bothFormats = []string{FormatCSV, FormatXLSX}

// presets is the registry, in detection order (generic is never detected)
var presets = []*Preset{
	binanceTradesPreset,
	binanceTransactionsPreset,
	ledgerLivePreset,
	tradeRepublicPreset,
	genericPreset,
}

// Presets returns the public description of every preset
func Presets() []models.ImportPresetInfo {
	result := make([]models.ImportPresetInfo, len(presets))
	for i, p := range presets {
		result[i] = p.Info
	}
	return result
}

// GetPreset returns a preset by id
func GetPreset(id string) (*Preset, bool) {
	for _, p := range presets {
		if p.Info.ID == id {
			return p, true
		}
	}
	return nil, false
}

// DetectPreset returns the first preset matching the headers
func DetectPreset(hdrs []string) (*Preset, bool) {
	h := newHeaders(hdrs)
	for _, p := range presets {
		if p.detect != nil && p.detect(h) {
			return p, true
		}
	}
	return nil, false
}

// headers indexes the file columns by normalized name
type headers map[string]int

func normalizeHeader(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(s)), " "))
}

func newHeaders(hdrs []string) headers {
	h := headers{}
	for i, name := range hdrs {
		key := normalizeHeader(name)
		if _, exists := h[key]; !exists {
			h[key] = i
		}
	}
	return h
}

// has reports whether every name (or one of its "a|b" aliases) is present
func (h headers) has(names ...string) bool {
	for _, name := range names {
		if h.index(name) < 0 {
			return false
		}
	}
	return true
}

// index returns the column index of the first matching alias ("a|b"), -1 when absent
func (h headers) index(name string) int {
	for _, alias := range strings.Split(name, "|") {
		if i, ok := h[normalizeHeader(alias)]; ok {
			return i
		}
	}
	return -1
}

// exact returns the column index of a name (no alias), -1 when absent
func (h headers) exact(name string) int {
	if i, ok := h[normalizeHeader(name)]; ok {
		return i
	}
	return -1
}

// record is a data row with access by column name
type record struct {
	h      headers
	values []string
}

// get returns the trimmed value of the first matching column ("a|b" aliases), "" when absent
func (r record) get(name string) string {
	i := r.h.index(name)
	if i < 0 || i >= len(r.values) {
		return ""
	}
	return strings.TrimSpace(r.values[i])
}

// getExact returns the trimmed value of a column (no alias), "" when absent
func (r record) getExact(name string) string {
	if name == "" {
		return ""
	}
	i := r.h.exact(name)
	if i < 0 || i >= len(r.values) {
		return ""
	}
	return strings.TrimSpace(r.values[i])
}

// typeAliases maps lower-cased labels to transaction types
type typeAliases map[string]models.TransactionType

func (a typeAliases) lookup(value string) (models.TransactionType, bool) {
	t, ok := a[strings.ToLower(strings.TrimSpace(value))]
	return t, ok
}

// parseAmount parses an optional amount: "" is zero, otherwise errCode is appended on failure.
// Negative values are made positive (exports often sign the cash flow).
func parseAmount(value, sep, errCode string, errs *[]string) decimal.Decimal {
	if strings.TrimSpace(value) == "" {
		return decimal.Zero
	}
	d, err := ParseDecimal(value, sep)
	if err != nil {
		*errs = append(*errs, errCode)
		return decimal.Zero
	}
	return d.Abs()
}

func optional(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func columns(cols ...models.ImportPresetColumn) []models.ImportPresetColumn {
	return cols
}

func col(key, label string, required bool) models.ImportPresetColumn {
	return models.ImportPresetColumn{Key: key, Label: label, Required: required}
}
