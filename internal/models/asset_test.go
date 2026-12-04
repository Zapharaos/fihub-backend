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
