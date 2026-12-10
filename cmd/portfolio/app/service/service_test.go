package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var (
	user    = uuid.MustParse("00000000-0000-0000-0000-0000000000aa")
	cto     = uuid.MustParse("00000000-0000-0000-0000-00000000000a")
	wallet  = uuid.MustParse("00000000-0000-0000-0000-00000000000b")
	etf     = uuid.MustParse("00000000-0000-0000-0000-000000000001")
	bitcoin = uuid.MustParse("00000000-0000-0000-0000-000000000002")
)

func day(n int) time.Time { return time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n-1) }

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func tx(n int, account, asset uuid.UUID, typ models.TransactionType, qty, price string) portfolio.Tx {
	return portfolio.Tx{ID: uuid.New(), AccountID: account, AssetID: asset, Date: day(n).Add(12 * time.Hour), Type: typ,
		Quantity: dec(qty), Price: dec(price), Currency: "EUR", FeeCurrency: "EUR"}
}

// setup builds the scenario of the tests and computes the snapshots up to 2024-01-10:
//   - CTO (no cash tracking): buy 10 ETF for 1000 (01-01), dividend 5 (01-06), sell 5 for 600 (01-09);
//     ETF closes 100 (01-01), 110 (01-05), 120 (01-08)
//   - wallet: buy 1 BTC for 20000 (01-03); BTC closes 20000 (01-03), 25000 (01-07)
func setup(t *testing.T) (*repositories.Memory, *Service, *worker.Engine) {
	repo := repositories.NewMemory()
	repo.Data[user] = repositories.Inputs{
		Accounts: []portfolio.Account{{ID: cto, Name: "CTO", Type: models.AccountTypeCTO},
			{ID: wallet, Name: "Wallet", Type: models.AccountTypeWallet}},
		Assets: []portfolio.Asset{{ID: etf, Symbol: "CW8", Name: "MSCI World", Type: models.AssetETF, QuoteCurrency: "EUR", Country: "IE"},
			{ID: bitcoin, Symbol: "BTC", Name: "Bitcoin", Type: models.AssetCrypto, QuoteCurrency: "EUR"}},
		Txs: []portfolio.Tx{
			tx(1, cto, etf, models.BUY, "10", "1000"),
			tx(6, cto, etf, models.DIVIDEND, "0", "5"),
			tx(9, cto, etf, models.SELL, "5", "600"),
			tx(3, wallet, bitcoin, models.BUY, "1", "20000"),
		},
	}
	for _, c := range []struct {
		asset uuid.UUID
		day   int
		close string
	}{{etf, 1, "100"}, {etf, 5, "110"}, {etf, 8, "120"}, {bitcoin, 3, "20000"}, {bitcoin, 7, "25000"}} {
		repo.CloseRows = append(repo.CloseRows, repositories.Close{AssetID: c.asset, Date: day(c.day), Close: dec(c.close), Currency: "EUR"})
	}
	repo.Mark(user, cto, day(1))
	repo.Mark(user, wallet, day(3))
	t.Cleanup(repositories.ReplaceGlobals(repo))

	engine := worker.New(worker.Config{})
	engine.Now = func() time.Time { return day(10).Add(15 * time.Hour) }
	engine.FX = func() fx.Service { return nil }
	require.Equal(t, 1, engine.RunOnce(context.Background()))
	svc := &Service{Engine: engine, Now: engine.Now, FX: func() fx.Service { return nil }}
	return repo, svc, engine
}

func ctx() context.Context { return context.Background() }

func assertCode(t *testing.T, err error, code codes.Code, message string) {
	t.Helper()
	s, ok := status.FromError(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, code, s.Code())
	if message != "" {
		assert.Equal(t, message, s.Message())
	}
}

