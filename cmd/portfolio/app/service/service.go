// Package service implements the PortfolioService gRPC server. Every chart reads the daily snapshots computed by
// the worker; only the tax report replays the history on demand (in EUR).
package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/insights"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/worker"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Errors returned to the clients (translated by the api)
var (
	ErrUserInvalid        = errors.New("user-id-invalid")
	ErrDateInvalid        = errors.New("date-invalid")
	ErrGroupInvalid       = errors.New("group-by-invalid")
	ErrGranularityInvalid = errors.New("granularity-invalid")
	ErrYearInvalid        = errors.New("tax-year-invalid")
	ErrBenchmarkInvalid   = errors.New("benchmark-invalid")
	ErrBrokerInvalid      = errors.New("broker-invalid")
)

const (
	amountDecimals  = 8
	percentDecimals = 2
	returnDecimals  = 6
	// defaultTopFlop is the number of positions of the top and of the flop
	defaultTopFlop = 5
	maxTopFlop     = 50
	// cashKey is the key of the cash in the allocations and series
	cashKey = "cash"
	// noCountryKey is the country group of the assets without country (crypto-assets, unknown)
	noCountryKey = "none"
)

// Group keys
const (
	GroupTotal      = "total"
	GroupAccount    = "account"
	GroupAsset      = "asset"
	GroupAssetClass = "asset_class"
	GroupCurrency   = "currency"
	// GroupCountry groups by the country of the assets (noCountryKey: crypto-assets and unknown, cashKey: cash)
	GroupCountry = "country"
)

// Service implements portfoliopb.PortfolioServiceServer
type Service struct {
	portfoliopb.UnimplementedPortfolioServiceServer
	// Engine is woken up by the refresh requests (nil: no wake up)
	Engine *worker.Engine
	// FX converts the benchmark closes and the tax reports (nil: fx.S())
	FX func() fx.Service
	// Now returns the current time (replaced in tests)
	Now func() time.Time
	// Insights builds the portfolio analysis (nil: insights.New())
	Insights *insights.Builder
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) fx() fx.Service {
	if s.FX != nil {
		return s.FX()
	}
	return fx.S()
}

func internal(err error, message string) error {
	zap.L().Error(message, zap.Error(err))
	return status.Error(codes.Internal, message)
}

func invalid(err error) error {
	return status.Error(codes.InvalidArgument, err.Error())
}

func amount(d decimal.Decimal) string {
	return d.Round(amountDecimals).String()
}

func rate(f float64) string {
	return decimal.NewFromFloat(f).Round(returnDecimals).String()
}

// percent returns part / total in % (2 decimals), 0 when total is not positive
func percent(part, total decimal.Decimal) string {
	if !total.IsPositive() {
		return "0"
	}
	return part.Mul(decimal.NewFromInt(100)).Div(total).Round(percentDecimals).String()
}

// assetLabel is the label of an asset in the groups: "SYMBOL · Name" (the symbol alone when the name repeats it)
func assetLabel(a portfolio.Asset) string {
	if a.Name == "" || strings.EqualFold(a.Name, a.Symbol) {
		return a.Symbol
	}
	return a.Symbol + AssetLabelSeparator + a.Name
}

// AssetLabelSeparator separates the symbol and the name in an asset label
const AssetLabelSeparator = " · "

func dayString(t time.Time) string {
	return t.Format(portfolio.DateLayout)
}

func parseUser(id string) (uuid.UUID, error) {
	userID, err := uuid.Parse(id)
	if err != nil || userID == uuid.Nil {
		return uuid.Nil, invalid(ErrUserInvalid)
	}
	return userID, nil
}

func parseAccounts(ids []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		accountID, err := uuid.Parse(id)
		if err != nil {
			return nil, invalid(models.ErrAccountInvalid)
		}
		out = append(out, accountID)
	}
	return out, nil
}

// parseDay parses an optional day (nil when empty)
func parseDay(value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	day, err := models.ParseDay(value)
	if err != nil {
		return nil, invalid(ErrDateInvalid)
	}
	return &day, nil
}

// scope is the common context of a read: user, accounts filter, base currency, snapshots bounds
type scope struct {
	userID   uuid.UUID
	accounts []uuid.UUID
	base     string
	first    *time.Time
	last     *time.Time
	catalog  repositories.Inputs
}

func (sc scope) filter(from, to time.Time) repositories.SnapshotFilter {
	return repositories.SnapshotFilter{UserID: sc.userID, AccountIDs: sc.accounts, From: from, To: to}
}

func (sc scope) empty() bool {
	return sc.first == nil || sc.last == nil
}

func (sc scope) asset(id uuid.UUID) portfolio.Asset {
	for _, a := range sc.catalog.Assets {
		if a.ID == id {
			return a
		}
	}
	return portfolio.Asset{ID: id, Type: models.AssetOther}
}

// accountBroker returns the id and name of the broker of an account
func (sc scope) accountBroker(id uuid.UUID) (string, string) {
	for _, a := range sc.catalog.Accounts {
		if a.ID == id {
			return a.BrokerID.String(), a.BrokerName
		}
	}
	return uuid.Nil.String(), ""
}

func (sc scope) accountName(id uuid.UUID) string {
	for _, a := range sc.catalog.Accounts {
		if a.ID == id {
			return a.Name
		}
	}
	return ""
}

