package mappers

import (
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/models"
)

// PortfolioStatusFromProto converts a portfoliopb.GetStatusResponse
func PortfolioStatusFromProto(r *portfoliopb.GetStatusResponse) models.PortfolioStatus {
	return models.PortfolioStatus{BaseCurrency: r.GetBaseCurrency(), AsOf: r.GetAsOf(), ComputedAt: r.GetComputedAt(), Pending: r.GetPending()}
}

// PortfolioPositionFromProto converts a portfoliopb.Position
func PortfolioPositionFromProto(p *portfoliopb.Position) models.PortfolioPosition {
	accounts := make([]models.PortfolioPositionAccount, 0, len(p.GetAccounts()))
	for _, a := range p.GetAccounts() {
		accounts = append(accounts, models.PortfolioPositionAccount{AccountID: a.GetAccountId(), AccountName: a.GetAccountName(),
			Quantity: a.GetQuantity(), AverageCost: a.GetAverageCost(), CostBasis: a.GetCostBasis(), MarketValue: a.GetMarketValue()})
	}
	return models.PortfolioPosition{
		AssetID: p.GetAssetId(), Symbol: p.GetSymbol(), Name: p.GetName(), AssetType: p.GetAssetType(),
		Quantity: p.GetQuantity(), Currency: p.GetCurrency(), AverageCost: p.GetAverageCost(),
		CostBasisNative: p.GetCostBasisNative(), AverageCostBase: p.GetAverageCostBase(), CostBasis: p.GetCostBasis(),
		Price: p.GetPrice(), PriceCurrency: p.GetPriceCurrency(), Priced: p.GetPriced(), MarketValue: p.GetMarketValue(),
		UnrealizedPnl: p.GetUnrealizedPnl(), UnrealizedPnlPercent: p.GetUnrealizedPnlPercent(),
		RealizedPnl: p.GetRealizedPnl(), Income: p.GetIncome(), Fees: p.GetFees(), Weight: p.GetWeight(),
		Accounts: accounts,
	}
}

// PortfolioPositionsFromProto converts a portfoliopb.GetPositionsResponse
func PortfolioPositionsFromProto(r *portfoliopb.GetPositionsResponse) models.PortfolioPositions {
	positions := make([]models.PortfolioPosition, 0, len(r.GetPositions()))
	for _, p := range r.GetPositions() {
		positions = append(positions, PortfolioPositionFromProto(p))
	}
	t := r.GetTotals()
	return models.PortfolioPositions{Date: r.GetDate(), BaseCurrency: r.GetBaseCurrency(), Positions: positions,
		Totals: models.PortfolioPositionTotals{MarketValue: t.GetMarketValue(), Cash: t.GetCash(), CostBasis: t.GetCostBasis(),
			UnrealizedPnl: t.GetUnrealizedPnl(), RealizedPnl: t.GetRealizedPnl(), Income: t.GetIncome(), Fees: t.GetFees()}}
}

// PortfolioAssetPositionFromProto converts a portfoliopb.GetAssetPositionResponse
func PortfolioAssetPositionFromProto(r *portfoliopb.GetAssetPositionResponse) models.PortfolioAssetPosition {
	out := models.PortfolioAssetPosition{BaseCurrency: r.GetBaseCurrency(), History: make([]models.PortfolioCostPoint, 0, len(r.GetHistory()))}
	if r.GetPosition() != nil {
		p := PortfolioPositionFromProto(r.GetPosition())
		out.Position = &p
	}
	for _, h := range r.GetHistory() {
		out.History = append(out.History, models.PortfolioCostPoint{Date: h.GetDate(), Quantity: h.GetQuantity(),
			AverageCost: h.GetAverageCost(), AverageCostBase: h.GetAverageCostBase(), CostBasis: h.GetCostBasis(),
			Price: h.GetPrice(), MarketValue: h.GetMarketValue()})
	}
	return out
}

// PortfolioValueSeriesFromProto converts a portfoliopb.GetValueSeriesResponse
func PortfolioValueSeriesFromProto(r *portfoliopb.GetValueSeriesResponse) models.PortfolioValueSeries {
	out := models.PortfolioValueSeries{BaseCurrency: r.GetBaseCurrency(), GroupBy: r.GetGroupBy(), Granularity: r.GetGranularity(),
		From: r.GetFrom(), To: r.GetTo(), Series: make([]models.PortfolioSeries, 0, len(r.GetSeries()))}
	for _, s := range r.GetSeries() {
		series := models.PortfolioSeries{Key: s.GetKey(), Label: s.GetLabel(), Points: make([]models.PortfolioSeriesPoint, 0, len(s.GetPoints()))}
		for _, p := range s.GetPoints() {
			series.Points = append(series.Points, models.PortfolioSeriesPoint{Date: p.GetDate(), Value: p.GetValue(),
				CostBasis: p.GetCostBasis(), NetInvested: p.GetNetInvested()})
		}
		out.Series = append(out.Series, series)
	}
	return out
}

