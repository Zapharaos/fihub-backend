package service

import (
	"context"
	"errors"
	"math"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis/rebalance"
	"github.com/Zapharaos/fihub-backend/internal/analysis/simulate"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Errors of the analysis actions
var (
	ErrAccountInvalid = errors.New("account-invalid")
	ErrAssetInvalid   = errors.New("asset-invalid")
	ErrNoPosition     = errors.New("position-not-found")
)

// holdings are the positions and cash of a user at the last snapshot day (base currency)
type holdings struct {
	accounts  []rebalance.Account
	positions []rebalance.Position
	total     float64 // positions + cash
}

// loadHoldings loads the holdings of the accounts in scope (every account when accountIDs is empty)
func (s *Service) loadHoldings(ctx context.Context, user string, accountIDs []string) (holdings, error) {
	var h holdings
	b, c, err := s.analysisContext(ctx, user, accountIDs, "")
	if err != nil || c.Empty {
		return h, err
	}
	inScope := map[uuid.UUID]bool{}
	for _, id := range c.Accounts {
		inScope[id] = true
	}
	accounts := map[uuid.UUID]int{}
	for _, a := range c.Catalog.Accounts {
		if len(inScope) > 0 && !inScope[a.ID] {
			continue
		}
		accounts[a.ID] = len(h.accounts)
		h.accounts = append(h.accounts, rebalance.Account{Account: a})
	}
	assets := map[uuid.UUID]portfolio.Asset{}
	for _, a := range c.Catalog.Assets {
		assets[a.ID] = a
	}
	repo := b.Repository()
	filter := repositories.SnapshotFilter{UserID: c.UserID, AccountIDs: c.Accounts, From: c.End, To: c.End}
	snapshots, err := repo.AccountSnapshots(ctx, filter)
	if err != nil {
		return h, internal(err, "Failed to get the account snapshots")
	}
	for _, snap := range snapshots {
		if i, ok := accounts[snap.AccountID]; ok {
			h.accounts[i].Cash = snap.Cash.InexactFloat64()
			h.total += h.accounts[i].Cash
		}
	}
	filter.From = c.First
	positions, err := repo.LatestPositions(ctx, filter)
	if err != nil {
		return h, internal(err, "Failed to get the positions")
	}
	for _, p := range positions {
		if _, ok := accounts[p.AccountID]; !ok || !p.Quantity.IsPositive() {
			continue
		}
		asset := assets[p.AssetID]
		qty, value := p.Quantity.InexactFloat64(), p.MarketValueBase.InexactFloat64()
		h.positions = append(h.positions, rebalance.Position{AccountID: p.AccountID, AssetID: p.AssetID, Symbol: asset.Symbol,
			AssetType: asset.Type, Country: asset.Country, Currency: p.PriceCurrency, Quantity: qty, Price: value / qty,
			CostBasis: p.CostBasisBase.InexactFloat64()})
		h.total += value
	}
	return h, nil
}

// SimulateSale implements the SimulateSale RPC method: proceeds, fees, cost basis (PRU), realized P&L and French
// tax of a sale, and the weight of the position afterwards
func (s *Service) SimulateSale(ctx context.Context, req *portfoliopb.SimulateSaleRequest) (*portfoliopb.SimulateSaleResponse, error) {
	accountID, err := uuid.Parse(req.GetAccountId())
	if err != nil {
		return nil, invalid(ErrAccountInvalid)
	}
	assetID, err := uuid.Parse(req.GetAssetId())
	if err != nil {
		return nil, invalid(ErrAssetInvalid)
	}
	h, err := s.loadHoldings(ctx, req.GetUserId(), nil)
	if err != nil {
		return nil, err
	}
	var account *rebalance.Account
	for i := range h.accounts {
		if h.accounts[i].ID == accountID {
			account = &h.accounts[i]
		}
	}
	if account == nil {
		return nil, invalid(ErrAccountInvalid)
	}
	in := simulate.Input{Account: account.Account, Quantity: req.GetQuantity(), PortfolioValue: h.total, Today: s.now()}
	for _, p := range h.positions {
		if p.AccountID == accountID && p.AssetID == assetID {
			in.AssetType, in.Held, in.CostBasis, in.Price = p.AssetType, p.Quantity, p.CostBasis, p.Price
		}
	}
	res, err := simulate.Simulate(in)
	switch {
	case errors.Is(err, simulate.ErrNoPosition):
		return nil, status.Error(codes.NotFound, ErrNoPosition.Error())
	case err != nil:
		return nil, invalid(err)
	}
	return mappers.SimulateSaleToProto(res), nil
}

// Rebalance implements the Rebalance RPC method: moves bringing the portfolio closer to the allocation targets
func (s *Service) Rebalance(ctx context.Context, req *portfoliopb.RebalanceRequest) (*portfoliopb.RebalanceResponse, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	store, err := targetsStore()
	if err != nil {
		return nil, err
	}
	targets, err := store.ListTargets(ctx, userID)
	if err != nil {
		return nil, internal(err, "Failed to get the allocation targets")
	}
	h, err := s.loadHoldings(ctx, req.GetUserId(), req.GetAccountIds())
	if err != nil {
		return nil, err
	}
	res := rebalance.Rebalance(rebalance.Input{Accounts: h.accounts, Positions: h.positions, Targets: rebalanceTargets(targets),
		ExtraCash: req.GetExtraCash(), AllowSales: req.GetAllowSales(), Today: s.now()})
	return mappers.RebalanceToProto(res), nil
}

// targetsStore returns the allocation targets storage (Unavailable when not set up)
func targetsStore() (repositories.TargetsRepository, error) {
	store := repositories.TargetsR()
	if store == nil {
		return nil, status.Error(codes.Unavailable, "targets-unavailable")
	}
	return store, nil
}

// GetAllocationTargets implements the GetAllocationTargets RPC method
func (s *Service) GetAllocationTargets(ctx context.Context, req *portfoliopb.GetAllocationTargetsRequest) (*portfoliopb.AllocationTargets, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	store, err := targetsStore()
	if err != nil {
		return nil, err
	}
	targets, err := store.ListTargets(ctx, userID)
	if err != nil {
		return nil, internal(err, "Failed to get the allocation targets")
	}
	return mappers.AllocationTargetsToProto(rebalanceTargets(targets)), nil
}

// ReplaceAllocationTargets implements the ReplaceAllocationTargets RPC method: replaces the full set (per
// dimension the sum must be ≤ 1, InvalidArgument targets-invalid otherwise); the signals are evaluated again
func (s *Service) ReplaceAllocationTargets(ctx context.Context, req *portfoliopb.ReplaceAllocationTargetsRequest) (*portfoliopb.AllocationTargets, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return nil, err
	}
	store, err := targetsStore()
	if err != nil {
		return nil, err
	}
	if err := store.ReplaceTargets(ctx, userID, storedTargets(mappers.AllocationTargetsFromProto(req.GetItems()))); err != nil {
		if errors.Is(err, repositories.ErrTargetsInvalid) {
			return nil, invalid(err)
		}
		return nil, internal(err, "Failed to save the allocation targets")
	}
	s.insights().AfterRecompute(ctx, userID)
	return s.GetAllocationTargets(ctx, &portfoliopb.GetAllocationTargetsRequest{UserId: req.GetUserId()})
}

func rebalanceTargets(ts []repositories.AllocationTarget) []rebalance.Target {
	out := make([]rebalance.Target, 0, len(ts))
	for _, t := range ts {
		out = append(out, rebalance.Target{Dimension: t.Dimension, Key: t.Key, Target: t.Target.InexactFloat64()})
	}
	return out
}

func storedTargets(ts []rebalance.Target) []repositories.AllocationTarget {
	out := make([]repositories.AllocationTarget, 0, len(ts))
	for _, t := range ts {
		if math.IsNaN(t.Target) || math.IsInf(t.Target, 0) {
			t.Target = -1 // rejected by the validation
		}
		out = append(out, repositories.AllocationTarget{Dimension: t.Dimension, Key: t.Key, Target: decimal.NewFromFloat(t.Target)})
	}
	return out
}
