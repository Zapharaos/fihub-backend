package service

import (
	"context"
	"errors"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/security"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// parseAssetInput maps, normalizes and validates a proto AssetInput
func parseAssetInput(in *transactionpb.AssetInput) (models.AssetInput, error) {
	input := mappers.AssetInputFromProto(in)
	input.Normalize()
	if _, err := input.IsValid(); err != nil {
		return input, err
	}
	return input, nil
}

// getAsset retrieves an asset and converts failures to gRPC status errors
func getAsset(assetID uuid.UUID) (models.Asset, error) {
	asset, found, err := repositories.A().Get(assetID)
	if err != nil {
		zap.L().Error("Cannot get asset", zap.String("uuid", assetID.String()), zap.Error(err))
		return asset, status.Error(codes.Internal, "Failed to get asset")
	}
	if !found {
		return asset, status.Error(codes.NotFound, "Asset not found")
	}
	return asset, nil
}

// CreateAsset implements the CreateAsset RPC method (any authenticated user).
func (s *Service) CreateAsset(ctx context.Context, req *transactionpb.CreateAssetRequest) (*transactionpb.CreateAssetResponse, error) {
	input, err := parseAssetInput(req.GetInput())
	if err != nil {
		zap.L().Warn("Asset validation failed", zap.Error(err))
		return &transactionpb.CreateAssetResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	// Any user may create an asset: only a CoinGecko image is accepted as logo (the administrators set the others)
	if input.LogoURL != nil && *input.LogoURL != "" && !models.IsCoinGeckoLogoURL(*input.LogoURL) {
		return &transactionpb.CreateAssetResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetLogoInvalid.Error())
	}

	// A stock without country receives the country of its ISIN prefix (the issuer; Yahoo search data has none)
	if input.Country == nil || *input.Country == "" {
		input.Country = models.CountryFromISIN(input.Type, input.ISIN)
	}

	assetID, err := repositories.A().Create(input)
	if errors.Is(err, models.ErrAssetExists) {
		// An existing asset without price mapping receives the mapping of the chosen candidate
		if asset, mapped := mapExistingAsset(input); mapped {
			return &transactionpb.CreateAssetResponse{Asset: mappers.AssetToProto(asset)}, nil
		}
		return &transactionpb.CreateAssetResponse{}, assetExistsStatus(input)
	}
	if err != nil {
		zap.L().Warn("Create asset", zap.Error(err))
		return &transactionpb.CreateAssetResponse{}, writeErrorStatus(err, "Failed to create asset")
	}

	asset, err := getAsset(assetID)
	if err != nil {
		return &transactionpb.CreateAssetResponse{}, err
	}
	return &transactionpb.CreateAssetResponse{Asset: mappers.AssetToProto(asset)}, nil
}

// GetAsset implements the GetAsset RPC method.
func (s *Service) GetAsset(ctx context.Context, req *transactionpb.GetAssetRequest) (*transactionpb.GetAssetResponse, error) {
	assetID, err := uuid.Parse(req.GetId())
	if err != nil {
		return &transactionpb.GetAssetResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetInvalid.Error())
	}

	asset, err := getAsset(assetID)
	if err != nil {
		return &transactionpb.GetAssetResponse{}, err
	}
	return &transactionpb.GetAssetResponse{Asset: mappers.AssetToProto(asset)}, nil
}

// UpdateAsset implements the UpdateAsset RPC method (permission admin.assets.update).
func (s *Service) UpdateAsset(ctx context.Context, req *transactionpb.UpdateAssetRequest) (*transactionpb.UpdateAssetResponse, error) {
	if err := security.Facade().CheckPermission(ctx, "admin.assets.update"); err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return &transactionpb.UpdateAssetResponse{}, err
	}

	assetID, err := uuid.Parse(req.GetId())
	if err != nil {
		return &transactionpb.UpdateAssetResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetInvalid.Error())
	}

	input, err := parseAssetInput(req.GetInput())
	if err != nil {
		zap.L().Warn("Asset validation failed", zap.Error(err))
		return &transactionpb.UpdateAssetResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	if _, err := getAsset(assetID); err != nil {
		return &transactionpb.UpdateAssetResponse{}, err
	}

	if err := repositories.A().Update(assetID, input); err != nil {
		zap.L().Warn("Update asset", zap.Error(err))
		return &transactionpb.UpdateAssetResponse{}, writeErrorStatus(err, "Failed to update asset")
	}

	asset, err := getAsset(assetID)
	if err != nil {
		return &transactionpb.UpdateAssetResponse{}, err
	}
	return &transactionpb.UpdateAssetResponse{Asset: mappers.AssetToProto(asset)}, nil
}

// DeleteAsset implements the DeleteAsset RPC method (permission admin.assets.delete).
// An asset used by transactions cannot be deleted (asset-in-use).
func (s *Service) DeleteAsset(ctx context.Context, req *transactionpb.DeleteAssetRequest) (*transactionpb.DeleteAssetResponse, error) {
	if err := security.Facade().CheckPermission(ctx, "admin.assets.delete"); err != nil {
		zap.L().Error("CheckPermission", zap.Error(err))
		return &transactionpb.DeleteAssetResponse{}, err
	}

	assetID, err := uuid.Parse(req.GetId())
	if err != nil {
		return &transactionpb.DeleteAssetResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetInvalid.Error())
	}

	if _, err := getAsset(assetID); err != nil {
		return &transactionpb.DeleteAssetResponse{}, err
	}

	if err := repositories.A().Delete(assetID); err != nil {
		zap.L().Warn("Delete asset", zap.Error(err))
		return &transactionpb.DeleteAssetResponse{}, writeErrorStatus(err, "Failed to delete asset")
	}
	return &transactionpb.DeleteAssetResponse{}, nil
}

