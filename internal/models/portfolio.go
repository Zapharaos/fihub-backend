package models

// Portfolio responses (api). Amounts are decimal strings in the base (analysis) currency of the user unless
// stated otherwise, days are YYYY-MM-DD, returns (twr, xirr) are fractions (0.1 = 10 %) and weights and
// percentages are in %.

// PortfolioStatus is the state of the snapshots of a user
type PortfolioStatus struct {
	BaseCurrency string `json:"base_currency" example:"EUR"`
	// AsOf is the last day of the snapshots (empty when none yet)
	AsOf string `json:"as_of" example:"2026-12-08"`
	// ComputedAt is when the snapshots were last computed (RFC 3339, empty when none yet)
	ComputedAt string `json:"computed_at,omitempty" example:"2026-12-08T22:05:00Z"`
	// Pending is true while a recomputation is queued
	Pending bool `json:"pending"`
}

// PortfolioRefresh is the response of a recomputation request
type PortfolioRefresh struct {
	Queued bool `json:"queued"`
}

// PortfolioPositionAccount is the part of a position held in an account
type PortfolioPositionAccount struct {
	AccountID   string `json:"account_id"`
	AccountName string `json:"account_name"`
	Quantity    string `json:"quantity" example:"1.5"`
	// AverageCost is the PRU in the cost currency of the position
	AverageCost string `json:"average_cost" example:"101.5"`
	CostBasis   string `json:"cost_basis" example:"152.25"`
	MarketValue string `json:"market_value" example:"180"`
}

// PortfolioPosition is a position (all accounts of the filter)
type PortfolioPosition struct {
	AssetID   string `json:"asset_id"`
	Symbol    string `json:"symbol" example:"CW8"`
	Name      string `json:"name"`
	AssetType string `json:"asset_type" example:"etf"`
	Quantity  string `json:"quantity" example:"1.5"`
	// Currency is the cost currency (quote currency of the asset); empty when the accounts use different ones
	Currency        string `json:"currency" example:"EUR"`
	AverageCost     string `json:"average_cost" example:"101.5"`
	CostBasisNative string `json:"cost_basis_native" example:"152.25"`
	AverageCostBase string `json:"average_cost_base" example:"101.5"`
	CostBasis       string `json:"cost_basis" example:"152.25"`
	// Price is the close of the day (priced) or, without close, the last transaction unit price
	Price                string                     `json:"price" example:"120"`
	PriceCurrency        string                     `json:"price_currency" example:"EUR"`
	Priced               bool                       `json:"priced"`
	MarketValue          string                     `json:"market_value" example:"180"`
	UnrealizedPnl        string                     `json:"unrealized_pnl" example:"27.75"`
	UnrealizedPnlPercent string                     `json:"unrealized_pnl_percent" example:"18.23"`
	RealizedPnl          string                     `json:"realized_pnl" example:"0"`
	Income               string                     `json:"income" example:"0"`
	Fees                 string                     `json:"fees" example:"1.5"`
	Weight               string                     `json:"weight" example:"12.5"`
	Accounts             []PortfolioPositionAccount `json:"accounts"`
}

// PortfolioPositionTotals are the totals of the positions; realized P&L, income and fees are cumulative
type PortfolioPositionTotals struct {
	MarketValue   string `json:"market_value"`
	Cash          string `json:"cash"`
	CostBasis     string `json:"cost_basis"`
	UnrealizedPnl string `json:"unrealized_pnl"`
	RealizedPnl   string `json:"realized_pnl"`
	Income        string `json:"income"`
	Fees          string `json:"fees"`
}

// PortfolioPositions are the positions held at a day
type PortfolioPositions struct {
	Date         string                  `json:"date" example:"2026-12-08"`
	BaseCurrency string                  `json:"base_currency" example:"EUR"`
	Positions    []PortfolioPosition     `json:"positions"`
	Totals       PortfolioPositionTotals `json:"totals"`
}