// clamp returns day bounded by the snapshots (nil: the last day)
func (sc scope) clamp(day *time.Time) time.Time {
	if day == nil || day.After(*sc.last) {
		return *sc.last
	}
	return portfolio.Day(*day)
}

func (s *Service) scope(ctx context.Context, userID string, accountIDs []string, catalog bool, brokerIDs ...string) (scope, error) {
	var sc scope
	var err error
	if sc.userID, err = parseUser(userID); err != nil {
		return sc, err
	}
	if sc.accounts, err = parseAccounts(accountIDs); err != nil {
		return sc, err
	}
	brokers, err := parseBrokers(brokerIDs)
	if err != nil {
		return sc, err
	}
	repo := repositories.R()
	if len(brokers) > 0 {
		catalog = true
	}
	if sc.base, err = repo.BaseCurrency(ctx, sc.userID); err != nil {
		return sc, internal(err, "Failed to get the base currency")
	}
	if sc.first, err = repo.FirstSnapshotDate(ctx, sc.userID); err != nil {
		return sc, internal(err, "Failed to get the snapshots")
	}
	if sc.last, err = repo.LastSnapshotDate(ctx, sc.userID); err != nil {
		return sc, internal(err, "Failed to get the snapshots")
	}
	if catalog {
		if sc.catalog, err = repo.Catalog(ctx, sc.userID); err != nil {
			return sc, internal(err, "Failed to get the accounts and assets")
		}
	}
	if len(brokers) > 0 {
		sc.accounts = brokerAccounts(sc.catalog.Accounts, sc.accounts, brokers)
	}
	return sc, nil
}

// parseBrokers parses the broker ids of a filter
func parseBrokers(ids []string) (map[uuid.UUID]bool, error) {
	brokers := map[uuid.UUID]bool{}
	for _, id := range ids {
		brokerID, err := uuid.Parse(id)
		if err != nil {
			return nil, invalid(ErrBrokerInvalid)
		}
		brokers[brokerID] = true
	}
	return brokers, nil
}

// brokerAccounts restricts an account filter to the accounts of brokers (intersection with the requested accounts
// when any). No match yields a filter matching no account.
func brokerAccounts(accounts []portfolio.Account, requested []uuid.UUID, brokers map[uuid.UUID]bool) []uuid.UUID {
	wanted := map[uuid.UUID]bool{}
	for _, id := range requested {
		wanted[id] = true
	}
	result := []uuid.UUID{}
	for _, a := range accounts {
		if brokers[a.BrokerID] && (len(requested) == 0 || wanted[a.ID]) {
			result = append(result, a.ID)
		}
	}
	if len(result) == 0 {
		result = append(result, uuid.Nil)
	}
	return result
}

// GetStatus implements the GetStatus RPC method
func (s *Service) GetStatus(ctx context.Context, req *portfoliopb.GetStatusRequest) (*portfoliopb.GetStatusResponse, error) {
	sc, err := s.scope(ctx, req.GetUserId(), nil, false)
	if err != nil {
		return &portfoliopb.GetStatusResponse{}, err
	}
	pending, err := repositories.R().Pending(ctx, sc.userID)
	if err != nil {
		return &portfoliopb.GetStatusResponse{}, internal(err, "Failed to get the portfolio status")
	}
	response := &portfoliopb.GetStatusResponse{BaseCurrency: sc.base, Pending: pending}
	computedAt, err := repositories.R().ComputedAt(ctx, sc.userID)
	if err != nil {
		return &portfoliopb.GetStatusResponse{}, internal(err, "Failed to get the portfolio status")
	}
	if computedAt != nil {
		response.ComputedAt = computedAt.Format(time.RFC3339)
	}
	if sc.last != nil {
		response.AsOf = dayString(*sc.last)
	}
	return response, nil
}

// Refresh implements the Refresh RPC method: every account of the user is recomputed from its first transaction
func (s *Service) Refresh(ctx context.Context, req *portfoliopb.RefreshRequest) (*portfoliopb.RefreshResponse, error) {
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return &portfoliopb.RefreshResponse{}, err
	}
	if err := repositories.R().MarkUserDirty(ctx, userID); err != nil {
		return &portfoliopb.RefreshResponse{}, internal(err, "Failed to queue the portfolio recomputation")
	}
	if s.Engine != nil {
		s.Engine.Wake()
	}
	return &portfoliopb.RefreshResponse{Queued: true}, nil
}

// aggregate is the sum of position snapshots of an asset over several accounts
type aggregate struct {
	asset                                             portfolio.Asset
	quantity, costNative, costBase, value, unrealized decimal.Decimal
	realized, income, fees                            decimal.Decimal
	currency, priceCurrency                           string
	price                                             decimal.Decimal
	priced, mixedCurrency                             bool
	accounts                                          []*portfoliopb.PositionAccount
	firstAccountRow                                   bool
}

