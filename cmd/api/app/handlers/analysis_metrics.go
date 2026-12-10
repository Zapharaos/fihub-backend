package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"go.uber.org/zap"
)

// GetAnalysisPositions godoc
//
// @Id 				GetAnalysisPositions
//
// @Summary 		Analysis per position
// @Description 	Returns the metrics of each held position over a period: returns (TWR, XIRR, total), benchmark and
// @Description 	excess return, risk (volatility, drawdowns, beta, Sharpe, Sortino), yield on cost, contribution to
// @Description 	the return and to the risk, a 0–100 score with its bucket, the points of the score per criterion
// @Description 	(score_breakdown, summing to score), the rules of the signals of the asset (score_reasons) and a
// @Description 	sparkline. Never buy / sell orders.
// @Tags 			Analysis
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			date 		query 	string 		false 	"day (YYYY-MM-DD, default: last snapshot day)"
// @Param 			period 		query 	string 		false 	"1M | 3M | 6M | 1Y | YTD | ALL (default 1Y)"
// @Security 		Bearer
// @Success 		200 {object} 	analysis.PositionsReport 	"positions metrics"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (period-invalid, date-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/positions [get]
func GetAnalysisPositions(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetAnalysisPositions(r.Context(), &portfoliopb.GetAnalysisPositionsRequest{
		UserId: userID, AccountIds: q["account_id"], Date: q.Get("date"), Period: q.Get("period"),
	})
	if err != nil {
		portfolioError(w, r, err, "Get analysis positions")
		return
	}
	render.JSON(w, r, mappers.AnalysisPositionsFromProto(response))
}

// GetAnalysisPortfolio godoc
//
// @Id 				GetAnalysisPortfolio
//
// @Summary 		Analysis of the portfolio
// @Description 	Returns the portfolio metrics over 1 year: returns, risk, concentration (HHI, top 1 / top 5,
// @Description 	effective positions), breakdowns, correlation matrix, duplicates, idle cash and allocation drift.
// @Tags 			Analysis
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			date 		query 	string 		false 	"day (YYYY-MM-DD, default: last snapshot day)"
// @Security 		Bearer
// @Success 		200 {object} 	analysis.PortfolioReport 	"portfolio metrics"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (date-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/portfolio [get]
func GetAnalysisPortfolio(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetAnalysisPortfolio(r.Context(), &portfoliopb.GetAnalysisPortfolioRequest{
		UserId: userID, AccountIds: q["account_id"], Date: q.Get("date"),
	})
	if err != nil {
		portfolioError(w, r, err, "Get analysis portfolio")
		return
	}
	render.JSON(w, r, mappers.AnalysisPortfolioFromProto(response))
}

// GetAnalysisSignals godoc
//
// @Id 				GetAnalysisSignals
//
// @Summary 		Analysis signals
// @Description 	Returns the signals of the last evaluation (after each recomputation of the portfolio), with the
// @Description 	figures which triggered them (params) and an i18n key (title_key).
// @Tags 			Analysis
// @Produce 		json
// @Param 			severity 	query 	[]string 	false 	"critical | warning | positive | info (repeatable)" collectionFormat(multi)
// @Security 		Bearer
// @Success 		200 {object} 	analysis.SignalsReport 		"signals"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (severity-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/signals [get]
func GetAnalysisSignals(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().GetAnalysisSignals(r.Context(), &portfoliopb.GetAnalysisSignalsRequest{
		UserId: userID, Severities: r.URL.Query()["severity"],
	})
	if err != nil {
		portfolioError(w, r, err, "Get analysis signals")
		return
	}
	render.JSON(w, r, mappers.AnalysisSignalsFromProto(response))
}

