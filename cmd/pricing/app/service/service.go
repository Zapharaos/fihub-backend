// Package service implements the PricingService gRPC server
package service

import (
	"context"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/pricing/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/pricing"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// SearchTimeout bounds the provider searches
	SearchTimeout = 15 * time.Second
	// PricesTimeout bounds a price history request (it can fill gaps from the providers)
	PricesTimeout = time.Minute
	// localSearchLimit is the maximum number of local assets returned by a search
	localSearchLimit = 20
	// defaultHistoryDays is the history returned when no start is given
	defaultHistoryDays = 365
)

// Service implements pricingpb.PricingServiceServer
type Service struct {
	pricingpb.UnimplementedPricingServiceServer
	Engine *worker.Engine
	// Now returns the current time (replaced in tests)
	Now func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func internal(err error, message string) error {
	zap.L().Error(message, zap.Error(err))
	return status.Error(codes.Internal, message)
}

// getAsset returns an asset (NotFound asset-not-found)
func getAsset(ctx context.Context, id string) (models.Asset, error) {
	assetID, err := uuid.Parse(id)
	if err != nil {
		return models.Asset{}, status.Error(codes.InvalidArgument, models.ErrAssetInvalid.Error())
	}
	asset, found, err := repositories.R().GetAsset(ctx, assetID)
	if err != nil {
		return models.Asset{}, internal(err, "Failed to get asset")
	}
	if !found {
		return models.Asset{}, status.Error(codes.NotFound, models.ErrAssetNotFound.Error())
	}
	return asset, nil
}

func pricingAsset(a models.Asset) pricing.Asset {
	return pricing.Asset{ID: a.ID, PriceSource: a.PriceSource, PriceSourceID: a.PriceSourceID, QuoteCurrency: a.QuoteCurrency}
}

func currency(a models.Asset) string {
	if a.QuoteCurrency == nil {
		return ""
	}
	return *a.QuoteCurrency
}

// SearchAssets implements the SearchAssets RPC method: the local assets, then the provider candidates which are
// not known locally yet. A provider failure only removes its candidates.
func (s *Service) SearchAssets(ctx context.Context, req *pricingpb.SearchAssetsRequest) (*pricingpb.SearchAssetsResponse, error) {
	query := strings.TrimSpace(req.GetQuery())
	if n := utf8.RuneCountInString(query); n < models.AssetSearchMinLength || n > models.AssetSearchMaxLength {
		return &pricingpb.SearchAssetsResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetSearchInvalid.Error())
	}
	assets, err := repositories.R().SearchAssets(ctx, query, localSearchLimit)
	if err != nil {
		return &pricingpb.SearchAssetsResponse{}, internal(err, "Failed to search assets")
	}
	known := map[string]bool{}
	for _, a := range assets {
		if a.PriceSourceID != nil {
			known[string(a.PriceSource)+":"+*a.PriceSourceID] = true
		}
	}

	result := models.AssetSearchResult{Assets: assets, Candidates: []models.AssetCandidate{}}
	searchCtx, cancel := context.WithTimeout(ctx, SearchTimeout)
	defer cancel()
	candidates, err := pricing.S().Search(searchCtx, query)
	if err != nil {
		zap.L().Warn("Search price providers", zap.Error(err))
	}
	for _, c := range candidates {
		if !known[string(c.Source)+":"+c.SourceID] {
			result.Candidates = append(result.Candidates, c)
		}
	}
	return mappers.AssetSearchResultToProto(result), nil
}

// GetAssetPrices implements the GetAssetPrices RPC method: the daily closes of an asset (default: the last year).
// Missing days are filled from the provider of the asset.
func (s *Service) GetAssetPrices(ctx context.Context, req *pricingpb.GetAssetPricesRequest) (*pricingpb.GetAssetPricesResponse, error) {
	asset, err := getAsset(ctx, req.GetAssetId())
	if err != nil {
		return &pricingpb.GetAssetPricesResponse{}, err
	}
	end := pricing.Day(s.now())
	if req.GetEnd() != "" {
		if end, err = models.ParseDay(req.GetEnd()); err != nil {
			return &pricingpb.GetAssetPricesResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetPriceDateInvalid.Error())
		}
	}
	start := end.AddDate(0, 0, -defaultHistoryDays)
	if req.GetStart() != "" {
		if start, err = models.ParseDay(req.GetStart()); err != nil {
			return &pricingpb.GetAssetPricesResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetPriceDateInvalid.Error())
		}
	}
	if start.After(end) || end.Sub(start) > models.AssetPricesMaxDays*24*time.Hour {
		return &pricingpb.GetAssetPricesResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetPriceDateInvalid.Error())
	}

	pricesCtx, cancel := context.WithTimeout(ctx, PricesTimeout)
	defer cancel()
	closes, err := pricing.S().Closes(pricesCtx, pricingAsset(asset), start, end)
	if err != nil {
		return &pricingpb.GetAssetPricesResponse{}, internal(err, "Failed to get asset prices")
	}
	days := make([]string, 0, len(closes))
	for day := range closes {
		days = append(days, day)
	}
	sort.Strings(days)
	prices := make([]models.AssetPrice, len(days))
	for i, day := range days {
		prices[i] = models.AssetPrice{Date: day, Close: closes[day], Currency: currency(asset), Source: asset.PriceSource}
	}
	return &pricingpb.GetAssetPricesResponse{Prices: mappers.AssetPricesToProto(prices)}, nil
}

