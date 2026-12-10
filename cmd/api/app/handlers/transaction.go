package handlers

import (
	"encoding/json"
	"errors"
	"github.com/Zapharaos/fihub-backend/gen/go/userpb"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
	"net/http"
)

var (
	errDateInvalid   = errors.New("date-invalid")
	errSourceInvalid = errors.New("source-invalid")
)

// CreateTransaction 	godoc
//
// @Id 					CreateTransaction
//
// @Summary 			Create a new transaction
// @Description 		Create a new transaction.
// @Tags 				Transactions
// @Accept 				json
// @Produce 			json
// @Param 				transaction body 	models.TransactionInput true 	"transaction (json, decimal amounts as strings, date RFC3339 UTC)"
// @Security 			Bearer
// @Success 			200 {object} 		models.Transaction 		"transaction"
// @Failure 			400 {object} 		render.ErrorResponse 			"Bad Request (account-required, asset-invalid, currency-invalid, quantity-invalid, price-invalid, fee-invalid, type-invalid, date-invalid, notes-invalid)"
// @Failure 			404 {object} 		render.ErrorResponse 			"Not Found (account-not-found)"
// @Failure 			409 {object} 		render.ErrorResponse 			"Conflict (transaction-duplicate)"
// @Failure 			401 {string} 		string 							"Permission denied"
// @Failure 			500 {object} 		render.ErrorResponse 			"Internal Server Error"
// @Router /api/v1/transaction [post]
func CreateTransaction(w http.ResponseWriter, r *http.Request) {

	// Get the authenticated user from the context
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Parse request body to TransactionInput
	var transactionInput models.TransactionInput
	err := json.NewDecoder(r.Body).Decode(&transactionInput)
	if err != nil {
		zap.L().Warn("Transaction json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// The account is required (broker_id alone is refused); its ownership is checked by the transaction service
	if transactionInput.AccountID == uuid.Nil {
		render.BadRequest(w, r, models.ErrAccountRequired)
		return
	}

	// Map TransactionInput to gRPC request (source is always "manual" through the REST API)
	transactionInput.Source = models.SourceManual
	transactionInput.ExternalID = nil
	transactionRequest := &transactionpb.CreateTransactionRequest{
		UserId: userID,
		Input:  mappers.TransactionInputToProto(transactionInput),
	}

	// Create the transaction
	response, err := clients.C().Transaction().CreateTransaction(r.Context(), transactionRequest)
	if err != nil {
		zap.L().Error("Create transaction", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	// Map gRPC response to Transaction
	transaction := mappers.TransactionFromProto(response.Transaction)

	// Retrieve broker object
	responseBroker, err := clients.C().Broker().GetBroker(r.Context(), &brokerpb.GetBrokerRequest{
		Id: transaction.Broker.ID.String(),
	})
	if err != nil {
		zap.L().Error("Get broker", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	// Put the broker object into the transaction
	transaction.Broker = mappers.BrokerFromProto(responseBroker.Broker)
	render.JSON(w, r, transaction)
}

// GetTransaction godoc
//
// @Id 				GetTransaction
//
// @Summary 		Get a transaction
// @Description 	Get a transaction.
// @Tags 			Transactions
// @Accept 			json
// @Produce 		json
// @Param 			id path 		string true 				"transaction id"
// @Security 		Bearer
// @Success 		200 {object} 	models.Transaction 	"transaction"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/transaction/{id} [get]
func GetTransaction(w http.ResponseWriter, r *http.Request) {

	// Retrieve transactionID
	transactionID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	// Retrieve the transaction
	response, err := clients.C().Transaction().GetTransaction(r.Context(), &transactionpb.GetTransactionRequest{
		TransactionId: transactionID.String(),
	})
	if err != nil {
		zap.L().Error("Get transaction", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	// Get the authenticated user from the context
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Map gRPC response to Transaction
	transaction := mappers.TransactionFromProto(response.Transaction)

	// Check if the transaction belongs to the user
	if transaction.UserID.String() != userID {
		zap.L().Warn("Transaction does not belong to user", zap.String("uuid", transactionID.String()))
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Retrieve broker object
	responseBroker, err := clients.C().Broker().GetBroker(r.Context(), &brokerpb.GetBrokerRequest{
		Id: transaction.Broker.ID.String(),
	})
	if err != nil {
		zap.L().Error("Get broker", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	// Put the broker object in the transaction
	transaction.Broker = mappers.BrokerFromProto(responseBroker.Broker)
	render.JSON(w, r, transaction)
}

// UpdateTransaction godoc
//
// @Id 				UpdateTransaction
//
// @Summary 		Update a transaction
// @Description 	Update a transaction.
// @Tags 			Transactions
// @Accept 			json
// @Produce 		json
// @Param 			id path 		string true 				"transaction ID"
// @Param 			transaction body models.TransactionInput true "transaction (json, decimal amounts as strings, date RFC3339 UTC)"
// @Security 		Bearer
// @Success 		200 {object} 	models.Transaction 	"transaction"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (account-required, asset-invalid, currency-invalid, quantity-invalid, price-invalid, fee-invalid, type-invalid, date-invalid, notes-invalid)"
// @Failure 		409 {object} 	render.ErrorResponse 		"Conflict (transaction-duplicate)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure			404	{object}	render.ErrorResponse		"Not Found (account-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/transaction/{id} [put]
func UpdateTransaction(w http.ResponseWriter, r *http.Request) {

	// Retrieve transactionID
	transactionID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	// Get the authenticated user from the context
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Parse request body
	var transactionInput models.TransactionInput
	err := json.NewDecoder(r.Body).Decode(&transactionInput)
	if err != nil {
		zap.L().Warn("Transaction json decode", zap.Error(err))
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	// The account is required (broker_id alone is refused); its ownership is checked by the transaction service
	if transactionInput.AccountID == uuid.Nil {
		render.BadRequest(w, r, models.ErrAccountRequired)
		return
	}

	// Map TransactionInput to gRPC request (source and external_id are not modifiable through the REST API)
	transactionInput.Source = models.SourceManual
	transactionInput.ExternalID = nil
	transactionRequest := &transactionpb.UpdateTransactionRequest{
		TransactionId: transactionID.String(),
		UserId:        userID,
		Input:         mappers.TransactionInputToProto(transactionInput),
	}

	// Create the transaction
	response, err := clients.C().Transaction().UpdateTransaction(r.Context(), transactionRequest)
	if err != nil {
		zap.L().Error("Update transaction", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	// Map gRPC response to Transaction
	transaction := mappers.TransactionFromProto(response.Transaction)

	// Retrieve broker object
	responseBroker, err := clients.C().Broker().GetBroker(r.Context(), &brokerpb.GetBrokerRequest{
		Id: transaction.Broker.ID.String(),
	})
	if err != nil {
		zap.L().Error("Get broker", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	// Put the broker object in the transaction
	transaction.Broker = mappers.BrokerFromProto(responseBroker.Broker)
	render.JSON(w, r, transaction)
}

// DeleteTransaction godoc
//
// @Id 				DeleteTransaction
//
// @Summary 		Delete a transaction
// @Description 	Delete a transaction.
// @Tags 			Transactions
// @Accept 			json
// @Produce 		json
// @Param 			id path 		string true 			"transaction ID"
// @Security 		Bearer
// @Success 		200 {array} 	string 					"Status OK"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure			404	{object}	render.ErrorResponse	"Not Found"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/transaction/{id} [delete]
func DeleteTransaction(w http.ResponseWriter, r *http.Request) {

	// Retrieve transactionID
	transactionID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}

	// Get the authenticated user from the context
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Retrieve the transaction
	_, err := clients.C().Transaction().DeleteTransaction(r.Context(), &transactionpb.DeleteTransactionRequest{
		TransactionId: transactionID.String(),
		UserId:        userID,
	})
	if err != nil {
		zap.L().Error("Delete transaction", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.OK(w, r)
}

// ListTransactions godoc
//
// @Id 				GetTransactions
//
// @Summary 		List transactions
// @Description 	Gets a page of the user's transactions, filtered, searched and sorted.
// @Tags 			Transactions
// @Produce 		json
// @Param 			page 		query 	int 		false 	"page (default 1)"
// @Param 			page_size 	query 	int 		false 	"page size (default 25, max 200)"
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			asset_id 	query 	[]string 	false 	"asset ids (repeatable or comma separated)" collectionFormat(multi)
// @Param 			type 		query 	[]string 	false 	"transaction types (repeatable or comma separated)" collectionFormat(multi)
// @Param 			source 		query 	[]string 	false 	"sources: manual | csv | api (repeatable or comma separated)" collectionFormat(multi)
// @Param 			currency 	query 	[]string 	false 	"currencies (repeatable or comma separated)" collectionFormat(multi)
// @Param 			min_amount 	query 	string 		false 	"min amount (price, decimal, inclusive)"
// @Param 			max_amount 	query 	string 		false 	"max amount (price, decimal, inclusive)"
// @Param 			min_quantity 	query 	string 		false 	"min quantity (decimal, inclusive)"
// @Param 			max_quantity 	query 	string 		false 	"max quantity (decimal, inclusive)"
// @Param 			sync_run_id query 	string 		false 	"only the transactions created by this synchronization run"
// @Param 			import_id 	query 	string 		false 	"only the transactions created by this file import"
// @Param 			from 		query 	string 		false 	"min date (RFC3339, inclusive)"
// @Param 			to 			query 	string 		false 	"max date (RFC3339, inclusive)"
// @Param 			search 		query 	string 		false 	"search on asset symbol/name/isin, notes and external id"
// @Param 			sort 		query 	string 		false 	"date | -date (default) | price | -price | quantity | -quantity | asset | -asset"
// @Security 		Bearer
// @Success 		200 {object} 	models.TransactionPage 	"Page of transactions"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (page-invalid, sort-invalid, type-invalid, date-invalid, currency-invalid, account-invalid, source-invalid, amount-invalid, sync-run-invalid, import-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/transaction [get]
func ListTransactions(w http.ResponseWriter, r *http.Request) {

	// Get the authenticated user from the context
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Parse the query parameters
	request, err := parseTransactionsQuery(r, userID)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}
	if request.PageSize > models.MaxPageSize {
		render.BadRequest(w, r, models.ErrPageInvalid)
		return
	}

	// List transactions
	response, err := clients.C().Transaction().ListTransactions(r.Context(), request)
	if err != nil {
		zap.L().Error("List transactions", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	transactions, ok := withBrokers(w, r, response.GetTransactions())
	if !ok {
		return
	}

	render.JSON(w, r, models.NewPage(transactions, response.GetTotal(), int(response.GetPage()), int(response.GetPageSize())))
}

// withBrokers maps gRPC transactions to models and embeds their broker objects
func withBrokers(w http.ResponseWriter, r *http.Request, protoTransactions []*transactionpb.Transaction) ([]models.Transaction, bool) {
	transactions := mappers.TransactionsFromProto(protoTransactions)
	if len(transactions) == 0 {
		return transactions, true
	}

	// Retrieve broker objects
	responseBrokers, err := clients.C().Broker().ListBrokers(r.Context(), &brokerpb.ListBrokersRequest{
		EnabledOnly: false,
	})
	if err != nil {
		zap.L().Error("List brokers", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return nil, false
	}

	// Create a map of brokers indexed by broker ID for faster lookup
	brokersMap := make(map[string]models.Broker)
	for _, b := range responseBrokers.Brokers {
		broker := mappers.BrokerFromProto(b)
		brokersMap[broker.ID.String()] = broker
	}

	for i := range transactions {
		if broker, found := brokersMap[transactions[i].BrokerID.String()]; found {
			transactions[i].Broker = broker
		}
	}
	return transactions, true
}

// parseTransactionsQuery parses the list/export query parameters into a gRPC request
func parseTransactionsQuery(r *http.Request, userID string) (*transactionpb.ListTransactionsRequest, error) {
	query := r.URL.Query()
	request := &transactionpb.ListTransactionsRequest{
		UserId:      userID,
		AccountIds:  splitList(query["account_id"]),
		BrokerIds:   splitList(query["broker_id"]),
		AssetIds:    splitList(query["asset_id"]),
		Search:      query.Get("search"),
		Sort:        query.Get("sort"),
		Sources:     splitList(query["source"]),
		MinAmount:   query.Get("min_amount"),
		MaxAmount:   query.Get("max_amount"),
		MinQuantity: query.Get("min_quantity"),
		MaxQuantity: query.Get("max_quantity"),
		SyncRunId:   query.Get("sync_run_id"),
		ImportId:    query.Get("import_id"),
	}
	// currency: a single value keeps the historical behaviour, several values (repeatable or comma separated) filter on any
	if currencies := splitList(query["currency"]); len(currencies) == 1 {
		request.Currency = currencies[0]
	} else {
		request.Currencies = currencies
	}
	for _, source := range request.Sources {
		if !models.TransactionSource(strings.ToLower(source)).IsValid() {
			return nil, errSourceInvalid
		}
	}
	for _, amount := range []string{request.MinAmount, request.MaxAmount, request.MinQuantity, request.MaxQuantity} {
		if amount == "" {
			continue
		}
		if _, err := decimal.NewFromString(amount); err != nil {
			return nil, models.ErrAmountInvalid
		}
	}
	if request.SyncRunId != "" {
		if _, err := uuid.Parse(request.SyncRunId); err != nil {
			return nil, models.ErrSyncRunInvalid
		}
	}
	if request.ImportId != "" {
		if _, err := uuid.Parse(request.ImportId); err != nil {
			return nil, models.ErrImportInvalid
		}
	}

	page, err := parseQueryInt(query.Get("page"))
	if err != nil || page < 0 {
		return nil, models.ErrPageInvalid
	}
	pageSize, err := parseQueryInt(query.Get("page_size"))
	if err != nil || pageSize < 0 {
		return nil, models.ErrPageInvalid
	}
	request.Page = int32(page)
	request.PageSize = int32(pageSize)

	if request.Sort != "" && !models.IsValidTransactionSort(request.Sort) {
		return nil, models.ErrSortInvalid
	}

	for _, value := range splitList(query["type"]) {
		t := models.TransactionType(strings.ToUpper(value))
		if ok, err := t.IsValid(); !ok {
			return nil, err
		}
		request.Types = append(request.Types, mappers.TransactionTypeToProto(t))
	}

	for key, target := range map[string]**timestamppb.Timestamp{"from": &request.From, "to": &request.To} {
		if value := query.Get(key); value != "" {
			date, err := time.Parse(time.RFC3339, value)
			if err != nil {
				return nil, errDateInvalid
			}
			if key == "to" && date.Nanosecond() == 0 {
				// "to" is inclusive: include the whole last second (e.g. 23:59:59Z)
				date = date.Add(time.Second - time.Nanosecond)
			}
			*target = timestamppb.New(date.UTC())
		}
	}

	return request, nil
}

// parseQueryInt parses an optional integer query parameter (0 when empty)
func parseQueryInt(value string) (int, error) {
	if value == "" {
		return 0, nil
	}
	result, err := strconv.Atoi(value)
	if err != nil || result > math.MaxInt32 {
		return 0, models.ErrPageInvalid
	}
	return result, nil
}

// GetTransactionStats godoc
//
// @Id 				GetTransactionStats
//
// @Summary 		Transaction statistics
// @Description 	Statistics of the user's transactions, computed in a single query: totals, realized P&L, positions
// @Description 	(average cost method), allocation by asset and by broker (cost basis) and a monthly time series.
// @Description 	No market price source exists: values are based on the cost basis, never on a market value.
// @Description 	Every amount is converted into the requested currency (default: the analysis currency of the user) at the
// @Description 	daily exchange rate (ECB) of each transaction. Transactions without available rate are left out (missing_rate_count).
// @Tags 			Transactions
// @Produce 		json
// @Param 			broker_id 	query 	[]string 	false 	"broker ids (repeatable)" collectionFormat(multi)
// @Param 			account_id 	query 	[]string 	false 	"account ids (repeatable)" collectionFormat(multi)
// @Param 			currency 	query 	string 		false 	"currency (default: the analysis currency of the user)"
// @Param 			from 		query 	string 		false 	"period start (RFC3339, inclusive)"
// @Param 			to 			query 	string 		false 	"period end (RFC3339, inclusive)"
// @Security 		Bearer
// @Success 		200 {object} 	models.TransactionStats 	"Statistics"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request (date-invalid, currency-invalid, broker-required, account-invalid)"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/transaction/stats [get]
func GetTransactionStats(w http.ResponseWriter, r *http.Request) {

	// Get the authenticated user from the context
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Parse the query parameters (same format as the list)
	list, err := parseTransactionsQuery(r, userID)
	if err != nil {
		render.BadRequest(w, r, err)
		return
	}

	// Every amount is converted into the requested currency, by default the analysis currency of the user
	currency := list.Currency
	if currency == "" {
		currency = analysisCurrency(r, userID)
	}

	response, err := clients.C().Transaction().GetTransactionStats(r.Context(), &transactionpb.GetTransactionStatsRequest{
		UserId:     userID,
		BrokerIds:  list.BrokerIds,
		AccountIds: list.AccountIds,
		Currency:   currency,
		From:       list.From,
		To:         list.To,
	})
	if err != nil {
		zap.L().Error("Get transaction stats", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	render.JSON(w, r, mappers.TransactionStatsFromProto(response))
}

// analysisCurrency returns the analysis currency of the user (empty when it cannot be read: no conversion)
func analysisCurrency(r *http.Request, userID string) string {
	if clients.C().User() == nil {
		return ""
	}
	response, err := clients.C().User().GetUser(r.Context(), &userpb.GetUserRequest{Id: userID})
	if err != nil {
		zap.L().Warn("Cannot read the analysis currency", zap.Error(err))
		return ""
	}
	return response.GetUser().GetAnalysisCurrency()
}