func (a *aggregate) add(p portfolio.PositionSnapshot, accountName string) {
	if !a.firstAccountRow {
		a.firstAccountRow = true
		a.currency, a.price, a.priceCurrency, a.priced = p.Currency, p.Price, p.PriceCurrency, p.Priced
	} else if a.currency != p.Currency {
		a.mixedCurrency = true
	}
	a.quantity = a.quantity.Add(p.Quantity)
	a.costNative = a.costNative.Add(p.CostBasis)
	a.costBase = a.costBase.Add(p.CostBasisBase)
	a.value = a.value.Add(p.MarketValueBase)
	a.unrealized = a.unrealized.Add(p.UnrealizedBase)
	a.realized = a.realized.Add(p.RealizedBase)
	a.income = a.income.Add(p.IncomeBase)
	a.fees = a.fees.Add(p.FeesBase)
	a.priced = a.priced && p.Priced
	if p.Quantity.IsZero() {
		return
	}
	a.accounts = append(a.accounts, &portfoliopb.PositionAccount{
		AccountId: p.AccountID.String(), AccountName: accountName, Quantity: p.Quantity.String(),
		AverageCost: amount(p.AverageCost), CostBasis: amount(p.CostBasisBase), MarketValue: amount(p.MarketValueBase),
	})
}

func (a *aggregate) proto(totalValue decimal.Decimal) *portfoliopb.Position {
	p := &portfoliopb.Position{
		AssetId: a.asset.ID.String(), Symbol: a.asset.Symbol, Name: a.asset.Name, AssetType: string(a.asset.Type),
		Quantity: a.quantity.String(), CostBasis: amount(a.costBase), Price: amount(a.price),
		PriceCurrency: a.priceCurrency, Priced: a.priced, MarketValue: amount(a.value),
		UnrealizedPnl: amount(a.unrealized), UnrealizedPnlPercent: percent(a.unrealized, a.costBase),
		RealizedPnl: amount(a.realized), Income: amount(a.income), Fees: amount(a.fees),
		Weight: percent(a.value, totalValue), Accounts: a.accounts,
	}
	if p.Accounts == nil {
		p.Accounts = []*portfoliopb.PositionAccount{}
	}
	if a.quantity.IsPositive() {
		p.AverageCostBase = amount(a.costBase.Div(a.quantity))
		if !a.mixedCurrency {
			p.Currency = a.currency
			p.AverageCost = amount(a.costNative.Div(a.quantity))
			p.CostBasisNative = amount(a.costNative)
		}
	}
	return p
}

// aggregatePositions sums the snapshots per asset (in the order of the first appearance)
func aggregatePositions(sc scope, rows []portfolio.PositionSnapshot) ([]*aggregate, decimal.Decimal) {
	byAsset := map[uuid.UUID]*aggregate{}
	var order []*aggregate
	total := decimal.Zero
	for _, p := range rows {
		a := byAsset[p.AssetID]
		if a == nil {
			a = &aggregate{asset: sc.asset(p.AssetID), priced: true}
			byAsset[p.AssetID] = a
			order = append(order, a)
		}
		a.add(p, sc.accountName(p.AccountID))
		total = total.Add(p.MarketValueBase)
	}
	return order, total
}

// GetPositions implements the GetPositions RPC method: the positions held at a day (default: the last snapshot)
func (s *Service) GetPositions(ctx context.Context, req *portfoliopb.GetPositionsRequest) (*portfoliopb.GetPositionsResponse, error) {
	response := &portfoliopb.GetPositionsResponse{Positions: []*portfoliopb.Position{}, Totals: &portfoliopb.PositionTotals{}}
	day, err := parseDay(req.GetDate())
	if err != nil {
		return response, err
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), true, req.GetBrokerIds()...)
	if err != nil {
		return response, err
	}
	response.BaseCurrency = sc.base
	if sc.empty() || (day != nil && day.Before(*sc.first)) {
		return response, nil
	}
	date := sc.clamp(day)
	response.Date = dayString(date)
	repo := repositories.R()
	rows, err := repo.PositionSnapshots(ctx, sc.filter(date, date))
	if err != nil {
		return response, internal(err, "Failed to get the positions")
	}
	held := make([]portfolio.PositionSnapshot, 0, len(rows))
	for _, p := range rows {
		if !p.Quantity.IsZero() {
			held = append(held, p)
		}
	}
	aggregates, total := aggregatePositions(sc, held)
	sort.SliceStable(aggregates, func(i, j int) bool { return aggregates[i].value.GreaterThan(aggregates[j].value) })
	unrealized := decimal.Zero
	for _, a := range aggregates {
		response.Positions = append(response.Positions, a.proto(total))
		unrealized = unrealized.Add(a.unrealized)
	}

	// account totals: value and cash of the day, cumulative realized P&L, income and fees
	accounts, err := repo.AccountSnapshots(ctx, sc.filter(time.Time{}, date))
	if err != nil {
		return response, internal(err, "Failed to get the account snapshots")
	}
	var value, cash, cost, realized, income, fees decimal.Decimal
	for _, a := range accounts {
		realized, income, fees = realized.Add(a.RealizedPnl), income.Add(a.Income), fees.Add(a.Fees)
		if a.Date.Equal(date) {
			value, cash, cost = value.Add(a.MarketValue), cash.Add(a.Cash), cost.Add(a.CostBasis)
		}
	}
	response.Totals = &portfoliopb.PositionTotals{MarketValue: amount(value), Cash: amount(cash), CostBasis: amount(cost),
		UnrealizedPnl: amount(unrealized), RealizedPnl: amount(realized), Income: amount(income), Fees: amount(fees)}
	return response, nil
}