func TestWorker(t *testing.T) {
	repo, _, engine := setup(t)
	assert.Len(t, repo.Accounts[user], 18, "10 days for the CTO, 8 for the wallet")
	pending, _ := repo.Pending(ctx(), user)
	assert.False(t, pending)
	assert.Equal(t, 0, engine.RunOnce(ctx()), "nothing left to do")

	// idempotent: recomputing from a day replaces the snapshots from that day
	before := len(repo.Positions[user])
	repo.Mark(user, cto, day(5))
	assert.Equal(t, 1, engine.RunOnce(ctx()))
	assert.Len(t, repo.Positions[user], before)
	assert.Len(t, repo.Accounts[user], 18)

	// rolled forward to the current day
	engine.Now = func() time.Time { return day(12) }
	assert.Equal(t, 1, engine.RunOnce(ctx()))
	last, _ := repo.LastSnapshotDate(ctx(), user)
	assert.Equal(t, day(12), *last)

	// every transaction deleted: every snapshot is deleted
	in := repo.Data[user]
	in.Txs = nil
	repo.Data[user] = in
	repo.Mark(user, cto, day(1))
	assert.Equal(t, 1, engine.RunOnce(ctx()))
	assert.Empty(t, repo.Accounts[user])

	// a failure keeps the marks
	repo.Mark(user, cto, day(1))
	repo.Err = errors.New("boom")
	assert.Equal(t, 0, engine.RunOnce(ctx()))
	repo.Err = nil
	pending, _ = repo.Pending(ctx(), user)
	assert.True(t, pending)
}

