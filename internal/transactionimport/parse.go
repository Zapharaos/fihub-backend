package transactionimport

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

var (
	errInvalidAmount = errors.New("amount-invalid")
	errInvalidDate   = errors.New("date-invalid")
)

// Error codes of the rows, translated by the client (the codes of the models are reused as is)
const (
	CodeBrokerUnknown    = "broker-unknown"
	CodeAssetRequired    = "asset-required"
	CodeAssetUnknown     = "asset-unknown"
	CodeAssetCreate      = "asset-create-failed"
	CodeBrokerLinkFailed = "broker-link-failed"
	CodeTypeInvalid      = "type-invalid"
	CodeDateInvalid      = "date-invalid"
	CodeAmountInvalid    = "amount-invalid"
	CodeCreateFailed     = "create-failed"
)

// RowError is a problem on one cell (Field) or on the whole row (Field empty).
// Code is a stable machine-readable identifier the client translates.
type RowError struct {
	Field Field  `json:"field,omitempty"`
	Code  string `json:"code"`
}

// AssetRef identifies the asset of a row
type AssetRef struct {
	Symbol string
	Name   string
	Type   models.AssetType
	ISIN   string
}

// Row is the outcome for one data row of the file.
type Row struct {
	// Line is the 1-based line number in the file (the header is line 1).
	Line        int        `json:"line"`
	Date        string     `json:"date,omitempty"`
	Type        string     `json:"type,omitempty"`
	Broker      string     `json:"broker,omitempty"`
	AssetSymbol string     `json:"asset_symbol,omitempty"`
	AssetName   string     `json:"asset_name,omitempty"`
	Quantity    string     `json:"quantity,omitempty"`
	Price       string     `json:"price,omitempty"`
	Currency    string     `json:"currency,omitempty"`
	Errors      []RowError `json:"errors"`
	// Duplicate: matches an existing transaction or an earlier import of the same row.
	Duplicate bool `json:"duplicate"`
	// Created: the transaction was created (never true on a dry run).
	Created       bool       `json:"created"`
	TransactionID *uuid.UUID `json:"transaction_id,omitempty"`

	// Input is the parsed transaction, without the broker and asset ids (resolved by the caller)
	Input models.TransactionInput `json:"-"`
	// BrokerName and Asset are the references of the row to resolve
	BrokerName string   `json:"-"`
	Asset      AssetRef `json:"-"`
	// ExternalID is the explicit external id of the row ("" when the file has none)
	ExternalID string `json:"-"`
	// Occurrence counts the identical rows before this one in the file
	Occurrence int `json:"-"`
}

// Fail appends a row error
func (r *Row) Fail(f Field, code string) {
	r.Errors = append(r.Errors, RowError{Field: f, Code: code})
}

// ParseRows parses and validates every data row of the sheet. Rows are never dropped: problems are reported in Row.Errors.
func ParseRows(sheet Sheet, mapping ColumnMapping) []Row {
	rows := make([]Row, 0, len(sheet.Rows))
	seen := map[string]int{}
	for i, cells := range sheet.Rows {
		row := buildRow(i+2, cells, mapping)
		// Identical rows of the same file are distinct transactions (two similar buys the same day)
		key := fingerprint(row)
		row.Occurrence = seen[key]
		seen[key]++
		rows = append(rows, row)
	}
	return rows
}

// transactionTypeAliases accept the API values and the English / French labels
var transactionTypeAliases = map[string]models.TransactionType{
	"buy": models.BUY, "achat": models.BUY, "acheter": models.BUY, "purchase": models.BUY, "bought": models.BUY,
	"sell": models.SELL, "vente": models.SELL, "vendre": models.SELL, "sale": models.SELL, "sold": models.SELL,
	"deposit": models.DEPOSIT, "depot": models.DEPOSIT, "versement": models.DEPOSIT,
	"withdrawal": models.WITHDRAWAL, "withdraw": models.WITHDRAWAL, "retrait": models.WITHDRAWAL,
	"dividend": models.DIVIDEND, "dividende": models.DIVIDEND, "dividendes": models.DIVIDEND,
	"interest": models.INTEREST, "interet": models.INTEREST, "interets": models.INTEREST,
	"fee": models.FEE, "fees": models.FEE, "frais": models.FEE,
	"transferin": models.TransferIn, "transfertentrant": models.TransferIn, "transferentrant": models.TransferIn,
	"transferout": models.TransferOut, "transfertsortant": models.TransferOut, "transfersortant": models.TransferOut,
	"stakingreward": models.StakingReward, "staking": models.StakingReward, "recompensedestaking": models.StakingReward,
	"split": models.SPLIT, "regroupement": models.SPLIT, "division": models.SPLIT,
}

