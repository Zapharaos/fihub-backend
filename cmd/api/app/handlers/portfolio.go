package handlers

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
)

var (
	errLimitInvalid   = errors.New("limit-invalid")
	errTaxYearInvalid = errors.New("tax-year-invalid")
)

// portfolioUser returns the authenticated user (401 written when absent)
func portfolioUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
	}
	return userID, ok
}

// portfolioError renders a gRPC error of the portfolio service
func portfolioError(w http.ResponseWriter, r *http.Request, err error, message string) {
	zap.L().Warn(message, zap.Error(err))
	render.ErrorCodesCodeToHttpCode(w, r, err)
}

// GetPortfolioStatus godoc
//
// @Id 				GetPortfolioStatus
//
// @Summary 		Portfolio status
// @Description 	Returns the base (analysis) currency, the last day of the portfolio snapshots and whether a
// @Description 	recomputation is pending (transactions, prices or settings changed since the last computation).
// @Tags 			Portfolio
// @Produce 		json
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioStatus 		"status"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/status [get]
func GetPortfolioStatus(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().GetStatus(r.Context(), &portfoliopb.GetStatusRequest{UserId: userID})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio status")
		return
	}
	render.JSON(w, r, mappers.PortfolioStatusFromProto(response))
}

// RefreshPortfolio godoc
//
// @Id 				RefreshPortfolio
//
// @Summary 		Recompute the portfolio
// @Description 	Queues the recomputation of the snapshots of every account of the user from its first transaction.
// @Tags 			Portfolio
// @Produce 		json
// @Security 		Bearer
// @Success 		202 {object} 	models.PortfolioRefresh 	"recomputation queued"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		429 {string} 	string 						"Too Many Requests"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/refresh [post]
func RefreshPortfolio(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().Refresh(r.Context(), &portfoliopb.RefreshRequest{UserId: userID})
	if err != nil {
		portfolioError(w, r, err, "Refresh portfolio")
		return
	}
	w.WriteHeader(http.StatusAccepted)
	render.JSON(w, r, models.PortfolioRefresh{Queued: response.GetQueued()})
}