func TestGetStatusAndRefresh(t *testing.T) {
	_, svc, _ := setup(t)
	status, err := svc.GetStatus(ctx(), &portfoliopb.GetStatusRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Equal(t, "2024-01-10", status.GetAsOf())
	assert.Equal(t, "EUR", status.GetBaseCurrency())
	assert.False(t, status.GetPending())

	refresh, err := svc.Refresh(ctx(), &portfoliopb.RefreshRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.True(t, refresh.GetQueued())
	status, _ = svc.GetStatus(ctx(), &portfoliopb.GetStatusRequest{UserId: user.String()})
	assert.True(t, status.GetPending())

	_, err = svc.GetStatus(ctx(), &portfoliopb.GetStatusRequest{UserId: "x"})
	assertCode(t, err, codes.InvalidArgument, "user-id-invalid")
	_, err = svc.Refresh(ctx(), &portfoliopb.RefreshRequest{UserId: ""})
	assertCode(t, err, codes.InvalidArgument, "user-id-invalid")
}

func TestGetPositions(t *testing.T) {
	_, svc, _ := setup(t)
	r, err := svc.GetPositions(ctx(), &portfoliopb.GetPositionsRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Equal(t, "2024-01-10", r.GetDate())
	require.Len(t, r.GetPositions(), 2)
	btc, cw8 := r.GetPositions()[0], r.GetPositions()[1]
	assert.Equal(t, "BTC", btc.GetSymbol(), "sorted by value")
	assert.Equal(t, "25000", btc.GetMarketValue())
	assert.Equal(t, "5000", btc.GetUnrealizedPnl())
	assert.Equal(t, "25", btc.GetUnrealizedPnlPercent())
	assert.Equal(t, "97.66", btc.GetWeight())
	assert.Equal(t, "5", cw8.GetQuantity())
	assert.Equal(t, "100", cw8.GetAverageCost())
	assert.Equal(t, "EUR", cw8.GetCurrency())
	assert.Equal(t, "600", cw8.GetMarketValue())
	assert.Equal(t, "100", cw8.GetRealizedPnl())
	assert.Equal(t, "5", cw8.GetIncome())
	require.Len(t, cw8.GetAccounts(), 1)
	assert.Equal(t, "CTO", cw8.GetAccounts()[0].GetAccountName())
	totals := r.GetTotals()
	assert.Equal(t, "25600", totals.GetMarketValue())
	assert.Equal(t, "20500", totals.GetCostBasis())
	assert.Equal(t, "5100", totals.GetUnrealizedPnl())
	assert.Equal(t, "100", totals.GetRealizedPnl())
	assert.Equal(t, "5", totals.GetIncome())

	// at a past day, filtered on an account
	r, err = svc.GetPositions(ctx(), &portfoliopb.GetPositionsRequest{UserId: user.String(), Date: "2024-01-02",
		AccountIds: []string{cto.String()}})
	require.NoError(t, err)
	require.Len(t, r.GetPositions(), 1)
	assert.Equal(t, "10", r.GetPositions()[0].GetQuantity())
	// before the first snapshot
	r, err = svc.GetPositions(ctx(), &portfoliopb.GetPositionsRequest{UserId: user.String(), Date: "2023-01-02"})
	require.NoError(t, err)
	assert.Empty(t, r.GetPositions())

	_, err = svc.GetPositions(ctx(), &portfoliopb.GetPositionsRequest{UserId: user.String(), Date: "2024-13-45"})
	assertCode(t, err, codes.InvalidArgument, "date-invalid")
	_, err = svc.GetPositions(ctx(), &portfoliopb.GetPositionsRequest{UserId: user.String(), AccountIds: []string{"x"}})
	assertCode(t, err, codes.InvalidArgument, "account-invalid")
}

func TestGetAssetPosition(t *testing.T) {
	_, svc, _ := setup(t)
	r, err := svc.GetAssetPosition(ctx(), &portfoliopb.GetAssetPositionRequest{UserId: user.String(), AssetId: etf.String()})
	require.NoError(t, err)
	assert.Equal(t, "5", r.GetPosition().GetQuantity())
	require.Len(t, r.GetHistory(), 3, "buy, sell (quantity change), last day")
	assert.Equal(t, "2024-01-01", r.GetHistory()[0].GetDate())
	assert.Equal(t, "100", r.GetHistory()[0].GetAverageCost())
	assert.Equal(t, "2024-01-09", r.GetHistory()[1].GetDate())
	assert.Equal(t, "100", r.GetHistory()[1].GetAverageCostBase(), "a sale keeps the PRU")
	assert.Equal(t, "2024-01-10", r.GetHistory()[2].GetDate())

	_, err = svc.GetAssetPosition(ctx(), &portfoliopb.GetAssetPositionRequest{UserId: user.String(), AssetId: uuid.NewString()})
	assertCode(t, err, codes.NotFound, "asset-not-found")
	_, err = svc.GetAssetPosition(ctx(), &portfoliopb.GetAssetPositionRequest{UserId: user.String(), AssetId: "x"})
	assertCode(t, err, codes.InvalidArgument, "asset-invalid")
}

func TestGetValueSeries(t *testing.T) {
	_, svc, _ := setup(t)
	r, err := svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String()})
	require.NoError(t, err)
	require.Len(t, r.GetSeries(), 1)
	points := r.GetSeries()[0].GetPoints()
	require.Len(t, points, 10)
	last := points[9]
	assert.Equal(t, "25600", last.GetValue())
	assert.Equal(t, "20395", last.GetNetInvested(), "1000 + 20000 − 5 − 600")
	assert.Equal(t, "20500", last.GetCostBasis())

	// from a later day: the net invested carries the history
	r, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), From: "2024-01-04", To: "2024-01-04"})
	require.NoError(t, err)
	require.Len(t, r.GetSeries()[0].GetPoints(), 1)
	assert.Equal(t, "21000", r.GetSeries()[0].GetPoints()[0].GetNetInvested())

	r, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), GroupBy: "asset_class", Granularity: "week"})
	require.NoError(t, err)
	require.Len(t, r.GetSeries(), 2)
	assert.Equal(t, "etf", r.GetSeries()[0].GetKey())
	require.Len(t, r.GetSeries()[0].GetPoints(), 2, "week of 01-01 (ends 01-07) and week of 01-08")
	assert.Equal(t, "2024-01-07", r.GetSeries()[0].GetPoints()[0].GetDate())
	assert.Equal(t, "1100", r.GetSeries()[0].GetPoints()[0].GetValue())

	r, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), GroupBy: "account", Granularity: "month"})
	require.NoError(t, err)
	require.Len(t, r.GetSeries(), 2)
	assert.Equal(t, "CTO", r.GetSeries()[0].GetLabel())

	r, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), GroupBy: "currency", Granularity: "month"})
	require.NoError(t, err)
	require.Len(t, r.GetSeries(), 1)
	assert.Equal(t, "25600", r.GetSeries()[0].GetPoints()[0].GetValue())

	_, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), GroupBy: "asset"})
	assertCode(t, err, codes.InvalidArgument, "group-by-invalid")
	_, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), Granularity: "year"})
	assertCode(t, err, codes.InvalidArgument, "granularity-invalid")
	_, err = svc.GetValueSeries(ctx(), &portfoliopb.GetValueSeriesRequest{UserId: user.String(), From: "2024-02-01", To: "2024-01-01"})
	assertCode(t, err, codes.InvalidArgument, "date-invalid")
}

