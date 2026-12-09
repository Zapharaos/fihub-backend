package models

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func strPtr(s string) *string { return &s }

func TestAssetTypeIsValid(t *testing.T) {
	for _, at := range AssetTypes {
		assert.True(t, at.IsValid())
	}
	assert.False(t, AssetType("nope").IsValid())
}

func TestAssetInputNormalize(t *testing.T) {
	a := AssetInput{Symbol: " BTC ", Name: " Bitcoin ", Type: " Crypto ", ISIN: strPtr(" ")}
	a.Normalize()
	assert.Equal(t, "BTC", a.Symbol)
	assert.Equal(t, "Bitcoin", a.Name)
	assert.Equal(t, AssetCrypto, a.Type)
	assert.Nil(t, a.ISIN)

	a = AssetInput{Symbol: "AAPL", Name: "Apple", Type: AssetStock, ISIN: strPtr("us0378331005")}
	a.Normalize()
	assert.Equal(t, "US0378331005", *a.ISIN)
}

func TestAssetInputIsValid(t *testing.T) {
	tests := []struct {
		name  string
		input AssetInput
		valid bool
	}{
		{"valid", AssetInput{Symbol: "BTC", Name: "Bitcoin", Type: AssetCrypto}, true},
		{"valid isin", AssetInput{Symbol: "AAPL", Name: "Apple", Type: AssetStock, ISIN: strPtr("US0378331005")}, true},
		{"symbol", AssetInput{Name: "Bitcoin", Type: AssetCrypto}, false},
		{"symbol too long", AssetInput{Symbol: strings.Repeat("A", 101), Name: "x", Type: AssetCrypto}, false},
		{"name", AssetInput{Symbol: "BTC", Type: AssetCrypto}, false},
		{"type", AssetInput{Symbol: "BTC", Name: "Bitcoin", Type: "coin"}, false},
		{"isin", AssetInput{Symbol: "AAPL", Name: "Apple", Type: AssetStock, ISIN: strPtr("US03783310")}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := tt.input.IsValid()
			assert.Equal(t, tt.valid, ok)
			if !tt.valid {
				assert.Equal(t, ErrAssetInvalid, err)
			}
		})
	}
}

func TestPagination(t *testing.T) {
	page, size, err := NormalizePagination(0, 0, DefaultTransactionPageSize, MaxPageSize)
	assert.NoError(t, err)
	assert.Equal(t, 1, page)
	assert.Equal(t, DefaultTransactionPageSize, size)

	_, _, err = NormalizePagination(1, MaxPageSize+1, DefaultTransactionPageSize, MaxPageSize)
	assert.Equal(t, ErrPageInvalid, err)
	_, _, err = NormalizePagination(-1, 10, DefaultTransactionPageSize, MaxPageSize)
	assert.Equal(t, ErrPageInvalid, err)

	assert.Equal(t, 50, Offset(3, 25))

	p := NewPage[int](nil, 0, 1, 25)
	assert.NotNil(t, p.Items)
}

// TestAssetLogoURL tests the validation of the logo of an asset
func TestAssetLogoURL(t *testing.T) {
	assert.True(t, IsValidLogoURL("https://example.com/logo.png"))
	assert.False(t, IsValidLogoURL("http://example.com/logo.png"))
	assert.False(t, IsValidLogoURL("https://user:pw@example.com/logo.png"))
	assert.False(t, IsValidLogoURL("javascript:alert(1)"))
	assert.False(t, IsValidLogoURL("https://example.com/"+strings.Repeat("a", AssetLogoURLMaxLength)))
	assert.True(t, IsCoinGeckoLogoURL("https://coin-images.coingecko.com/coins/images/1/large/bitcoin.png"))
	assert.False(t, IsCoinGeckoLogoURL("https://evilcoingecko.com/x.png"))

	logo := "  https://example.com/logo.png "
	input := AssetInput{Symbol: "AAPL", Name: "Apple", Type: AssetStock, LogoURL: &logo}
	input.Normalize()
	assert.Equal(t, "https://example.com/logo.png", *input.LogoURL)
	ok, err := input.IsValid()
	assert.True(t, ok)
	assert.NoError(t, err)

	empty := ""
	input.LogoURL = &empty
	ok, _ = input.IsValid()
	assert.True(t, ok, "an empty logo clears it")

	bad := "ftp://example.com/logo.png"
	input.LogoURL = &bad
	_, err = input.IsValid()
	assert.ErrorIs(t, err, ErrAssetLogoInvalid)
}

func TestCountryFromISIN(t *testing.T) {
	assert.Equal(t, strPtr("FR"), CountryFromISIN(AssetStock, strPtr("FR0000120271")))
	assert.Equal(t, strPtr("US"), CountryFromISIN(AssetStock, strPtr("US0378331005")))
	assert.Nil(t, CountryFromISIN(AssetETF, strPtr("IE00B4L5Y983")))
	assert.Nil(t, CountryFromISIN(AssetStock, strPtr("XS1234567890")))
	assert.Nil(t, CountryFromISIN(AssetStock, nil))
	assert.Nil(t, CountryFromISIN(AssetStock, strPtr("nope")))
}

func TestAssetInputCountry(t *testing.T) {
	a := AssetInput{Symbol: "AI", Name: "Air Liquide", Type: AssetStock, Country: strPtr(" fr ")}
	a.Normalize()
	assert.Equal(t, "FR", *a.Country)
	ok, err := a.IsValid()
	assert.True(t, ok)
	assert.NoError(t, err)
	a.Country = strPtr("FRA")
	_, err = a.IsValid()
	assert.ErrorIs(t, err, ErrAssetCountryInvalid)
	a.Country = strPtr("")
	_, err = a.IsValid()
	assert.NoError(t, err)
}