// PortfolioCostPoint is a point of the PRU history of a position
type PortfolioCostPoint struct {
	Date            string `json:"date"`
	Quantity        string `json:"quantity"`
	AverageCost     string `json:"average_cost"`
	AverageCostBase string `json:"average_cost_base"`
	CostBasis       string `json:"cost_basis"`
	Price           string `json:"price"`
	MarketValue     string `json:"market_value"`
}

// PortfolioAssetPosition is the detail of a position: its last state and its PRU history (one point per change)
type PortfolioAssetPosition struct {
	BaseCurrency string               `json:"base_currency"`
	Position     *PortfolioPosition   `json:"position"`
	History      []PortfolioCostPoint `json:"history"`
}

// PortfolioSeriesPoint is a point of a value series
type PortfolioSeriesPoint struct {
	Date  string `json:"date"`
	Value string `json:"value"`
	// CostBasis and NetInvested (cumulative net external flows) are only set on the total series
	CostBasis   string `json:"cost_basis,omitempty"`
	NetInvested string `json:"net_invested,omitempty"`
}

// PortfolioSeries is the value of a group over time
type PortfolioSeries struct {
	Key    string                 `json:"key"`
	Label  string                 `json:"label"`
	Points []PortfolioSeriesPoint `json:"points"`
}

// PortfolioValueSeries are the value series of a period
type PortfolioValueSeries struct {
	BaseCurrency string            `json:"base_currency"`
	GroupBy      string            `json:"group_by" enums:"total,account,asset_class,currency,country"`
	Granularity  string            `json:"granularity" enums:"day,week,month"`
	From         string            `json:"from"`
	To           string            `json:"to"`
	Series       []PortfolioSeries `json:"series"`
}

// PortfolioAllocationItem is a part of an allocation
type PortfolioAllocationItem struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Value  string `json:"value"`
	Weight string `json:"weight"`
}

// PortfolioAllocation is the split of the value at a day
type PortfolioAllocation struct {
	Date         string                    `json:"date"`
	BaseCurrency string                    `json:"base_currency"`
	GroupBy      string                    `json:"group_by" enums:"asset,account,broker,asset_class,currency,country"`
	Total        string                    `json:"total"`
	Items        []PortfolioAllocationItem `json:"items"`
}

// PortfolioPerformancePoint is a point of the performance chart
type PortfolioPerformancePoint struct {
	Date           string `json:"date"`
	Value          string `json:"value"`
	NetInvested    string `json:"net_invested"`
	Twr            string `json:"twr"`
	BenchmarkValue string `json:"benchmark_value,omitempty"`
	BenchmarkTwr   string `json:"benchmark_twr,omitempty"`
}

// PortfolioBenchmark is the simulation of the same external flows invested in a benchmark asset
type PortfolioBenchmark struct {
	AssetID  string  `json:"asset_id"`
	Symbol   string  `json:"symbol"`
	Name     string  `json:"name"`
	EndValue string  `json:"end_value"`
	Twr      string  `json:"twr"`
	Xirr     *string `json:"xirr"`
	Gain     string  `json:"gain"`
}

// PortfolioPerformance is the performance over a period
type PortfolioPerformance struct {
	Period       string `json:"period" enums:"1D,7D,1M,3M,YTD,1Y,3Y,ALL,CUSTOM"`
	From         string `json:"from"`
	To           string `json:"to"`
	BaseCurrency string `json:"base_currency"`
	StartValue   string `json:"start_value"`
	EndValue     string `json:"end_value"`
	NetFlows     string `json:"net_flows"`
	// Gain = EndValue − StartValue − NetFlows
	Gain   string `json:"gain"`
	Income string `json:"income"`
	Fees   string `json:"fees"`
	// Twr is the time-weighted return (daily chaining), Xirr the annualized money-weighted return (null when undefined)
	Twr       string                      `json:"twr" example:"0.0832"`
	Xirr      *string                     `json:"xirr" example:"0.0751"`
	Benchmark *PortfolioBenchmark         `json:"benchmark"`
	Points    []PortfolioPerformancePoint `json:"points"`
}

