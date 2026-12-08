package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestFindExistingExternalIds(t *testing.T) {
	userID, brokerID := uuid.NewString(), uuid.NewString()
	tests := []struct {
		name    string
		req     *transactionpb.FindExistingExternalIdsRequest
		repoIDs []string
		repoErr error
		calls   int
		want    codes.Code
	}{
		{name: "bad user", req: &transactionpb.FindExistingExternalIdsRequest{UserId: "x", BrokerId: brokerID}, want: codes.InvalidArgument},
		{name: "bad broker", req: &transactionpb.FindExistingExternalIdsRequest{UserId: userID, BrokerId: "x"}, want: codes.InvalidArgument},
		{name: "too many", req: &transactionpb.FindExistingExternalIdsRequest{UserId: userID, BrokerId: brokerID, ExternalIds: make([]string, maxExternalIDsLookup+1)}, want: codes.InvalidArgument},
		{name: "repo error", req: &transactionpb.FindExistingExternalIdsRequest{UserId: userID, BrokerId: brokerID, ExternalIds: []string{"a"}}, repoErr: errors.New("db"), calls: 1, want: codes.Internal},
		{name: "ok", req: &transactionpb.FindExistingExternalIdsRequest{UserId: userID, BrokerId: brokerID, ExternalIds: []string{"a", "b"}}, repoIDs: []string{"a"}, calls: 1, want: codes.OK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			tr := mocks.NewTransactionsRepository(ctrl)
			tr.EXPECT().FindExistingExternalIDs(gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.repoIDs, tt.repoErr).Times(tt.calls)
			repositories.ReplaceGlobals(tr)

			res, err := (&Service{}).FindExistingExternalIds(context.Background(), tt.req)
			assert.Equal(t, tt.want, status.Code(err))
			if tt.want == codes.OK {
				assert.Equal(t, tt.repoIDs, res.ExternalIds)
			}
		})
	}
}
