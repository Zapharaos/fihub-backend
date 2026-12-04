package service

import (
	"context"
	"errors"
	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"testing"
)

// TestGetTransaction tests the GetTransaction service
func TestGetTransaction(t *testing.T) {
	service := &Service{}

	// Define request data
	transactionID := uuid.New()
	request := &transactionpb.GetTransactionRequest{
		TransactionId: transactionID.String(),
	}

	// Define tests
	tests := []struct {
		name            string
		mockSetup       func(ctrl *gomock.Controller)
		request         *transactionpb.GetTransactionRequest
		expected        *transactionpb.GetTransactionResponse
		expectedErrCode codes.Code
	}{
		{
			name: "missing request body",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request: nil,
			expected: &transactionpb.GetTransactionResponse{
				Transaction: nil,
			},
			expectedErrCode: codes.InvalidArgument,
		},
		{
			name: "fails to parse ID from request",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request: &transactionpb.GetTransactionRequest{
				TransactionId: "bad-uuid",
			},
			expected: &transactionpb.GetTransactionResponse{
				Transaction: nil,
			},
			expectedErrCode: codes.InvalidArgument,
		},
		{
			name: "fails to retrieve the transaction",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{}, false, errors.New("error"))
				repositories.ReplaceGlobals(tr)
			},
			request: request,
			expected: &transactionpb.GetTransactionResponse{
				Transaction: nil,
			},
			expectedErrCode: codes.Internal,
		},
		{
			name: "could not find the transaction",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{}, false, nil)
				repositories.ReplaceGlobals(tr)
			},
			request: request,
			expected: &transactionpb.GetTransactionResponse{
				Transaction: nil,
			},
			expectedErrCode: codes.NotFound,
		},
		{
			name: "succeeded",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{
					ID: transactionID,
				}, true, nil)
				repositories.ReplaceGlobals(tr)
			},
			request: request,
			expected: &transactionpb.GetTransactionResponse{
				Transaction: &transactionpb.Transaction{
					Id: transactionID.String(),
				},
			},
			expectedErrCode: codes.OK,
		},
	}

	// Run tests
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Apply mocks
			ctrl := gomock.NewController(t)
			tt.mockSetup(ctrl)
			defer ctrl.Finish()

			// Call service
			response, err := service.GetTransaction(context.Background(), tt.request)

			// Handle errors
			if err != nil && tt.expectedErrCode == codes.OK {
				assert.Fail(t, "unexpected error", err)
			} else if err != nil {
				if s, ok := status.FromError(err); ok {
					assert.Equal(t, tt.expectedErrCode, s.Code())
				} else {
					assert.Fail(t, "failed to get status from error")
				}
			}

			// Handle response
			if tt.expectedErrCode == codes.OK {
				assert.NotNil(t, response)
				assert.Equal(t, tt.expected.Transaction.Id, response.Transaction.Id)
			} else {
				assert.Equal(t, tt.expected, response)
			}
		})
	}
}

