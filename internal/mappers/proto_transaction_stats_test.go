package mappers

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

func sampleStats() models.TransactionStats {
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	return models.TransactionStats{
		Currency:            "EUR",
		AvailableCurrencies: []string{"EUR", "USD"},
		Converted:           true,
		MissingRateCount:    2,
		From:                &from,
		To:                  &to,
		Totals:              models.TransactionStatsTotals{TransactionCount: 3, BuyCount: 2, SellCount: 1, TotalInvested: "10", TotalProceeds: "5", TotalFees: "1", NetInvested: "5", TotalIncome: "2", RealizedPnl: "3", CostBasis: "4", PositionCount: 1},
		Positions:           []models.TransactionStatsPosition{{AssetID: uuid.New(), Symbol: "BTC", Name: "Bitcoin", Type: "crypto", Quantity: "1", AverageCost: "2", CostBasis: "3", RealizedPnl: "4", Weight: "5"}},
		AllocationByAsset:   []models.TransactionStatsAllocation{{ID: uuid.New(), Label: "BTC", CostBasis: "3", Weight: "100"}},
		AllocationByBroker:  []models.TransactionStatsAllocation{{ID: uuid.New(), Label: "Broker", CostBasis: "3", Weight: "100"}},
		Series:              []models.TransactionStatsPoint{{Month: "2026-01", Invested: "1", Proceeds: "2", NetInvested: "3", CumulativeNetInvested: "4", CostBasis: "5"}},
	}
}

func Test_TransactionStatsRoundTrip(t *testing.T) {
	stats := sampleStats()
	proto := TransactionStatsToProto(stats)
	assert.Equal(t, "EUR", proto.Currency)
	assert.Equal(t, stats.Positions[0].AssetID.String(), proto.Positions[0].AssetId)
	assert.Equal(t, int64(3), proto.Totals.TransactionCount)

	back := TransactionStatsFromProto(proto)
	assert.Equal(t, stats.Currency, back.Currency)
	assert.Equal(t, stats.AvailableCurrencies, back.AvailableCurrencies)
	assert.Equal(t, stats.Converted, back.Converted)
	assert.Equal(t, stats.MissingRateCount, back.MissingRateCount)
	assert.True(t, stats.From.Equal(*back.From))
	assert.True(t, stats.To.Equal(*back.To))
	assert.Equal(t, stats.Totals, back.Totals)
	assert.Equal(t, stats.Positions, back.Positions)
	assert.Equal(t, stats.AllocationByAsset, back.AllocationByAsset)
	assert.Equal(t, stats.AllocationByBroker, back.AllocationByBroker)
	assert.Equal(t, stats.Series, back.Series)
}

func Test_TransactionStatsToProto_NilDates(t *testing.T) {
	proto := TransactionStatsToProto(models.TransactionStats{})
	assert.Nil(t, proto.From)
	assert.Nil(t, proto.To)
	assert.Empty(t, proto.Positions)
}

func Test_TransactionStatsFromProto_Empty(t *testing.T) {
	stats := TransactionStatsFromProto(&transactionpb.GetTransactionStatsResponse{})
	assert.Nil(t, stats.From)
	assert.Nil(t, stats.To)
	assert.NotNil(t, stats.Positions)
	assert.NotNil(t, stats.AllocationByAsset)
	assert.NotNil(t, stats.AllocationByBroker)
	assert.NotNil(t, stats.Series)
	assert.NotNil(t, stats.AvailableCurrencies)
	assert.Equal(t, models.TransactionStatsTotals{}, stats.Totals)
}