// GetAssetPosition implements the GetAssetPosition RPC method: the last position of an asset and its PRU history
func (s *Service) GetAssetPosition(ctx context.Context, req *portfoliopb.GetAssetPositionRequest) (*portfoliopb.GetAssetPositionResponse, error) {
	response := &portfoliopb.GetAssetPositionResponse{History: []*portfoliopb.CostPoint{}}
	assetID, err := uuid.Parse(req.GetAssetId())
	if err != nil {
		return response, invalid(models.ErrAssetInvalid)
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), true)
	if err != nil {
		return response, err
	}
	response.BaseCurrency = sc.base
	filter := sc.filter(time.Time{}, time.Time{})
	filter.AssetID = assetID
	rows, err := repositories.R().PositionSnapshots(ctx, filter)
	if err != nil {
		return response, internal(err, "Failed to get the position")
	}
	if len(rows) == 0 {
		return response, status.Error(codes.NotFound, models.ErrAssetNotFound.Error())
	}

	// History: one aggregate per day, a point when the quantity or the PRU changes, and the last day
	var points []*portfoliopb.CostPoint
	var lastQty, lastPRU string
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows) && rows[j].Date.Equal(rows[i].Date) {
			j++
		}
		aggs, _ := aggregatePositions(sc, rows[i:j])
		a := aggs[0]
		pru, pruBase := decimal.Zero, decimal.Zero
		if a.quantity.IsPositive() {
			pruBase = a.costBase.Div(a.quantity)
			pru = a.costNative.Div(a.quantity)
		}
		point := &portfoliopb.CostPoint{Date: dayString(rows[i].Date), Quantity: a.quantity.String(),
			AverageCost: amount(pru), AverageCostBase: amount(pruBase), CostBasis: amount(a.costBase),
			Price: amount(a.price), MarketValue: amount(a.value)}
		if point.Quantity != lastQty || point.AverageCostBase != lastPRU || j == len(rows) {
			points = append(points, point)
			lastQty, lastPRU = point.Quantity, point.AverageCostBase
		}
		if j == len(rows) {
			response.Position = a.proto(a.value)
		}
		i = j
	}
	response.History = points
	return response, nil
}

// series accumulates the daily values of the groups of a series
type series struct {
	order  []string
	labels map[string]string
	values map[string]map[time.Time]decimal.Decimal
}

func newSeries() *series {
	return &series{labels: map[string]string{}, values: map[string]map[time.Time]decimal.Decimal{}}
}

func (s *series) add(key, label string, day time.Time, value decimal.Decimal) {
	if _, ok := s.values[key]; !ok {
		s.order = append(s.order, key)
		s.labels[key] = label
		s.values[key] = map[time.Time]decimal.Decimal{}
	}
	s.values[key][day] = s.values[key][day].Add(value)
}

func validGranularity(g string) (string, error) {
	switch strings.ToLower(g) {
	case "", portfolio.GranularityDay:
		return portfolio.GranularityDay, nil
	case portfolio.GranularityWeek, portfolio.GranularityMonth:
		return strings.ToLower(g), nil
	}
	return "", invalid(ErrGranularityInvalid)
}

// keep returns the indexes of the days kept by a granularity (the last day of each bucket)
func keep(days []time.Time, granularity string) []int {
	var out []int
	for i := range days {
		if i+1 == len(days) || !portfolio.BucketStart(days[i+1], granularity).Equal(portfolio.BucketStart(days[i], granularity)) {
			out = append(out, i)
		}
	}
	return out
}

