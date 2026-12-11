package models

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// TransactionStatsRow is the minimal projection of a transaction used to compute statistics
type TransactionStatsRow struct {
	Date        time.Time       `db:"date"`
	Type        TransactionType `db:"transaction_type"`
	Quantity    decimal.Decimal `db:"quantity"`
	Price       decimal.Decimal `db:"price"`
	Fee         decimal.Decimal `db:"fee"`
	Currency    string          `db:"currency"`
	FeeCurrency string          `db:"fee_currency"`
	BrokerID    uuid.UUID       `db:"broker_id"`
	BrokerName  string          `db:"broker_name"`
	AssetID     uuid.UUID       `db:"asset_id"`
	AssetSymbol string          `db:"asset_symbol"`
	AssetName   string          `db:"asset_name"`
	AssetType   string          `db:"asset_type"`
	// Counterparty is the counterparty of a bank transaction (cash flow only)
	Counterparty string `db:"counterparty"`
}

// TransactionStatsFilter holds the parameters of the statistics
// Rows are loaded up to To (the history before From is required by the average cost method).
type TransactionStatsFilter struct {
	UserID     uuid.UUID
	AccountIDs []uuid.UUID
	BrokerIDs  []uuid.UUID
	From       *time.Time
	To         *time.Time
}

// TransactionStatsTotals are the totals over the requested period
type TransactionStatsTotals struct {
	TransactionCount int64  `json:"transaction_count"`
	BuyCount         int64  `json:"buy_count"`
	SellCount        int64  `json:"sell_count"`
	TotalInvested    string `json:"total_invested" swaggertype:"string" example:"1500.5"`
	TotalProceeds    string `json:"total_proceeds" swaggertype:"string" example:"200"`
	TotalFees        string `json:"total_fees" swaggertype:"string" example:"3.2"`
	NetInvested      string `json:"net_invested" swaggertype:"string" example:"1300.5"`
	TotalIncome      string `json:"total_income" swaggertype:"string" example:"12"`
	RealizedPnl      string `json:"realized_pnl" swaggertype:"string" example:"25.4"`
	CostBasis        string `json:"cost_basis" swaggertype:"string" example:"1100"`
	PositionCount    int64  `json:"position_count"`
}

// TransactionStatsPosition is the position held on an asset at the end of the period (average cost method)
type TransactionStatsPosition struct {
	AssetID     uuid.UUID `json:"asset_id"`
	Symbol      string    `json:"symbol"`
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	Quantity    string    `json:"quantity" swaggertype:"string" example:"0.5"`
	AverageCost string    `json:"average_cost" swaggertype:"string" example:"39"`
	CostBasis   string    `json:"cost_basis" swaggertype:"string" example:"19.5"`
	RealizedPnl string    `json:"realized_pnl" swaggertype:"string" example:"0"`
	Weight      string    `json:"weight" swaggertype:"string" example:"12.5"`
}

// TransactionStatsAllocation is a share of the cost basis (percentages are between 0 and 100)
type TransactionStatsAllocation struct {
	ID        uuid.UUID `json:"id"`
	Label     string    `json:"label"`
	CostBasis string    `json:"cost_basis" swaggertype:"string" example:"19.5"`
	Weight    string    `json:"weight" swaggertype:"string" example:"12.5"`
}

// TransactionStatsPoint is a month of the time series
type TransactionStatsPoint struct {
	Month                 string `json:"month" example:"2026-12"`
	Invested              string `json:"invested" swaggertype:"string" example:"100"`
	Proceeds              string `json:"proceeds" swaggertype:"string" example:"0"`
	NetInvested           string `json:"net_invested" swaggertype:"string" example:"100"`
	CumulativeNetInvested string `json:"cumulative_net_invested" swaggertype:"string" example:"100"`
	CostBasis             string `json:"cost_basis" swaggertype:"string" example:"100"`
}

// TransactionStats is the statistics of the transactions of a user
// No market price source exists: values are based on the cost basis, never on a market value.
type TransactionStats struct {
	Currency            string                       `json:"currency" example:"EUR"`
	AvailableCurrencies []string                     `json:"available_currencies"`
	From                *time.Time                   `json:"from"`
	To                  *time.Time                   `json:"to"`
	Totals              TransactionStatsTotals       `json:"totals"`
	Positions           []TransactionStatsPosition   `json:"positions"`
	AllocationByAsset   []TransactionStatsAllocation `json:"allocation_by_asset"`
	AllocationByBroker  []TransactionStatsAllocation `json:"allocation_by_broker"`
	Series              []TransactionStatsPoint      `json:"series"`
	// Converted is true when amounts of other currencies were converted at the daily rate of each transaction
	Converted bool `json:"converted"`
	// MissingRateCount is the number of transactions left out because no exchange rate was available
	MissingRateCount int64 `json:"missing_rate_count"`
}
