package service

import (
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

var (
	brokerA = uuid.MustParse("00000000-0000-0000-0000-0000000000b1")
	brokerB = uuid.MustParse("00000000-0000-0000-0000-0000000000b2")
)

// withBrokers puts the CTO at broker A and the wallet at broker B
func withBrokers(repo *repositories.Memory) {
	in := repo.Data[user]
	in.Accounts[0].BrokerID, in.Accounts[0].BrokerName = brokerA, "Broker A"
	in.Accounts[1].BrokerID, in.Accounts[1].BrokerName = brokerB, "Broker B"
	repo.Data[user] = in
}

func TestGetAccountSummaries(t *testing.T) {
	repo, svc, _ := setup(t)
	withBrokers(repo)

	r, err := svc.GetAccountSummaries(ctx(), &portfoliopb.GetAccountSummariesRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Equal(t, "account", r.GetGroupBy())
	assert.Equal(t, "EUR", r.GetBaseCurrency())
	require.Len(t, r.GetSummaries(), 2)
	w, c := r.GetSummaries()[0], r.GetSummaries()[1]
	assert.Equal(t, "Wallet", w.GetName(), "sorted by value")
	assert.Equal(t, "25000", w.GetMarketValue())
	assert.Equal(t, "5000", w.GetUnrealizedPnl())
	assert.Equal(t, int32(1), w.GetPositionCount())
	assert.Equal(t, "2024-01-03", w.GetFirstDate())
	assert.Equal(t, "2024-01-10", w.GetLastDate())
	assert.Equal(t, brokerB.String(), w.GetBrokerId())
	assert.Equal(t, "wallet", w.GetAccountType())
	assert.NotEqual(t, "0", w.GetTwr())

	assert.Equal(t, "CTO", c.GetName())
	assert.Equal(t, "600", c.GetMarketValue())
	assert.Equal(t, "500", c.GetCostBasis())
	assert.Equal(t, "100", c.GetUnrealizedPnl())
	assert.Equal(t, "100", c.GetRealizedPnl())
	assert.Equal(t, "5", c.GetIncome())
	assert.Equal(t, "Broker A", c.GetBrokerName())
	assert.Equal(t, []string{cto.String()}, c.GetAccountIds())

	// per broker, filtered
	r, err = svc.GetAccountSummaries(ctx(), &portfoliopb.GetAccountSummariesRequest{UserId: user.String(), GroupBy: "broker",
		BrokerIds: []string{brokerA.String()}})
	require.NoError(t, err)
	require.Len(t, r.GetSummaries(), 1)
	assert.Equal(t, brokerA.String(), r.GetSummaries()[0].GetId())
	assert.Equal(t, "Broker A", r.GetSummaries()[0].GetName())
	assert.Equal(t, "600", r.GetSummaries()[0].GetMarketValue())

	// an account without snapshots has a zero summary
	in := repo.Data[user]
	empty := uuid.New()
	in.Accounts = append(in.Accounts, in.Accounts[0])
	in.Accounts[2].ID, in.Accounts[2].Name = empty, "Empty"
	repo.Data[user] = in
	r, err = svc.GetAccountSummaries(ctx(), &portfoliopb.GetAccountSummariesRequest{UserId: user.String(), AccountIds: []string{empty.String()}})
	require.NoError(t, err)
	require.Len(t, r.GetSummaries(), 1)
	assert.Equal(t, "0", r.GetSummaries()[0].GetMarketValue())
	assert.Empty(t, r.GetSummaries()[0].GetLastDate())
	assert.Nil(t, r.GetSummaries()[0].Xirr)

	// errors
	_, err = svc.GetAccountSummaries(ctx(), &portfoliopb.GetAccountSummariesRequest{UserId: user.String(), GroupBy: "asset"})
	assertCode(t, err, codes.InvalidArgument, "group-by-invalid")
	_, err = svc.GetAccountSummaries(ctx(), &portfoliopb.GetAccountSummariesRequest{UserId: user.String(), BrokerIds: []string{"x"}})
	assertCode(t, err, codes.InvalidArgument, "broker-invalid")
}

func TestBrokerFilter(t *testing.T) {
	repo, svc, _ := setup(t)
	withBrokers(repo)

	byAccount, err := svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), AccountIds: []string{cto.String()}})
	require.NoError(t, err)
	byBroker, err := svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), BrokerIds: []string{brokerA.String()}})
	require.NoError(t, err)
	assert.Equal(t, byAccount.GetSeries()[0].GetPoints(), byBroker.GetSeries()[0].GetPoints())

	// intersection with the accounts: nothing matches
	r, err := svc.GetPerformance(ctx(), &portfoliopb.GetPerformanceRequest{UserId: user.String(), AccountIds: []string{wallet.String()},
		BrokerIds: []string{brokerA.String()}, Granularity: "month"})
	require.NoError(t, err)
	assert.Equal(t, "0", r.GetEndValue())

	positions, err := svc.GetPositions(ctx(), &portfoliopb.GetPositionsRequest{UserId: user.String(), BrokerIds: []string{brokerB.String()}})
	require.NoError(t, err)
	require.Len(t, positions.GetPositions(), 1)
	assert.Equal(t, "BTC", positions.GetPositions()[0].GetSymbol())

	_, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), BrokerIds: []string{"x"}})
	assertCode(t, err, codes.InvalidArgument, "broker-invalid")
}
