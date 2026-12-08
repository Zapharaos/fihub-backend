package portfolio

import (
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Market provides the closes of the assets and the exchange rates
type Market interface {
	// Close returns the close of an asset on a day (last known close on or before the day) and its currency.
	// ok is false when no close is known on or before the day.
	Close(assetID uuid.UUID, day time.Time) (close decimal.Decimal, currency string, ok bool)
	// Rate returns the rate converting 1 unit of from into to on a day (last known rate on or before the day,
	// else the first known one). ok is false when the pair is unknown.
	Rate(from, to string, day time.Time) (decimal.Decimal, bool)
}

// series is a daily time series looked up with the last known value
type series struct {
	days   []time.Time
	values []decimal.Decimal
	sorted bool
}

func (s *series) add(day time.Time, value decimal.Decimal) {
	s.days = append(s.days, Day(day))
	s.values = append(s.values, value)
	s.sorted = false
}

func (s *series) sort() {
	if s.sorted {
		return
	}
	idx := make([]int, len(s.days))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return s.days[idx[a]].Before(s.days[idx[b]]) })
	days := make([]time.Time, 0, len(idx))
	values := make([]decimal.Decimal, 0, len(idx))
	for _, i := range idx {
		// a day added twice keeps its last value
		if n := len(days); n > 0 && days[n-1].Equal(s.days[i]) {
			values[n-1] = s.values[i]
			continue
		}
		days = append(days, s.days[i])
		values = append(values, s.values[i])
	}
	s.days, s.values, s.sorted = days, values, true
}

// at returns the last value on or before day; with first, the first value when day precedes the series
func (s *series) at(day time.Time, first bool) (decimal.Decimal, bool) {
	if s == nil || len(s.days) == 0 {
		return decimal.Zero, false
	}
	s.sort()
	i := sort.Search(len(s.days), func(i int) bool { return s.days[i].After(day) })
	if i == 0 {
		if first {
			return s.values[0], true
		}
		return decimal.Zero, false
	}
	return s.values[i-1], true
}

// MarketData is an in-memory Market. Rates are resolved directly, through the inverse pair, through EUR
// (cross rate) or, for a currency which is a priced asset (e.g. USDT), through the close of that asset.
type MarketData struct {
	closes    map[uuid.UUID]*series
	currency  map[uuid.UUID]string
	rates     map[string]*series
	bySymbol  map[string]uuid.UUID
	crossBase string
}

// NewMarketData returns an empty MarketData
func NewMarketData() *MarketData {
	return &MarketData{
		closes:    map[uuid.UUID]*series{},
		currency:  map[uuid.UUID]string{},
		rates:     map[string]*series{},
		bySymbol:  map[string]uuid.UUID{},
		crossBase: "EUR",
	}
}

// AddClose adds the close of an asset on a day
func (m *MarketData) AddClose(assetID uuid.UUID, day time.Time, close decimal.Decimal, currency string) {
	s := m.closes[assetID]
	if s == nil {
		s = &series{}
		m.closes[assetID] = s
	}
	s.add(day, close)
	if currency != "" {
		m.currency[assetID] = strings.ToUpper(currency)
	}
}

// AddRate adds the rate converting 1 from into to on a day
func (m *MarketData) AddRate(from, to string, day time.Time, rate decimal.Decimal) {
	key := strings.ToUpper(from) + "/" + strings.ToUpper(to)
	s := m.rates[key]
	if s == nil {
		s = &series{}
		m.rates[key] = s
	}
	s.add(day, rate)
}

// MapSymbol declares that a currency code is the symbol of a priced asset (e.g. USDT): its rate is its close
func (m *MarketData) MapSymbol(symbol string, assetID uuid.UUID) {
	m.bySymbol[strings.ToUpper(symbol)] = assetID
}

// Close implements Market
func (m *MarketData) Close(assetID uuid.UUID, day time.Time) (decimal.Decimal, string, bool) {
	v, ok := m.closes[assetID].at(Day(day), false)
	return v, m.currency[assetID], ok
}

// Rate implements Market
func (m *MarketData) Rate(from, to string, day time.Time) (decimal.Decimal, bool) {
	return m.rate(strings.ToUpper(from), strings.ToUpper(to), Day(day), 2)
}

func (m *MarketData) rate(from, to string, day time.Time, depth int) (decimal.Decimal, bool) {
	if from == to {
		return decimal.NewFromInt(1), true
	}
	if v, ok := m.rates[from+"/"+to].at(day, true); ok && v.IsPositive() {
		return v, true
	}
	if v, ok := m.rates[to+"/"+from].at(day, true); ok && v.IsPositive() {
		return decimal.NewFromInt(1).Div(v), true
	}
	if depth <= 0 {
		return decimal.Zero, false
	}
	// cross rate through EUR (the ECB publishes every rate against EUR)
	if from != m.crossBase && to != m.crossBase {
		if a, ok := m.rate(from, m.crossBase, day, 0); ok {
			if b, ok := m.rate(m.crossBase, to, day, 0); ok {
				return a.Mul(b), true
			}
		}
	}
	// a currency which is a priced asset (stablecoins, crypto-assets used as quote currency)
	if id, ok := m.bySymbol[from]; ok {
		if c, ccy, ok := m.Close(id, day); ok && ccy != "" && ccy != from {
			if r, ok := m.rate(ccy, to, day, depth-1); ok {
				return c.Mul(r), true
			}
		}
	}
	if id, ok := m.bySymbol[to]; ok {
		if c, ccy, ok := m.Close(id, day); ok && c.IsPositive() && ccy != "" && ccy != to {
			if r, ok := m.rate(from, ccy, day, depth-1); ok {
				return r.Div(c), true
			}
		}
	}
	return decimal.Zero, false
}