// TestListTransactions tests the ListTransactions service
// TestDeleteTransaction tests the DeleteTransaction handler
func TestDeleteTransaction(t *testing.T) {
	service := &Service{}

	// Define request data
	userID := uuid.New()
	transactionID := uuid.New()
	request := &transactionpb.DeleteTransactionRequest{
		UserId:        userID.String(),
		TransactionId: transactionID.String(),
	}

	// Define tests
	tests := []struct {
		name            string
		mockSetup       func(ctrl *gomock.Controller)
		request         *transactionpb.DeleteTransactionRequest
		expectedErrCode codes.Code
	}{
		{
			name: "missing request body",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request:         nil,
			expectedErrCode: codes.InvalidArgument,
		},
		{
			name: "fails to parse ID from request",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request: &transactionpb.DeleteTransactionRequest{
				UserId: "bad-uuid",
			},
			expectedErrCode: codes.InvalidArgument,
		},
		{
			name: "fails to retrieve the transaction",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{}, false, errors.New("error"))
				tr.EXPECT().Delete(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request:         request,
			expectedErrCode: codes.Internal,
		},
		{
			name: "could not find the transaction",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{}, false, nil)
				tr.EXPECT().Delete(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request:         request,
			expectedErrCode: codes.NotFound,
		},
		{
			name: "transaction user does not correspond to context user",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{UserID: uuid.New()}, true, nil)
				tr.EXPECT().Delete(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request:         request,
			expectedErrCode: codes.PermissionDenied,
		},
		{
			name: "fails to delete the transaction",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{UserID: userID}, true, nil)
				tr.EXPECT().Delete(gomock.Any()).Return(errors.New("error"))
				repositories.ReplaceGlobals(tr)
			},
			request:         request,
			expectedErrCode: codes.Internal,
		},
		{
			name: "succeeded",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().Get(gomock.Any()).Return(models.Transaction{UserID: userID}, true, nil)
				tr.EXPECT().Delete(gomock.Any()).Return(nil)
				repositories.ReplaceGlobals(tr)
			},
			request:         request,
			expectedErrCode: codes.OK,
		},
	}

	// Run tests
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Apply mocks
			ctrl := gomock.NewController(t)
			tt.mockSetup(ctrl)
			defer ctrl.Finish()

			// Call service
			response, err := service.DeleteTransaction(context.Background(), tt.request)

			// Handle errors
			if err != nil && tt.expectedErrCode == codes.OK {
				assert.Fail(t, "unexpected error", err)
			} else if err != nil {
				if s, ok := status.FromError(err); ok {
					assert.Equal(t, tt.expectedErrCode, s.Code())
				} else {
					assert.Fail(t, "failed to get status from error")
				}
			}

			// Handle response
			if tt.expectedErrCode == codes.OK {
				assert.NotNil(t, response)
			}
		})
	}
}

// TestDeleteTransactionByBroker tests the DeleteTransactionByBroker handler
func TestDeleteTransactionByBroker(t *testing.T) {
	service := &Service{}

	// Define request data
	userID := uuid.New()
	brokerID := uuid.New()
	request := &transactionpb.DeleteTransactionByBrokerRequest{
		UserId:   userID.String(),
		BrokerId: brokerID.String(),
	}

	// Define tests
	tests := []struct {
		name            string
		mockSetup       func(ctrl *gomock.Controller)
		request         *transactionpb.DeleteTransactionByBrokerRequest
		expectedErrCode codes.Code
	}{
		{
			name: "missing request body",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().DeleteByBroker(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request:         nil,
			expectedErrCode: codes.InvalidArgument,
		},
		{
			name: "fails to parse ID from request",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().DeleteByBroker(gomock.Any()).Times(0)
				repositories.ReplaceGlobals(tr)
			},
			request: &transactionpb.DeleteTransactionByBrokerRequest{
				UserId: "bad-uuid",
			},
			expectedErrCode: codes.InvalidArgument,
		},
		{
			name: "fails to delete the transaction",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().DeleteByBroker(gomock.Any()).Return(errors.New("error"))
				repositories.ReplaceGlobals(tr)
			},
			request:         request,
			expectedErrCode: codes.Internal,
		},
		{
			name: "succeeded",
			mockSetup: func(ctrl *gomock.Controller) {
				tr := mocks.NewTransactionsRepository(ctrl)
				tr.EXPECT().DeleteByBroker(gomock.Any()).Return(nil)
				repositories.ReplaceGlobals(tr)
			},
			request:         request,
			expectedErrCode: codes.OK,
		},
	}

	// Run tests
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Apply mocks
			ctrl := gomock.NewController(t)
			tt.mockSetup(ctrl)
			defer ctrl.Finish()

			// Call service
			response, err := service.DeleteTransactionByBroker(context.Background(), tt.request)

			// Handle errors
			if err != nil && tt.expectedErrCode == codes.OK {
				assert.Fail(t, "unexpected error", err)
			} else if err != nil {
				if s, ok := status.FromError(err); ok {
					assert.Equal(t, tt.expectedErrCode, s.Code())
				} else {
					assert.Fail(t, "failed to get status from error")
				}
			}

			// Handle response
			if tt.expectedErrCode == codes.OK {
				assert.NotNil(t, response)
			}
		})
	}
}