// GetValueSeries implements the GetValueSeries RPC method: the value over time, in total or by account, asset
// class or currency (the cash is a group of its own)
func (s *Service) GetValueSeries(ctx context.Context, req *portfoliopb.GetValueSeriesRequest) (*portfoliopb.GetValueSeriesResponse, error) {
	response := &portfoliopb.GetValueSeriesResponse{Series: []*portfoliopb.Series{}}
	granularity, err := validGranularity(req.GetGranularity())
	if err != nil {
		return response, err
	}
	group := strings.ToLower(req.GetGroupBy())
	if group == "" {
		group = GroupTotal
	}
	if group != GroupTotal && group != GroupAccount && group != GroupAssetClass && group != GroupCurrency &&
		group != GroupCountry {
		return response, invalid(ErrGroupInvalid)
	}
	from, err := parseDay(req.GetFrom())
	if err != nil {
		return response, err
	}
	to, err := parseDay(req.GetTo())
	if err != nil {
		return response, err
	}
	if from != nil && to != nil && from.After(*to) {
		return response, invalid(ErrDateInvalid)
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), group != GroupTotal, req.GetBrokerIds()...)
	if err != nil {
		return response, err
	}
	response.BaseCurrency, response.GroupBy, response.Granularity = sc.base, group, granularity
	if sc.empty() {
		return response, nil
	}
	end := sc.clamp(to)
	start := *sc.first
	if from != nil && from.After(start) {
		start = portfolio.Day(*from)
	}
	if start.After(end) {
		return response, nil
	}
	response.From, response.To = dayString(start), dayString(end)
	repo := repositories.R()
	// the whole history is read for the cumulative net external flows
	accounts, err := repo.AccountSnapshots(ctx, sc.filter(time.Time{}, end))
	if err != nil {
		return response, internal(err, "Failed to get the account snapshots")
	}
	var days []time.Time
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		days = append(days, d)
	}
	kept := keep(days, granularity)

	if group == GroupTotal {
		type total struct{ value, cost, flow decimal.Decimal }
		byDay := map[time.Time]*total{}
		for _, a := range accounts {
			t := byDay[a.Date]
			if t == nil {
				t = &total{}
				byDay[a.Date] = t
			}
			t.value, t.cost, t.flow = t.value.Add(a.MarketValue), t.cost.Add(a.CostBasis), t.flow.Add(a.NetExternalFlow)
		}
		invested := decimal.Zero
		for d := *sc.first; d.Before(start); d = d.AddDate(0, 0, 1) {
			if t := byDay[d]; t != nil {
				invested = invested.Add(t.flow)
			}
		}
		cumulative := make([]decimal.Decimal, len(days))
		for i, d := range days {
			if t := byDay[d]; t != nil {
				invested = invested.Add(t.flow)
			}
			cumulative[i] = invested
		}
		out := &portfoliopb.Series{Key: GroupTotal, Label: GroupTotal, Points: []*portfoliopb.SeriesPoint{}}
		for _, i := range kept {
			t := byDay[days[i]]
			if t == nil {
				t = &total{}
			}
			out.Points = append(out.Points, &portfoliopb.SeriesPoint{Date: dayString(days[i]), Value: amount(t.value),
				CostBasis: amount(t.cost), NetInvested: amount(cumulative[i])})
		}
		response.Series = append(response.Series, out)
		return response, nil
	}

	acc := newSeries()
	if group == GroupAccount {
		for _, a := range accounts {
			if !a.Date.Before(start) {
				acc.add(a.AccountID.String(), sc.accountName(a.AccountID), a.Date, a.MarketValue)
			}
		}
	} else {
		positions, err := repo.PositionSnapshots(ctx, sc.filter(start, end))
		if err != nil {
			return response, internal(err, "Failed to get the position snapshots")
		}
		for _, p := range positions {
			if p.Quantity.IsZero() {
				continue
			}
			switch group {
			case GroupAssetClass:
				t := string(sc.asset(p.AssetID).Type)
				acc.add(t, t, p.Date, p.MarketValueBase)
			case GroupCountry:
				c := countryKey(sc.asset(p.AssetID))
				acc.add(c, c, p.Date, p.MarketValueBase)
			default:
				acc.add(p.PriceCurrency, p.PriceCurrency, p.Date, p.MarketValueBase)
			}
		}
		for _, a := range accounts {
			if a.Date.Before(start) || a.Cash.IsZero() {
				continue
			}
			key := cashKey
			if group == GroupCurrency {
				key = cashCurrency(a, sc.base)
			}
			acc.add(key, key, a.Date, a.Cash)
		}
	}
	for _, key := range acc.order {
		out := &portfoliopb.Series{Key: key, Label: acc.labels[key], Points: []*portfoliopb.SeriesPoint{}}
		for _, i := range kept {
			out.Points = append(out.Points, &portfoliopb.SeriesPoint{Date: dayString(days[i]), Value: amount(acc.values[key][days[i]])})
		}
		response.Series = append(response.Series, out)
	}
	return response, nil
}

// countryKey returns the country group of an asset: its country, noCountryKey for the crypto-assets and the
// assets without country, cashKey for a cash asset
func countryKey(a portfolio.Asset) string {
	switch {
	case a.Type == models.AssetCash:
		return cashKey
	case a.Type == models.AssetCrypto || a.Country == "":
		return noCountryKey
	}
	return a.Country
}

// cashCurrency returns the currency of the cash of an account snapshot (the base currency when it holds several)
func cashCurrency(a portfolio.AccountSnapshot, base string) string {
	if len(a.CashByCurrency) == 1 {
		for ccy := range a.CashByCurrency {
			return ccy
		}
	}
	return base
}

// GetAllocation implements the GetAllocation RPC method: the split of the value at a day
func (s *Service) GetAllocation(ctx context.Context, req *portfoliopb.GetAllocationRequest) (*portfoliopb.GetAllocationResponse, error) {
	response := &portfoliopb.GetAllocationResponse{Items: []*portfoliopb.AllocationItem{}, Total: "0"}
	group := strings.ToLower(req.GetGroupBy())
	if group == "" {
		group = GroupAsset
	}
	if group != GroupAsset && group != GroupAccount && group != GroupAssetClass && group != GroupCurrency &&
		group != GroupCountry && group != GroupBroker {
		return response, invalid(ErrGroupInvalid)
	}
	day, err := parseDay(req.GetDate())
	if err != nil {
		return response, err
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), true, req.GetBrokerIds()...)
	if err != nil {
		return response, err
	}
	response.BaseCurrency, response.GroupBy = sc.base, group
	if sc.empty() || (day != nil && day.Before(*sc.first)) {
		return response, nil
	}
	date := sc.clamp(day)
	response.Date = dayString(date)
	repo := repositories.R()
	accounts, err := repo.AccountSnapshots(ctx, sc.filter(date, date))
	if err != nil {
		return response, internal(err, "Failed to get the account snapshots")
	}
	acc := newSeries()
	switch group {
	case GroupAccount:
		for _, a := range accounts {
			acc.add(a.AccountID.String(), sc.accountName(a.AccountID), date, a.MarketValue)
		}
	case GroupBroker:
		for _, a := range accounts {
			id, name := sc.accountBroker(a.AccountID)
			acc.add(id, name, date, a.MarketValue)
		}
	default:
		positions, err := repo.PositionSnapshots(ctx, sc.filter(date, date))
		if err != nil {
			return response, internal(err, "Failed to get the position snapshots")
		}
		for _, p := range positions {
			if p.Quantity.IsZero() {
				continue
			}
			switch group {
			case GroupAsset:
				a := sc.asset(p.AssetID)
				acc.add(a.ID.String(), assetLabel(a), date, p.MarketValueBase)
			case GroupAssetClass:
				t := string(sc.asset(p.AssetID).Type)
				acc.add(t, t, date, p.MarketValueBase)
			case GroupCountry:
				c := countryKey(sc.asset(p.AssetID))
				acc.add(c, c, date, p.MarketValueBase)
			default:
				acc.add(p.PriceCurrency, p.PriceCurrency, date, p.MarketValueBase)
			}
		}
		for _, a := range accounts {
			if a.Cash.IsZero() {
				continue
			}
			key := cashKey
			if group == GroupCurrency {
				key = cashCurrency(a, sc.base)
			}
			acc.add(key, key, date, a.Cash)
		}
	}
	total := decimal.Zero
	for _, key := range acc.order {
		total = total.Add(acc.values[key][date])
	}
	for _, key := range acc.order {
		v := acc.values[key][date]
		response.Items = append(response.Items, &portfoliopb.AllocationItem{Key: key, Label: acc.labels[key],
			Value: amount(v), Weight: percent(v, total)})
	}
	sort.SliceStable(response.Items, func(i, j int) bool {
		a, _ := decimal.NewFromString(response.Items[i].Value)
		b, _ := decimal.NewFromString(response.Items[j].Value)
		return a.GreaterThan(b)
	})
	response.Total = amount(total)
	return response, nil
}

