package service

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// GroupBroker groups the summaries per broker
const GroupBroker = "broker"

// summaryGroup accumulates the snapshots of the accounts of a summary
type summaryGroup struct {
	proto    *portfoliopb.AccountSummary
	accounts map[uuid.UUID]bool
	snaps    []portfolio.AccountSnapshot
	assets   map[uuid.UUID]bool
	first    *time.Time
	last     map[uuid.UUID]time.Time
}

// GetAccountSummaries implements the GetAccountSummaries RPC method: per account (or per broker) since the
// inception, the last value, cash and cost basis, the cumulative realized P&L, income, fees and net external
// flows, the TWR and the XIRR, and the number of positions held on the last snapshot day.
func (s *Service) GetAccountSummaries(ctx context.Context, req *portfoliopb.GetAccountSummariesRequest) (*portfoliopb.GetAccountSummariesResponse, error) {
	group := strings.ToLower(req.GetGroupBy())
	if group == "" {
		group = GroupAccount
	}
	response := &portfoliopb.GetAccountSummariesResponse{GroupBy: group, Summaries: []*portfoliopb.AccountSummary{}}
	if group != GroupAccount && group != GroupBroker {
		return response, invalid(ErrGroupInvalid)
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), true, req.GetBrokerIds()...)
	if err != nil {
		return response, err
	}
	response.BaseCurrency = sc.base

	// groups of the accounts in scope (accounts without snapshots included)
	inScope := map[uuid.UUID]bool{}
	for _, id := range sc.accounts {
		inScope[id] = true
	}
	groups := map[uuid.UUID]*summaryGroup{}
	var order []uuid.UUID
	byAccount := map[uuid.UUID]*summaryGroup{}
	for _, a := range sc.catalog.Accounts {
		if len(sc.accounts) > 0 && !inScope[a.ID] {
			continue
		}
		key := a.ID
		if group == GroupBroker {
			key = a.BrokerID
		}
		g := groups[key]
		if g == nil {
			g = &summaryGroup{accounts: map[uuid.UUID]bool{}, assets: map[uuid.UUID]bool{}, last: map[uuid.UUID]time.Time{},
				proto: &portfoliopb.AccountSummary{Id: key.String(), BrokerId: a.BrokerID.String(), BrokerName: a.BrokerName}}
			if group == GroupAccount {
				g.proto.Name, g.proto.AccountType = a.Name, string(a.Type)
			} else {
				g.proto.Name = a.BrokerName
			}
			groups[key] = g
			order = append(order, key)
		}
		g.accounts[a.ID] = true
		g.proto.AccountIds = append(g.proto.AccountIds, a.ID.String())
		byAccount[a.ID] = g
	}

	if !sc.empty() {
		repo := repositories.R()
		accounts, err := repo.AccountSnapshots(ctx, sc.filter(time.Time{}, *sc.last))
		if err != nil {
			return response, internal(err, "Failed to get the account snapshots")
		}
		for _, a := range accounts {
			if g := byAccount[a.AccountID]; g != nil {
				g.snaps = append(g.snaps, a)
				if g.first == nil || a.Date.Before(*g.first) {
					day := a.Date
					g.first = &day
				}
				if a.Date.After(g.last[a.AccountID]) {
					g.last[a.AccountID] = a.Date
				}
			}
		}
		positions, err := repo.PositionSnapshots(ctx, sc.filter(*sc.last, *sc.last))
		if err != nil {
			return response, internal(err, "Failed to get the positions")
		}
		for _, p := range positions {
			if g := byAccount[p.AccountID]; g != nil && !p.Quantity.IsZero() {
				g.assets[p.AssetID] = true
			}
		}
	}

	for _, key := range order {
		g := groups[key]
		summarize(g)
		response.Summaries = append(response.Summaries, g.proto)
	}
	sort.SliceStable(response.Summaries, func(i, j int) bool {
		a, _ := decimal.NewFromString(response.Summaries[i].MarketValue)
		b, _ := decimal.NewFromString(response.Summaries[j].MarketValue)
		if !a.Equal(b) {
			return a.GreaterThan(b)
		}
		return response.Summaries[i].Name < response.Summaries[j].Name
	})
	return response, nil
}

// summarize computes the figures of a summary from its snapshots
func summarize(g *summaryGroup) {
	var value, cash, cost, realized, income, fees, flows decimal.Decimal
	var lastDay time.Time
	for _, a := range g.snaps {
		realized, income, fees, flows = realized.Add(a.RealizedPnl), income.Add(a.Income), fees.Add(a.Fees), flows.Add(a.NetExternalFlow)
		if a.Date.Equal(g.last[a.AccountID]) {
			value, cash, cost = value.Add(a.MarketValue), cash.Add(a.Cash), cost.Add(a.CostBasis)
		}
		if a.Date.After(lastDay) {
			lastDay = a.Date
		}
	}
	p := g.proto
	p.MarketValue, p.Cash, p.CostBasis = amount(value), amount(cash), amount(cost)
	p.UnrealizedPnl = amount(value.Sub(cash).Sub(cost))
	p.RealizedPnl, p.Income, p.Fees, p.NetInvested = amount(realized), amount(income), amount(fees), amount(flows)
	p.PositionCount = int32(len(g.assets))
	p.Twr = "0"
	if g.first == nil {
		return
	}
	p.FirstDate, p.LastDate = dayString(*g.first), dayString(lastDay)
	// performance since the inception: the base is the day before the first snapshot (value 0)
	points, _, _ := dailyPoints(g.snaps, g.first.AddDate(0, 0, -1), lastDay)
	twr, _ := portfolio.TWR(points)
	p.Twr = rate(twr)
	if x, ok := portfolio.XIRR(portfolio.FlowsForXIRR(points)); ok {
		v := rate(x)
		p.Xirr = &v
	}
}