func parseType(raw string) (models.TransactionType, bool) {
	t, ok := transactionTypeAliases[normalizeHeader(raw)]
	return t, ok
}

func buildRow(line int, cells []string, m ColumnMapping) Row {
	values := make(map[Field]string, len(m.ByIndex))
	for idx, f := range m.ByIndex {
		if idx < len(cells) {
			values[f] = strings.TrimSpace(cells[idx])
		}
	}

	r := Row{
		Line: line, Errors: []RowError{},
		Type: values[FieldType], Broker: values[FieldBroker], AssetSymbol: values[FieldAssetSymbol],
		AssetName: values[FieldAssetName], Currency: strings.ToUpper(values[FieldCurrency]),
		BrokerName: values[FieldBroker], ExternalID: values[FieldExternalID],
		Asset: AssetRef{
			Symbol: values[FieldAssetSymbol], Name: values[FieldAssetName],
			Type: models.AssetType(strings.ToLower(values[FieldAssetType])), ISIN: strings.ToUpper(values[FieldISIN]),
		},
	}
	in := &r.Input

	// Date
	if date, err := parseDate(values[FieldDate]); err != nil || date.IsZero() {
		r.Fail(FieldDate, CodeDateInvalid)
	} else {
		in.Date = date
		r.Date = date.Format(time.RFC3339)
	}

	// Type
	if t, ok := parseType(values[FieldType]); !ok {
		r.Fail(FieldType, CodeTypeInvalid)
	} else {
		in.Type = t
		r.Type = string(t)
	}

	// Broker and asset references
	if r.BrokerName == "" {
		r.Fail(FieldBroker, "broker-required")
	}
	if r.Asset.Symbol == "" && r.Asset.ISIN == "" {
		r.Fail(FieldAssetSymbol, CodeAssetRequired)
	}
	if r.Asset.Symbol == "" {
		// An asset identified by its ISIN only: the symbol is resolved (or defaults to the ISIN)
		r.AssetSymbol = r.Asset.ISIN
	}

	// Amounts
	for _, a := range []struct {
		field    Field
		raw      string
		required bool
		dst      *decimal.Decimal
	}{
		{FieldQuantity, values[FieldQuantity], false, &in.Quantity},
		{FieldPrice, values[FieldPrice], true, &in.Price},
		{FieldFee, values[FieldFee], false, &in.Fee},
	} {
		if strings.TrimSpace(a.raw) == "" {
			if a.required {
				r.Fail(a.field, CodeAmountInvalid)
			}
			continue
		}
		v, err := parseDecimal(a.raw)
		if err != nil {
			r.Fail(a.field, CodeAmountInvalid)
			continue
		}
		*a.dst = v
	}
	if raw := values[FieldPriceUnit]; raw != "" {
		if v, err := parseDecimal(raw); err != nil {
			r.Fail(FieldPriceUnit, CodeAmountInvalid)
		} else {
			in.PriceUnit = decimal.NewNullDecimal(v)
		}
	}
	r.Quantity, r.Price = in.Quantity.String(), in.Price.String()

	in.Currency = values[FieldCurrency]
	in.FeeCurrency = values[FieldFeeCurrency]
	if notes := values[FieldNotes]; notes != "" {
		in.Notes = &notes
	}
	in.Source = models.SourceCSV
	in.Normalize()
	r.Currency = in.Currency

	// Business validation (the broker and the asset ids are placeholders, resolved later)
	if len(r.Errors) == 0 {
		probe := *in
		probe.BrokerID, probe.AssetID = uuid.New(), uuid.New()
		if _, err := probe.IsValid(); err != nil {
			r.Fail(fieldOfError(err), err.Error())
		}
		if (in.Type == models.BUY || in.Type == models.SELL) && !in.Quantity.IsPositive() {
			r.Fail(FieldQuantity, "quantity-invalid")
		}
	}
	return r
}

// fieldOfError maps a validation error to the field it comes from
func fieldOfError(err error) Field {
	switch err.Error() {
	case "date-invalid":
		return FieldDate
	case "type-invalid":
		return FieldType
	case "quantity-invalid":
		return FieldQuantity
	case "price-invalid":
		return FieldPrice
	case "fee-invalid":
		return FieldFee
	case "currency-invalid":
		return FieldCurrency
	case "notes-invalid":
		return FieldNotes
	case "external-id-invalid":
		return FieldExternalID
	}
	return ""
}

