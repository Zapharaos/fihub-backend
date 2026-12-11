package service

import (
	"context"
	"errors"
	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"strings"
)

// Service is the implementation of the TransactionService interface.
type Service struct {
	transactionpb.UnimplementedTransactionServiceServer
	// Bank manages the bank connections (nil: the bank RPCs answer Unavailable)
	Bank *BankManager
}

// CreateTransaction implements the CreateTransaction RPC method.
func (s *Service) CreateTransaction(ctx context.Context, req *transactionpb.CreateTransactionRequest) (*transactionpb.CreateTransactionResponse, error) {
	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetUserId()), zap.Error(err))
		return &transactionpb.CreateTransactionResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	// Construct and validate the transaction input object
	transactionInput, err := parseTransactionInput(req.GetInput())
	if err != nil {
		zap.L().Warn("Transaction validation failed", zap.Error(err))
		return &transactionpb.CreateTransactionResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	transactionInput.UserID = userID

	// The account must belong to the user; the broker is denormalized from the account
	if err := fillAccount(&transactionInput); err != nil {
		return &transactionpb.CreateTransactionResponse{}, err
	}

	// Create the transaction
	transactionID, err := repositories.R().Create(transactionInput)
	if err != nil {
		zap.L().Error("Create transaction", zap.Error(err))
		return &transactionpb.CreateTransactionResponse{}, writeErrorStatus(err, "Failed to create transaction")
	}

	// Get transaction back from database
	t, ok, err := repositories.R().Get(transactionID)
	if err != nil {
		zap.L().Error("Cannot get transaction", zap.String("uuid", transactionID.String()), zap.Error(err))
		return &transactionpb.CreateTransactionResponse{}, status.Error(codes.Internal, "Failed to get transaction")
	}
	if !ok {
		zap.L().Error("Transaction not found after creation", zap.String("uuid", transactionID.String()))
		return &transactionpb.CreateTransactionResponse{}, status.Error(codes.NotFound, "Transaction not found")
	}

	// Return the created transaction
	return &transactionpb.CreateTransactionResponse{
		Transaction: mappers.TransactionToProto(t),
	}, nil
}

// parseTransactionInput maps, normalizes and validates a proto TransactionInput
func parseTransactionInput(in *transactionpb.TransactionInput) (models.TransactionInput, error) {
	transactionInput, err := mappers.TransactionInputFromProto(in)
	if err != nil {
		return transactionInput, err
	}
	transactionInput.Normalize()
	if _, err := transactionInput.IsValid(); err != nil {
		return transactionInput, err
	}
	return transactionInput, nil
}

// fillAccount checks that the account of a transaction input belongs to its user and copies its broker.
// It returns a gRPC status error.
func fillAccount(input *models.TransactionInput) error {
	account, ok, err := repositories.Accounts().Get(input.UserID, input.AccountID)
	if err != nil {
		zap.L().Error("Get account", zap.String("account_id", input.AccountID.String()), zap.Error(err))
		return status.Error(codes.Internal, "Failed to get account")
	}
	if !ok {
		return status.Error(codes.NotFound, models.ErrAccountNotFound.Error())
	}
	input.BrokerID = account.BrokerID
	return nil
}

// writeErrorStatus converts a repository write error to a gRPC status error
// (conflicts are returned with codes.Aborted, translated to HTTP 409 by the API gateway)
func writeErrorStatus(err error, internalMessage string) error {
	switch {
	case errors.Is(err, models.ErrTransactionDup),
		errors.Is(err, models.ErrAssetExists),
		errors.Is(err, models.ErrAssetInUse),
		errors.Is(err, models.ErrAccountExists),
		errors.Is(err, models.ErrAccountNotEmpty),
		errors.Is(err, models.ErrImportAlreadyCommitted):
		return status.Error(codes.Aborted, err.Error())
	case errors.Is(err, models.ErrAssetInvalid),
		errors.Is(err, models.ErrBrokerInvalid):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, models.ErrAccountNotFound),
		errors.Is(err, models.ErrImportNotFound):
		return status.Error(codes.NotFound, err.Error())
	}
	return status.Error(codes.Internal, internalMessage)
}