// GetAnalysisSettings godoc
//
// @Id 				GetAnalysisSettings
//
// @Summary 		Analysis settings
// @Description 	Returns the thresholds of the analysis rules (defaults when never saved).
// @Tags 			Analysis
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {object} 	analysis.Settings 			"settings"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/settings [get]
func GetAnalysisSettings(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().GetAnalysisSettings(r.Context(), &portfoliopb.GetAnalysisSettingsRequest{UserId: userID})
	if err != nil {
		portfolioError(w, r, err, "Get analysis settings")
		return
	}
	render.JSON(w, r, mappers.AnalysisSettingsFromProto(response))
}

// UpdateAnalysisSettings godoc
//
// @Id 				UpdateAnalysisSettings
//
// @Summary 		Update the analysis settings
// @Description 	Replaces the thresholds of the analysis rules (each in (0, 1]) and evaluates the signals again.
// @Tags 			Analysis
// @Accept 			json
// @Produce 		json
// @Param 			settings 	body 	analysis.Settings 	true 	"settings"
// @Security 		Bearer
// @Success 		200 {object} 	analysis.Settings 			"settings"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (body-invalid, analysis-settings-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/settings [put]
func UpdateAnalysisSettings(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	var input analysis.Settings
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Analysis settings json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	if err := input.Validate(); err != nil {
		render.BadRequest(w, r, err)
		return
	}
	response, err := clients.C().Portfolio().UpdateAnalysisSettings(r.Context(), &portfoliopb.UpdateAnalysisSettingsRequest{
		UserId: userID, Settings: mappers.AnalysisSettingsToProto(input),
	})
	if err != nil {
		portfolioError(w, r, err, "Update analysis settings")
		return
	}
	render.JSON(w, r, mappers.AnalysisSettingsFromProto(response))
}

// GetAnalysisBenchmarks godoc
//
// @Id 				GetAnalysisBenchmarks
//
// @Summary 		Analysis benchmarks
// @Description 	Returns the available benchmark indices and the benchmark of each asset of the user
// @Description 	(is_default: derived from the country / type of the asset, else chosen by the user).
// @Tags 			Analysis
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {object} 	analysis.BenchmarksReport 	"benchmarks"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/benchmarks [get]
func GetAnalysisBenchmarks(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().GetAnalysisBenchmarks(r.Context(), &portfoliopb.GetAnalysisBenchmarksRequest{UserId: userID})
	if err != nil {
		portfolioError(w, r, err, "Get analysis benchmarks")
		return
	}
	render.JSON(w, r, mappers.AnalysisBenchmarksFromProto(response))
}

// SetAnalysisBenchmark godoc
//
// @Id 				SetAnalysisBenchmark
//
// @Summary 		Set the benchmark of an asset
// @Description 	Sets the benchmark index of an asset (benchmark_asset_id null: back to the default benchmark).
// @Tags 			Analysis
// @Accept 			json
// @Produce 		json
// @Param 			asset_id 	path 	string 						true 	"asset ID"
// @Param 			body 		body 	analysis.BenchmarkUpdate 	true 	"benchmark"
// @Security 		Bearer
// @Success 		200 {object} 	analysis.BenchmarkOverride 	"benchmark of the asset"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (body-invalid, asset-invalid, benchmark-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Asset not found"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/analysis/benchmarks/{asset_id} [put]
func SetAnalysisBenchmark(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	assetID, ok := U().ParseParamUUID(w, r, "asset_id")
	if !ok {
		return
	}
	var input analysis.BenchmarkUpdate
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		zap.L().Warn("Analysis benchmark json decode", zap.Error(err))
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	response, err := clients.C().Portfolio().SetAnalysisBenchmark(r.Context(), &portfoliopb.SetAnalysisBenchmarkRequest{
		UserId: userID, AssetId: assetID.String(), BenchmarkAssetId: input.BenchmarkAssetID,
	})
	if err != nil {
		portfolioError(w, r, err, "Set analysis benchmark")
		return
	}
	render.JSON(w, r, mappers.AnalysisOverrideFromProto(response.GetOverride()))
}