// RefreshPrices implements the RefreshPrices RPC method: queues a refresh of an asset, or of every held asset
func (s *Service) RefreshPrices(ctx context.Context, req *pricingpb.RefreshPricesRequest) (*pricingpb.RefreshPricesResponse, error) {
	assetID := uuid.Nil
	if req.GetAssetId() != "" {
		asset, err := getAsset(ctx, req.GetAssetId())
		if err != nil {
			return &pricingpb.RefreshPricesResponse{}, err
		}
		if !asset.PriceSource.IsProvider() {
			return &pricingpb.RefreshPricesResponse{}, status.Error(codes.FailedPrecondition, models.ErrAssetPriceMappingInvalid.Error())
		}
		assetID = asset.ID
	}
	if !s.Engine.Trigger(assetID) {
		return &pricingpb.RefreshPricesResponse{}, status.Error(codes.Aborted, models.ErrPriceRefreshBusy.Error())
	}
	return &pricingpb.RefreshPricesResponse{Queued: true}, nil
}

// manualAsset checks that the user can set the prices of an asset: a manual price source and transactions of the
// user with this asset
func manualAsset(ctx context.Context, userID, assetID string) (models.Asset, error) {
	user, err := uuid.Parse(userID)
	if err != nil {
		return models.Asset{}, status.Error(codes.InvalidArgument, "user-id-invalid")
	}
	asset, err := getAsset(ctx, assetID)
	if err != nil {
		return models.Asset{}, err
	}
	if asset.PriceSource != models.PriceSourceManual {
		return models.Asset{}, status.Error(codes.FailedPrecondition, models.ErrAssetPriceNotManual.Error())
	}
	holds, err := repositories.R().HoldsAsset(ctx, user, asset.ID)
	if err != nil {
		return models.Asset{}, internal(err, "Failed to check asset holding")
	}
	if !holds {
		return models.Asset{}, status.Error(codes.FailedPrecondition, models.ErrAssetNotHeld.Error())
	}
	return asset, nil
}

// UpsertManualPrice implements the UpsertManualPrice RPC method
func (s *Service) UpsertManualPrice(ctx context.Context, req *pricingpb.UpsertManualPriceRequest) (*pricingpb.AssetPriceResponse, error) {
	value, err := decimal.NewFromString(strings.TrimSpace(req.GetClose()))
	if err != nil {
		return &pricingpb.AssetPriceResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetPriceCloseInvalid.Error())
	}
	input := models.ManualPriceInput{Date: req.GetDate(), Close: value}
	day, err := input.IsValid(s.now())
	if err != nil {
		return &pricingpb.AssetPriceResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	asset, err := manualAsset(ctx, req.GetUserId(), req.GetAssetId())
	if err != nil {
		return &pricingpb.AssetPriceResponse{}, err
	}
	price := pricing.Price{AssetID: asset.ID, Date: day, Close: value, Currency: currency(asset), Source: models.PriceSourceManual}
	if err := pricing.R().Upsert(ctx, price); err != nil {
		return &pricingpb.AssetPriceResponse{}, internal(err, "Failed to save asset price")
	}
	return &pricingpb.AssetPriceResponse{Price: mappers.AssetPriceToProto(models.AssetPrice{
		Date: day.Format(pricing.DateLayout), Close: value, Currency: price.Currency, Source: models.PriceSourceManual,
	})}, nil
}

// DeleteManualPrice implements the DeleteManualPrice RPC method
func (s *Service) DeleteManualPrice(ctx context.Context, req *pricingpb.DeleteManualPriceRequest) (*pricingpb.DeleteManualPriceResponse, error) {
	day, err := models.ParseDay(req.GetDate())
	if err != nil {
		return &pricingpb.DeleteManualPriceResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetPriceDateInvalid.Error())
	}
	asset, err := manualAsset(ctx, req.GetUserId(), req.GetAssetId())
	if err != nil {
		return &pricingpb.DeleteManualPriceResponse{}, err
	}
	deleted, err := pricing.R().Delete(ctx, asset.ID, day)
	if err != nil {
		return &pricingpb.DeleteManualPriceResponse{}, internal(err, "Failed to delete asset price")
	}
	if !deleted {
		return &pricingpb.DeleteManualPriceResponse{}, status.Error(codes.NotFound, models.ErrAssetPriceNotFound.Error())
	}
	return &pricingpb.DeleteManualPriceResponse{}, nil
}