func TestGetAllocation(t *testing.T) {
	_, svc, _ := setup(t)
	r, err := svc.GetAllocation(ctx(), &portfoliopb.GetAllocationRequest{UserId: user.String(), GroupBy: "asset_class"})
	require.NoError(t, err)
	assert.Equal(t, "25600", r.GetTotal())
	require.Len(t, r.GetItems(), 2)
	assert.Equal(t, "crypto", r.GetItems()[0].GetKey())
	assert.Equal(t, "97.66", r.GetItems()[0].GetWeight())
	assert.Equal(t, "2.34", r.GetItems()[1].GetWeight())

	r, err = svc.GetAllocation(ctx(), &portfoliopb.GetAllocationRequest{UserId: user.String(), Date: "2024-01-02"})
	require.NoError(t, err)
	require.Len(t, r.GetItems(), 1)
	assert.Equal(t, "CW8 · MSCI World", r.GetItems()[0].GetLabel(), "the symbol and the name")
	assert.Equal(t, "100", r.GetItems()[0].GetWeight())

	r, err = svc.GetAllocation(ctx(), &portfoliopb.GetAllocationRequest{UserId: user.String(), GroupBy: "account"})
	require.NoError(t, err)
	assert.Len(t, r.GetItems(), 2)

	r, err = svc.GetAllocation(ctx(), &portfoliopb.GetAllocationRequest{UserId: user.String(), GroupBy: "country"})
	require.NoError(t, err)
	require.Len(t, r.GetItems(), 2)
	assert.Equal(t, "none", r.GetItems()[0].GetKey())
	assert.Equal(t, "IE", r.GetItems()[1].GetKey())
	assert.Equal(t, "2.34", r.GetItems()[1].GetWeight())

	r, err = svc.GetAllocation(ctx(), &portfoliopb.GetAllocationRequest{UserId: user.String(), GroupBy: "broker"})
	require.NoError(t, err)
	assert.Len(t, r.GetItems(), 1)
	assert.Equal(t, "25600", r.GetTotal())

	_, err = svc.GetAllocation(ctx(), &portfoliopb.GetAllocationRequest{UserId: user.String(), GroupBy: "total"})
	assertCode(t, err, codes.InvalidArgument, "group-by-invalid")
}