// PortfolioContribution is the gain of a position over a period
type PortfolioContribution struct {
	AssetID          string `json:"asset_id"`
	Symbol           string `json:"symbol"`
	Name             string `json:"name"`
	AssetType        string `json:"asset_type"`
	Gain             string `json:"gain"`
	UnrealizedChange string `json:"unrealized_change"`
	RealizedPnl      string `json:"realized_pnl"`
	Income           string `json:"income"`
	MarketValue      string `json:"market_value"`
	GainPercent      string `json:"gain_percent"`
}

// PortfolioTopFlop are the best and worst positions of a period
type PortfolioTopFlop struct {
	Period       string                  `json:"period"`
	From         string                  `json:"from"`
	To           string                  `json:"to"`
	BaseCurrency string                  `json:"base_currency"`
	Top          []PortfolioContribution `json:"top"`
	Flop         []PortfolioContribution `json:"flop"`
}

// PortfolioIncomeMonth is the income of a month (Month empty for the totals)
type PortfolioIncomeMonth struct {
	Month     string `json:"month" example:"2026-11"`
	Dividends string `json:"dividends"`
	Interest  string `json:"interest"`
	Staking   string `json:"staking"`
	Total     string `json:"total"`
}

// PortfolioIncome is the income per month of a period
type PortfolioIncome struct {
	From         string                 `json:"from"`
	To           string                 `json:"to"`
	BaseCurrency string                 `json:"base_currency"`
	Months       []PortfolioIncomeMonth `json:"months"`
	Totals       PortfolioIncomeMonth   `json:"totals"`
}

// PortfolioCryptoDisposal is a taxable disposal of crypto-assets (form 2086, EUR)
type PortfolioCryptoDisposal struct {
	Date        string `json:"date"`
	AccountID   string `json:"account_id"`
	AccountName string `json:"account_name"`
	AssetID     string `json:"asset_id"`
	Symbol      string `json:"symbol"`
	Quantity    string `json:"quantity"`
	// Proceeds (line 213), Fees (214), PortfolioValue (212, raised to the proceeds when ValueAdjusted)
	Proceeds       string `json:"proceeds"`
	Fees           string `json:"fees"`
	PortfolioValue string `json:"portfolio_value"`
	ValueAdjusted  bool   `json:"value_adjusted"`
	// AcquisitionTotal (218), ImputedBefore (219), NetAcquisition (220)
	AcquisitionTotal string `json:"acquisition_total"`
	ImputedBefore    string `json:"imputed_before"`
	NetAcquisition   string `json:"net_acquisition"`
	// Fraction = NetAcquisition × Proceeds / PortfolioValue; Gain = Proceeds − Fees − Fraction
	Fraction string `json:"fraction"`
	Gain     string `json:"gain"`
}

// PortfolioCryptoTax is the summary of form 2086 (global portfolio method)
type PortfolioCryptoTax struct {
	TotalProceeds string `json:"total_proceeds"`
	TotalFees     string `json:"total_fees"`
	TotalGain     string `json:"total_gain"`
	// CryptoExchanges is the number of crypto-to-crypto disposals (not taxable)
	CryptoExchanges int32 `json:"crypto_exchanges"`
	// Exempt is true when the yearly disposals do not exceed the threshold (305 €)
	Exempt    bool                      `json:"exempt"`
	Threshold string                    `json:"threshold" example:"305"`
	Disposals []PortfolioCryptoDisposal `json:"disposals"`
}

// PortfolioSecuritiesDisposal is a sale of securities in an ordinary account (form 2074, EUR)
type PortfolioSecuritiesDisposal struct {
	Date        string `json:"date"`
	AccountID   string `json:"account_id"`
	AccountName string `json:"account_name"`
	AssetID     string `json:"asset_id"`
	Symbol      string `json:"symbol"`
	Name        string `json:"name"`
	Quantity    string `json:"quantity"`
	Proceeds    string `json:"proceeds"`
	Fees        string `json:"fees"`
	AverageCost string `json:"average_cost"`
	CostBasis   string `json:"cost_basis"`
	Gain        string `json:"gain"`
}