// period resolves the period of a request against the snapshots
func period(sc scope, name, from, to string) (time.Time, time.Time, error) {
	fromDay, err := parseDay(from)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	toDay, err := parseDay(to)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if name == "" {
		name = portfolio.PeriodAll
		if fromDay != nil || toDay != nil {
			name = portfolio.PeriodCustom
		}
	}
	if strings.EqualFold(name, portfolio.PeriodCustom) && fromDay == nil {
		fromDay = sc.first
	}
	base, end, err := portfolio.PeriodRange(name, fromDay, toDay, *sc.first, *sc.last)
	if err != nil {
		return time.Time{}, time.Time{}, invalid(err)
	}
	return base, end, nil
}

// dailyPoints sums the account snapshots per day between base and end (days without snapshot are worth 0)
func dailyPoints(accounts []portfolio.AccountSnapshot, base, end time.Time) ([]portfolio.Point, decimal.Decimal, decimal.Decimal) {
	byDay := map[time.Time]*portfolio.Point{}
	income, fees := decimal.Zero, decimal.Zero
	for _, a := range accounts {
		p := byDay[a.Date]
		if p == nil {
			p = &portfolio.Point{Date: a.Date}
			byDay[a.Date] = p
		}
		p.Value, p.Flow = p.Value.Add(a.MarketValue), p.Flow.Add(a.NetExternalFlow)
		if a.Date.After(base) {
			income, fees = income.Add(a.Income), fees.Add(a.Fees)
		}
	}
	var points []portfolio.Point
	for d := base; !d.After(end); d = d.AddDate(0, 0, 1) {
		if p := byDay[d]; p != nil {
			points = append(points, *p)
		} else {
			points = append(points, portfolio.Point{Date: d})
		}
	}
	return points, income, fees
}

// GetPerformance implements the GetPerformance RPC method: TWR, XIRR and the comparison with a benchmark over a
// period (returns are fractions: 0.1 = 10 %)
func (s *Service) GetPerformance(ctx context.Context, req *portfoliopb.GetPerformanceRequest) (*portfoliopb.GetPerformanceResponse, error) {
	response := &portfoliopb.GetPerformanceResponse{Points: []*portfoliopb.PerformancePoint{}, Period: strings.ToUpper(req.GetPeriod())}
	granularity, err := validGranularity(req.GetGranularity())
	if err != nil {
		return response, err
	}
	var benchmarkID uuid.UUID
	if req.GetBenchmarkAssetId() != "" {
		if benchmarkID, err = uuid.Parse(req.GetBenchmarkAssetId()); err != nil {
			return response, invalid(ErrBenchmarkInvalid)
		}
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), false, req.GetBrokerIds()...)
	if err != nil {
		return response, err
	}
	response.BaseCurrency = sc.base
	if sc.empty() {
		return response, nil
	}
	base, end, err := period(sc, req.GetPeriod(), req.GetFrom(), req.GetTo())
	if err != nil {
		return response, err
	}
	if response.Period == "" {
		response.Period = portfolio.PeriodAll
	}
	response.From, response.To = dayString(base.AddDate(0, 0, 1)), dayString(end)
	repo := repositories.R()
	accounts, err := repo.AccountSnapshots(ctx, sc.filter(base, end))
	if err != nil {
		return response, internal(err, "Failed to get the account snapshots")
	}
	points, income, fees := dailyPoints(accounts, base, end)
	twr, cumulative := portfolio.TWR(points)
	netFlows := decimal.Zero
	invested := make([]decimal.Decimal, len(points))
	for i, p := range points {
		if i > 0 {
			netFlows = netFlows.Add(p.Flow)
		}
		invested[i] = points[0].Value.Add(netFlows)
	}
	startValue, endValue := points[0].Value, points[len(points)-1].Value
	response.StartValue, response.EndValue = amount(startValue), amount(endValue)
	response.NetFlows, response.Gain = amount(netFlows), amount(endValue.Sub(startValue).Sub(netFlows))
	response.Income, response.Fees = amount(income), amount(fees)
	response.Twr = rate(twr)
	if x, ok := portfolio.XIRR(portfolio.FlowsForXIRR(points)); ok {
		v := rate(x)
		response.Xirr = &v
	}

	var bench *portfolio.Benchmark
	if benchmarkID != uuid.Nil {
		b, info, err := s.benchmark(ctx, sc, benchmarkID, points)
		if err != nil {
			return response, err
		}
		bench = &b
		last := b.Values[len(b.Values)-1]
		response.Benchmark = &portfoliopb.Benchmark{AssetId: info.ID.String(), Symbol: info.Symbol, Name: info.Name,
			EndValue: amount(last), Twr: rate(b.TWR), Gain: amount(last.Sub(startValue).Sub(netFlows))}
		if b.XIRROK {
			v := rate(b.XIRR)
			response.Benchmark.Xirr = &v
		}
	}

	days := make([]time.Time, len(points))
	for i, p := range points {
		days[i] = p.Date
	}
	for _, i := range keep(days, granularity) {
		point := &portfoliopb.PerformancePoint{Date: dayString(days[i]), Value: amount(points[i].Value),
			NetInvested: amount(invested[i]), Twr: rate(cumulative[i])}
		if bench != nil {
			point.BenchmarkValue, point.BenchmarkTwr = amount(bench.Values[i]), rate(bench.Cumulative[i])
		}
		response.Points = append(response.Points, point)
	}
	return response, nil
}

