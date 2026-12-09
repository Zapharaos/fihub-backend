package mappers

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

func strPtr(s string) *string { return &s }

func TestAssetSearchResultRoundTrip(t *testing.T) {
	lastPrice := time.Date(2025, 1, 3, 0, 0, 0, 0, time.UTC)
	result := models.AssetSearchResult{
		Assets: []models.Asset{{ID: uuid.New(), Symbol: "CW8", Name: "Amundi", Type: models.AssetETF, QuoteCurrency: strPtr("EUR"),
			Exchange: strPtr("PAR"), PriceSource: models.PriceSourceYahoo, PriceSourceID: strPtr("CW8.PA"), LastPriceDate: &lastPrice}},
		Candidates: []models.AssetCandidate{{Symbol: "BTC", Name: "Bitcoin", QuoteCurrency: strPtr("USD"), Type: models.AssetCrypto,
			Source: models.PriceSourceCoinGecko, SourceID: "bitcoin"}},
	}
	assert.Equal(t, result, AssetSearchResultFromProto(AssetSearchResultToProto(result)))
}

func TestAssetPricesRoundTrip(t *testing.T) {
	prices := []models.AssetPrice{{Date: "2025-01-03", Close: decimal.RequireFromString("512.5"), Currency: "EUR", Source: models.PriceSourceYahoo}}
	back := AssetPricesFromProto(AssetPricesToProto(prices))
	assert.Equal(t, prices[0].Date, back[0].Date)
	assert.True(t, prices[0].Close.Equal(back[0].Close))

	assert.True(t, AssetPriceFromProto(&pricingpb.AssetPrice{Close: "x"}).Close.IsZero())
}

func TestAssetPriceMappingRoundTrip(t *testing.T) {
	lastPrice := time.Date(2025, 1, 3, 0, 0, 0, 0, time.UTC)
	asset := models.Asset{ID: uuid.New(), Symbol: "CW8", PriceSource: models.PriceSourceYahoo, PriceSourceID: strPtr("CW8.PA"),
		QuoteCurrency: strPtr("EUR"), Exchange: strPtr("PAR"), LastPriceDate: &lastPrice}
	back := AssetFromProto(AssetToProto(asset))
	assert.Equal(t, asset.PriceSourceID, back.PriceSourceID)
	assert.Equal(t, asset.LastPriceDate, back.LastPriceDate)
	assert.Equal(t, models.PriceSourceYahoo, back.PriceSource)

	input := models.AssetInput{Symbol: "CW8", PriceSource: models.PriceSourceYahoo, PriceSourceID: strPtr("CW8.PA"), QuoteCurrency: strPtr("EUR")}
	assert.Equal(t, input, AssetInputFromProto(AssetInputToProto(input)))
}

func TestAccountWrapperFieldsRoundTrip(t *testing.T) {
	openedAt := time.Date(2019, 5, 2, 0, 0, 0, 0, time.UTC)
	account := models.Account{ID: uuid.New(), Type: models.AccountTypePEA, OpenedAt: &openedAt, TrackCash: true}
	back := AccountFromProto(AccountToProto(account))
	assert.Equal(t, &openedAt, back.OpenedAt)
	assert.True(t, back.TrackCash)

	input := models.AccountInput{Type: models.AccountTypeCTO, OpenedAt: strPtr("2019-05-02"), TrackCash: true}
	assert.Equal(t, "2019-05-02", AccountInputToProto(input).GetOpenedAt())
	assert.Equal(t, input.OpenedAt, AccountInputFromProto(AccountInputToProto(input)).OpenedAt)

	assert.Nil(t, DateFromProto(strPtr("x")))
	assert.Nil(t, DateToProto(nil))
	assert.Nil(t, AccountFromProto(&transactionpb.Account{}).OpenedAt)
}
