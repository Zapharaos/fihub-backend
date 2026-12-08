package transactionimport

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Field is an importable transaction field. Its value is also the column key of the export and of the import template.
type Field string

const (
	FieldDate        Field = "date"
	FieldType        Field = "type"
	FieldBroker      Field = "broker"
	FieldAssetSymbol Field = "asset_symbol"
	FieldAssetName   Field = "asset_name"
	FieldAssetType   Field = "asset_type"
	FieldISIN        Field = "isin"
	FieldQuantity    Field = "quantity"
	FieldPriceUnit   Field = "price_unit"
	FieldPrice       Field = "price"
	FieldCurrency    Field = "currency"
	FieldFee         Field = "fee"
	FieldFeeCurrency Field = "fee_currency"
	FieldNotes       Field = "notes"
	FieldExternalID  Field = "external_id"
)

// Fields lists the importable fields in template order. The columns of the export that are derived
// (source) are not importable and are ignored if present.
var Fields = []Field{
	FieldDate, FieldType, FieldBroker, FieldAssetSymbol, FieldAssetName, FieldAssetType, FieldISIN, FieldQuantity,
	FieldPriceUnit, FieldPrice, FieldCurrency, FieldFee, FieldFeeCurrency, FieldNotes, FieldExternalID,
}

// RequiredFields must be mapped for the file to be importable at all. The asset must also be identified by
// its symbol or by its ISIN (see ColumnMapping.Missing).
var RequiredFields = []Field{FieldDate, FieldType, FieldBroker, FieldPrice}

// aliases are extra header spellings per field, on top of the field key itself: the export labels (English and
// French) plus common synonyms. Compared after normalizeHeader (case, accents, punctuation and spacing ignored).
var aliases = map[Field][]string{
	FieldDate:        {"Date", "Date de l'opération", "executed at", "trade date", "date d'exécution"},
	FieldType:        {"Type", "Transaction type", "transaction_type", "opération", "operation", "action", "side", "sens"},
	FieldBroker:      {"Broker", "Courtier", "plateforme", "platform", "exchange"},
	FieldAssetSymbol: {"Asset symbol", "Symbole", "symbol", "ticker", "asset", "actif", "code"},
	FieldAssetName:   {"Asset name", "Nom de l'actif", "name", "nom", "libellé", "label", "description"},
	FieldAssetType:   {"Asset type", "Type d'actif", "catégorie"},
	FieldISIN:        {"ISIN", "code isin"},
	FieldQuantity:    {"Quantity", "Quantité", "qty", "amount", "nombre", "shares", "units"},
	FieldPriceUnit:   {"Unit price", "Prix unitaire", "price per unit", "price_unit"},
	FieldPrice:       {"Price", "Prix", "Prix total", "total", "montant", "total price", "value", "valeur"},
	FieldCurrency:    {"Currency", "Devise"},
	FieldFee:         {"Fee", "Frais", "fees", "commission"},
	FieldFeeCurrency: {"Fee currency", "Devise des frais"},
	FieldNotes:       {"Notes", "Note", "commentaire", "comment", "memo"},
	FieldExternalID:  {"External id", "ID externe", "reference", "référence", "id", "order id"},
}

// headerIndex maps every normalized spelling to its field.
var headerIndex = func() map[string]Field {
	idx := make(map[string]Field)
	for _, f := range Fields {
		idx[normalizeHeader(string(f))] = f
	}
	for _, f := range Fields {
		for _, a := range aliases[f] {
			// the field keys win over the aliases of other fields
			if _, taken := idx[normalizeHeader(a)]; !taken {
				idx[normalizeHeader(a)] = f
			}
		}
	}
	return idx
}()

// ColumnMapping is the result of matching a file's headers to transaction fields.
type ColumnMapping struct {
	// ByIndex maps a column index to its field (unmapped columns are absent).
	ByIndex map[int]Field `json:"-"`
	// Columns describes every header for display: the field it maps to, or "".
	Columns []MappedColumn `json:"columns"`
	// Missing lists required fields with no matching column (asset_symbol stands for "symbol or isin").
	Missing []Field `json:"missing"`
}

// MappedColumn is one header of the uploaded file and the field it maps to.
type MappedColumn struct {
	Header string `json:"header"`
	Field  Field  `json:"field,omitempty"`
}

// MapColumns matches headers to fields. The first column matching a field wins; later duplicates are ignored.
func MapColumns(headers []string) ColumnMapping {
	m := ColumnMapping{ByIndex: make(map[int]Field), Columns: []MappedColumn{}, Missing: []Field{}}
	seen := make(map[Field]bool)
	for i, h := range headers {
		f, ok := headerIndex[normalizeHeader(h)]
		col := MappedColumn{Header: strings.TrimSpace(h)}
		if ok && !seen[f] {
			seen[f] = true
			m.ByIndex[i] = f
			col.Field = f
		}
		m.Columns = append(m.Columns, col)
	}
	for _, f := range RequiredFields {
		if !seen[f] {
			m.Missing = append(m.Missing, f)
		}
	}
	if !seen[FieldAssetSymbol] && !seen[FieldISIN] {
		m.Missing = append(m.Missing, FieldAssetSymbol)
	}
	return m
}

// normalizeHeader lowercases, strips accents and keeps only letters and digits, so "Asset symbol",
// "asset_symbol" and "ASSET-SYMBOL" all compare equal.
func normalizeHeader(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	stripped, _, err := transform.String(t, s)
	if err != nil {
		stripped = s
	}
	var b strings.Builder
	for _, r := range strings.ToLower(stripped) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