// benchmark simulates the flows of the points invested in an asset (closes converted into the base currency)
func (s *Service) benchmark(ctx context.Context, sc scope, assetID uuid.UUID, points []portfolio.Point) (portfolio.Benchmark, portfolio.Asset, error) {
	repo := repositories.R()
	asset, found, err := repo.Asset(ctx, assetID)
	if err != nil {
		return portfolio.Benchmark{}, asset, internal(err, "Failed to get the benchmark")
	}
	if !found {
		return portfolio.Benchmark{}, asset, status.Error(codes.NotFound, models.ErrAssetNotFound.Error())
	}
	first, last := points[0].Date, points[len(points)-1].Date
	closes, err := repo.Closes(ctx, []uuid.UUID{assetID}, first.AddDate(0, 0, -10))
	if err != nil {
		return portfolio.Benchmark{}, asset, internal(err, "Failed to get the benchmark closes")
	}
	market := portfolio.NewMarketData()
	currencies := map[string]bool{}
	for _, c := range closes {
		market.AddClose(c.AssetID, c.Date, c.Close, c.Currency)
		currencies[c.Currency] = true
	}
	if rates := s.fx(); rates != nil {
		var days []time.Time
		for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
			days = append(days, d)
		}
		for ccy := range currencies {
			if ccy == sc.base || !portfolio.IsFiat(ccy) {
				continue
			}
			values, err := rates.Rates(ctx, ccy, sc.base, days)
			if err != nil {
				zap.L().Warn("portfolio: benchmark rates", zap.Error(err))
				continue
			}
			for day, r := range values {
				if d, err := time.Parse(portfolio.DateLayout, day); err == nil {
					market.AddRate(ccy, sc.base, d, r)
				}
			}
		}
	}
	prices := make([]decimal.Decimal, len(points))
	for i, p := range points {
		c, ccy, ok := market.Close(assetID, p.Date)
		if !ok {
			continue
		}
		if ccy == "" {
			ccy = asset.QuoteCurrency
		}
		if r, ok := market.Rate(ccy, sc.base, p.Date); ok || ccy == "" {
			if !ok {
				r = decimal.NewFromInt(1)
			}
			prices[i] = c.Mul(r)
		}
	}
	return portfolio.SimulateBenchmark(points, prices), asset, nil
}

