package service

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// statsDecimals is the number of decimals of the amounts returned by the statistics
	statsDecimals = 8
	monthLayout   = "2006-01"
)

// GetTransactionStats implements the GetTransactionStats RPC method.
func (s *Service) GetTransactionStats(ctx context.Context, req *transactionpb.GetTransactionStatsRequest) (*transactionpb.GetTransactionStatsResponse, error) {
	filter, currency, err := parseTransactionStatsRequest(req)
	if err != nil {
		zap.L().Warn("Invalid transactions stats request", zap.Error(err))
		return &transactionpb.GetTransactionStatsResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	// Single query: the aggregation is done by the service
	rows, err := repositories.R().StatsRows(filter)
	if err != nil {
		zap.L().Error("Cannot get transactions stats", zap.String("uuid", filter.UserID.String()), zap.Error(err))
		return &transactionpb.GetTransactionStatsResponse{}, status.Error(codes.Internal, "Failed to get transaction stats")
	}

	// A requested currency means every amount is expressed in it, at the daily rate of each transaction
	var conversion statsConversion
	available := availableStatsCurrencies(rows)
	if currency != "" {
		rows, conversion = ConvertStatsRows(ctx, rows, currency, fx.S())
	}

	stats := ComputeTransactionStats(rows, filter, currency, time.Now())
	stats.Converted = conversion.converted
	stats.MissingRateCount = conversion.missing
	if currency != "" {
		stats.AvailableCurrencies = available
	}
	return mappers.TransactionStatsToProto(stats), nil
}

// parseTransactionStatsRequest validates a GetTransactionStatsRequest and converts it to a filter and a currency
func parseTransactionStatsRequest(req *transactionpb.GetTransactionStatsRequest) (models.TransactionStatsFilter, string, error) {
	var filter models.TransactionStatsFilter
	var err error

	if filter.UserID, err = uuid.Parse(req.GetUserId()); err != nil {
		return filter, "", errors.New("invalid user ID")
	}
	for _, id := range req.GetAccountIds() {
		accountID, err := uuid.Parse(id)
		if err != nil {
			return filter, "", models.ErrAccountInvalid
		}
		filter.AccountIDs = append(filter.AccountIDs, accountID)
	}
	for _, id := range req.GetBrokerIds() {
		brokerID, err := uuid.Parse(id)
		if err != nil {
			return filter, "", errors.New("broker-required")
		}
		filter.BrokerIDs = append(filter.BrokerIDs, brokerID)
	}

	currency := ""
	if req.GetCurrency() != "" {
		currency = models.NormalizeCurrency(req.GetCurrency())
		if !models.IsValidCurrency(currency) {
			return filter, "", errors.New("currency-invalid")
		}
	}

	if req.GetFrom() != nil {
		from := req.GetFrom().AsTime()
		filter.From = &from
	}
	if req.GetTo() != nil {
		to := req.GetTo().AsTime()
		filter.To = &to
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return filter, "", errors.New("date-invalid")
	}
	return filter, currency, nil
}

// statsPosition is the running state of an (broker, asset) account
type statsPosition struct {
	brokerID    uuid.UUID
	brokerName  string
	assetID     uuid.UUID
	symbol      string
	name        string
	assetType   string
	quantity    decimal.Decimal
	cost        decimal.Decimal
	realizedPnl decimal.Decimal
}

type statsMonth struct {
	invested decimal.Decimal
	proceeds decimal.Decimal
}

// ComputeTransactionStats computes the statistics from the chronologically ordered rows (up to filter.To).
//
// Conventions (no market price source exists, so nothing is valued at market):
//   - price is the total amount of the operation (price_unit = price / quantity)
//   - only the rows in the requested currency are used; an empty currency selects the most used one
//   - fees count only when expressed in the currency of the operation
//   - positions use the average cost method per (broker, asset), the whole history before From is replayed
//   - BUY adds quantity and price + fee to the cost basis; TRANSFER_IN and STAKING_REWARD add quantity and price
//   - SELL removes quantity at the average cost, realized P&L = (price - fee) - average cost * quantity sold
//   - TRANSFER_OUT removes quantity at the average cost without realizing anything
//   - DEPOSIT, WITHDRAWAL, FEE and SPLIT do not move positions; DIVIDEND and INTEREST count as income
//   - totals, fees, realized P&L and the series flows cover [From, To]; positions and cost basis are as of To
func ComputeTransactionStats(rows []models.TransactionStatsRow, filter models.TransactionStatsFilter, currency string, now time.Time) models.TransactionStats {
	currency, available := selectStatsCurrency(rows, currency)

	stats := models.TransactionStats{
		Currency:            currency,
		AvailableCurrencies: available,
		From:                filter.From,
		To:                  filter.To,
		Positions:           []models.TransactionStatsPosition{},
		AllocationByAsset:   []models.TransactionStatsAllocation{},
		AllocationByBroker:  []models.TransactionStatsAllocation{},
		Series:              []models.TransactionStatsPoint{},
	}

	type key struct{ broker, asset uuid.UUID }
	states := map[key]*statsPosition{}
	months := map[string]*statsMonth{}
	costAfter := map[string]decimal.Decimal{} // total cost basis after the last row of each month
	totalCost := decimal.Zero
	var firstRow, lastRow time.Time

	var buys, sells, count int64
	invested, proceeds, fees, income, realized := decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero

	for _, row := range rows {
		if row.Currency != currency {
			continue
		}
		date := row.Date.UTC()
		if filter.To != nil && date.After(*filter.To) {
			continue
		}
		if firstRow.IsZero() {
			firstRow = date
		}
		lastRow = date
		inWindow := filter.From == nil || !date.Before(*filter.From)

		fee := decimal.Zero
		if row.FeeCurrency == "" || row.FeeCurrency == row.Currency {
			fee = row.Fee
		}
		month := date.Format(monthLayout)
		bucket := months[month]
		if bucket == nil {
			bucket = &statsMonth{}
			months[month] = bucket
		}

		k := key{row.BrokerID, row.AssetID}
		state := states[k]
		if state == nil {
			state = &statsPosition{
				brokerID: row.BrokerID, brokerName: row.BrokerName,
				assetID: row.AssetID, symbol: row.AssetSymbol, name: row.AssetName, assetType: row.AssetType,
			}
			states[k] = state
		}

		if inWindow {
			count++
			fees = fees.Add(fee)
		}

		switch row.Type.Base() {
		case models.BUY:
			state.quantity = state.quantity.Add(row.Quantity)
			added := row.Price.Add(fee)
			state.cost = state.cost.Add(added)
			totalCost = totalCost.Add(added)
			if inWindow {
				buys++
				invested = invested.Add(row.Price)
				bucket.invested = bucket.invested.Add(row.Price)
			}
		case models.TransferIn, models.StakingReward:
			state.quantity = state.quantity.Add(row.Quantity)
			state.cost = state.cost.Add(row.Price)
			totalCost = totalCost.Add(row.Price)
		case models.SELL, models.TransferOut:
			sold, relief := state.dispose(row.Quantity)
			totalCost = totalCost.Sub(relief)
			if row.Type == models.TransferOut {
				break
			}
			net := row.Price.Sub(fee)
			if row.Quantity.IsPositive() {
				net = net.Mul(sold).Div(row.Quantity)
			} else {
				net = decimal.Zero
			}
			pnl := net.Sub(relief)
			state.realizedPnl = state.realizedPnl.Add(pnl)
			if inWindow {
				sells++
				proceeds = proceeds.Add(row.Price)
				bucket.proceeds = bucket.proceeds.Add(row.Price)
				realized = realized.Add(pnl)
			}
		case models.DIVIDEND, models.INTEREST:
			if inWindow {
				income = income.Add(row.Price)
			}
		}
		costAfter[month] = totalCost
	}

	// Positions (quantity > 0) and allocations, as of the end of the period
	assets := map[uuid.UUID]*models.TransactionStatsPosition{}
	assetCost := map[uuid.UUID]decimal.Decimal{}
	assetQty := map[uuid.UUID]decimal.Decimal{}
	assetRealized := map[uuid.UUID]decimal.Decimal{}
	brokerCost := map[uuid.UUID]decimal.Decimal{}
	brokerLabel := map[uuid.UUID]string{}
	positionsCost := decimal.Zero
	for _, state := range states {
		assetRealized[state.assetID] = assetRealized[state.assetID].Add(state.realizedPnl)
		if !state.quantity.IsPositive() {
			continue
		}
		if assets[state.assetID] == nil {
			assets[state.assetID] = &models.TransactionStatsPosition{
				AssetID: state.assetID, Symbol: state.symbol, Name: state.name, Type: state.assetType,
			}
		}
		assetQty[state.assetID] = assetQty[state.assetID].Add(state.quantity)
		assetCost[state.assetID] = assetCost[state.assetID].Add(state.cost)
		brokerCost[state.brokerID] = brokerCost[state.brokerID].Add(state.cost)
		brokerLabel[state.brokerID] = state.brokerName
		positionsCost = positionsCost.Add(state.cost)
	}

	for id, p := range assets {
		qty, cost := assetQty[id], assetCost[id]
		p.Quantity = qty.String()
		p.AverageCost = money(cost.Div(qty))
		p.CostBasis = money(cost)
		p.RealizedPnl = money(assetRealized[id])
		p.Weight = weight(cost, positionsCost)
		stats.Positions = append(stats.Positions, *p)
		stats.AllocationByAsset = append(stats.AllocationByAsset, models.TransactionStatsAllocation{
			ID: id, Label: p.Symbol, CostBasis: p.CostBasis, Weight: p.Weight,
		})
	}
	for id, cost := range brokerCost {
		stats.AllocationByBroker = append(stats.AllocationByBroker, models.TransactionStatsAllocation{
			ID: id, Label: brokerLabel[id], CostBasis: money(cost), Weight: weight(cost, positionsCost),
		})
	}
	sort.Slice(stats.Positions, func(i, j int) bool {
		return lessByCost(stats.Positions[i].CostBasis, stats.Positions[j].CostBasis, stats.Positions[i].Symbol, stats.Positions[j].Symbol)
	})
	for _, list := range [][]models.TransactionStatsAllocation{stats.AllocationByAsset, stats.AllocationByBroker} {
		sort.Slice(list, func(i, j int) bool {
			return lessByCost(list[i].CostBasis, list[j].CostBasis, list[i].Label, list[j].Label)
		})
	}

	stats.Totals = models.TransactionStatsTotals{
		TransactionCount: count,
		BuyCount:         buys,
		SellCount:        sells,
		TotalInvested:    money(invested),
		TotalProceeds:    money(proceeds),
		TotalFees:        money(fees),
		NetInvested:      money(invested.Sub(proceeds)),
		TotalIncome:      money(income),
		RealizedPnl:      money(realized),
		CostBasis:        money(positionsCost),
		PositionCount:    int64(len(stats.Positions)),
	}

	stats.Series = buildStatsSeries(months, costAfter, filter, firstRow, lastRow, now)
	return stats
}

// dispose removes up to quantity from the position at the average cost
// It returns the quantity actually removed and the cost removed with it.
func (p *statsPosition) dispose(quantity decimal.Decimal) (decimal.Decimal, decimal.Decimal) {
	if !p.quantity.IsPositive() || !quantity.IsPositive() {
		return decimal.Zero, decimal.Zero
	}
	if quantity.GreaterThanOrEqual(p.quantity) {
		relief := p.cost
		sold := p.quantity
		p.quantity, p.cost = decimal.Zero, decimal.Zero
		return sold, relief
	}
	relief := p.cost.Mul(quantity).Div(p.quantity)
	p.quantity = p.quantity.Sub(quantity)
	p.cost = p.cost.Sub(relief)
	return quantity, relief
}

// buildStatsSeries builds the monthly series covering the period (continuous, empty months included)
func buildStatsSeries(months map[string]*statsMonth, costAfter map[string]decimal.Decimal, filter models.TransactionStatsFilter,
	firstRow, lastRow, now time.Time) []models.TransactionStatsPoint {
	series := []models.TransactionStatsPoint{}
	if firstRow.IsZero() {
		return series
	}

	start := firstRow
	if filter.From != nil && filter.From.After(firstRow) {
		start = *filter.From
	}
	end := now
	if filter.To != nil {
		end = *filter.To
	} else if lastRow.After(end) {
		end = lastRow
	}
	start, end = monthStart(start), monthStart(end)

	// The cost basis carried into the first month comes from the history before it
	carried := decimal.Zero
	for m := monthStart(firstRow); m.Before(start); m = m.AddDate(0, 1, 0) {
		if v, ok := costAfter[m.Format(monthLayout)]; ok {
			carried = v
		}
	}

	cumulative := decimal.Zero
	for m := start; !m.After(end); m = m.AddDate(0, 1, 0) {
		label := m.Format(monthLayout)
		flow := months[label]
		if flow == nil {
			flow = &statsMonth{}
		}
		if v, ok := costAfter[label]; ok {
			carried = v
		}
		net := flow.invested.Sub(flow.proceeds)
		cumulative = cumulative.Add(net)
		series = append(series, models.TransactionStatsPoint{
			Month:                 label,
			Invested:              money(flow.invested),
			Proceeds:              money(flow.proceeds),
			NetInvested:           money(net),
			CumulativeNetInvested: money(cumulative),
			CostBasis:             money(carried),
		})
	}
	return series
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// selectStatsCurrency returns the currency used (the requested one, else the most used) and the sorted currencies found
func selectStatsCurrency(rows []models.TransactionStatsRow, requested string) (string, []string) {
	counts := map[string]int{}
	for _, row := range rows {
		counts[row.Currency]++
	}
	available := make([]string, 0, len(counts))
	for c := range counts {
		available = append(available, c)
	}
	sort.Strings(available)

	if requested != "" {
		return requested, available
	}
	best := models.DefaultCurrency
	if len(counts) > 0 && counts[best] == 0 {
		best = available[0]
		for _, c := range available {
			if counts[c] > counts[best] {
				best = c
			}
		}
	}
	return best, available
}

func money(d decimal.Decimal) string {
	return d.Round(statsDecimals).String()
}

// weight returns the percentage (2 decimals) of part in total, 0 when total is not positive
func weight(part, total decimal.Decimal) string {
	if !total.IsPositive() {
		return "0"
	}
	return part.Mul(decimal.NewFromInt(100)).Div(total).Round(2).String()
}

// lessByCost orders by decreasing cost basis then by label
func lessByCost(costA, costB, labelA, labelB string) bool {
	a, _ := decimal.NewFromString(costA)
	b, _ := decimal.NewFromString(costB)
	if !a.Equal(b) {
		return a.GreaterThan(b)
	}
	return labelA < labelB
}
