package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	statsBroker1 = uuid.New()
	statsBroker2 = uuid.New()
	statsAssetA  = uuid.New()
	statsAssetC  = uuid.New()
	statsNow     = time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC)
)

func statsRow(date string, t models.TransactionType, broker, asset uuid.UUID, qty, price, fee string) models.TransactionStatsRow {
	d, _ := time.Parse("2006-01-02", date)
	symbol, brokerName := "AAA", "Broker 1"
	if asset == statsAssetC {
		symbol = "CCC"
	}
	if broker == statsBroker2 {
		brokerName = "Broker 2"
	}
	return models.TransactionStatsRow{
		Date: d, Type: t, Quantity: decimal.RequireFromString(qty), Price: decimal.RequireFromString(price),
		Fee: decimal.RequireFromString(fee), Currency: "EUR", FeeCurrency: "EUR",
		BrokerID: broker, BrokerName: brokerName, AssetID: asset, AssetSymbol: symbol, AssetName: symbol + " name", AssetType: "stock",
	}
}

func sampleStatsRows() []models.TransactionStatsRow {
	usd := statsRow("2026-01-20", models.BUY, statsBroker1, statsAssetA, "1", "999", "0")
	usd.Currency, usd.FeeCurrency = "USD", "USD"
	return []models.TransactionStatsRow{
		statsRow("2026-01-10", models.BUY, statsBroker1, statsAssetA, "10", "100", "1"), // cost 101
		usd, // other currency: ignored
		statsRow("2026-02-05", models.BUY, statsBroker1, statsAssetA, "10", "120", "1"),   // cost 222, qty 20, avg 11.1
		statsRow("2026-02-20", models.SELL, statsBroker1, statsAssetA, "5", "80", "1"),    // relief 55.5, net 79 => +23.5
		statsRow("2026-03-01", models.BUY, statsBroker2, statsAssetC, "1", "33.5", "0"),   // cost 33.5
		statsRow("2026-04-01", models.DIVIDEND, statsBroker1, statsAssetA, "0", "3", "0"), // income
	}
}

func TestComputeTransactionStats_Full(t *testing.T) {
	stats := ComputeTransactionStats(sampleStatsRows(), models.TransactionStatsFilter{}, "", statsNow)

	assert.Equal(t, "EUR", stats.Currency)
	assert.Equal(t, []string{"EUR", "USD"}, stats.AvailableCurrencies)

	tot := stats.Totals
	assert.Equal(t, int64(5), tot.TransactionCount)
	assert.Equal(t, int64(3), tot.BuyCount)
	assert.Equal(t, int64(1), tot.SellCount)
	assert.Equal(t, "253.5", tot.TotalInvested)
	assert.Equal(t, "80", tot.TotalProceeds)
	assert.Equal(t, "3", tot.TotalFees)
	assert.Equal(t, "173.5", tot.NetInvested)
	assert.Equal(t, "3", tot.TotalIncome)
	assert.Equal(t, "23.5", tot.RealizedPnl)
	assert.Equal(t, "200", tot.CostBasis)
	assert.Equal(t, int64(2), tot.PositionCount)

	// Positions sorted by cost basis
	if assert.Len(t, stats.Positions, 2) {
		a := stats.Positions[0]
		assert.Equal(t, "AAA", a.Symbol)
		assert.Equal(t, "15", a.Quantity)
		assert.Equal(t, "11.1", a.AverageCost)
		assert.Equal(t, "166.5", a.CostBasis)
		assert.Equal(t, "23.5", a.RealizedPnl)
		assert.Equal(t, "83.25", a.Weight)
		assert.Equal(t, "CCC", stats.Positions[1].Symbol)
		assert.Equal(t, "16.75", stats.Positions[1].Weight)
	}
	if assert.Len(t, stats.AllocationByAsset, 2) {
		assert.Equal(t, "AAA", stats.AllocationByAsset[0].Label)
		assert.Equal(t, "83.25", stats.AllocationByAsset[0].Weight)
	}
	if assert.Len(t, stats.AllocationByBroker, 2) {
		assert.Equal(t, "Broker 1", stats.AllocationByBroker[0].Label)
		assert.Equal(t, "166.5", stats.AllocationByBroker[0].CostBasis)
		assert.Equal(t, "Broker 2", stats.AllocationByBroker[1].Label)
		assert.Equal(t, "33.5", stats.AllocationByBroker[1].CostBasis)
	}

	// Continuous monthly series from the first row to the current month
	if assert.Len(t, stats.Series, 5) {
		months := []string{"2026-01", "2026-02", "2026-03", "2026-04", "2026-05"}
		cumulative := []string{"100", "140", "173.5", "173.5", "173.5"}
		costBasis := []string{"101", "166.5", "200", "200", "200"}
		for i, p := range stats.Series {
			assert.Equal(t, months[i], p.Month)
			assert.Equal(t, cumulative[i], p.CumulativeNetInvested, p.Month)
			assert.Equal(t, costBasis[i], p.CostBasis, p.Month)
		}
		assert.Equal(t, "120", stats.Series[1].Invested)
		assert.Equal(t, "80", stats.Series[1].Proceeds)
		assert.Equal(t, "40", stats.Series[1].NetInvested)
	}
}