// PortfolioAllocationFromProto converts a portfoliopb.GetAllocationResponse
func PortfolioAllocationFromProto(r *portfoliopb.GetAllocationResponse) models.PortfolioAllocation {
	out := models.PortfolioAllocation{Date: r.GetDate(), BaseCurrency: r.GetBaseCurrency(), GroupBy: r.GetGroupBy(),
		Total: r.GetTotal(), Items: make([]models.PortfolioAllocationItem, 0, len(r.GetItems()))}
	for _, i := range r.GetItems() {
		out.Items = append(out.Items, models.PortfolioAllocationItem{Key: i.GetKey(), Label: i.GetLabel(), Value: i.GetValue(), Weight: i.GetWeight()})
	}
	return out
}

// PortfolioPerformanceFromProto converts a portfoliopb.GetPerformanceResponse
func PortfolioPerformanceFromProto(r *portfoliopb.GetPerformanceResponse) models.PortfolioPerformance {
	out := models.PortfolioPerformance{Period: r.GetPeriod(), From: r.GetFrom(), To: r.GetTo(), BaseCurrency: r.GetBaseCurrency(),
		StartValue: r.GetStartValue(), EndValue: r.GetEndValue(), NetFlows: r.GetNetFlows(), Gain: r.GetGain(),
		Income: r.GetIncome(), Fees: r.GetFees(), Twr: r.GetTwr(), Xirr: r.Xirr,
		Points: make([]models.PortfolioPerformancePoint, 0, len(r.GetPoints()))}
	if b := r.GetBenchmark(); b != nil {
		out.Benchmark = &models.PortfolioBenchmark{AssetID: b.GetAssetId(), Symbol: b.GetSymbol(), Name: b.GetName(),
			EndValue: b.GetEndValue(), Twr: b.GetTwr(), Xirr: b.Xirr, Gain: b.GetGain()}
	}
	for _, p := range r.GetPoints() {
		out.Points = append(out.Points, models.PortfolioPerformancePoint{Date: p.GetDate(), Value: p.GetValue(),
			NetInvested: p.GetNetInvested(), Twr: p.GetTwr(), BenchmarkValue: p.GetBenchmarkValue(), BenchmarkTwr: p.GetBenchmarkTwr()})
	}
	return out
}

func portfolioContributionsFromProto(list []*portfoliopb.Contribution) []models.PortfolioContribution {
	out := make([]models.PortfolioContribution, 0, len(list))
	for _, c := range list {
		out = append(out, models.PortfolioContribution{AssetID: c.GetAssetId(), Symbol: c.GetSymbol(), Name: c.GetName(),
			AssetType: c.GetAssetType(), Gain: c.GetGain(), UnrealizedChange: c.GetUnrealizedChange(),
			RealizedPnl: c.GetRealizedPnl(), Income: c.GetIncome(), MarketValue: c.GetMarketValue(), GainPercent: c.GetGainPercent()})
	}
	return out
}

// PortfolioTopFlopFromProto converts a portfoliopb.GetTopFlopResponse
func PortfolioTopFlopFromProto(r *portfoliopb.GetTopFlopResponse) models.PortfolioTopFlop {
	return models.PortfolioTopFlop{Period: r.GetPeriod(), From: r.GetFrom(), To: r.GetTo(), BaseCurrency: r.GetBaseCurrency(),
		Top: portfolioContributionsFromProto(r.GetTop()), Flop: portfolioContributionsFromProto(r.GetFlop())}
}

func portfolioIncomeMonthFromProto(m *portfoliopb.IncomeMonth) models.PortfolioIncomeMonth {
	return models.PortfolioIncomeMonth{Month: m.GetMonth(), Dividends: m.GetDividends(), Interest: m.GetInterest(),
		Staking: m.GetStaking(), Total: m.GetTotal()}
}

// PortfolioIncomeFromProto converts a portfoliopb.GetIncomeResponse
func PortfolioIncomeFromProto(r *portfoliopb.GetIncomeResponse) models.PortfolioIncome {
	out := models.PortfolioIncome{From: r.GetFrom(), To: r.GetTo(), BaseCurrency: r.GetBaseCurrency(),
		Months: make([]models.PortfolioIncomeMonth, 0, len(r.GetMonths())), Totals: portfolioIncomeMonthFromProto(r.GetTotals())}
	for _, m := range r.GetMonths() {
		out.Months = append(out.Months, portfolioIncomeMonthFromProto(m))
	}
	return out
}

