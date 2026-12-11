package handlers

import (
	"net/http"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// parseCashFlowDate parses a date (YYYY-MM-DD or RFC3339); a day as end date covers the whole day
func parseCashFlowDate(value string, end bool) (*timestamppb.Timestamp, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if day, err := time.Parse(time.DateOnly, value); err == nil {
		if end {
			day = day.Add(24*time.Hour - time.Nanosecond)
		}
		return timestamppb.New(day.UTC()), nil
	}
	date, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, errDateInvalid
	}
	return timestamppb.New(date.UTC()), nil
}

// GetCashFlow godoc
//
// @Id 				GetCashFlow
//
// @Summary 		Cash flow of the bank accounts
// @Description 	Monthly income, expenses and net of the bank accounts of the user (default: the last 12 months).
// @Description 	Internal transfers between the accounts of the user are left out, interest counts as income and fees
// @Description 	as expenses. Every amount is converted into the requested currency (default: the analysis currency
// @Description 	of the user) at the daily exchange rate (ECB); transactions without rate are left out (missing_rate_count).
// @Description 	account_count is 0 when no bank account is linked. top_counterparties lists the 5 largest counterparties.
// @Tags 			Transactions
// @Produce 		json
// @Param 			from 		query 	string 	false 	"period start (YYYY-MM-DD or RFC3339, inclusive)"
// @Param 			to 			query 	string 	false 	"period end (YYYY-MM-DD or RFC3339, inclusive)"
// @Param 			currency 	query 	string 	false 	"currency (default: the analysis currency of the user)"
// @Param 			account_id 	query 	string 	false 	"bank account id (default: every bank account)"
// @Security 		Bearer
// @Success 		200 {object} 	models.CashFlow 		"Cash flow"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (date-invalid, currency-invalid, account-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/transaction/stats/cash-flow [get]
func GetCashFlow(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	query := r.URL.Query()
	from, err := parseCashFlowDate(query.Get("from"), false)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	to, err := parseCashFlowDate(query.Get("to"), true)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	currency := strings.TrimSpace(query.Get("currency"))
	if currency == "" {
		currency = analysisCurrency(r, userID)
	}
	request := &transactionpb.GetCashFlowRequest{UserId: userID, From: from, To: to, Currency: currency}
	if accountID := strings.TrimSpace(query.Get("account_id")); accountID != "" {
		request.AccountId = &accountID
	}

	response, err := clients.C().Transaction().GetCashFlow(r.Context(), request)
	if err != nil {
		zap.L().Error("Get cash flow", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.CashFlowFromProto(response))
}