func TestComputeTransactionStats_Period(t *testing.T) {
	from := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 3, 31, 23, 59, 59, 0, time.UTC)

	// The history before "from" is replayed: realized P&L and cost basis stay exact
	stats := ComputeTransactionStats(sampleStatsRows(), models.TransactionStatsFilter{From: &from, To: &to}, "EUR", statsNow)
	// in the window: Feb BUY, Feb SELL, Mar BUY (the April dividend is after "to")
	assert.Equal(t, int64(3), stats.Totals.TransactionCount)
	assert.Equal(t, int64(2), stats.Totals.BuyCount)
	assert.Equal(t, int64(1), stats.Totals.SellCount)
	assert.Equal(t, "153.5", stats.Totals.TotalInvested)
	assert.Equal(t, "0", stats.Totals.TotalIncome)
	assert.Equal(t, "23.5", stats.Totals.RealizedPnl)
	assert.Equal(t, "200", stats.Totals.CostBasis)
	if assert.Len(t, stats.Series, 2) {
		assert.Equal(t, "2026-02", stats.Series[0].Month)
		assert.Equal(t, "40", stats.Series[0].CumulativeNetInvested)
		assert.Equal(t, "166.5", stats.Series[0].CostBasis)
		assert.Equal(t, "2026-03", stats.Series[1].Month)
		assert.Equal(t, "73.5", stats.Series[1].CumulativeNetInvested)
		assert.Equal(t, "200", stats.Series[1].CostBasis)
	}

	// A window after every sale realizes nothing but keeps the carried cost basis
	later := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	stats = ComputeTransactionStats(sampleStatsRows(), models.TransactionStatsFilter{From: &later}, "EUR", statsNow)
	assert.Equal(t, "0", stats.Totals.RealizedPnl)
	assert.Equal(t, int64(2), stats.Totals.TransactionCount)
	assert.Equal(t, "200", stats.Totals.CostBasis)
	assert.Equal(t, "2026-03", stats.Series[0].Month)
}

func TestComputeTransactionStats_Edges(t *testing.T) {
	// No rows
	empty := ComputeTransactionStats(nil, models.TransactionStatsFilter{}, "", statsNow)
	assert.Equal(t, "EUR", empty.Currency)
	assert.Empty(t, empty.Series)
	assert.Empty(t, empty.Positions)
	assert.Equal(t, "0", empty.Totals.NetInvested)

	// The most used currency is selected when EUR is absent
	usd := statsRow("2026-01-10", models.BUY, statsBroker1, statsAssetA, "1", "10", "0")
	usd.Currency, usd.FeeCurrency = "USD", "USD"
	stats := ComputeTransactionStats([]models.TransactionStatsRow{usd}, models.TransactionStatsFilter{}, "", statsNow)
	assert.Equal(t, "USD", stats.Currency)
	assert.Equal(t, "10", stats.Totals.TotalInvested)

	// Fees in another currency are ignored
	foreignFee := statsRow("2026-01-10", models.BUY, statsBroker1, statsAssetA, "1", "10", "5")
	foreignFee.FeeCurrency = "USD"
	stats = ComputeTransactionStats([]models.TransactionStatsRow{foreignFee}, models.TransactionStatsFilter{}, "EUR", statsNow)
	assert.Equal(t, "0", stats.Totals.TotalFees)
	assert.Equal(t, "10", stats.Totals.CostBasis)

	// Selling more than held only removes what is held; a full sale empties the position
	rows := []models.TransactionStatsRow{
		statsRow("2026-01-10", models.BUY, statsBroker1, statsAssetA, "10", "100", "0"),
		statsRow("2026-01-11", models.SELL, statsBroker1, statsAssetA, "20", "400", "0"), // sold 10 for 200, +100
		statsRow("2026-01-12", models.SELL, statsBroker1, statsAssetA, "1", "10", "0"),   // nothing held: no pnl
		statsRow("2026-01-13", models.BUY, statsBroker1, statsAssetC, "4", "40", "0"),
		statsRow("2026-01-14", models.TransferOut, statsBroker1, statsAssetC, "1", "0", "0"), // cost 10 leaves, no pnl
		statsRow("2026-01-15", models.TransferIn, statsBroker1, statsAssetC, "2", "30", "0"), // cost 30 added
		statsRow("2026-01-16", models.SELL, statsBroker1, statsAssetC, "0", "5", "0"),        // zero quantity: ignored
	}
	stats = ComputeTransactionStats(rows, models.TransactionStatsFilter{}, "EUR", statsNow)
	assert.Equal(t, "100", stats.Totals.RealizedPnl)
	assert.Equal(t, int64(1), stats.Totals.PositionCount)
	assert.Equal(t, "CCC", stats.Positions[0].Symbol)
	assert.Equal(t, "5", stats.Positions[0].Quantity)
	assert.Equal(t, "60", stats.Positions[0].CostBasis)
	assert.Equal(t, "12", stats.Positions[0].AverageCost)
	assert.Equal(t, "100", stats.Positions[0].Weight)
}

