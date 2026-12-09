package mappers

import (
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
)

// PricingAssetToProto converts a models.Asset to a pricingpb.Asset
func PricingAssetToProto(a models.Asset) *pricingpb.Asset {
	return &pricingpb.Asset{
		Id:            a.ID.String(),
		Symbol:        a.Symbol,
		Name:          a.Name,
		Type:          string(a.Type),
		Isin:          a.ISIN,
		QuoteCurrency: a.QuoteCurrency,
		Exchange:      a.Exchange,
		PriceSource:   string(a.PriceSource),
		PriceSourceId: a.PriceSourceID,
		LastPriceDate: DateToProto(a.LastPriceDate),
		LogoUrl:       a.LogoURL,
	}
}

// PricingAssetFromProto converts a pricingpb.Asset to a models.Asset
func PricingAssetFromProto(a *pricingpb.Asset) models.Asset {
	return models.Asset{
		ID:            parseUUIDOrNil(a.GetId()),
		Symbol:        a.GetSymbol(),
		Name:          a.GetName(),
		Type:          models.AssetType(a.GetType()),
		ISIN:          a.Isin,
		QuoteCurrency: a.QuoteCurrency,
		Exchange:      a.Exchange,
		PriceSource:   models.PriceSource(a.GetPriceSource()),
		PriceSourceID: a.PriceSourceId,
		LastPriceDate: DateFromProto(a.LastPriceDate),
		LogoURL:       a.LogoUrl,
	}
}

// AssetCandidateToProto converts a models.AssetCandidate
func AssetCandidateToProto(c models.AssetCandidate) *pricingpb.AssetCandidate {
	return &pricingpb.AssetCandidate{
		Symbol:        c.Symbol,
		Name:          c.Name,
		Isin:          c.ISIN,
		Exchange:      c.Exchange,
		QuoteCurrency: c.QuoteCurrency,
		Type:          string(c.Type),
		Source:        string(c.Source),
		SourceId:      c.SourceID,
		LogoUrl:       c.LogoURL,
	}
}

// AssetCandidateFromProto converts a pricingpb.AssetCandidate
func AssetCandidateFromProto(c *pricingpb.AssetCandidate) models.AssetCandidate {
	return models.AssetCandidate{
		Symbol:        c.GetSymbol(),
		Name:          c.GetName(),
		ISIN:          c.Isin,
		Exchange:      c.Exchange,
		QuoteCurrency: c.QuoteCurrency,
		Type:          models.AssetType(c.GetType()),
		Source:        models.PriceSource(c.GetSource()),
		SourceID:      c.GetSourceId(),
		LogoURL:       c.LogoUrl,
	}
}

// AssetSearchResultToProto converts a models.AssetSearchResult
func AssetSearchResultToProto(r models.AssetSearchResult) *pricingpb.SearchAssetsResponse {
	resp := &pricingpb.SearchAssetsResponse{
		Assets:     make([]*pricingpb.Asset, len(r.Assets)),
		Candidates: make([]*pricingpb.AssetCandidate, len(r.Candidates)),
	}
	for i, a := range r.Assets {
		resp.Assets[i] = PricingAssetToProto(a)
	}
	for i, c := range r.Candidates {
		resp.Candidates[i] = AssetCandidateToProto(c)
	}
	return resp
}

// AssetSearchResultFromProto converts a pricingpb.SearchAssetsResponse
func AssetSearchResultFromProto(r *pricingpb.SearchAssetsResponse) models.AssetSearchResult {
	result := models.AssetSearchResult{
		Assets:     make([]models.Asset, len(r.GetAssets())),
		Candidates: make([]models.AssetCandidate, len(r.GetCandidates())),
	}
	for i, a := range r.GetAssets() {
		result.Assets[i] = PricingAssetFromProto(a)
	}
	for i, c := range r.GetCandidates() {
		result.Candidates[i] = AssetCandidateFromProto(c)
	}
	return result
}

// AssetPriceToProto converts a models.AssetPrice
func AssetPriceToProto(p models.AssetPrice) *pricingpb.AssetPrice {
	return &pricingpb.AssetPrice{Date: p.Date, Close: p.Close.String(), Currency: p.Currency, Source: string(p.Source)}
}

// AssetPriceFromProto converts a pricingpb.AssetPrice (an invalid close becomes zero)
func AssetPriceFromProto(p *pricingpb.AssetPrice) models.AssetPrice {
	value, err := decimal.NewFromString(p.GetClose())
	if err != nil {
		value = decimal.Zero
	}
	return models.AssetPrice{Date: p.GetDate(), Close: value, Currency: p.GetCurrency(), Source: models.PriceSource(p.GetSource())}
}

// AssetPricesToProto converts a slice of models.AssetPrice
func AssetPricesToProto(prices []models.AssetPrice) []*pricingpb.AssetPrice {
	result := make([]*pricingpb.AssetPrice, len(prices))
	for i, p := range prices {
		result[i] = AssetPriceToProto(p)
	}
	return result
}

// AssetPricesFromProto converts a slice of pricingpb.AssetPrice
func AssetPricesFromProto(prices []*pricingpb.AssetPrice) []models.AssetPrice {
	result := make([]models.AssetPrice, len(prices))
	for i, p := range prices {
		result[i] = AssetPriceFromProto(p)
	}
	return result
}