// PortfolioTaxReportFromProto converts a portfoliopb.GetTaxReportResponse
func PortfolioTaxReportFromProto(r *portfoliopb.GetTaxReportResponse) models.PortfolioTaxReport {
	c, s := r.GetCrypto(), r.GetSecurities()
	out := models.PortfolioTaxReport{Year: r.GetYear(), Currency: r.GetCurrency(), Warnings: append([]string{}, r.GetWarnings()...),
		Crypto: models.PortfolioCryptoTax{TotalProceeds: c.GetTotalProceeds(), TotalFees: c.GetTotalFees(), TotalGain: c.GetTotalGain(),
			CryptoExchanges: c.GetCryptoExchanges(), Exempt: c.GetExempt(), Threshold: c.GetThreshold(),
			Disposals: make([]models.PortfolioCryptoDisposal, 0, len(c.GetDisposals()))},
		Securities: models.PortfolioSecuritiesTax{Proceeds: s.GetProceeds(), Gains: s.GetGains(), Losses: s.GetLosses(), Net: s.GetNet(),
			Dividends: s.GetDividends(), Interest: s.GetInterest(), Disposals: make([]models.PortfolioSecuritiesDisposal, 0, len(s.GetDisposals()))},
		Wrappers: make([]models.PortfolioWrapper, 0, len(r.GetWrappers())),
	}
	for _, d := range c.GetDisposals() {
		out.Crypto.Disposals = append(out.Crypto.Disposals, models.PortfolioCryptoDisposal{Date: d.GetDate(), AccountID: d.GetAccountId(),
			AccountName: d.GetAccountName(), AssetID: d.GetAssetId(), Symbol: d.GetSymbol(), Quantity: d.GetQuantity(),
			Proceeds: d.GetProceeds(), Fees: d.GetFees(), PortfolioValue: d.GetPortfolioValue(), ValueAdjusted: d.GetValueAdjusted(),
			AcquisitionTotal: d.GetAcquisitionTotal(), ImputedBefore: d.GetImputedBefore(), NetAcquisition: d.GetNetAcquisition(),
			Fraction: d.GetFraction(), Gain: d.GetGain()})
	}
	for _, d := range s.GetDisposals() {
		out.Securities.Disposals = append(out.Securities.Disposals, models.PortfolioSecuritiesDisposal{Date: d.GetDate(),
			AccountID: d.GetAccountId(), AccountName: d.GetAccountName(), AssetID: d.GetAssetId(), Symbol: d.GetSymbol(),
			Name: d.GetName(), Quantity: d.GetQuantity(), Proceeds: d.GetProceeds(), Fees: d.GetFees(),
			AverageCost: d.GetAverageCost(), CostBasis: d.GetCostBasis(), Gain: d.GetGain()})
	}
	for _, w := range r.GetWrappers() {
		out.Wrappers = append(out.Wrappers, models.PortfolioWrapper{AccountID: w.GetAccountId(), Name: w.GetName(), Type: w.GetType(),
			OpenedAt: w.OpenedAt, MilestoneYears: w.GetMilestoneYears(), MilestoneDate: w.MilestoneDate,
			MilestoneReached: w.GetMilestoneReached(), Deposits: w.GetDeposits(), Withdrawals: w.GetWithdrawals(),
			Ceiling: w.Ceiling, Remaining: w.Remaining})
	}
	return out
}

// PortfolioSummaryFromProto converts a portfoliopb.AccountSummary
func PortfolioSummaryFromProto(p *portfoliopb.AccountSummary) models.PortfolioSummary {
	accountIDs := p.GetAccountIds()
	if accountIDs == nil {
		accountIDs = []string{}
	}
	return models.PortfolioSummary{ID: p.GetId(), Name: p.GetName(), AccountType: p.GetAccountType(),
		BrokerID: p.GetBrokerId(), BrokerName: p.GetBrokerName(), AccountIDs: accountIDs, MarketValue: p.GetMarketValue(),
		Cash: p.GetCash(), CostBasis: p.GetCostBasis(), UnrealizedPnl: p.GetUnrealizedPnl(), RealizedPnl: p.GetRealizedPnl(),
		Income: p.GetIncome(), Fees: p.GetFees(), NetInvested: p.GetNetInvested(), Twr: p.GetTwr(), Xirr: p.Xirr,
		PositionCount: int(p.GetPositionCount()), FirstDate: p.GetFirstDate(), LastDate: p.GetLastDate()}
}

// PortfolioSummariesFromProto converts a portfoliopb.GetAccountSummariesResponse
func PortfolioSummariesFromProto(r *portfoliopb.GetAccountSummariesResponse) models.PortfolioSummaries {
	items := make([]models.PortfolioSummary, 0, len(r.GetSummaries()))
	for _, s := range r.GetSummaries() {
		items = append(items, PortfolioSummaryFromProto(s))
	}
	return models.PortfolioSummaries{BaseCurrency: r.GetBaseCurrency(), GroupBy: r.GetGroupBy(), Items: items}
}
