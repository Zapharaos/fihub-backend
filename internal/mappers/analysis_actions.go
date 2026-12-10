package mappers

import (
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis/rebalance"
	"github.com/Zapharaos/fihub-backend/internal/analysis/simulate"
	"github.com/google/uuid"
)

// SimulateSaleToProto converts a simulated sale to its message
func SimulateSaleToProto(r simulate.Result) *portfoliopb.SimulateSaleResponse {
	return &portfoliopb.SimulateSaleResponse{Proceeds: r.Proceeds, FeesEstimate: r.FeesEstimate, CostBasis: r.CostBasis,
		RealizedPnl: r.RealizedPnl, NetProceeds: r.NetProceeds, NewWeight: r.NewWeight, Quantity: r.Quantity,
		Tax: &portfoliopb.SaleTax{Regime: r.Tax.Regime, TaxableGain: r.Tax.TaxableGain, IncomeTax: r.Tax.IncomeTax,
			SocialCharges: r.Tax.SocialCharges, Total: r.Tax.Total, NotesKeys: r.Tax.NotesKeys}}
}

// SimulateSaleFromProto converts a simulated sale message to the contract
func SimulateSaleFromProto(p *portfoliopb.SimulateSaleResponse) simulate.Result {
	t := p.GetTax()
	notes := append([]string{}, t.GetNotesKeys()...)
	return simulate.Result{Quantity: p.GetQuantity(), Proceeds: p.GetProceeds(), FeesEstimate: p.GetFeesEstimate(),
		CostBasis: p.GetCostBasis(), RealizedPnl: p.GetRealizedPnl(), NetProceeds: p.GetNetProceeds(), NewWeight: p.GetNewWeight(),
		Tax: simulate.Tax{Regime: t.GetRegime(), TaxableGain: t.GetTaxableGain(), IncomeTax: t.GetIncomeTax(),
			SocialCharges: t.GetSocialCharges(), Total: t.GetTotal(), NotesKeys: notes}}
}

func driftsToProto(ds []rebalance.Drift) []*portfoliopb.RebalanceDrift {
	out := make([]*portfoliopb.RebalanceDrift, 0, len(ds))
	for _, d := range ds {
		out = append(out, &portfoliopb.RebalanceDrift{Dimension: d.Dimension, Key: d.Key, Actual: d.Actual, Target: d.Target})
	}
	return out
}

func driftsFromProto(ds []*portfoliopb.RebalanceDrift) []rebalance.Drift {
	out := make([]rebalance.Drift, 0, len(ds))
	for _, d := range ds {
		out = append(out, rebalance.Drift{Dimension: d.GetDimension(), Key: d.GetKey(), Actual: d.GetActual(), Target: d.GetTarget()})
	}
	return out
}

// RebalanceToProto converts a rebalance proposal to its message
func RebalanceToProto(r rebalance.Result) *portfoliopb.RebalanceResponse {
	out := &portfoliopb.RebalanceResponse{Moves: []*portfoliopb.RebalanceMove{}, Before: driftsToProto(r.Before),
		After: driftsToProto(r.After), TotalTaxEstimate: r.TotalTaxEstimate, TotalFeesEstimate: r.TotalFeesEstimate}
	for _, m := range r.Moves {
		out.Moves = append(out.Moves, &portfoliopb.RebalanceMove{AccountId: m.AccountID.String(), AssetId: m.AssetID.String(),
			Symbol: m.Symbol, Action: m.Action, Quantity: m.Quantity, Amount: m.Amount, TaxEstimate: m.TaxEstimate, ReasonKey: m.ReasonKey})
	}
	return out
}

// RebalanceFromProto converts a rebalance message to the contract
func RebalanceFromProto(p *portfoliopb.RebalanceResponse) rebalance.Result {
	out := rebalance.Result{Moves: []rebalance.Move{}, Before: driftsFromProto(p.GetBefore()), After: driftsFromProto(p.GetAfter()),
		TotalTaxEstimate: p.GetTotalTaxEstimate(), TotalFeesEstimate: p.GetTotalFeesEstimate()}
	for _, m := range p.GetMoves() {
		accountID, _ := uuid.Parse(m.GetAccountId())
		assetID, _ := uuid.Parse(m.GetAssetId())
		out.Moves = append(out.Moves, rebalance.Move{AccountID: accountID, AssetID: assetID, Symbol: m.GetSymbol(), Action: m.GetAction(),
			Quantity: m.GetQuantity(), Amount: m.GetAmount(), TaxEstimate: m.GetTaxEstimate(), ReasonKey: m.GetReasonKey()})
	}
	return out
}

// AllocationTargetsToProto converts allocation targets to their message
func AllocationTargetsToProto(ts []rebalance.Target) *portfoliopb.AllocationTargets {
	return &portfoliopb.AllocationTargets{Items: AllocationTargetItemsToProto(ts)}
}

// AllocationTargetItemsToProto converts allocation targets to their messages
func AllocationTargetItemsToProto(ts []rebalance.Target) []*portfoliopb.AllocationTarget {
	out := make([]*portfoliopb.AllocationTarget, 0, len(ts))
	for _, t := range ts {
		out = append(out, &portfoliopb.AllocationTarget{Dimension: t.Dimension, Key: t.Key, Target: t.Target})
	}
	return out
}

// AllocationTargetsFromProto converts allocation target messages
func AllocationTargetsFromProto(ps []*portfoliopb.AllocationTarget) []rebalance.Target {
	out := make([]rebalance.Target, 0, len(ps))
	for _, p := range ps {
		out = append(out, rebalance.Target{Dimension: p.GetDimension(), Key: p.GetKey(), Target: p.GetTarget()})
	}
	return out
}
