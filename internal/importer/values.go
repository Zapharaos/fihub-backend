package importer

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Separators of the decimal parser
const (
	DecimalAuto  = ""
	DecimalDot   = "."
	DecimalComma = ","
)

// DateAuto lets the parser try the common layouts
const DateAuto = "auto"

var (
	errDecimal = errors.New("decimal")
	errDate    = errors.New("date")

	// amountWithUnit matches "0.0012BTC", "45.60 USDT", "-1,5 EUR"
	amountWithUnit = regexp.MustCompile(`^\s*([-+]?[0-9][0-9.,\s]*)\s*([A-Za-z][A-Za-z0-9]*)\s*$`)

	// autoDateLayouts are tried in order. Ambiguous day/month dates are read day first (European order).
	autoDateLayouts = []string{
		time.RFC3339Nano,
		"2006-01-02T15:04:05.000Z07:00",
		"2006-01-02T15:04:05",
		"2006-01-02T15:04:05.000",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04:05.000",
		"2006-01-02 15:04",
		"2006-01-02",
		"2006/01/02 15:04:05",
		"2006/01/02",
		"02/01/2006 15:04:05",
		"02/01/2006 15:04",
		"02/01/2006",
		"02.01.2006 15:04:05",
		"02.01.2006 15:04",
		"02.01.2006",
		"02-01-2006 15:04:05",
		"02-01-2006",
		"01-02-06",
		"2 Jan 2006",
		"02 Jan 2006 15:04",
		"Jan 2, 2006",
	}
)

// ParseDecimal parses an amount. Spaces (including non-breaking), currency signs and the thousands separator
// are ignored. sep is "." or "," (DecimalAuto: "," is the decimal separator when it is the last separator
// and is not followed by exactly 3 digits, or when there is no dot).
func ParseDecimal(value, sep string) (decimal.Decimal, error) {
	s := strings.TrimSpace(value)
	s = strings.NewReplacer(" ", "", " ", "", " ", "", "'", "", "€", "", "$", "", "£", "").Replace(s)
	if s == "" {
		return decimal.Zero, errDecimal
	}
	negative := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		negative = true
		s = s[1 : len(s)-1]
	}

	if sep == DecimalAuto {
		sep = guessDecimalSeparator(s)
	}
	if sep == DecimalComma {
		s = strings.ReplaceAll(s, ".", "")
		s = strings.ReplaceAll(s, ",", ".")
	} else {
		s = strings.ReplaceAll(s, ",", "")
	}

	d, err := decimal.NewFromString(s)
	if err != nil || strings.ContainsAny(s, "eE") {
		return decimal.Zero, errDecimal
	}
	if negative {
		d = d.Neg()
	}
	return d, nil
}

func guessDecimalSeparator(s string) string {
	lastComma := strings.LastIndex(s, ",")
	lastDot := strings.LastIndex(s, ".")
	switch {
	case lastComma < 0:
		return DecimalDot
	case lastDot > lastComma:
		return DecimalDot
	case lastDot >= 0:
		// "1.234,56"
		return DecimalComma
	}
	// only commas: "1,5" is a decimal, "1,234" or "1,234,567" are thousands
	if strings.Count(s, ",") == 1 && len(s)-lastComma-1 != 3 {
		return DecimalComma
	}
	if strings.Count(s, ",") == 1 && strings.HasPrefix(strings.TrimLeft(s, "+-"), "0,") {
		return DecimalComma
	}
	return DecimalDot
}

// SplitAmountUnit splits "0.0012BTC" into (0.0012, "BTC")
func SplitAmountUnit(value, sep string) (decimal.Decimal, string, error) {
	m := amountWithUnit.FindStringSubmatch(value)
	if m == nil {
		return decimal.Zero, "", errDecimal
	}
	d, err := ParseDecimal(m[1], sep)
	if err != nil {
		return decimal.Zero, "", err
	}
	return d, strings.ToUpper(m[2]), nil
}

// ParseDate parses a date with a Go layout or DateAuto. Dates without timezone are read as UTC.
// Unix timestamps (seconds or milliseconds) are accepted by DateAuto.
func ParseDate(value, layout string) (time.Time, error) {
	s := strings.TrimSpace(value)
	if s == "" {
		return time.Time{}, errDate
	}
	if layout != "" && layout != DateAuto {
		t, err := time.Parse(layout, s)
		if err != nil {
			return time.Time{}, errDate
		}
		return t.UTC(), nil
	}
	for _, l := range autoDateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), nil
		}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
		switch {
		case n > 1e14:
			return time.Time{}, errDate
		case n > 1e11:
			return time.UnixMilli(n).UTC(), nil
		case n > 1e8:
			return time.Unix(n, 0).UTC(), nil
		}
	}
	return time.Time{}, errDate
}
