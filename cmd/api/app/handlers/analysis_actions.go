package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis/rebalance"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"go.uber.org/zap"
)

// SimulateSaleInput is the body of POST /analysis/simulate-sale
type SimulateSaleInput struct {
	AccountID string `json:"account_id"`
	AssetID   string `json:"asset_id"`
	// Quantity to sell (omitted: whole position)
	Quantity *float64 `json:"quantity,omitempty"`
}

// RebalanceInput is the body of POST /analysis/rebalance
type RebalanceInput struct {
	ExtraCash  float64  `json:"extra_cash"`
	AllowSales bool     `json:"allow_sales"`
	AccountIDs []string `json:"account_ids"`
}

// SimulateSale godoc
//
// @Id 				SimulateSale
//
// @Summary 		Simulate a sale
// @Description 	Estimates the sale of a position (whole position when quantity is omitted): proceeds, fees, cost
// @Description 	basis (average cost), realized P&L, French tax by account regime (PFU, PEA before / after 5 years,
// @Description 	life insurance before / after 8 years, PER), net proceeds and the weight of the position afterwards.
// @Tags 			Analysis
// @Accept 			json
// @Produce 		json
// @Param 			sale 	body 	handlers.SimulateSaleInput 	true 	"sale"
// @Security 		Bearer
// @Success 		200 {object} 	simulate.Result 			"simulated sale"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (body-invalid, account-invalid, asset-invalid, invalid-quantity, price-unavailable)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (position-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/simulate-sale [post]
func SimulateSale(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	var input SimulateSaleInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Simulate sale json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	response, err := clients.C().Portfolio().SimulateSale(r.Context(), &portfoliopb.SimulateSaleRequest{
		UserId: userID, AccountId: input.AccountID, AssetId: input.AssetID, Quantity: input.Quantity,
	})
	if err != nil {
		portfolioError(w, r, err, "Simulate sale")
		return
	}
	render.JSON(w, r, mappers.SimulateSaleFromProto(response))
}

// Rebalance godoc
//
// @Id 				Rebalance
//
// @Summary 		Rebalance proposal
// @Description 	Proposes moves bringing the portfolio closer to the allocation targets: the cash (and extra_cash)
// @Description 	first, sales only when allow_sales (cheapest tax wrapper first, CTO losses first), respecting the
// @Description 	eligibility rules (no non-EEA equities in a PEA / PEA-PME). Signals with figures, never orders.
// @Tags 			Analysis
// @Accept 			json
// @Produce 		json
// @Param 			rebalance 	body 	handlers.RebalanceInput 	true 	"parameters"
// @Security 		Bearer
// @Success 		200 {object} 	rebalance.Result 			"proposal"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (body-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/rebalance [post]
func Rebalance(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	var input RebalanceInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Rebalance json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	response, err := clients.C().Portfolio().Rebalance(r.Context(), &portfoliopb.RebalanceRequest{
		UserId: userID, ExtraCash: input.ExtraCash, AllowSales: input.AllowSales, AccountIds: input.AccountIDs,
	})
	if err != nil {
		portfolioError(w, r, err, "Rebalance")
		return
	}
	render.JSON(w, r, mappers.RebalanceFromProto(response))
}

// GetAllocationTargets godoc
//
// @Id 				GetAllocationTargets
//
// @Summary 		Allocation targets
// @Description 	Returns the allocation targets of the user (dimension asset_type, country, currency or asset).
// @Tags 			Analysis
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {object} 	rebalance.Targets 			"targets"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/targets [get]
func GetAllocationTargets(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().GetAllocationTargets(r.Context(), &portfoliopb.GetAllocationTargetsRequest{UserId: userID})
	if err != nil {
		portfolioError(w, r, err, "Get allocation targets")
		return
	}
	render.JSON(w, r, rebalance.Targets{Items: mappers.AllocationTargetsFromProto(response.GetItems())})
}

// ReplaceAllocationTargets godoc
//
// @Id 				ReplaceAllocationTargets
//
// @Summary 		Replace the allocation targets
// @Description 	Replaces the full set of allocation targets; per dimension the sum must be ≤ 1.
// @Tags 			Analysis
// @Accept 			json
// @Produce 		json
// @Param 			targets 	body 	rebalance.Targets 	true 	"targets"
// @Security 		Bearer
// @Success 		200 {object} 	rebalance.Targets 			"targets"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (body-invalid, targets-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/targets [put]
func ReplaceAllocationTargets(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	var input rebalance.Targets
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Allocation targets json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	response, err := clients.C().Portfolio().ReplaceAllocationTargets(r.Context(), &portfoliopb.ReplaceAllocationTargetsRequest{
		UserId: userID, Items: mappers.AllocationTargetItemsToProto(input.Items),
	})
	if err != nil {
		portfolioError(w, r, err, "Replace allocation targets")
		return
	}
	render.JSON(w, r, rebalance.Targets{Items: mappers.AllocationTargetsFromProto(response.GetItems())})
}