// GetPortfolioPositions godoc
//
// @Id 				GetPortfolioPositions
//
// @Summary 		Portfolio positions
// @Description 	Returns the positions held at a day (default: the last snapshot day), aggregated by asset over the
// @Description 	selected accounts: quantity, PRU (weighted average cost, buy fees included), cost basis, market value,
// @Description 	unrealized and cumulative realized P&L, income and fees, weight, and the split by account.
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts, intersected with account_id" collectionFormat(multi)
// @Param 			date 		query 	string 		false 	"day (YYYY-MM-DD)"
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioPositions 	"positions"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (date-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/positions [get]
func GetPortfolioPositions(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetPositions(r.Context(), &portfoliopb.GetPositionsRequest{
		UserId: userID, AccountIds: q["account_id"], BrokerIds: q["broker_id"], Date: q.Get("date"),
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio positions")
		return
	}
	render.JSON(w, r, mappers.PortfolioPositionsFromProto(response))
}

// GetPortfolioAssetPosition godoc
//
// @Id 				GetPortfolioAssetPosition
//
// @Summary 		Position detail
// @Description 	Returns the last position of an asset over the selected accounts and the history of its PRU
// @Description 	(one point per change of quantity or PRU, plus the last day).
// @Tags 			Portfolio
// @Produce 		json
// @Param 			id 			path 	string 		true 	"asset ID"
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioAssetPosition 	"position detail"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (asset-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/positions/{id} [get]
func GetPortfolioAssetPosition(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	assetID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().GetAssetPosition(r.Context(), &portfoliopb.GetAssetPositionRequest{
		UserId: userID, AssetId: assetID.String(), AccountIds: r.URL.Query()["account_id"],
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio asset position")
		return
	}
	render.JSON(w, r, mappers.PortfolioAssetPositionFromProto(response))
}

// GetPortfolioSeries godoc
//
// @Id 				GetPortfolioSeries
//
// @Summary 		Portfolio value series
// @Description 	Returns the value over time (end of day, base currency): in total (with the cost basis and the
// @Description 	cumulative net external flows), by account, by asset class or by currency (the cash is a group of its
// @Description 	own). week and month keep the last day of each bucket.
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts, intersected with account_id" collectionFormat(multi)
// @Param 			from 		query 	string 		false 	"first day (YYYY-MM-DD, default: the first snapshot)"
// @Param 			to 			query 	string 		false 	"last day (YYYY-MM-DD, default: the last snapshot)"
// @Param 			group_by 	query 	string 		false 	"total (default), account, asset_class, currency, country" Enums(total, account, asset_class, currency, country)
// @Param 			granularity query 	string 		false 	"day (default), week, month" Enums(day, week, month)
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioValueSeries 	"series"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (date-invalid, group-by-invalid, granularity-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/series [get]
func GetPortfolioSeries(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetValueSeries(r.Context(), &portfoliopb.GetValueSeriesRequest{
		UserId: userID, AccountIds: q["account_id"], BrokerIds: q["broker_id"], From: q.Get("from"), To: q.Get("to"),
		GroupBy: q.Get("group_by"), Granularity: q.Get("granularity"),
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio series")
		return
	}
	render.JSON(w, r, mappers.PortfolioValueSeriesFromProto(response))
}

// GetPortfolioAllocation godoc
//
// @Id 				GetPortfolioAllocation
//
// @Summary 		Portfolio allocation
// @Description 	Returns the split of the value at a day (default: the last snapshot day) by asset, account, asset
// @Description 	class or currency, with weights in %.
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts, intersected with account_id" collectionFormat(multi)
// @Param 			date 		query 	string 		false 	"day (YYYY-MM-DD)"
// @Param 			group_by 	query 	string 		false 	"asset (default), account, broker, asset_class, currency, country" Enums(asset, account, broker, asset_class, currency, country)
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioAllocation 	"allocation"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (date-invalid, group-by-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/allocation [get]
func GetPortfolioAllocation(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetAllocation(r.Context(), &portfoliopb.GetAllocationRequest{
		UserId: userID, AccountIds: q["account_id"], BrokerIds: q["broker_id"], Date: q.Get("date"), GroupBy: q.Get("group_by"),
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio allocation")
		return
	}
	render.JSON(w, r, mappers.PortfolioAllocationFromProto(response))
}

// GetPortfolioPerformance godoc
//
// @Id 				GetPortfolioPerformance
//
// @Summary 		Portfolio performance
// @Description 	Returns the performance over a period: time-weighted return (daily chaining,
// @Description 	r_t = (V_t − F_t) / V_{t−1} − 1, flows at the end of the day), annualized money-weighted return (XIRR,
// @Description 	null when undefined), gain, income and fees. With a benchmark asset, the same external flows are
// @Description 	simulated invested in it. Returns are fractions (0.1 = 10 %).
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 			query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts, intersected with account_id" collectionFormat(multi)
// @Param 			period 				query 	string 		false 	"1D, 7D, 1M, 3M, YTD, 1Y, 3Y, ALL (default), CUSTOM" Enums(1D, 7D, 1M, 3M, YTD, 1Y, 3Y, ALL, CUSTOM)
// @Param 			from 				query 	string 		false 	"CUSTOM: first day (YYYY-MM-DD)"
// @Param 			to 					query 	string 		false 	"CUSTOM: last day (YYYY-MM-DD)"
// @Param 			benchmark_asset_id 	query 	string 		false 	"benchmark asset ID (e.g. an MSCI World ETF, BTC)"
// @Param 			granularity 		query 	string 		false 	"points: day (default), week, month" Enums(day, week, month)
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioPerformance 	"performance"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (period-invalid, date-invalid, benchmark-invalid, granularity-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (asset-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/performance [get]
func GetPortfolioPerformance(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetPerformance(r.Context(), &portfoliopb.GetPerformanceRequest{
		UserId: userID, AccountIds: q["account_id"], BrokerIds: q["broker_id"], Period: q.Get("period"), From: q.Get("from"), To: q.Get("to"),
		BenchmarkAssetId: q.Get("benchmark_asset_id"), Granularity: q.Get("granularity"),
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio performance")
		return
	}
	render.JSON(w, r, mappers.PortfolioPerformanceFromProto(response))
}

// GetPortfolioTopFlop godoc
//
// @Id 				GetPortfolioTopFlop
//
// @Summary 		Best and worst positions
// @Description 	Returns the positions which gained (top) and lost (flop) the most over a period: change of the
// @Description 	unrealized P&L plus the realized P&L and the income of the period.
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts, intersected with account_id" collectionFormat(multi)
// @Param 			period 		query 	string 		false 	"1D, 7D, 1M, 3M, YTD, 1Y, 3Y, ALL (default), CUSTOM" Enums(1D, 7D, 1M, 3M, YTD, 1Y, 3Y, ALL, CUSTOM)
// @Param 			from 		query 	string 		false 	"CUSTOM: first day (YYYY-MM-DD)"
// @Param 			to 			query 	string 		false 	"CUSTOM: last day (YYYY-MM-DD)"
// @Param 			limit 		query 	int 		false 	"positions per list (default 5, max 50)"
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioTopFlop 	"top and flop"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (period-invalid, date-invalid, limit-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/top-flop [get]
func GetPortfolioTopFlop(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var limit int64
	if value := q.Get("limit"); value != "" {
		var err error
		if limit, err = strconv.ParseInt(value, 10, 32); err != nil || limit < 0 {
			render.BadRequest(w, r, errLimitInvalid)
			return
		}
	}
	response, err := clients.C().Portfolio().GetTopFlop(r.Context(), &portfoliopb.GetTopFlopRequest{
		UserId: userID, AccountIds: q["account_id"], BrokerIds: q["broker_id"], Period: q.Get("period"), From: q.Get("from"), To: q.Get("to"),
		Limit: int32(limit),
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio top flop")
		return
	}
	render.JSON(w, r, mappers.PortfolioTopFlopFromProto(response))
}

// GetPortfolioIncome godoc
//
// @Id 				GetPortfolioIncome
//
// @Summary 		Monthly income
// @Description 	Returns the dividends, interest and staking rewards per month (default: the last 12 months).
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts, intersected with account_id" collectionFormat(multi)
// @Param 			from 		query 	string 		false 	"first day (YYYY-MM-DD)"
// @Param 			to 			query 	string 		false 	"last day (YYYY-MM-DD)"
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioIncome 		"income"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (date-invalid, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/income [get]
func GetPortfolioIncome(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetIncome(r.Context(), &portfoliopb.GetIncomeRequest{
		UserId: userID, AccountIds: q["account_id"], BrokerIds: q["broker_id"], From: q.Get("from"), To: q.Get("to"),
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio income")
		return
	}
	render.JSON(w, r, mappers.PortfolioIncomeFromProto(response))
}

// GetPortfolioTaxReport godoc
//
// @Id 				GetPortfolioTaxReport
//
// @Summary 		Tax aid
// @Description 	Returns the French tax aid of a year, in EUR (an aid to fill the forms, not tax advice):
// @Description 	form 2086 for the crypto-assets (global portfolio method, art. 150 VH bis CGI:
// @Description 	gain = proceeds − fees − net acquisition price × proceeds / portfolio value; crypto-to-crypto exchanges
// @Description 	are not taxable; exemption under 305 € of yearly disposals), form 2074 summary for the securities of
// @Description 	the ordinary accounts (CTO, brokerage: disposals at the PRU, gains, losses, gross dividends), and the
// @Description 	information of the PEA, PEA-PME, life insurance and PER accounts (milestone date, deposits, ceiling).
// @Tags 			Portfolio
// @Produce 		json
// @Param 			year 	path 	int 	true 	"tax year"
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioTaxReport 	"tax aid"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (tax-year-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/tax/{year} [get]
func GetPortfolioTaxReport(w http.ResponseWriter, r *http.Request) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	value, ok := U().ParseParamString(w, r, "year")
	if !ok {
		return
	}
	year, err := strconv.ParseInt(value, 10, 32)
	if err != nil {
		render.BadRequest(w, r, errTaxYearInvalid)
		return
	}
	response, err := clients.C().Portfolio().GetTaxReport(r.Context(), &portfoliopb.GetTaxReportRequest{UserId: userID, Year: int32(year)})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio tax report")
		return
	}
	render.JSON(w, r, mappers.PortfolioTaxReportFromProto(response))
}

// portfolioSummaries renders the summaries of a group
func portfolioSummaries(w http.ResponseWriter, r *http.Request, group string) {
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	response, err := clients.C().Portfolio().GetAccountSummaries(r.Context(), &portfoliopb.GetAccountSummariesRequest{
		UserId: userID, AccountIds: q["account_id"], BrokerIds: q["broker_id"], GroupBy: group,
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio summaries")
		return
	}
	render.JSON(w, r, mappers.PortfolioSummariesFromProto(response))
}

// GetPortfolioAccountSummaries godoc
//
// @Id 				GetPortfolioAccountSummaries
//
// @Summary 		Portfolio summary per account
// @Description 	Returns, for each account (every account of the user, with or without snapshots), the last value,
// @Description 	cash and cost basis, the unrealized P&L, the realized P&L, income, fees and net external flows since
// @Description 	the inception, the TWR and XIRR since the inception, the number of positions held and the first and
// @Description 	last snapshot days. Sorted by value, highest first.
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable): their accounts, intersected with account_id" collectionFormat(multi)
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioSummaries 	"summaries (group_by account)"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (account-invalid, broker-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/accounts [get]
func GetPortfolioAccountSummaries(w http.ResponseWriter, r *http.Request) {
	portfolioSummaries(w, r, "account")
}

// GetPortfolioAccountSummary godoc
//
// @Id 				GetPortfolioAccountSummary
//
// @Summary 		Portfolio summary of an account
// @Description 	Same figures as GET /portfolio/accounts for a single account (account detail page).
// @Tags 			Portfolio
// @Produce 		json
// @Param 			id path 		string true 				"account id"
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioSummary 	"summary"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/accounts/{id} [get]
func GetPortfolioAccountSummary(w http.ResponseWriter, r *http.Request) {
	accountID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := portfolioUser(w, r)
	if !ok {
		return
	}
	response, err := clients.C().Portfolio().GetAccountSummaries(r.Context(), &portfoliopb.GetAccountSummariesRequest{
		UserId: userID, AccountIds: []string{accountID.String()}, GroupBy: "account",
	})
	if err != nil {
		portfolioError(w, r, err, "Get portfolio account summary")
		return
	}
	if len(response.GetSummaries()) == 0 {
		render.NotFound(w, r, models.ErrAccountNotFound)
		return
	}
	render.JSON(w, r, mappers.PortfolioSummaryFromProto(response.GetSummaries()[0]))
}

// GetPortfolioBrokerSummaries godoc
//
// @Id 				GetPortfolioBrokerSummaries
//
// @Summary 		Portfolio summary per broker
// @Description 	Same figures as GET /portfolio/accounts, aggregated over the accounts of each broker (id and name
// @Description 	are the broker ones, account_ids lists its accounts, account_type is empty).
// @Tags 			Portfolio
// @Produce 		json
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable)" collectionFormat(multi)
// @Security 		Bearer
// @Success 		200 {object} 	models.PortfolioSummaries 	"summaries (group_by broker)"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (account-invalid, broker-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/portfolio/brokers [get]
func GetPortfolioBrokerSummaries(w http.ResponseWriter, r *http.Request) {
	portfolioSummaries(w, r, "broker")
}