// GetTransaction implements the GetTransaction RPC method.
func (s *Service) GetTransaction(ctx context.Context, req *transactionpb.GetTransactionRequest) (*transactionpb.GetTransactionResponse, error) {
	transactionID, err := uuid.Parse(req.GetTransactionId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid transaction ID", zap.String("transaction_id", req.GetTransactionId()), zap.Error(err))
		return &transactionpb.GetTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.InvalidArgument, "Invalid transaction ID")
	}

	// Get transaction
	t, ok, err := repositories.R().Get(transactionID)
	if err != nil {
		zap.L().Error("Cannot get transaction", zap.String("uuid", transactionID.String()), zap.Error(err))
		return &transactionpb.GetTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.Internal, "Failed to get transaction")
	}
	if !ok {
		zap.L().Error("Transaction not found", zap.String("uuid", transactionID.String()))
		return &transactionpb.GetTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.NotFound, "Transaction not found")
	}

	// Return the transaction
	return &transactionpb.GetTransactionResponse{
		Transaction: mappers.TransactionToProto(t),
	}, nil
}

// ListTransactions implements the ListTransactions RPC method.
// The page size is bounded by models.MaxExportRows (the REST API enforces models.MaxPageSize for listings).
func (s *Service) ListTransactions(ctx context.Context, req *transactionpb.ListTransactionsRequest) (*transactionpb.ListTransactionsResponse, error) {
	filter, err := parseTransactionFilter(req)
	if err != nil {
		zap.L().Warn("Invalid transactions filter", zap.Error(err))
		return &transactionpb.ListTransactionsResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	// Get the page of transactions
	t, total, err := repositories.R().List(filter)
	if err != nil {
		if errors.Is(err, models.ErrSortInvalid) {
			return &transactionpb.ListTransactionsResponse{}, status.Error(codes.InvalidArgument, err.Error())
		}
		zap.L().Error("Cannot get transactions", zap.String("uuid", filter.UserID.String()), zap.Error(err))
		return &transactionpb.ListTransactionsResponse{}, status.Error(codes.Internal, "Failed to get transaction")
	}

	return &transactionpb.ListTransactionsResponse{
		Transactions: mappers.TransactionsToProto(t),
		Total:        total,
		Page:         int32(filter.Page),
		PageSize:     int32(filter.PageSize),
	}, nil
}

// parseTransactionFilter validates a ListTransactionsRequest and converts it to a models.TransactionFilter
func parseTransactionFilter(req *transactionpb.ListTransactionsRequest) (models.TransactionFilter, error) {
	var filter models.TransactionFilter
	var err error

	if filter.UserID, err = uuid.Parse(req.GetUserId()); err != nil {
		return filter, errors.New("invalid user ID")
	}

	filter.Page, filter.PageSize, err = models.NormalizePagination(int(req.GetPage()), int(req.GetPageSize()),
		models.DefaultTransactionPageSize, models.MaxExportRows)
	if err != nil {
		return filter, err
	}

	filter.Sort = req.GetSort()
	if filter.Sort == "" {
		filter.Sort = models.DefaultTransactionSort
	}
	if !models.IsValidTransactionSort(filter.Sort) {
		return filter, models.ErrSortInvalid
	}

	for _, id := range req.GetAccountIds() {
		accountID, err := uuid.Parse(id)
		if err != nil {
			return filter, models.ErrAccountInvalid
		}
		filter.AccountIDs = append(filter.AccountIDs, accountID)
	}
	for _, id := range req.GetBrokerIds() {
		brokerID, err := uuid.Parse(id)
		if err != nil {
			return filter, errors.New("broker-required")
		}
		filter.BrokerIDs = append(filter.BrokerIDs, brokerID)
	}
	for _, id := range req.GetAssetIds() {
		assetID, err := uuid.Parse(id)
		if err != nil {
			return filter, models.ErrAssetInvalid
		}
		filter.AssetIDs = append(filter.AssetIDs, assetID)
	}
	for _, protoType := range req.GetTypes() {
		t := mappers.TransactionTypeFromProto(protoType)
		if ok, err := t.IsValid(); !ok {
			return filter, err
		}
		filter.Types = append(filter.Types, t)
	}

	if req.GetCurrency() != "" {
		filter.Currency = models.NormalizeCurrency(req.GetCurrency())
		if !models.IsValidCurrency(filter.Currency) {
			return filter, errors.New("currency-invalid")
		}
	}
	if req.GetFrom() != nil {
		from := req.GetFrom().AsTime().UTC()
		filter.From = &from
	}
	if req.GetTo() != nil {
		to := req.GetTo().AsTime().UTC()
		filter.To = &to
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return filter, errors.New("date-invalid")
	}
	filter.Search = req.GetSearch()

	for _, currency := range req.GetCurrencies() {
		currency = models.NormalizeCurrency(currency)
		if !models.IsValidCurrency(currency) {
			return filter, errors.New("currency-invalid")
		}
		filter.Currencies = append(filter.Currencies, currency)
	}
	for _, value := range req.GetSources() {
		source := models.TransactionSource(strings.ToLower(strings.TrimSpace(value)))
		if !source.IsValid() {
			return filter, errors.New("source-invalid")
		}
		filter.Sources = append(filter.Sources, source)
	}
	for value, target := range map[string]**decimal.Decimal{req.GetMinAmount(): &filter.MinAmount, req.GetMaxAmount(): &filter.MaxAmount} {
		if value == "" {
			continue
		}
		amount, err := decimal.NewFromString(value)
		if err != nil {
			return filter, models.ErrAmountInvalid
		}
		*target = &amount
	}
	if filter.MinAmount != nil && filter.MaxAmount != nil && filter.MinAmount.GreaterThan(*filter.MaxAmount) {
		return filter, models.ErrAmountInvalid
	}
	for value, target := range map[string]**decimal.Decimal{req.GetMinQuantity(): &filter.MinQuantity, req.GetMaxQuantity(): &filter.MaxQuantity} {
		if value == "" {
			continue
		}
		quantity, err := decimal.NewFromString(value)
		if err != nil {
			return filter, models.ErrAmountInvalid
		}
		*target = &quantity
	}
	if filter.MinQuantity != nil && filter.MaxQuantity != nil && filter.MinQuantity.GreaterThan(*filter.MaxQuantity) {
		return filter, models.ErrAmountInvalid
	}
	if id := req.GetSyncRunId(); id != "" {
		if filter.SyncRunID, err = uuid.Parse(id); err != nil {
			return filter, models.ErrSyncRunInvalid
		}
	}
	if id := req.GetImportId(); id != "" {
		if filter.ImportID, err = uuid.Parse(id); err != nil {
			return filter, models.ErrImportInvalid
		}
	}

	return filter, nil
}

// UpdateTransaction implements the UpdateTransaction RPC method.
func (s *Service) UpdateTransaction(ctx context.Context, req *transactionpb.UpdateTransactionRequest) (*transactionpb.UpdateTransactionResponse, error) {

	// Parse the transaction ID from the request
	transactionID, err := uuid.Parse(req.GetTransactionId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid transaction ID", zap.String("transaction_id", req.GetUserId()), zap.Error(err))
		return &transactionpb.UpdateTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.InvalidArgument, "Invalid transaction ID")
	}

	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetUserId()), zap.Error(err))
		return &transactionpb.UpdateTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	// Construct and validate the transaction input object
	transactionInput, err := parseTransactionInput(req.GetInput())
	if err != nil {
		zap.L().Warn("Transaction validation failed", zap.Error(err))
		return &transactionpb.UpdateTransactionResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	transactionInput.ID = transactionID
	transactionInput.UserID = userID

	// The account must belong to the user; the broker is denormalized from the account
	if err := fillAccount(&transactionInput); err != nil {
		return &transactionpb.UpdateTransactionResponse{}, err
	}

	// Verify that the transaction belongs to the user
	oldTransaction, ok, err := repositories.R().Get(transactionID)
	if err != nil {
		zap.L().Error("Cannot get transaction", zap.String("uuid", transactionID.String()), zap.Error(err))
		return &transactionpb.UpdateTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.Internal, "Failed to get transaction")
	}
	if !ok {
		zap.L().Error("Transaction not found after creation", zap.String("uuid", transactionID.String()))
		return &transactionpb.UpdateTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.NotFound, "Transaction not found")
	}
	if oldTransaction.UserID != userID {
		zap.L().Warn("Transaction does not belong to user", zap.String("uuid", transactionID.String()))
		return &transactionpb.UpdateTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.PermissionDenied, "Transaction does not belong to user")
	}

	// Update the transaction
	err = repositories.R().Update(transactionInput)
	if err != nil {
		zap.L().Error("Cannot update transaction", zap.String("uuid", transactionID.String()), zap.Error(err))
		return &transactionpb.UpdateTransactionResponse{}, writeErrorStatus(err, "Failed to update transaction")
	}

	// Get transaction back from database
	t, ok, err := repositories.R().Get(transactionID)
	if err != nil {
		zap.L().Error("Cannot get transaction", zap.String("uuid", transactionID.String()), zap.Error(err))
		return &transactionpb.UpdateTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.Internal, "Failed to get transaction")
	}
	if !ok {
		zap.L().Error("Transaction not found after update", zap.String("uuid", transactionID.String()))
		return &transactionpb.UpdateTransactionResponse{
			Transaction: nil,
		}, status.Error(codes.NotFound, "Transaction not found")
	}

	// Return the created transaction
	return &transactionpb.UpdateTransactionResponse{
		Transaction: mappers.TransactionToProto(t),
	}, nil
}