func TestGetTransactionStats(t *testing.T) {
	service := &Service{}
	userID := uuid.New().String()

	tests := []struct {
		name            string
		request         *transactionpb.GetTransactionStatsRequest
		repoErr         error
		repoCalls       int
		expectedErrCode codes.Code
	}{
		{"missing request", nil, nil, 0, codes.InvalidArgument},
		{"bad user", &transactionpb.GetTransactionStatsRequest{UserId: "x"}, nil, 0, codes.InvalidArgument},
		{"bad broker", &transactionpb.GetTransactionStatsRequest{UserId: userID, BrokerIds: []string{"x"}}, nil, 0, codes.InvalidArgument},
		{"bad currency", &transactionpb.GetTransactionStatsRequest{UserId: userID, Currency: "e"}, nil, 0, codes.InvalidArgument},
		{
			"from after to",
			&transactionpb.GetTransactionStatsRequest{UserId: userID, From: timestamppb.New(statsNow), To: timestamppb.New(statsNow.Add(-time.Hour))},
			nil, 0, codes.InvalidArgument,
		},
		{"repository error", &transactionpb.GetTransactionStatsRequest{UserId: userID}, errors.New("error"), 1, codes.Internal},
		{
			"success",
			&transactionpb.GetTransactionStatsRequest{
				UserId: userID, BrokerIds: []string{uuid.New().String()}, Currency: "eur",
				From: timestamppb.New(statsNow.AddDate(0, -1, 0)), To: timestamppb.New(statsNow),
			},
			nil, 1, codes.OK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			tr := mocks.NewTransactionsRepository(ctrl)
			tr.EXPECT().StatsRows(gomock.Any()).DoAndReturn(func(f models.TransactionStatsFilter) ([]models.TransactionStatsRow, error) {
				if tt.repoErr != nil {
					return nil, tt.repoErr
				}
				assert.Len(t, f.BrokerIDs, 1)
				assert.NotNil(t, f.From)
				assert.NotNil(t, f.To)
				return sampleStatsRows(), nil
			}).Times(tt.repoCalls)
			repositories.ReplaceGlobals(tr)

			response, err := service.GetTransactionStats(context.Background(), tt.request)
			assert.Equal(t, tt.expectedErrCode, status.Code(err))
			if tt.expectedErrCode == codes.OK {
				assert.Equal(t, "EUR", response.GetCurrency())
				// the sale happened before "from": nothing realized in the period, the cost basis is still exact
				assert.Equal(t, "0", response.GetTotals().GetRealizedPnl())
				assert.Equal(t, "200", response.GetTotals().GetCostBasis())
				assert.Len(t, response.GetPositions(), 2)
				assert.Len(t, response.GetAllocationByBroker(), 2)
				assert.NotEmpty(t, response.GetSeries())
				assert.NotNil(t, response.GetFrom())
			}
		})
	}
}