// ListAssets implements the ListAssets RPC method.
func (s *Service) ListAssets(ctx context.Context, req *transactionpb.ListAssetsRequest) (*transactionpb.ListAssetsResponse, error) {
	page, pageSize, err := models.NormalizePagination(int(req.GetPage()), int(req.GetPageSize()),
		models.DefaultAssetPageSize, models.MaxPageSize)
	if err != nil {
		return &transactionpb.ListAssetsResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	filter := models.AssetFilter{
		Search:   req.GetSearch(),
		Type:     models.AssetType(req.GetType()),
		Page:     page,
		PageSize: pageSize,
	}
	if filter.Type != "" && !filter.Type.IsValid() {
		return &transactionpb.ListAssetsResponse{}, status.Error(codes.InvalidArgument, errors.New("type-invalid").Error())
	}

	assets, total, err := repositories.A().List(filter)
	if err != nil {
		zap.L().Error("List assets", zap.Error(err))
		return &transactionpb.ListAssetsResponse{}, status.Error(codes.Internal, "Failed to list assets")
	}

	return &transactionpb.ListAssetsResponse{
		Assets:   mappers.AssetsToProto(assets),
		Total:    total,
		Page:     int32(page),
		PageSize: int32(pageSize),
	}, nil
}

// mapExistingAsset sets the price mapping of the input on the asset it conflicts with, when that asset has no
// mapping yet (e.g. created by an import). Mapped assets are only changed by the administrators.
func mapExistingAsset(input models.AssetInput) (models.Asset, bool) {
	if input.PriceSource == models.PriceSourceNone || input.PriceSource == "" {
		return models.Asset{}, false
	}
	existing, found, err := repositories.A().FindDuplicate(input)
	if err != nil || !found || (existing.PriceSource != models.PriceSourceNone && existing.PriceSource != "") {
		return models.Asset{}, false
	}
	updated, err := repositories.A().SetPriceMapping(existing.ID, input)
	if err != nil || !updated {
		if err != nil {
			zap.L().Warn("Set asset price mapping", zap.String("uuid", existing.ID.String()), zap.Error(err))
		}
		return models.Asset{}, false
	}
	asset, found, err := repositories.A().Get(existing.ID)
	if err != nil || !found {
		return models.Asset{}, false
	}
	return asset, true
}

// assetExistsStatus builds an asset-exists conflict error carrying the existing asset as status detail
func assetExistsStatus(input models.AssetInput) error {
	st := status.New(codes.Aborted, models.ErrAssetExists.Error())
	existing, found, err := repositories.A().FindDuplicate(input)
	if err != nil || !found {
		return st.Err()
	}
	withDetails, err := st.WithDetails(mappers.AssetToProto(existing))
	if err != nil {
		return st.Err()
	}
	return withDetails.Err()
}

// SetAssetAlias implements the SetAssetAlias RPC method: the custom name of an asset for the user.
func (s *Service) SetAssetAlias(ctx context.Context, req *transactionpb.SetAssetAliasRequest) (*transactionpb.SetAssetAliasResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return &transactionpb.SetAssetAliasResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	assetID, err := uuid.Parse(req.GetAssetId())
	if err != nil {
		return &transactionpb.SetAssetAliasResponse{}, status.Error(codes.InvalidArgument, models.ErrAssetInvalid.Error())
	}
	alias, err := models.NormalizeAssetAlias(req.GetAlias())
	if err != nil {
		return &transactionpb.SetAssetAliasResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	found, err := repositories.A().SetAlias(userID, assetID, alias)
	if err != nil {
		zap.L().Error("Set asset alias", zap.Error(err))
		return &transactionpb.SetAssetAliasResponse{}, status.Error(codes.Internal, "Failed to set the asset alias")
	}
	if !found {
		return &transactionpb.SetAssetAliasResponse{}, status.Error(codes.NotFound, "Asset not found")
	}
	response := &transactionpb.SetAssetAliasResponse{}
	if alias != "" {
		response.Alias = &alias
	}
	return response, nil
}

// ListAssetAliases implements the ListAssetAliases RPC method: the assets the user named.
func (s *Service) ListAssetAliases(ctx context.Context, req *transactionpb.ListAssetAliasesRequest) (*transactionpb.ListAssetAliasesResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return &transactionpb.ListAssetAliasesResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	assets, err := repositories.A().ListAliases(userID)
	if err != nil {
		zap.L().Error("List asset aliases", zap.Error(err))
		return &transactionpb.ListAssetAliasesResponse{}, status.Error(codes.Internal, "Failed to list the asset aliases")
	}
	return &transactionpb.ListAssetAliasesResponse{Assets: mappers.AssetsToProto(assets)}, nil
}
