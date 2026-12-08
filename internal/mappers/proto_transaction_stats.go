package mappers

import (
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func timeToProto(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// TransactionStatsToProto converts models.TransactionStats to a transactionpb.GetTransactionStatsResponse
func TransactionStatsToProto(s models.TransactionStats) *transactionpb.GetTransactionStatsResponse {
	response := &transactionpb.GetTransactionStatsResponse{
		Currency:            s.Currency,
		AvailableCurrencies: s.AvailableCurrencies,
		Converted:           s.Converted,
		MissingRateCount:    s.MissingRateCount,
		From:                timeToProto(s.From),
		To:                  timeToProto(s.To),
		Totals: &transactionpb.TransactionStatsTotals{
			TransactionCount: s.Totals.TransactionCount,
			BuyCount:         s.Totals.BuyCount,
			SellCount:        s.Totals.SellCount,
			TotalInvested:    s.Totals.TotalInvested,
			TotalProceeds:    s.Totals.TotalProceeds,
			TotalFees:        s.Totals.TotalFees,
			NetInvested:      s.Totals.NetInvested,
			TotalIncome:      s.Totals.TotalIncome,
			RealizedPnl:      s.Totals.RealizedPnl,
			CostBasis:        s.Totals.CostBasis,
			PositionCount:    s.Totals.PositionCount,
		},
	}
	for _, p := range s.Positions {
		response.Positions = append(response.Positions, &transactionpb.TransactionStatsPosition{
			AssetId: p.AssetID.String(), Symbol: p.Symbol, Name: p.Name, Type: p.Type, Quantity: p.Quantity,
			AverageCost: p.AverageCost, CostBasis: p.CostBasis, RealizedPnl: p.RealizedPnl, Weight: p.Weight,
		})
	}
	response.AllocationByAsset = allocationsToProto(s.AllocationByAsset)
	response.AllocationByBroker = allocationsToProto(s.AllocationByBroker)
	for _, p := range s.Series {
		response.Series = append(response.Series, &transactionpb.TransactionStatsPoint{
			Month: p.Month, Invested: p.Invested, Proceeds: p.Proceeds, NetInvested: p.NetInvested,
			CumulativeNetInvested: p.CumulativeNetInvested, CostBasis: p.CostBasis,
		})
	}
	return response
}

func allocationsToProto(list []models.TransactionStatsAllocation) []*transactionpb.TransactionStatsAllocation {
	var result []*transactionpb.TransactionStatsAllocation
	for _, a := range list {
		result = append(result, &transactionpb.TransactionStatsAllocation{
			Id: a.ID.String(), Label: a.Label, CostBasis: a.CostBasis, Weight: a.Weight,
		})
	}
	return result
}

// TransactionStatsFromProto converts a transactionpb.GetTransactionStatsResponse to models.TransactionStats
// (lists are never nil so they are serialized as empty arrays)
func TransactionStatsFromProto(r *transactionpb.GetTransactionStatsResponse) models.TransactionStats {
	stats := models.TransactionStats{
		Currency:            r.GetCurrency(),
		AvailableCurrencies: append([]string{}, r.GetAvailableCurrencies()...),
		Converted:           r.GetConverted(),
		MissingRateCount:    r.GetMissingRateCount(),
		Positions:           []models.TransactionStatsPosition{},
		AllocationByAsset:   []models.TransactionStatsAllocation{},
		AllocationByBroker:  []models.TransactionStatsAllocation{},
		Series:              []models.TransactionStatsPoint{},
	}
	if r.GetFrom() != nil {
		t := r.GetFrom().AsTime()
		stats.From = &t
	}
	if r.GetTo() != nil {
		t := r.GetTo().AsTime()
		stats.To = &t
	}
	if t := r.GetTotals(); t != nil {
		stats.Totals = models.TransactionStatsTotals{
			TransactionCount: t.GetTransactionCount(), BuyCount: t.GetBuyCount(), SellCount: t.GetSellCount(),
			TotalInvested: t.GetTotalInvested(), TotalProceeds: t.GetTotalProceeds(), TotalFees: t.GetTotalFees(),
			NetInvested: t.GetNetInvested(), TotalIncome: t.GetTotalIncome(), RealizedPnl: t.GetRealizedPnl(),
			CostBasis: t.GetCostBasis(), PositionCount: t.GetPositionCount(),
		}
	}
	for _, p := range r.GetPositions() {
		stats.Positions = append(stats.Positions, models.TransactionStatsPosition{
			AssetID: parseUUIDOrNil(p.GetAssetId()), Symbol: p.GetSymbol(), Name: p.GetName(), Type: p.GetType(),
			Quantity: p.GetQuantity(), AverageCost: p.GetAverageCost(), CostBasis: p.GetCostBasis(),
			RealizedPnl: p.GetRealizedPnl(), Weight: p.GetWeight(),
		})
	}
	stats.AllocationByAsset = allocationsFromProto(r.GetAllocationByAsset())
	stats.AllocationByBroker = allocationsFromProto(r.GetAllocationByBroker())
	for _, p := range r.GetSeries() {
		stats.Series = append(stats.Series, models.TransactionStatsPoint{
			Month: p.GetMonth(), Invested: p.GetInvested(), Proceeds: p.GetProceeds(), NetInvested: p.GetNetInvested(),
			CumulativeNetInvested: p.GetCumulativeNetInvested(), CostBasis: p.GetCostBasis(),
		})
	}
	return stats
}

func allocationsFromProto(list []*transactionpb.TransactionStatsAllocation) []models.TransactionStatsAllocation {
	result := []models.TransactionStatsAllocation{}
	for _, a := range list {
		result = append(result, models.TransactionStatsAllocation{
			ID: parseUUIDOrNil(a.GetId()), Label: a.GetLabel(), CostBasis: a.GetCostBasis(), Weight: a.GetWeight(),
		})
	}
	return result
}