// fingerprint identifies the content of a row (broker and asset references by name)
func fingerprint(r Row) string {
	asset := strings.ToLower(r.Asset.ISIN)
	if asset == "" {
		asset = strings.ToLower(r.Asset.Symbol)
	}
	return strings.Join([]string{
		strings.ToLower(r.BrokerName), asset, string(r.Input.Type), r.Input.Date.UTC().Format(time.RFC3339),
		r.Input.Quantity.String(), r.Input.Price.String(), r.Input.Currency, r.Input.Fee.String(),
	}, "|")
}

// ExternalIDFor returns the external id of a row for a broker: the one of the file, else a stable hash of its content
// (the same row imported twice yields the same id, so that it is detected as a duplicate).
func ExternalIDFor(r Row, brokerID uuid.UUID) string {
	if r.ExternalID != "" {
		return r.ExternalID
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d", fingerprint(r), brokerID, r.Occurrence)))
	return "csv:" + hex.EncodeToString(sum[:16])
}

// parseDecimal reads an amount written in any common style: "1149.99", "1149,99", "1 149,99", "1,149.99", "-5".
// When both '.' and ',' appear, the last one is the decimal mark; a lone ',' is a decimal mark unless it groups
// exactly three digits ("1,149"). Currency symbols and codes are ignored.
func parseDecimal(raw string) (decimal.Decimal, error) {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case r >= '0' && r <= '9', r == '.', r == ',', r == '-', r == 'e', r == 'E', r == '+':
			b.WriteRune(r)
		case r == ' ', r == ' ', r == ' ', r == '\'':
			// thousands separators (incl. NBSP / narrow NBSP / Swiss apostrophe)
		default:
			// currency symbols and codes are ignored ("€", "EUR", "$")
		}
	}
	s := b.String()
	if s == "" || s == "-" {
		return decimal.Zero, errInvalidAmount
	}

	lastDot, lastComma := strings.LastIndex(s, "."), strings.LastIndex(s, ",")
	switch {
	case lastDot >= 0 && lastComma >= 0:
		if lastComma > lastDot { // 1.149,99
			s = strings.ReplaceAll(s, ".", "")
			s = strings.Replace(s, ",", ".", 1)
		} else { // 1,149.99
			s = strings.ReplaceAll(s, ",", "")
		}
	case lastComma >= 0:
		// "0,125" is a decimal number, "1,149" groups thousands
		if integerPart := strings.TrimLeft(s[:lastComma], "-+"); strings.Count(s, ",") == 1 && len(s)-lastComma-1 == 3 && integerPart != "" && integerPart != "0" {
			s = strings.Replace(s, ",", "", 1) // 1,149 (thousands)
		} else {
			s = strings.Replace(s, ",", ".", 1) // 1149,99
		}
	case strings.Count(s, ".") > 1: // 1.149.000
		s = strings.ReplaceAll(s, ".", "")
	}

	v, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero, errInvalidAmount
	}
	return v, nil
}

// dateLayouts are tried in order; day-first variants come before month-first ones (European spreadsheets) -
// an unambiguous ISO date always wins.
var dateLayouts = []string{
	time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "2006/01/02",
	"02/01/2006 15:04:05", "02/01/2006 15:04", "02/01/2006", "2/1/2006", "02-01-2006", "02.01.2006", "2.1.2006", "02/01/06",
}

// excelEpoch is day 0 of Excel's 1900 date system (accounting for its 1900 leap year bug, serial 60 = 1900-02-29
// never existed; modern dates are unaffected).
var excelEpoch = time.Date(1899, time.December, 30, 0, 0, 0, 0, time.UTC)

// parseDate reads a date (UTC): the layouts above, or an Excel serial number (XLSX cells read raw).
// A date without time is midnight UTC. Empty input yields the zero time.
func parseDate(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, nil
	}
	if serial, err := strconv.ParseFloat(s, 64); err == nil {
		// Plausible serials only (1950-2100), so a bare year or amount is rejected.
		if serial >= 18264 && serial <= 73051 {
			days := int(serial)
			seconds := int(((serial - float64(days)) * 86400) + 0.5)
			return excelEpoch.AddDate(0, 0, days).Add(time.Duration(seconds) * time.Second), nil
		}
		return time.Time{}, errInvalidDate
	}
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, errInvalidDate
}