func TestGetPerformance(t *testing.T) {
	_, svc, _ := setup(t)
	r, err := svc.GetPerformance(ctx(), &portfoliopb.GetPerformanceRequest{UserId: user.String(), BenchmarkAssetId: etf.String()})
	require.NoError(t, err)
	assert.Equal(t, "ALL", r.GetPeriod())
	assert.Equal(t, "2024-01-01", r.GetFrom())
	assert.Equal(t, "0", r.GetStartValue())
	assert.Equal(t, "25600", r.GetEndValue())
	assert.Equal(t, "20395", r.GetNetFlows())
	assert.Equal(t, "5205", r.GetGain(), "unrealized 5100 + realized 100 + dividend 5")
	assert.Equal(t, "5", r.GetIncome())
	// r_t = (V_t − F_t) / V_{t−1} − 1, only 01-05 to 01-08 move: 21100/21000 × 21105/21100 × 26100/21100 × 26200/26100
	expected := 21105.0 / 21000 * 26200 / 21100
	twr, _ := decimal.RequireFromString(r.GetTwr()).Float64()
	assert.InDelta(t, expected-1, twr, 1e-6)
	require.NotNil(t, r.Xirr)
	require.Len(t, r.GetPoints(), 11)
	assert.Equal(t, "20395", r.GetPoints()[10].GetNetInvested())
	require.NotNil(t, r.GetBenchmark())
	assert.Equal(t, "CW8", r.GetBenchmark().GetSymbol())
	assert.NotEmpty(t, r.GetPoints()[10].GetBenchmarkValue())

	// custom period: base value of 01-04 (21000)
	r, err = svc.GetPerformance(ctx(), &portfoliopb.GetPerformanceRequest{UserId: user.String(), Period: "CUSTOM",
		From: "2024-01-05", To: "2024-01-06", Granularity: "week"})
	require.NoError(t, err)
	assert.Equal(t, "21000", r.GetStartValue())
	assert.Equal(t, "21100", r.GetEndValue())
	assert.Equal(t, "-5", r.GetNetFlows())
	require.Len(t, r.GetPoints(), 1, "the base day and the two days are in the same week")
	assert.Equal(t, "2024-01-06", r.GetPoints()[0].GetDate())

	_, err = svc.GetPerformance(ctx(), &portfoliopb.GetPerformanceRequest{UserId: user.String(), Period: "2W"})
	assertCode(t, err, codes.InvalidArgument, "period-invalid")
	_, err = svc.GetPerformance(ctx(), &portfoliopb.GetPerformanceRequest{UserId: user.String(), BenchmarkAssetId: "x"})
	assertCode(t, err, codes.InvalidArgument, "benchmark-invalid")
	_, err = svc.GetPerformance(ctx(), &portfoliopb.GetPerformanceRequest{UserId: user.String(), BenchmarkAssetId: uuid.NewString()})
	assertCode(t, err, codes.NotFound, "asset-not-found")

	// no snapshot yet
	r, err = svc.GetPerformance(ctx(), &portfoliopb.GetPerformanceRequest{UserId: uuid.NewString()})
	require.NoError(t, err)
	assert.Empty(t, r.GetPoints())
}

func TestGetTopFlop(t *testing.T) {
	_, svc, _ := setup(t)
	r, err := svc.GetTopFlop(ctx(), &portfoliopb.GetTopFlopRequest{UserId: user.String()})
	require.NoError(t, err)
	require.Len(t, r.GetTop(), 2)
	assert.Equal(t, "BTC", r.GetTop()[0].GetSymbol())
	assert.Equal(t, "5000", r.GetTop()[0].GetGain())
	assert.Equal(t, "CW8", r.GetTop()[1].GetSymbol())
	assert.Equal(t, "205", r.GetTop()[1].GetGain())
	assert.Equal(t, "100", r.GetTop()[1].GetRealizedPnl())
	assert.Empty(t, r.GetFlop())

	r, err = svc.GetTopFlop(ctx(), &portfoliopb.GetTopFlopRequest{UserId: user.String(), Period: "CUSTOM", From: "2024-01-08", Limit: 1})
	require.NoError(t, err)
	// ETF: unrealized 100 (5 × 120 − 500) − 100 (10 × 110 − 1000) = 0, realized +100 → gain 100; BTC unchanged
	require.Len(t, r.GetTop(), 1)
	assert.Equal(t, "CW8", r.GetTop()[0].GetSymbol())
	assert.Equal(t, "100", r.GetTop()[0].GetGain())
}