// DeleteTransaction implements the DeleteTransaction RPC method.
func (s *Service) DeleteTransaction(ctx context.Context, req *transactionpb.DeleteTransactionRequest) (*transactionpb.DeleteTransactionResponse, error) {
	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetUserId()), zap.Error(err))
		return &transactionpb.DeleteTransactionResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	// Parse the transaction ID from the request
	transactionID, err := uuid.Parse(req.GetTransactionId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid transaction ID", zap.String("transaction_id", req.GetTransactionId()), zap.Error(err))
		return &transactionpb.DeleteTransactionResponse{}, status.Error(codes.InvalidArgument, "Invalid transaction ID")
	}

	// Verify that the transaction belongs to the user
	t, ok, err := repositories.R().Get(transactionID)
	if err != nil {
		zap.L().Error("Cannot get transaction", zap.String("uuid", transactionID.String()), zap.Error(err))
		return &transactionpb.DeleteTransactionResponse{}, status.Error(codes.Internal, "Failed to get transaction")
	}
	if !ok {
		zap.L().Error("Transaction not found", zap.String("uuid", transactionID.String()))
		return &transactionpb.DeleteTransactionResponse{}, status.Error(codes.NotFound, "Transaction not found")
	}
	if t.UserID != userID {
		zap.L().Warn("Transaction does not belong to user", zap.String("uuid", transactionID.String()))
		return &transactionpb.DeleteTransactionResponse{}, status.Error(codes.PermissionDenied, "Transaction does not belong to user")
	}

	// Remove transaction
	err = repositories.R().Delete(models.Transaction{ID: transactionID, UserID: userID})
	if err != nil {
		zap.L().Error("Cannot remove transaction", zap.String("uuid", transactionID.String()), zap.Error(err))
		return &transactionpb.DeleteTransactionResponse{}, status.Error(codes.Internal, "Failed to remove transaction")
	}

	// Return success response
	return &transactionpb.DeleteTransactionResponse{}, nil
}

