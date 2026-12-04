package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
)

// Normalized is a transaction read from a file row
type Normalized struct {
	Date        time.Time
	Type        models.TransactionType
	AssetSymbol string
	AssetISIN   *string
	AssetName   *string
	Quantity    decimal.Decimal
	Price       decimal.Decimal
	PriceUnit   decimal.NullDecimal
	Currency    string
	Fee         decimal.Decimal
	FeeCurrency string
	ExternalID  string
	Notes       *string
}

// Row is a converted file row
type Row struct {
	Line   int
	Errors []string
	// Transaction is nil only when the row could not be read at all
	Transaction *Normalized
	// ExternalID comes from the file, or is a stable SHA-256 of the normalized row
	ExternalID string
}

// Convert converts every data row of a table with a preset
func Convert(table Table, preset *Preset, opts Options) []Row {
	h := newHeaders(table.Headers)
	rows := make([]Row, len(table.Rows))
	occurrences := map[string]int{}

	for i, values := range table.Rows {
		n, errs := preset.convert(record{h: h, values: values}, opts)
		normalize(&n)
		errs = append(errs, validate(n)...)

		row := Row{Line: table.Lines[i], Errors: dedupe(errs), Transaction: &n}
		if n.ExternalID != "" {
			row.ExternalID = n.ExternalID
		} else {
			// identical rows in a file get distinct ids (occurrence index), stable across re-imports
			hash := rowHash(n)
			occurrences[hash]++
			if occurrences[hash] > 1 {
				hash = rowHashWithOccurrence(hash, occurrences[hash])
			}
			row.ExternalID = hash
		}
		if row.Errors == nil {
			row.Errors = []string{}
		}
		rows[i] = row
	}
	return rows
}

// normalize applies the transaction defaults (currencies, unit price)
func normalize(n *Normalized) {
	n.AssetSymbol = strings.ToUpper(strings.TrimSpace(n.AssetSymbol))
	n.Currency = models.NormalizeCurrency(n.Currency)
	if n.Currency == "" {
		n.Currency = models.DefaultCurrency
	}
	n.FeeCurrency = models.NormalizeCurrency(n.FeeCurrency)
	if n.FeeCurrency == "" {
		n.FeeCurrency = n.Currency
	}
	if !n.PriceUnit.Valid {
		n.PriceUnit = decimal.NewNullDecimal(models.ComputePriceUnit(n.Price, n.Quantity))
	}
	if n.AssetName != nil && strings.TrimSpace(*n.AssetName) == "" {
		n.AssetName = nil
	}
	if n.Notes != nil && utf8.RuneCountInString(*n.Notes) > models.NotesMaxLength {
		truncated := string([]rune(*n.Notes)[:models.NotesMaxLength])
		n.Notes = &truncated
	}
}

// validate returns the error codes of a normalized row
func validate(n Normalized) []string {
	var errs []string
	if n.Date.IsZero() || n.Date.After(time.Now()) {
		errs = append(errs, ErrCodeDate)
	}
	if ok, _ := n.Type.IsValid(); !ok {
		errs = append(errs, ErrCodeType)
	}
	if n.AssetSymbol == "" || utf8.RuneCountInString(n.AssetSymbol) > 100 {
		errs = append(errs, ErrCodeAsset)
	}
	if n.AssetISIN != nil && len(*n.AssetISIN) != 12 {
		errs = append(errs, ErrCodeISIN)
	}
	if !models.IsValidCurrency(n.Currency) || !models.IsValidCurrency(n.FeeCurrency) {
		errs = append(errs, ErrCodeCurrency)
	}
	if len(n.ExternalID) > models.ExternalIDMaxLength {
		errs = append(errs, ErrCodeExternalID)
	}
	return errs
}

// rowHash is the SHA-256 of the canonical representation of a normalized row
func rowHash(n Normalized) string {
	deref := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	canonical := strings.Join([]string{
		n.Date.UTC().Format(time.RFC3339Nano),
		string(n.Type),
		n.AssetSymbol,
		deref(n.AssetISIN),
		n.Quantity.String(),
		n.Price.String(),
		n.PriceUnit.Decimal.String(),
		n.Currency,
		n.Fee.String(),
		n.FeeCurrency,
		deref(n.Notes),
	}, "\x1f")
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

func rowHashWithOccurrence(hash string, occurrence int) string {
	sum := sha256.Sum256([]byte(hash + "#" + strconv.Itoa(occurrence)))
	return hex.EncodeToString(sum[:])
}

func dedupe(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			result = append(result, v)
		}
	}
	return result
}