// PortfolioSecuritiesTax is the summary of form 2074 (CTO and brokerage accounts)
type PortfolioSecuritiesTax struct {
	Proceeds  string                        `json:"proceeds"`
	Gains     string                        `json:"gains"`
	Losses    string                        `json:"losses"`
	Net       string                        `json:"net"`
	Dividends string                        `json:"dividends"`
	Interest  string                        `json:"interest"`
	Disposals []PortfolioSecuritiesDisposal `json:"disposals"`
}

// PortfolioWrapper is the information of a PEA, PEA-PME, life insurance or PER account
type PortfolioWrapper struct {
	AccountID string  `json:"account_id"`
	Name      string  `json:"name"`
	Type      string  `json:"type" enums:"pea,pea_pme,assurance_vie,per"`
	OpenedAt  *string `json:"opened_at"`
	// MilestoneYears: 5 (PEA, PEA-PME), 8 (life insurance), 0 (PER)
	MilestoneYears   int32   `json:"milestone_years"`
	MilestoneDate    *string `json:"milestone_date"`
	MilestoneReached bool    `json:"milestone_reached"`
	Deposits         string  `json:"deposits"`
	Withdrawals      string  `json:"withdrawals"`
	// Ceiling is the deposit ceiling (150 000 € PEA, 225 000 € PEA + PEA-PME), Remaining what can still be deposited
	Ceiling   *string `json:"ceiling"`
	Remaining *string `json:"remaining"`
}

// PortfolioTaxReport is the tax aid of a year (EUR). It is an aid to fill the forms, not tax advice.
type PortfolioTaxReport struct {
	Year       int32                  `json:"year"`
	Currency   string                 `json:"currency" example:"EUR"`
	Crypto     PortfolioCryptoTax     `json:"crypto"`
	Securities PortfolioSecuritiesTax `json:"securities"`
	Wrappers   []PortfolioWrapper     `json:"wrappers"`
	// Warnings are data quality issues (missing rates or prices, oversold positions)
	Warnings []string `json:"warnings"`
}

// PortfolioSummary is the summary of an account (or of a broker: its accounts) since the inception
type PortfolioSummary struct {
	// ID is the account id (group_by account) or the broker id (group_by broker)
	ID   string `json:"id"`
	Name string `json:"name" example:"PEA"`
	// AccountType is the type of the account (group_by account only)
	AccountType string   `json:"account_type,omitempty" example:"pea"`
	BrokerID    string   `json:"broker_id"`
	BrokerName  string   `json:"broker_name" example:"Boursorama"`
	AccountIDs  []string `json:"account_ids"`
	// MarketValue includes the cash
	MarketValue   string `json:"market_value" example:"12500.5"`
	Cash          string `json:"cash" example:"250"`
	CostBasis     string `json:"cost_basis" example:"10000"`
	UnrealizedPnl string `json:"unrealized_pnl" example:"2250.5"`
	// RealizedPnl, Income, Fees and NetInvested (net external flows) are cumulative since the inception
	RealizedPnl string `json:"realized_pnl" example:"120"`
	Income      string `json:"income" example:"85.2"`
	Fees        string `json:"fees" example:"12.5"`
	NetInvested string `json:"net_invested" example:"10000"`
	// Twr and Xirr since the inception (fractions; xirr null when it cannot be computed)
	Twr           string  `json:"twr" example:"0.1532"`
	Xirr          *string `json:"xirr" example:"0.0812"`
	PositionCount int     `json:"position_count" example:"4"`
	// FirstDate and LastDate of the snapshots (empty: none yet)
	FirstDate string `json:"first_date" example:"2021-03-15"`
	LastDate  string `json:"last_date" example:"2026-12-08"`
}

// PortfolioSummaries is the response of GET /portfolio/accounts and GET /portfolio/brokers
type PortfolioSummaries struct {
	BaseCurrency string             `json:"base_currency" example:"EUR"`
	GroupBy      string             `json:"group_by" example:"account"`
	Items        []PortfolioSummary `json:"items"`
}
