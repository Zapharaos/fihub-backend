package service

import (
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis/rebalance"
	"github.com/Zapharaos/fihub-backend/internal/analysis/simulate"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
)

func TestSimulateSale(t *testing.T) {
	svc, _, _ := setupAnalysis(t)
	// CTO: 5 CW8 at 120 (PRU 100); wallet: 1 BTC at 25 000 (cost 20 000); total 25 600
	q := 5.0
	res, err := svc.SimulateSale(ctx(), &portfoliopb.SimulateSaleRequest{UserId: user.String(), AccountId: cto.String(),
		AssetId: etf.String(), Quantity: &q})
	require.NoError(t, err)
	assert.InDelta(t, 600, res.GetProceeds(), 1e-6)
	assert.InDelta(t, 1, res.GetFeesEstimate(), 1e-6)
	assert.InDelta(t, 500, res.GetCostBasis(), 1e-6)
	assert.InDelta(t, 99, res.GetRealizedPnl(), 1e-6)
	assert.Equal(t, simulate.RegimePFU, res.GetTax().GetRegime())
	assert.InDelta(t, 29.7, res.GetTax().GetTotal(), 1e-6)
	assert.Zero(t, res.GetNewWeight())

	res, err = svc.SimulateSale(ctx(), &portfoliopb.SimulateSaleRequest{UserId: user.String(), AccountId: wallet.String(), AssetId: bitcoin.String()})
	require.NoError(t, err)
	assert.Contains(t, res.GetTax().GetNotesKeys(), simulate.NoteCrypto)

	_, err = svc.SimulateSale(ctx(), &portfoliopb.SimulateSaleRequest{UserId: user.String(), AccountId: "x", AssetId: etf.String()})
	assertCode(t, err, codes.InvalidArgument, ErrAccountInvalid.Error())
	_, err = svc.SimulateSale(ctx(), &portfoliopb.SimulateSaleRequest{UserId: user.String(), AccountId: cto.String(), AssetId: "x"})
	assertCode(t, err, codes.InvalidArgument, ErrAssetInvalid.Error())
	_, err = svc.SimulateSale(ctx(), &portfoliopb.SimulateSaleRequest{UserId: user.String(), AccountId: uuid.NewString(), AssetId: etf.String()})
	assertCode(t, err, codes.InvalidArgument, ErrAccountInvalid.Error())
	_, err = svc.SimulateSale(ctx(), &portfoliopb.SimulateSaleRequest{UserId: user.String(), AccountId: cto.String(), AssetId: bitcoin.String()})
	assertCode(t, err, codes.NotFound, ErrNoPosition.Error())
	q = 50
	_, err = svc.SimulateSale(ctx(), &portfoliopb.SimulateSaleRequest{UserId: user.String(), AccountId: cto.String(), AssetId: etf.String(), Quantity: &q})
	assertCode(t, err, codes.InvalidArgument, simulate.ErrInvalidQuantity.Error())
}

func TestAllocationTargetsAndRebalance(t *testing.T) {
	svc, _, _ := setupAnalysis(t)
	_, err := svc.GetAllocationTargets(ctx(), &portfoliopb.GetAllocationTargetsRequest{UserId: user.String()})
	assertCode(t, err, codes.Unavailable, "targets-unavailable")
	_, err = svc.Rebalance(ctx(), &portfoliopb.RebalanceRequest{UserId: user.String()})
	assertCode(t, err, codes.Unavailable, "targets-unavailable")

	t.Cleanup(repositories.ReplaceTargetsGlobals(repositories.NewTargetsMemory()))
	_, err = svc.ReplaceAllocationTargets(ctx(), &portfoliopb.ReplaceAllocationTargetsRequest{UserId: user.String(),
		Items: []*portfoliopb.AllocationTarget{{Dimension: "asset_type", Key: "etf", Target: 0.7}, {Dimension: "asset_type", Key: "crypto", Target: 0.7}}})
	assertCode(t, err, codes.InvalidArgument, repositories.ErrTargetsInvalid.Error())
	_, err = svc.ReplaceAllocationTargets(ctx(), &portfoliopb.ReplaceAllocationTargetsRequest{UserId: "x"})
	assertCode(t, err, codes.InvalidArgument, ErrUserInvalid.Error())

	saved, err := svc.ReplaceAllocationTargets(ctx(), &portfoliopb.ReplaceAllocationTargetsRequest{UserId: user.String(),
		Items: []*portfoliopb.AllocationTarget{{Dimension: "asset_type", Key: "ETF", Target: 0.5}, {Dimension: "asset_type", Key: "crypto", Target: 0.5}}})
	require.NoError(t, err)
	require.Len(t, saved.GetItems(), 2)
	assert.Equal(t, "etf", saved.GetItems()[0].GetKey())

	got, err := svc.GetAllocationTargets(ctx(), &portfoliopb.GetAllocationTargetsRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Len(t, got.GetItems(), 2)

	// no cash, no sales: nothing to do
	res, err := svc.Rebalance(ctx(), &portfoliopb.RebalanceRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Empty(t, res.GetMoves())
	require.Len(t, res.GetBefore(), 2)
	assert.InDelta(t, 600.0/25600, res.GetBefore()[0].GetActual(), 1e-6)

	// extra cash goes to the ETF; sales trim the bitcoin (taxed PFU gain)
	res, err = svc.Rebalance(ctx(), &portfoliopb.RebalanceRequest{UserId: user.String(), ExtraCash: 1000, AllowSales: true})
	require.NoError(t, err)
	require.NotEmpty(t, res.GetMoves())
	assert.Equal(t, rebalance.ActionBuy, res.GetMoves()[0].GetAction())
	assert.Equal(t, rebalance.ReasonUseCash, res.GetMoves()[0].GetReasonKey())
	sold := false
	for _, m := range res.GetMoves() {
		if m.GetAction() == rebalance.ActionSell {
			sold = true
			assert.Equal(t, bitcoin.String(), m.GetAssetId())
			assert.Positive(t, m.GetTaxEstimate())
		}
	}
	assert.True(t, sold)
	assert.Positive(t, res.GetTotalTaxEstimate())
	assert.InDelta(t, 0.5, res.GetAfter()[0].GetActual(), 0.02)

	_, err = svc.Rebalance(ctx(), &portfoliopb.RebalanceRequest{UserId: user.String(), AccountIds: []string{"x"}})
	assert.Error(t, err)
}
