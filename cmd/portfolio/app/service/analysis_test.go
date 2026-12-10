package service

import (
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/insights"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/analysis"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
)

var urth = uuid.MustParse("00000000-0000-0000-0000-0000000000b1")

type notified struct {
	userID uuid.UUID
	kind   string
	data   any
}

func setupAnalysis(t *testing.T) (*Service, *insights.Memory, *[]notified) {
	repo, svc, _ := setup(t)
	for n := 1; n <= 10; n++ {
		repo.CloseRows = append(repo.CloseRows, repositories.Close{AssetID: urth, Date: day(n), Close: decimal.NewFromInt(int64(100 + n)), Currency: "EUR"})
	}
	store := insights.NewMemory()
	store.Indices = []portfolio.Asset{{ID: urth, Symbol: analysis.BenchmarkMSCIWorld, Name: "MSCI World", Type: models.AssetETF}}
	var sent []notified
	b := insights.New()
	b.Repository = repositories.R
	b.Store = func() insights.Repository { return store }
	b.Notify = func(userID uuid.UUID, kind string, data any) { sent = append(sent, notified{userID, kind, data}) }
	svc.Insights = b
	return svc, store, &sent
}

func TestGetAnalysisPositionsAndPortfolio(t *testing.T) {
	svc, _, _ := setupAnalysis(t)
	_, err := svc.GetAnalysisPositions(ctx(), &portfoliopb.GetAnalysisPositionsRequest{UserId: user.String(), Period: "2W"})
	assertCode(t, err, codes.InvalidArgument, analysis.ErrPeriodInvalid.Error())
	_, err = svc.GetAnalysisPositions(ctx(), &portfoliopb.GetAnalysisPositionsRequest{UserId: "x"})
	assertCode(t, err, codes.InvalidArgument, ErrUserInvalid.Error())

	res, err := svc.GetAnalysisPositions(ctx(), &portfoliopb.GetAnalysisPositionsRequest{UserId: user.String(), Period: "all"})
	require.NoError(t, err)
	assert.Equal(t, "ALL", res.GetPeriod())
	assert.Equal(t, "2024-01-10", res.GetDate())
	assert.Equal(t, "EUR", res.GetBaseCurrency())
	require.Len(t, res.GetItems(), 2)
	btc, cw8 := res.GetItems()[0], res.GetItems()[1]
	assert.Equal(t, "BTC", btc.GetSymbol())
	assert.InDelta(t, 25000, btc.GetMarketValue(), 1e-6)
	assert.InDelta(t, 0.25, btc.GetTwr(), 1e-6)
	assert.Nil(t, btc.GetBenchmark(), "no bitcoin index seeded in the test")
	assert.Equal(t, "CW8", cw8.GetSymbol())
	assert.InDelta(t, 600, cw8.GetMarketValue(), 1e-6)
	require.NotNil(t, cw8.GetBenchmark())
	assert.Equal(t, urth.String(), cw8.GetBenchmark().GetAssetId())
	assert.NotNil(t, cw8.ExcessReturn)
	assert.Nil(t, cw8.Score, "not enough observations")
	assert.NotEmpty(t, cw8.GetSparkline())

	p, err := svc.GetAnalysisPortfolio(ctx(), &portfoliopb.GetAnalysisPortfolioRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.InDelta(t, 25600, p.GetMarketValue(), 1e-6)
	assert.Len(t, p.GetCorrelations().GetAssetIds(), 2)
	assert.NotEmpty(t, p.GetBreakdowns().GetAccountType())
	assert.InDelta(t, 25000.0/25600, p.GetConcentration().GetTop1Weight(), 1e-4)
}

func TestAnalysisSettingsAndSignals(t *testing.T) {
	svc, store, sent := setupAnalysis(t)
	s, err := svc.GetAnalysisSettings(ctx(), &portfoliopb.GetAnalysisSettingsRequest{UserId: user.String()})
	require.NoError(t, err)
	assert.Equal(t, 0.15, s.GetOverweightThreshold())
	assert.True(t, s.GetNotifyCritical())

	bad := proto.Clone(s).(*portfoliopb.AnalysisSettings)
	bad.DrawdownThreshold = 2
	_, err = svc.UpdateAnalysisSettings(ctx(), &portfoliopb.UpdateAnalysisSettingsRequest{UserId: user.String(), Settings: bad})
	assertCode(t, err, codes.InvalidArgument, analysis.ErrSettingsInvalid.Error())

	s.OverweightThreshold = 0.5
	updated, err := svc.UpdateAnalysisSettings(ctx(), &portfoliopb.UpdateAnalysisSettingsRequest{UserId: user.String(), Settings: s})
	require.NoError(t, err)
	assert.Equal(t, 0.5, updated.GetOverweightThreshold())
	assert.Equal(t, 0.5, store.SettingsMap[user].OverweightThreshold)

	// BTC weighs 98 %: overweight critical, notified once
	all, err := svc.GetAnalysisSignals(ctx(), &portfoliopb.GetAnalysisSignalsRequest{UserId: user.String()})
	require.NoError(t, err)
	require.NotEmpty(t, all.GetItems())
	crit, err := svc.GetAnalysisSignals(ctx(), &portfoliopb.GetAnalysisSignalsRequest{UserId: user.String(), Severities: []string{"critical"}})
	require.NoError(t, err)
	require.Len(t, crit.GetItems(), 1)
	assert.Equal(t, analysis.RuleOverweight, crit.GetItems()[0].GetRule())
	assert.Contains(t, crit.GetItems()[0].GetParamsJson(), `"symbol":"BTC"`)
	require.Len(t, *sent, 1)
	assert.Equal(t, models.NotificationAnalysisCritical, (*sent)[0].kind)

	// the positions carry the rules of their signals
	pos, err := svc.GetAnalysisPositions(ctx(), &portfoliopb.GetAnalysisPositionsRequest{UserId: user.String(), Period: "ALL"})
	require.NoError(t, err)
	assert.Contains(t, pos.GetItems()[0].GetScoreReasons(), analysis.RuleOverweight)

	// evaluated again: nothing new
	svc.Insights.AfterRecompute(ctx(), user)
	assert.Len(t, *sent, 1)

	_, err = svc.GetAnalysisSignals(ctx(), &portfoliopb.GetAnalysisSignalsRequest{UserId: user.String(), Severities: []string{"bad"}})
	assertCode(t, err, codes.InvalidArgument, analysis.ErrSeverityInvalid.Error())
}

func TestAnalysisBenchmarks(t *testing.T) {
	svc, store, _ := setupAnalysis(t)
	res, err := svc.GetAnalysisBenchmarks(ctx(), &portfoliopb.GetAnalysisBenchmarksRequest{UserId: user.String()})
	require.NoError(t, err)
	require.Len(t, res.GetIndices(), 1)
	require.Len(t, res.GetOverrides(), 2)
	for _, o := range res.GetOverrides() {
		assert.True(t, o.GetIsDefault())
		if o.GetAssetId() == etf.String() {
			assert.Equal(t, urth.String(), o.GetBenchmarkAssetId())
		} else {
			assert.Nil(t, o.BenchmarkAssetId)
		}
	}

	id := urth.String()
	set, err := svc.SetAnalysisBenchmark(ctx(), &portfoliopb.SetAnalysisBenchmarkRequest{UserId: user.String(), AssetId: bitcoin.String(), BenchmarkAssetId: &id})
	require.NoError(t, err)
	assert.False(t, set.GetOverride().GetIsDefault())
	assert.Equal(t, urth, store.OverrideMap[user][bitcoin])

	other := uuid.NewString()
	_, err = svc.SetAnalysisBenchmark(ctx(), &portfoliopb.SetAnalysisBenchmarkRequest{UserId: user.String(), AssetId: bitcoin.String(), BenchmarkAssetId: &other})
	assertCode(t, err, codes.InvalidArgument, ErrBenchmarkInvalid.Error())
	_, err = svc.SetAnalysisBenchmark(ctx(), &portfoliopb.SetAnalysisBenchmarkRequest{UserId: user.String(), AssetId: "x"})
	assertCode(t, err, codes.InvalidArgument, models.ErrAssetInvalid.Error())

	set, err = svc.SetAnalysisBenchmark(ctx(), &portfoliopb.SetAnalysisBenchmarkRequest{UserId: user.String(), AssetId: bitcoin.String()})
	require.NoError(t, err)
	assert.True(t, set.GetOverride().GetIsDefault())
	assert.Empty(t, store.OverrideMap[user])
}
