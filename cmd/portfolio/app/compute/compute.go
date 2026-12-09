// Package compute loads the inputs of the portfolio engine (transactions, closes, exchange rates) and runs it.
// It is shared by the worker (snapshots in the base currency of the user) and the tax reports (EUR).
package compute

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// closeMargin is how far before the first transaction the closes are loaded (last known close carried over)
const closeMargin = 10

// Run replays the whole history of a user in a base currency and returns the snapshots of [from, to]
func Run(ctx context.Context, repo repositories.Repository, rates fx.Service, userID uuid.UUID, base string,
	from, to time.Time) (portfolio.Result, repositories.Inputs, error) {
	inputs, err := repo.Inputs(ctx, userID)
	if err != nil {
		return portfolio.Result{}, inputs, err
	}
	if len(inputs.Txs) == 0 {
		return portfolio.Result{Flows: map[uuid.UUID]portfolio.FlowTotals{}}, inputs, nil
	}
	first := FirstDay(inputs.Txs)
	market, err := Market(ctx, repo, rates, inputs, base, first, to)
	if err != nil {
		return portfolio.Result{}, inputs, err
	}
	result := portfolio.Run(portfolio.Config{Base: base, Accounts: inputs.Accounts, Assets: inputs.Assets, Market: market},
		inputs.Txs, from, to)
	return result, inputs, nil
}

// FirstDay returns the day of the first transaction (zero when none)
func FirstDay(txs []portfolio.Tx) time.Time {
	var first time.Time
	for i, t := range txs {
		if i == 0 || t.Date.Before(first) {
			first = t.Date
		}
	}
	return portfolio.Day(first)
}

// Market loads the closes of the assets of the inputs and the exchange rates of every currency used into base,
// for every day between first and to. Crypto-assets whose symbol is used as a currency (e.g. USDT) are mapped so
// that the amounts in that currency are converted through their close.
func Market(ctx context.Context, repo repositories.Repository, rates fx.Service, inputs repositories.Inputs, base string,
	first, to time.Time) (*portfolio.MarketData, error) {
	market := portfolio.NewMarketData()
	ids := make([]uuid.UUID, 0, len(inputs.Assets))
	currencies := map[string]bool{}
	for _, a := range inputs.Assets {
		ids = append(ids, a.ID)
		if a.QuoteCurrency != "" {
			currencies[strings.ToUpper(a.QuoteCurrency)] = true
		}
	}
	for _, t := range inputs.Txs {
		currencies[strings.ToUpper(t.Currency)] = true
		if t.FeeCurrency != "" {
			currencies[strings.ToUpper(t.FeeCurrency)] = true
		}
	}
	for _, a := range inputs.Assets {
		if a.Type == models.AssetCrypto && currencies[strings.ToUpper(a.Symbol)] && !portfolio.IsFiat(a.Symbol) {
			market.MapSymbol(a.Symbol, a.ID)
		}
	}

	closes, err := repo.Closes(ctx, ids, first.AddDate(0, 0, -closeMargin))
	if err != nil {
		return nil, err
	}
	for _, c := range closes {
		market.AddClose(c.AssetID, c.Date, c.Close, c.Currency)
		currencies[strings.ToUpper(c.Currency)] = true
	}

	if rates == nil || !portfolio.IsFiat(base) {
		return market, nil
	}
	var days []time.Time
	for d := portfolio.Day(first); !d.After(portfolio.Day(to)); d = d.AddDate(0, 0, 1) {
		days = append(days, d)
	}
	list := make([]string, 0, len(currencies))
	for c := range currencies {
		list = append(list, c)
	}
	sort.Strings(list)
	for _, c := range list {
		if c == "" || c == base || !portfolio.IsFiat(c) {
			continue
		}
		values, err := rates.Rates(ctx, c, base, days)
		if err != nil {
			zap.L().Warn("portfolio: exchange rates", zap.String("from", c), zap.String("to", base), zap.Error(err))
			continue
		}
		for day, rate := range values {
			if d, err := time.Parse(portfolio.DateLayout, day); err == nil {
				market.AddRate(c, base, d, rate)
			}
		}
	}
	return market, nil
}
