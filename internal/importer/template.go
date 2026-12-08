package importer

import (
	"strings"

	"github.com/Zapharaos/fihub-backend/internal/models"
)

// TemplateFields are the keys of the columns of the downloadable import template, in order. They are the
// columns of the generic preset: the labels of the template headers are the (translated) labels of the export.
var TemplateFields = []string{
	"date", "type", "asset_symbol", "asset_isin", "asset_name", "quantity", "price_unit", "price", "currency",
	"fee", "fee_currency", "external_id", "notes",
}

// templateAliases are the header spellings recognized per field (compared after normalizeHeader): the field key,
// the labels of the export (English and French, so that an export or a template round-trips) and common synonyms.
var templateAliases = map[string][]string{
	"date":         {"date", "date de l'opération", "trade date", "executed at"},
	"type":         {"type", "transaction type", "transaction_type", "opération", "operation", "sens", "side"},
	"asset_symbol": {"asset_symbol", "asset symbol", "symbole de l'actif", "symbole", "ticker", "symbol"},
	"asset_isin":   {"asset_isin", "isin", "code isin"},
	"asset_name":   {"asset_name", "asset name", "nom de l'actif"},
	"quantity":     {"quantity", "quantité", "qty", "quantite"},
	"price_unit":   {"price_unit", "unit price", "prix unitaire"},
	"price":        {"price", "prix", "total price", "prix total"},
	"currency":     {"currency", "devise"},
	"fee":          {"fee", "frais", "fees"},
	"fee_currency": {"fee_currency", "fee currency", "devise des frais"},
	"external_id":  {"external_id", "external id", "id externe"},
	"notes":        {"notes", "note", "commentaire"},
}

// TemplateMapping builds the generic mapping of a file whose headers are those of the import template (or of
// an export): it returns nil unless the date, type, asset symbol and quantity columns are recognized.
func TemplateMapping(hdrs []string) *models.ImportMapping {
	index := map[string]string{}
	for field, names := range templateAliases {
		for _, name := range names {
			index[normalizeHeader(name)] = field
		}
	}
	byField := map[string]string{}
	for _, hdr := range hdrs {
		if field, ok := index[normalizeHeader(hdr)]; ok {
			if _, taken := byField[field]; !taken {
				byField[field] = strings.TrimSpace(hdr)
			}
		}
	}
	m := &models.ImportMapping{
		Date: byField["date"], Type: byField["type"], AssetSymbol: byField["asset_symbol"], AssetISIN: byField["asset_isin"],
		AssetName: byField["asset_name"], Quantity: byField["quantity"], Price: byField["price"],
		PriceUnit: byField["price_unit"], Currency: byField["currency"], Fee: byField["fee"],
		FeeCurrency: byField["fee_currency"], ExternalID: byField["external_id"], Notes: byField["notes"],
	}
	if m.Date == "" || m.Type == "" || m.AssetSymbol == "" || m.Quantity == "" {
		return nil
	}
	if m.Price == "" && m.PriceUnit == "" {
		return nil
	}
	return m
}