func TestGetIncome(t *testing.T) {
	_, svc, _ := setup(t)
	r, err := svc.GetIncome(ctx(), &portfoliopb.GetIncomeRequest{UserId: user.String(), From: "2023-12-01", To: "2024-01-31"})
	require.NoError(t, err)
	require.Len(t, r.GetMonths(), 2)
	assert.Equal(t, "2023-12", r.GetMonths()[0].GetMonth())
	assert.Equal(t, "0", r.GetMonths()[0].GetTotal())
	assert.Equal(t, "5", r.GetMonths()[1].GetDividends())
	assert.Equal(t, "5", r.GetTotals().GetTotal())

	r, err = svc.GetIncome(ctx(), &portfoliopb.GetIncomeRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Len(t, r.GetMonths(), 12, "the last 12 months by default")

	_, err = svc.GetIncome(ctx(), &portfoliopb.GetIncomeRequest{UserId: user.String(), From: "2024-02-01", To: "2024-01-01"})
	assertCode(t, err, codes.InvalidArgument, "date-invalid")
}

func TestGetTaxReport(t *testing.T) {
	repo, svc, _ := setup(t)
	// a PEA with a deposit and a crypto sale against EUR
	pea := uuid.New()
	opened := time.Date(2019, 5, 2, 0, 0, 0, 0, time.UTC)
	in := repo.Data[user]
	in.Accounts = append(in.Accounts, portfolio.Account{ID: pea, Name: "PEA", Type: models.AccountTypePEA, TrackCash: true, OpenedAt: &opened})
	in.Txs = append(in.Txs, tx(2, pea, etf, models.DEPOSIT, "0", "2000"), tx(8, wallet, bitcoin, models.SELL, "0.5", "12500"))
	repo.Data[user] = in

	r, err := svc.GetTaxReport(ctx(), &portfoliopb.GetTaxReportRequest{UserId: user.String(), Year: 2024})
	require.NoError(t, err)
	assert.Equal(t, "EUR", r.GetCurrency())
	// securities: ETF sale in the CTO, gain 100, dividend 5
	require.Len(t, r.GetSecurities().GetDisposals(), 1)
	assert.Equal(t, "100", r.GetSecurities().GetDisposals()[0].GetGain())
	assert.Equal(t, "CTO", r.GetSecurities().GetDisposals()[0].GetAccountName())
	assert.Equal(t, "5", r.GetSecurities().GetDividends())
	// crypto: V = 25000 (01-08), C = 12500, A = 20000 → fraction 10000, gain 2500
	require.Len(t, r.GetCrypto().GetDisposals(), 1)
	assert.Equal(t, "25000", r.GetCrypto().GetDisposals()[0].GetPortfolioValue())
	assert.Equal(t, "2500", r.GetCrypto().GetDisposals()[0].GetGain())
	assert.False(t, r.GetCrypto().GetExempt())
	// wrappers
	require.Len(t, r.GetWrappers(), 1)
	assert.Equal(t, "2000", r.GetWrappers()[0].GetDeposits())
	assert.Equal(t, "148000", r.GetWrappers()[0].GetRemaining())
	assert.Equal(t, "2024-05-02", r.GetWrappers()[0].GetMilestoneDate())
	assert.False(t, r.GetWrappers()[0].GetMilestoneReached(), "not reached on 2024-01-10")

	_, err = svc.GetTaxReport(ctx(), &portfoliopb.GetTaxReportRequest{UserId: user.String(), Year: 2030})
	assertCode(t, err, codes.InvalidArgument, "tax-year-invalid")
	r, err = svc.GetTaxReport(ctx(), &portfoliopb.GetTaxReportRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Equal(t, int32(2023), r.GetYear(), "default: the previous year")
	assert.Empty(t, r.GetCrypto().GetDisposals())
}

func TestRepositoryErrors(t *testing.T) {
	repo, svc, _ := setup(t)
	repo.Err = errors.New("boom")
	_, err := svc.GetPositions(ctx(), &portfoliopb.GetPositionsRequest{UserId: user.String()})
	assertCode(t, err, codes.Internal, "")
	_, err = svc.GetTaxReport(ctx(), &portfoliopb.GetTaxReportRequest{UserId: user.String(), Year: 2024})
	assertCode(t, err, codes.Internal, "")
	_, err = svc.Refresh(ctx(), &portfoliopb.RefreshRequest{UserId: user.String()})
	assertCode(t, err, codes.Internal, "")
}
