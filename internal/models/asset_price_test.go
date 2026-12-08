package models

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

func TestPriceSource(t *testing.T) {
	for _, s := range PriceSources {
		assert.True(t, s.IsValid())
	}
	assert.False(t, PriceSource("bloomberg").IsValid())
	assert.True(t, PriceSourceYahoo.IsProvider())
	assert.True(t, PriceSourceCoinGecko.IsProvider())
	assert.False(t, PriceSourceManual.IsProvider())
	assert.False(t, PriceSourceNone.IsProvider())
}

func TestAssetInputPriceMapping(t *testing.T) {
	a := AssetInput{Symbol: "BTC", Name: "Bitcoin", Type: AssetCrypto, PriceSource: " CoinGecko ", PriceSourceID: strPtr(" bitcoin ")}
	a.Normalize()
	assert.Equal(t, PriceSourceCoinGecko, a.PriceSource)
	assert.Equal(t, "bitcoin", *a.PriceSourceID)
	assert.Equal(t, "USD", *a.QuoteCurrency, "coingecko defaults to USD")

	a = AssetInput{Symbol: "X", Name: "X", Type: AssetOther, PriceSourceID: strPtr("x"), QuoteCurrency: strPtr(" eur "), Exchange: strPtr(" ")}
	a.Normalize()
	assert.Equal(t, PriceSourceNone, a.PriceSource)
	assert.Nil(t, a.PriceSourceID, "no source id without source")
	assert.Equal(t, "EUR", *a.QuoteCurrency)
	assert.Nil(t, a.Exchange)

	long := make([]byte, 101)
	for i := range long {
		long[i] = 'a'
	}
	tests := []struct {
		name  string
		input AssetInput
		valid bool
	}{
		{"yahoo", AssetInput{PriceSource: PriceSourceYahoo, PriceSourceID: strPtr("CW8.PA"), QuoteCurrency: strPtr("EUR"), Exchange: strPtr("PAR")}, true},
		{"manual", AssetInput{PriceSource: PriceSourceManual, QuoteCurrency: strPtr("EUR")}, true},
		{"none", AssetInput{}, true},
		{"unknown source", AssetInput{PriceSource: "bloomberg"}, false},
		{"yahoo without id", AssetInput{PriceSource: PriceSourceYahoo, QuoteCurrency: strPtr("EUR")}, false},
		{"yahoo without currency", AssetInput{PriceSource: PriceSourceYahoo, PriceSourceID: strPtr("CW8.PA")}, false},
		{"manual without currency", AssetInput{PriceSource: PriceSourceManual}, false},
		{"invalid currency", AssetInput{PriceSource: PriceSourceManual, QuoteCurrency: strPtr("€")}, false},
		{"exchange too long", AssetInput{Exchange: strPtr(string(long))}, false},
		{"source id too long", AssetInput{PriceSource: PriceSourceYahoo, PriceSourceID: strPtr(string(long)), QuoteCurrency: strPtr("EUR")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.input.Symbol, tt.input.Name, tt.input.Type = "X", "X", AssetOther
			ok, err := tt.input.IsValid()
			assert.Equal(t, tt.valid, ok)
			if !tt.valid {
				assert.ErrorIs(t, err, ErrAssetPriceMappingInvalid)
			}
		})
	}
}

func TestManualPriceInput(t *testing.T) {
	now := time.Date(2025, 1, 10, 12, 0, 0, 0, time.UTC)
	day, err := ManualPriceInput{Date: "2025-01-10", Close: decimal.NewFromInt(1)}.IsValid(now)
	assert.NoError(t, err)
	assert.Equal(t, time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC), day)

	_, err = ManualPriceInput{Date: "2025-01-11", Close: decimal.NewFromInt(1)}.IsValid(now)
	assert.ErrorIs(t, err, ErrAssetPriceDateInvalid)
	_, err = ManualPriceInput{Date: "1800-01-01", Close: decimal.NewFromInt(1)}.IsValid(now)
	assert.ErrorIs(t, err, ErrAssetPriceDateInvalid)
	_, err = ManualPriceInput{Date: "2025-01-01", Close: decimal.Zero}.IsValid(now)
	assert.ErrorIs(t, err, ErrAssetPriceCloseInvalid)
}

func TestAccountInputWrappers(t *testing.T) {
	for _, accountType := range []AccountType{AccountTypePEA, AccountTypePEAPME, AccountTypeCTO, AccountTypeAssuranceVie,
		AccountTypePER, AccountTypeSavings} {
		assert.True(t, accountType.IsValid())
	}

	input := AccountInput{BrokerID: uuid.New(), Name: "PEA", Type: " PEA ", OpenedAt: strPtr(" 2019-05-02 "), TrackCash: true}
	input.Normalize()
	ok, err := input.IsValid(true)
	assert.True(t, ok)
	assert.NoError(t, err)
	assert.Equal(t, AccountTypePEA, input.Type)
	assert.Equal(t, time.Date(2019, 5, 2, 0, 0, 0, 0, time.UTC), *input.OpenedAtDate())

	input.OpenedAt = strPtr(" ")
	input.Normalize()
	assert.Nil(t, input.OpenedAt)
	assert.Nil(t, input.OpenedAtDate())

	for _, openedAt := range []string{"02/05/2019", "2999-01-01", "1800-01-01"} {
		input.OpenedAt = strPtr(openedAt)
		ok, err = input.IsValid(true)
		assert.False(t, ok, openedAt)
		assert.ErrorIs(t, err, ErrAccountOpenedAtInvalid)
	}
}