// GetTopFlop implements the GetTopFlop RPC method: the positions which gained / lost the most over a period
// (change of the unrealized P&L, plus the realized P&L and the income of the period)
func (s *Service) GetTopFlop(ctx context.Context, req *portfoliopb.GetTopFlopRequest) (*portfoliopb.GetTopFlopResponse, error) {
	response := &portfoliopb.GetTopFlopResponse{Top: []*portfoliopb.Contribution{}, Flop: []*portfoliopb.Contribution{},
		Period: strings.ToUpper(req.GetPeriod())}
	limit := int(req.GetLimit())
	if limit <= 0 {
		limit = defaultTopFlop
	}
	if limit > maxTopFlop {
		limit = maxTopFlop
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), true, req.GetBrokerIds()...)
	if err != nil {
		return response, err
	}
	response.BaseCurrency = sc.base
	if sc.empty() {
		return response, nil
	}
	base, end, err := period(sc, req.GetPeriod(), req.GetFrom(), req.GetTo())
	if err != nil {
		return response, err
	}
	if response.Period == "" {
		response.Period = portfolio.PeriodAll
	}
	response.From, response.To = dayString(base.AddDate(0, 0, 1)), dayString(end)
	repo := repositories.R()
	startRows, err := repo.LatestPositions(ctx, sc.filter(time.Time{}, base))
	if err != nil {
		return response, internal(err, "Failed to get the position snapshots")
	}
	endRows, err := repo.LatestPositions(ctx, sc.filter(time.Time{}, end))
	if err != nil {
		return response, internal(err, "Failed to get the position snapshots")
	}
	type contribution struct {
		asset                                    portfolio.Asset
		unrealized, realized, income, value, ref decimal.Decimal
	}
	byAsset := map[uuid.UUID]*contribution{}
	get := func(id uuid.UUID) *contribution {
		c := byAsset[id]
		if c == nil {
			c = &contribution{asset: sc.asset(id)}
			byAsset[id] = c
		}
		return c
	}
	for _, p := range startRows {
		c := get(p.AssetID)
		c.unrealized = c.unrealized.Sub(p.UnrealizedBase)
		c.realized = c.realized.Sub(p.RealizedBase)
		c.income = c.income.Sub(p.IncomeBase)
		if p.Date.Equal(base) {
			c.ref = c.ref.Add(p.MarketValueBase)
		}
	}
	for _, p := range endRows {
		c := get(p.AssetID)
		c.unrealized = c.unrealized.Add(p.UnrealizedBase)
		c.realized = c.realized.Add(p.RealizedBase)
		c.income = c.income.Add(p.IncomeBase)
		if p.Date.Equal(end) {
			c.value = c.value.Add(p.MarketValueBase)
		}
		if !p.Date.After(base) {
			continue
		}
		// a position opened during the period: its return is measured against its cost basis
		if c.ref.IsZero() {
			c.ref = c.ref.Add(p.CostBasisBase)
		}
	}
	var list []*portfoliopb.Contribution
	var gains []decimal.Decimal
	for _, c := range byAsset {
		gain := c.unrealized.Add(c.realized).Add(c.income)
		if gain.IsZero() {
			continue
		}
		list = append(list, &portfoliopb.Contribution{AssetId: c.asset.ID.String(), Symbol: c.asset.Symbol,
			Name: c.asset.Name, AssetType: string(c.asset.Type), Gain: amount(gain), UnrealizedChange: amount(c.unrealized),
			RealizedPnl: amount(c.realized), Income: amount(c.income), MarketValue: amount(c.value),
			GainPercent: percent(gain, c.ref)})
		gains = append(gains, gain)
	}
	idx := make([]int, len(list))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		if !gains[idx[a]].Equal(gains[idx[b]]) {
			return gains[idx[a]].GreaterThan(gains[idx[b]])
		}
		return list[idx[a]].Symbol < list[idx[b]].Symbol
	})
	for _, i := range idx {
		if gains[i].IsPositive() && len(response.Top) < limit {
			response.Top = append(response.Top, list[i])
		}
	}
	for k := len(idx) - 1; k >= 0; k-- {
		if i := idx[k]; gains[i].IsNegative() && len(response.Flop) < limit {
			response.Flop = append(response.Flop, list[i])
		}
	}
	return response, nil
}

// GetIncome implements the GetIncome RPC method: dividends, interest and staking rewards per month
// (default: the last 12 months)
func (s *Service) GetIncome(ctx context.Context, req *portfoliopb.GetIncomeRequest) (*portfoliopb.GetIncomeResponse, error) {
	response := &portfoliopb.GetIncomeResponse{Months: []*portfoliopb.IncomeMonth{}}
	from, err := parseDay(req.GetFrom())
	if err != nil {
		return response, err
	}
	to, err := parseDay(req.GetTo())
	if err != nil {
		return response, err
	}
	if from != nil && to != nil && from.After(*to) {
		return response, invalid(ErrDateInvalid)
	}
	sc, err := s.scope(ctx, req.GetUserId(), req.GetAccountIds(), false, req.GetBrokerIds()...)
	if err != nil {
		return response, err
	}
	response.BaseCurrency = sc.base
	end := portfolio.Day(s.now())
	if to != nil {
		end = portfolio.Day(*to)
	}
	start := portfolio.BucketStart(end, portfolio.GranularityMonth).AddDate(0, -11, 0)
	if from != nil {
		start = portfolio.Day(*from)
	}
	response.From, response.To = dayString(start), dayString(end)
	accounts, err := repositories.R().AccountSnapshots(ctx, sc.filter(start, end))
	if err != nil {
		return response, internal(err, "Failed to get the account snapshots")
	}
	type month struct{ dividends, interest, staking decimal.Decimal }
	months := map[string]*month{}
	total := &month{}
	for _, a := range accounts {
		key := a.Date.Format("2006-01")
		m := months[key]
		if m == nil {
			m = &month{}
			months[key] = m
		}
		m.dividends, m.interest, m.staking = m.dividends.Add(a.Dividends), m.interest.Add(a.Interest), m.staking.Add(a.Staking)
		total.dividends, total.interest, total.staking = total.dividends.Add(a.Dividends), total.interest.Add(a.Interest), total.staking.Add(a.Staking)
	}
	toProto := func(key string, m *month) *portfoliopb.IncomeMonth {
		return &portfoliopb.IncomeMonth{Month: key, Dividends: amount(m.dividends), Interest: amount(m.interest),
			Staking: amount(m.staking), Total: amount(m.dividends.Add(m.interest).Add(m.staking))}
	}
	for m := portfolio.BucketStart(start, portfolio.GranularityMonth); !m.After(end); m = m.AddDate(0, 1, 0) {
		key := m.Format("2006-01")
		value := months[key]
		if value == nil {
			value = &month{}
		}
		response.Months = append(response.Months, toProto(key, value))
	}
	response.Totals = toProto("", total)
	return response, nil
}
