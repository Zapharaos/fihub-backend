package importer

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTemplateMapping(t *testing.T) {
	// English and French headers of the template / export
	en := TemplateMapping([]string{"Date", "Type", "Asset symbol", "ISIN", "Quantity", "Unit price", "Price", "Currency", "Notes", "Source"})
	if assert.NotNil(t, en) {
		assert.Equal(t, "Date", en.Date)
		assert.Equal(t, "Asset symbol", en.AssetSymbol)
		assert.Equal(t, "ISIN", en.AssetISIN)
		assert.Equal(t, "Unit price", en.PriceUnit)
		assert.Equal(t, "Price", en.Price)
	}
	fr := TemplateMapping([]string{"Date", "Type", "Symbole de l'actif", "Quantité", "Prix", "Devise des frais", "Frais"})
	if assert.NotNil(t, fr) {
		assert.Equal(t, "Symbole de l'actif", fr.AssetSymbol)
		assert.Equal(t, "Quantité", fr.Quantity)
		assert.Equal(t, "Frais", fr.Fee)
		assert.Equal(t, "Devise des frais", fr.FeeCurrency)
	}

	// Missing required columns
	assert.Nil(t, TemplateMapping([]string{"Date", "Type", "Quantity", "Price"}))
	assert.Nil(t, TemplateMapping([]string{"foo", "bar"}))
}