// DeleteTransactionByBroker implements the DeleteTransactionByBroker RPC method.
func (s *Service) DeleteTransactionByBroker(ctx context.Context, req *transactionpb.DeleteTransactionByBrokerRequest) (*transactionpb.DeleteTransactionByBrokerResponse, error) {
	// Parse the user ID from the request
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid user ID", zap.String("user_id", req.GetUserId()), zap.Error(err))
		return &transactionpb.DeleteTransactionByBrokerResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}

	// Parse the broker ID from the request
	brokerID, err := uuid.Parse(req.GetBrokerId())
	if err != nil {
		// Log the error and return an invalid response
		zap.L().Error("Invalid broker ID", zap.String("broker_id", req.GetBrokerId()), zap.Error(err))
		return &transactionpb.DeleteTransactionByBrokerResponse{}, status.Error(codes.InvalidArgument, "Invalid broker ID")
	}

	// Remove transactions by broker
	err = repositories.R().DeleteByBroker(models.Transaction{
		UserID: userID,
		Broker: models.Broker{
			ID: brokerID,
		},
	})
	if err != nil {
		zap.L().Error("Cannot remove broker related transactions", zap.String("uuid", brokerID.String()), zap.Error(err))
		return &transactionpb.DeleteTransactionByBrokerResponse{}, status.Error(codes.Internal, "Failed to remove broker related transactions")
	}

	// Return success response
	return &transactionpb.DeleteTransactionByBrokerResponse{}, nil
}
