package insights

import (
	"context"
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/analysis"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

// Builder loads the data of the analysis and evaluates the signals
type Builder struct {
	// Repository returns the portfolio storage (snapshots, catalog, closes)
	Repository func() repositories.Repository
	// Store returns the analysis storage (nil: analysis disabled)
	Store func() Repository
	// FX returns the exchange rates service (nil: no conversion of the benchmark closes)
	FX func() fx.Service
	// Notify delivers a notification (notifications.Notify by default)
	Notify func(userID uuid.UUID, notificationType string, data any)
	// Now returns the current time (replaced in tests)
	Now func() time.Time
}

// New returns a builder using the global repositories
func New() *Builder {
	return &Builder{Repository: repositories.R, Store: R, FX: fx.S, Notify: notifications.Notify, Now: time.Now}
}

func (b *Builder) store() Repository {
	if b == nil || b.Store == nil {
		return nil
	}
	return b.Store()
}

func (b *Builder) fx() fx.Service {
	if b.FX == nil {
		return nil
	}
	return b.FX()
}

// Context is the common data of a user analysis
type Context struct {
	UserID   uuid.UUID
	Accounts []uuid.UUID
	Base     string
	First    time.Time
	End      time.Time
	Catalog  repositories.Inputs
	Settings analysis.Settings
	// Benchmarks is the benchmark of each asset of the catalog (absent: none)
	Benchmarks map[uuid.UUID]portfolio.Asset
	// Empty: no snapshot yet
	Empty bool
}

// Load returns the context of a user analysis at a day (nil: the last snapshot day)
func (b *Builder) Load(ctx context.Context, userID uuid.UUID, accounts []uuid.UUID, day *time.Time) (Context, error) {
	c := Context{UserID: userID, Accounts: accounts, Settings: analysis.DefaultSettings(), Benchmarks: map[uuid.UUID]portfolio.Asset{}}
	repo := b.Repository()
	var err error
	if c.Base, err = repo.BaseCurrency(ctx, userID); err != nil {
		return c, err
	}
	first, err := repo.FirstSnapshotDate(ctx, userID)
	if err != nil {
		return c, err
	}
	last, err := repo.LastSnapshotDate(ctx, userID)
	if err != nil {
		return c, err
	}
	if first == nil || last == nil {
		c.Empty = true
		c.End = portfolio.Day(b.Now())
		if day != nil {
			c.End = portfolio.Day(*day)
		}
		return c, nil
	}
	c.First, c.End = portfolio.Day(*first), portfolio.Day(*last)
	if day != nil && day.Before(c.End) {
		c.End = portfolio.Day(*day)
	}
	if c.Catalog, err = repo.Catalog(ctx, userID); err != nil {
		return c, err
	}
	store := b.store()
	if store == nil {
		return c, nil
	}
	if c.Settings, err = store.Settings(ctx, userID); err != nil {
		return c, err
	}
	indices, err := store.BenchmarkIndices(ctx)
	if err != nil {
		return c, err
	}
	overrides, err := store.Overrides(ctx, userID)
	if err != nil {
		return c, err
	}
	c.Benchmarks = ResolveBenchmarks(c.Catalog.Assets, indices, overrides)
	return c, nil
}

// ResolveBenchmarks returns the benchmark of each asset: the override of the user, else the default index
func ResolveBenchmarks(assets, indices []portfolio.Asset, overrides map[uuid.UUID]uuid.UUID) map[uuid.UUID]portfolio.Asset {
	byID, bySymbol := map[uuid.UUID]portfolio.Asset{}, map[string]portfolio.Asset{}
	for _, i := range indices {
		byID[i.ID], bySymbol[i.Symbol] = i, i
	}
	out := map[uuid.UUID]portfolio.Asset{}
	for _, a := range assets {
		if id, ok := overrides[a.ID]; ok {
			if i, ok := byID[id]; ok {
				out[a.ID] = i
				continue
			}
		}
		if i, ok := bySymbol[analysis.DefaultBenchmarkSymbol(a)]; ok {
			out[a.ID] = i
		}
	}
	return out
}

func f64(d decimal.Decimal) float64 {
	v, _ := d.Float64()
	return v
}

// Input builds the analysis input of a period (base day excluded from the flows, see analysis.PeriodBase)
func (b *Builder) Input(ctx context.Context, c Context, period string) (analysis.PortfolioInput, error) {
	in := analysis.PortfolioInput{}
	if c.Empty {
		return in, nil
	}
	start, err := analysis.PeriodBase(period, c.End, c.First)
	if err != nil {
		return in, err
	}
	repo := b.Repository()
	filter := repositories.SnapshotFilter{UserID: c.UserID, AccountIDs: c.Accounts, From: start, To: c.End}
	positions, err := repo.PositionSnapshots(ctx, filter)
	if err != nil {
		return in, err
	}
	accounts, err := repo.AccountSnapshots(ctx, filter)
	if err != nil {
		return in, err
	}
	var days []time.Time
	for d := start; !d.After(c.End); d = d.AddDate(0, 0, 1) {
		days = append(days, d)
	}

	// total points, cash and the cash holdings at the end
	byDay := map[time.Time]*portfolio.Point{}
	accountTypes := map[uuid.UUID]string{}
	for _, a := range c.Catalog.Accounts {
		accountTypes[a.ID] = string(a.Type)
	}
	for _, a := range accounts {
		p := byDay[a.Date]
		if p == nil {
			p = &portfolio.Point{Date: a.Date}
			byDay[a.Date] = p
		}
		p.Value, p.Flow = p.Value.Add(a.MarketValue), p.Flow.Add(a.NetExternalFlow)
		if a.Date.Equal(c.End) && !a.Cash.IsZero() {
			in.Cash += f64(a.Cash)
			ccy := c.Base
			if len(a.CashByCurrency) == 1 {
				for k := range a.CashByCurrency {
					ccy = k
				}
			}
			in.Holdings = append(in.Holdings, analysis.Holding{AccountType: accountTypes[a.AccountID],
				AssetType: string(models.AssetCash), Currency: ccy, Value: f64(a.Cash)})
		}
	}
	in.Points = make([]portfolio.Point, len(days))
	for i, d := range days {
		if p := byDay[d]; p != nil {
			in.Points[i] = *p
		} else {
			in.Points[i] = portfolio.Point{Date: d}
		}
	}

	// positions per asset
	assets := map[uuid.UUID]portfolio.Asset{}
	for _, a := range c.Catalog.Assets {
		assets[a.ID] = a
	}
	perAsset := map[uuid.UUID]map[time.Time]analysis.Amounts{}
	for _, p := range positions {
		m := perAsset[p.AssetID]
		if m == nil {
			m = map[time.Time]analysis.Amounts{}
			perAsset[p.AssetID] = m
		}
		m[p.Date] = m[p.Date].Add(analysis.AmountsOf(p))
		if p.Date.Equal(c.End) && p.MarketValueBase.IsPositive() {
			a := assets[p.AssetID]
			ccy := p.PriceCurrency
			if ccy == "" {
				ccy = p.Currency
			}
			in.Holdings = append(in.Holdings, analysis.Holding{AssetID: p.AssetID.String(), AccountType: accountTypes[p.AccountID],
				AssetType: string(a.Type), Country: a.Country, Currency: ccy, Value: f64(p.MarketValueBase)})
		}
	}
	benchIDs := map[uuid.UUID]bool{}
	ids := make([]uuid.UUID, 0, len(perAsset))
	for id, m := range perAsset {
		if m[c.End].MarketValue <= 0 {
			continue
		}
		ids = append(ids, id)
		if bench, ok := c.Benchmarks[id]; ok {
			benchIDs[bench.ID] = true
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	prices, err := b.prices(ctx, c.Base, benchIDs, days)
	if err != nil {
		return in, err
	}
	for _, id := range ids {
		m := perAsset[id]
		asset, ok := assets[id]
		if !ok {
			asset = portfolio.Asset{ID: id, Type: models.AssetOther}
		}
		pi := analysis.PositionInput{Asset: asset, Points: analysis.PositionPoints(days, m), Start: m[start], End: m[c.End]}
		if bench, ok := c.Benchmarks[id]; ok && bench.ID != id {
			bench := bench
			pi.Benchmark, pi.BenchmarkPrices = &bench, prices[bench.ID]
		}
		in.Positions = append(in.Positions, pi)
	}

	if store := b.store(); store != nil {
		if in.Targets, err = store.Targets(ctx, c.UserID); err != nil {
			return in, err
		}
	}
	return in, nil
}

// prices returns the closes of assets converted into the base currency for each day (zero: unknown)
func (b *Builder) prices(ctx context.Context, base string, ids map[uuid.UUID]bool, days []time.Time) (map[uuid.UUID][]decimal.Decimal, error) {
	out := map[uuid.UUID][]decimal.Decimal{}
	if len(ids) == 0 || len(days) == 0 {
		return out, nil
	}
	list := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	repo := b.Repository()
	closes, err := repo.Closes(ctx, list, days[0].AddDate(0, 0, -10))
	if err != nil {
		return nil, err
	}
	market := portfolio.NewMarketData()
	currencies := map[string]bool{}
	for _, c := range closes {
		market.AddClose(c.AssetID, c.Date, c.Close, c.Currency)
		currencies[c.Currency] = true
	}
	if rates := b.fx(); rates != nil {
		for ccy := range currencies {
			if ccy == base || !portfolio.IsFiat(ccy) {
				continue
			}
			values, err := rates.Rates(ctx, ccy, base, days)
			if err != nil {
				zap.L().Warn("analysis: benchmark rates", zap.Error(err))
				continue
			}
			for day, r := range values {
				if d, err := time.Parse(portfolio.DateLayout, day); err == nil {
					market.AddRate(ccy, base, d, r)
				}
			}
		}
	}
	for _, id := range list {
		series := make([]decimal.Decimal, len(days))
		for i, d := range days {
			c, ccy, ok := market.Close(id, d)
			if !ok {
				continue
			}
			if ccy == "" || ccy == base {
				series[i] = c
				continue
			}
			if r, ok := market.Rate(ccy, base, d); ok {
				series[i] = c.Mul(r)
			}
		}
		out[id] = series
	}
	return out, nil
}

// AfterRecompute evaluates and stores the signals of a user (whole portfolio), and notifies the new critical
// signals when the user asked for it. It returns the number of signals.
func (b *Builder) AfterRecompute(ctx context.Context, userID uuid.UUID) int {
	store := b.store()
	if store == nil || b.Repository == nil || b.Repository() == nil {
		return 0
	}
	signals, err := b.evaluate(ctx, userID)
	if err != nil {
		zap.L().Error("analysis: evaluate signals", zap.String("user_id", userID.String()), zap.Error(err))
		return 0
	}
	return signals
}

func (b *Builder) evaluate(ctx context.Context, userID uuid.UUID) (int, error) {
	store := b.store()
	c, err := b.Load(ctx, userID, nil, nil)
	if err != nil {
		return 0, err
	}
	var signals []analysis.Signal
	if !c.Empty {
		in12, err := b.Input(ctx, c, analysis.Period1Y)
		if err != nil {
			return 0, err
		}
		in6, err := b.Input(ctx, c, analysis.Period6M)
		if err != nil {
			return 0, err
		}
		held := make([]uuid.UUID, 0, len(in12.Positions))
		for _, p := range in12.Positions {
			if p.End.MarketValue > 0 {
				held = append(held, p.Asset.ID)
			}
		}
		statuses, err := store.PriceStatuses(ctx, held)
		if err != nil {
			return 0, err
		}
		signals = analysis.Evaluate(analysis.RuleInput{Date: c.End, Settings: c.Settings,
			Positions12M: analysis.ComputePositions(in12, c.Settings), Positions6M: analysis.ComputePositions(in6, c.Settings),
			Portfolio: analysis.ComputePortfolio(in12, c.Settings), Prices: statuses})
	}
	previous, err := store.Signals(ctx, userID)
	if err != nil {
		return 0, err
	}
	signals, fresh := analysis.Reconcile(previous, signals, b.Now())
	if err := store.ReplaceSignals(ctx, userID, signals); err != nil {
		return 0, err
	}
	if c.Settings.NotifyCritical && b.Notify != nil {
		for _, s := range fresh {
			data := map[string]any{"rule": s.Rule, "severity": s.Severity, "title_key": s.TitleKey, "params": s.Params,
				"date": s.Date, "signal_id": s.ID}
			if s.AssetID != nil {
				data["asset_id"] = *s.AssetID
			}
			b.Notify(userID, models.NotificationAnalysisCritical, data)
		}
	}
	return len(signals), nil
}
