package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/pricingpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// RefreshPricesResponse is the response of a price refresh request
type RefreshPricesResponse struct {
	Queued bool `json:"queued"`
}

// SearchAssets godoc
//
// @Id 				SearchAssets
//
// @Summary 		Search assets
// @Description 	Searches the local assets (symbol, name, ISIN) and the price providers (Yahoo Finance for the
// @Description 	stocks, ETFs and funds, by ticker, name or ISIN; CoinGecko for the crypto-assets). A candidate is
// @Description 	created as an asset with its price mapping through POST /asset (price_source, price_source_id,
// @Description 	quote_currency, exchange). Candidates already known locally are omitted.
// @Tags 			Assets
// @Produce 		json
// @Param 			q query 		string true 				"ticker, name or ISIN"
// @Security 		Bearer
// @Success 		200 {object} 	models.AssetSearchResult 	"local assets and provider candidates"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (search-query-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/assets/search [get]
func SearchAssets(w http.ResponseWriter, r *http.Request) {
	if _, ok := U().GetUserIDFromContext(r); !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Pricing().SearchAssets(r.Context(), &pricingpb.SearchAssetsRequest{Query: r.URL.Query().Get("q")})
	if err != nil {
		zap.L().Warn("Search assets", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AssetSearchResultFromProto(response))
}

// GetAssetPrices godoc
//
// @Id 				GetAssetPrices
//
// @Summary 		Get the price history of an asset
// @Description 	Returns the daily closes of an asset between start and end (YYYY-MM-DD, default: the last year).
// @Description 	Days without quotation hold the last known close; missing days are fetched from the provider.
// @Tags 			Assets
// @Produce 		json
// @Param 			id path 		string true 				"asset ID"
// @Param 			start query 	string false 				"first day (YYYY-MM-DD)"
// @Param 			end query 		string false 				"last day (YYYY-MM-DD)"
// @Security 		Bearer
// @Success 		200 {array} 	models.AssetPrice 			"daily closes"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (price-date-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (asset-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/{id}/prices [get]
func GetAssetPrices(w http.ResponseWriter, r *http.Request) {
	assetID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	response, err := clients.C().Pricing().GetAssetPrices(r.Context(), &pricingpb.GetAssetPricesRequest{
		AssetId: assetID.String(),
		Start:   r.URL.Query().Get("start"),
		End:     r.URL.Query().Get("end"),
	})
	if err != nil {
		zap.L().Warn("Get asset prices", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AssetPricesFromProto(response.GetPrices()))
}

// RefreshAssetPrices godoc
//
// @Id 				RefreshAssetPrices
//
// @Summary 		Refresh the prices of an asset
// @Description 	Queues a refresh of the closes of an asset priced by a provider (history from its first transaction).
// @Tags 			Assets
// @Produce 		json
// @Param 			id path 		string true 				"asset ID"
// @Security 		Bearer
// @Success 		202 {object} 	handlers.RefreshPricesResponse 	"refresh queued"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (asset-price-mapping-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (asset-not-found)"
// @Failure 		409 {object} 	render.ErrorResponse 		"Conflict (price-refresh-busy)"
// @Failure 		429 {string} 	string 						"Too Many Requests"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/{id}/prices/refresh [post]
func RefreshAssetPrices(w http.ResponseWriter, r *http.Request) {
	assetID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	refreshPrices(w, r, assetID)
}

// RefreshAllPrices godoc
//
// @Id 				RefreshAllPrices
//
// @Summary 		Refresh the prices of every held asset
// @Description 	Queues a refresh of the closes of every asset used by transactions, and of the exchange rates.
// @Description 	Days already cached are not requested again.
// @Tags 			Assets
// @Produce 		json
// @Security 		Bearer
// @Success 		202 {object} 	handlers.RefreshPricesResponse 	"refresh queued"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		409 {object} 	render.ErrorResponse 		"Conflict (price-refresh-busy)"
// @Failure 		429 {string} 	string 						"Too Many Requests"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/prices/refresh [post]
func RefreshAllPrices(w http.ResponseWriter, r *http.Request) {
	if _, ok := U().GetUserIDFromContext(r); !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	refreshPrices(w, r, uuid.Nil)
}

func refreshPrices(w http.ResponseWriter, r *http.Request, assetID uuid.UUID) {
	req := &pricingpb.RefreshPricesRequest{}
	if assetID != uuid.Nil {
		req.AssetId = assetID.String()
	}
	response, err := clients.C().Pricing().RefreshPrices(r.Context(), req)
	if err != nil {
		zap.L().Warn("Refresh prices", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	render.JSON(w, r, RefreshPricesResponse{Queued: response.GetQueued()})
}

// SetAssetManualPrice godoc
//
// @Id 				SetAssetManualPrice
//
// @Summary 		Set a manual price of an asset
// @Description 	Creates or replaces the close of a day for an asset with a manual price source (euro funds,
// @Description 	unlisted assets). The user must have transactions of the asset.
// @Tags 			Assets
// @Accept 			json
// @Produce 		json
// @Param 			id path 		string true 				"asset ID"
// @Param 			price body 		models.ManualPriceInput true 	"price"
// @Security 		Bearer
// @Success 		200 {object} 	models.AssetPrice 			"price"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (price-date-invalid, price-close-invalid, asset-price-not-manual, asset-not-held)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (asset-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/{id}/prices [put]
func SetAssetManualPrice(w http.ResponseWriter, r *http.Request) {
	userID, assetID, ok := pricingRequestIDs(w, r)
	if !ok {
		return
	}
	var input models.ManualPriceInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Manual price json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	response, err := clients.C().Pricing().UpsertManualPrice(r.Context(), &pricingpb.UpsertManualPriceRequest{
		UserId:  userID,
		AssetId: assetID.String(),
		Date:    input.Date,
		Close:   input.Close.String(),
	})
	if err != nil {
		zap.L().Warn("Set manual price", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.AssetPriceFromProto(response.GetPrice()))
}

// DeleteAssetManualPrice godoc
//
// @Id 				DeleteAssetManualPrice
//
// @Summary 		Delete a manual price of an asset
// @Description 	Deletes the close of a day for an asset with a manual price source.
// @Tags 			Assets
// @Param 			id path 		string true 				"asset ID"
// @Param 			date path 		string true 				"day (YYYY-MM-DD)"
// @Security 		Bearer
// @Success 		204 			"No Content"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (price-date-invalid, asset-price-not-manual, asset-not-held)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (asset-not-found, price-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/asset/{id}/prices/{date} [delete]
func DeleteAssetManualPrice(w http.ResponseWriter, r *http.Request) {
	userID, assetID, ok := pricingRequestIDs(w, r)
	if !ok {
		return
	}
	date, ok := U().ParseParamString(w, r, "date")
	if !ok {
		return
	}
	_, err := clients.C().Pricing().DeleteManualPrice(r.Context(), &pricingpb.DeleteManualPriceRequest{
		UserId:  userID,
		AssetId: assetID.String(),
		Date:    date,
	})
	if err != nil {
		zap.L().Warn("Delete manual price", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pricingRequestIDs returns the authenticated user id and the asset id of the path
func pricingRequestIDs(w http.ResponseWriter, r *http.Request) (string, uuid.UUID, bool) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return "", uuid.Nil, false
	}
	assetID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return "", uuid.Nil, false
	}
	return userID, assetID, true
}
