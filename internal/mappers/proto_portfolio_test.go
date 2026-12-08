package mappers

import (
	"encoding/json"
	"testing"

	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Empty responses are rendered with empty lists (never null) for the clients
func TestPortfolioMappersEmptyResponses(t *testing.T) {
	values := []any{
		PortfolioPositionsFromProto(&portfoliopb.GetPositionsResponse{}),
		PortfolioAssetPositionFromProto(&portfoliopb.GetAssetPositionResponse{}),
		PortfolioValueSeriesFromProto(&portfoliopb.GetValueSeriesResponse{}),
		PortfolioAllocationFromProto(&portfoliopb.GetAllocationResponse{}),
		PortfolioPerformanceFromProto(&portfoliopb.GetPerformanceResponse{}),
		PortfolioTopFlopFromProto(&portfoliopb.GetTopFlopResponse{}),
		PortfolioIncomeFromProto(&portfoliopb.GetIncomeResponse{}),
		PortfolioTaxReportFromProto(&portfoliopb.GetTaxReportResponse{}),
	}
	for _, v := range values {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), ":null}", string(raw))
		assert.NotContains(t, string(raw), "[null", string(raw))
	}
}

func TestPortfolioMappers(t *testing.T) {
	xirr, opened := "0.1", "2020-01-01"
	perf := PortfolioPerformanceFromProto(&portfoliopb.GetPerformanceResponse{Twr: "0.2", Xirr: &xirr,
		Benchmark: &portfoliopb.Benchmark{Symbol: "CW8"}, Points: []*portfoliopb.PerformancePoint{{Date: "2024-01-01", BenchmarkTwr: "0.1"}}})
	assert.Equal(t, "0.1", *perf.Xirr)
	assert.Equal(t, "CW8", perf.Benchmark.Symbol)
	assert.Equal(t, "0.1", perf.Points[0].BenchmarkTwr)

	tax := PortfolioTaxReportFromProto(&portfoliopb.GetTaxReportResponse{Year: 2024,
		Crypto:   &portfoliopb.CryptoTax{Disposals: []*portfoliopb.CryptoDisposal{{Fraction: "1", ValueAdjusted: true}}},
		Wrappers: []*portfoliopb.Wrapper{{OpenedAt: &opened, MilestoneYears: 5}}, Warnings: []string{"rate-missing"}})
	assert.Equal(t, "1", tax.Crypto.Disposals[0].Fraction)
	assert.True(t, tax.Crypto.Disposals[0].ValueAdjusted)
	assert.Equal(t, "2020-01-01", *tax.Wrappers[0].OpenedAt)
	assert.Equal(t, []string{"rate-missing"}, tax.Warnings)

	asset := PortfolioAssetPositionFromProto(&portfoliopb.GetAssetPositionResponse{Position: &portfoliopb.Position{Symbol: "X",
		Accounts: []*portfoliopb.PositionAccount{{AccountName: "A"}}}})
	assert.Equal(t, "A", asset.Position.Accounts[0].AccountName)
	assert.Equal(t, "EUR", PortfolioStatusFromProto(&portfoliopb.GetStatusResponse{BaseCurrency: "EUR"}).BaseCurrency)
}
