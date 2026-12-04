package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// AssetConflictResponse is the 409 body of a duplicated asset creation
type AssetConflictResponse struct {
	render.ErrorResponse
	Asset models.Asset `json:"asset"`
}

// existingAssetFromError extracts the existing asset from an asset-exists gRPC error
func existingAssetFromError(err error) (models.Asset, bool) {
	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.Aborted {
		return models.Asset{}, false
	}
	for _, detail := range st.Details() {
		if asset, ok := detail.(*transactionpb.Asset); ok {
			return mappers.AssetFromProto(asset), true
		}
	}
	return models.Asset{}, false
}

// CreateAsset godoc
//
// @Id 				CreateAsset
//
// @Summary 		Create an asset
// @Description 	Create a new asset (any authenticated user).
// @Tags 			Assets
// @Accept 			json
// @Produce 		json
// @Param 			asset body 		models.AssetInput true 		"asset (json)"
// @Security 		Bearer
// @Success 		200 {object} 	models.Asset 				"asset"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (asset-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		409 {object} 	handlers.AssetConflictResponse 	"Conflict (asset-exists, with the existing asset)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset [post]
func CreateAsset(w http.ResponseWriter, r *http.Request) {
	var input models.AssetInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Asset json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	response, err := clients.C().Transaction().CreateAsset(r.Context(), &transactionpb.CreateAssetRequest{
		Input: mappers.AssetInputToProto(input),
	})
	if err != nil {
		zap.L().Warn("Create asset", zap.Error(err))
		if existing, ok := existingAssetFromError(err); ok {
			w.WriteHeader(http.StatusConflict)
			render.JSON(w, r, AssetConflictResponse{
				ErrorResponse: render.ErrorResponse{Title: render.TitleConflict, Message: models.ErrAssetExists.Error()},
				Asset:         existing,
			})
			return
		}
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.AssetFromProto(response.GetAsset()))
}

// GetAsset godoc
//
// @Id 				GetAsset
//
// @Summary 		Get an asset
// @Description 	Get an asset.
// @Tags 			Assets
// @Produce 		json
// @Param 			id path 		string true 				"asset ID"
// @Security 		Bearer
// @Success 		200 {object} 	models.Asset 				"asset"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/{id} [get]
func GetAsset(w http.ResponseWriter, r *http.Request) {
	assetID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	response, err := clients.C().Transaction().GetAsset(r.Context(), &transactionpb.GetAssetRequest{
		Id: assetID.String(),
	})
	if err != nil {
		zap.L().Warn("Get asset", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.AssetFromProto(response.GetAsset()))
}

// UpdateAsset godoc
//
// @Id 				UpdateAsset
//
// @Summary 		Update an asset
// @Description 	Update an asset. (Permission: <b>admin.assets.update</b>)
// @Tags 			Assets
// @Accept 			json
// @Produce 		json
// @Param 			id path 		string true 				"asset ID"
// @Param 			asset body 		models.AssetInput true 		"asset (json)"
// @Security 		Bearer
// @Success 		200 {object} 	models.Asset 				"asset"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (asset-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found"
// @Failure 		409 {object} 	render.ErrorResponse 		"Conflict (asset-exists)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/{id} [put]
func UpdateAsset(w http.ResponseWriter, r *http.Request) {
	assetID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	var input models.AssetInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Asset json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	response, err := clients.C().Transaction().UpdateAsset(r.Context(), &transactionpb.UpdateAssetRequest{
		Id:    assetID.String(),
		Input: mappers.AssetInputToProto(input),
	})
	if err != nil {
		zap.L().Warn("Update asset", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.AssetFromProto(response.GetAsset()))
}

// DeleteAsset godoc
//
// @Id 				DeleteAsset
//
// @Summary 		Delete an asset
// @Description 	Delete an asset not used by any transaction. (Permission: <b>admin.assets.delete</b>)
// @Tags 			Assets
// @Param 			id path 		string true 				"asset ID"
// @Security 		Bearer
// @Success 		200 {string} 	string 						"Status OK"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found"
// @Failure 		409 {object} 	render.ErrorResponse 		"Conflict (asset-in-use)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/{id} [delete]
func DeleteAsset(w http.ResponseWriter, r *http.Request) {
	assetID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	_, err := clients.C().Transaction().DeleteAsset(r.Context(), &transactionpb.DeleteAssetRequest{
		Id: assetID.String(),
	})
	if err != nil {
		zap.L().Warn("Delete asset", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.OK(w, r)
}

// ListAssets godoc
//
// @Id 				ListAssets
//
// @Summary 		List assets
// @Description 	Gets a page of assets (case-insensitive search on symbol, name and isin).
// @Tags 			Assets
// @Produce 		json
// @Param 			search 		query 	string 	false 	"search text"
// @Param 			type 		query 	string 	false 	"crypto | stock | etf | fund | bond | cash | other"
// @Param 			page 		query 	int 	false 	"page (default 1)"
// @Param 			page_size 	query 	int 	false 	"page size (default 20, max 200)"
// @Security 		Bearer
// @Success 		200 {object} 	models.AssetPage 	"Page of assets"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (page-invalid, type-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset [get]
func ListAssets(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	page, err := parseQueryInt(query.Get("page"))
	if err != nil || page < 0 {
		render.BadRequest(w, r, models.ErrPageInvalid)
		return
	}
	pageSize, err := parseQueryInt(query.Get("page_size"))
	if err != nil || pageSize < 0 || pageSize > models.MaxPageSize {
		render.BadRequest(w, r, models.ErrPageInvalid)
		return
	}

	response, err := clients.C().Transaction().ListAssets(r.Context(), &transactionpb.ListAssetsRequest{
		Search:   query.Get("search"),
		Type:     query.Get("type"),
		Page:     int32(page),
		PageSize: int32(pageSize),
	})
	if err != nil {
		zap.L().Warn("List assets", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, models.NewPage(mappers.AssetsFromProto(response.GetAssets()), response.GetTotal(),
		int(response.GetPage()), int(response.GetPageSize())))
}
