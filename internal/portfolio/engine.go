package portfolio

import (
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Config holds the static inputs of a run
type Config struct {
	// Base is the currency of every "Base" amount
	Base string
	// Accounts are the accounts of the transactions (a missing account does not track its cash)
	Accounts []Account
	// Assets are the assets of the transactions (a missing asset is of type other, without quote currency)
	Assets []Asset
	// Market provides the closes and the exchange rates
	Market Market
}

// PositionSnapshot is the state of a position (account, asset) at the end of a day
type PositionSnapshot struct {
	Date      time.Time
	AccountID uuid.UUID
	AssetID   uuid.UUID
	Quantity  decimal.Decimal
	// Currency is the currency of the cost basis: the quote currency of the asset, else the currency of its first transaction
	Currency        string
	CostBasis       decimal.Decimal // in Currency
	AverageCost     decimal.Decimal // PRU, in Currency
	CostBasisBase   decimal.Decimal // at the historical rates
	AverageCostBase decimal.Decimal // PRU in the base currency
	// Price is the close of the day (Priced) or, without any close, the last transaction unit price or the PRU
	Price           decimal.Decimal
	PriceCurrency   string
	Priced          bool
	MarketValue     decimal.Decimal // in PriceCurrency
	MarketValueBase decimal.Decimal
	UnrealizedBase  decimal.Decimal // MarketValueBase − CostBasisBase
	RealizedBase    decimal.Decimal // cumulative since the first transaction
	IncomeBase      decimal.Decimal // cumulative dividends, interest and staking rewards
	FeesBase        decimal.Decimal // cumulative fees
}

// AccountSnapshot is the state of an account at the end of a day (base currency). The flows, income, fees and
// realized P&L are the amounts of the day (not cumulative).
type AccountSnapshot struct {
	Date        time.Time
	AccountID   uuid.UUID
	MarketValue decimal.Decimal // positions + cash
	Cash        decimal.Decimal
	// CashByCurrency holds the cash balances in their own currency (accounts tracking their cash)
	CashByCurrency  map[string]decimal.Decimal
	CostBasis       decimal.Decimal
	NetExternalFlow decimal.Decimal // > 0: money brought into the account
	Income          decimal.Decimal // Dividends + Interest + Staking
	Dividends       decimal.Decimal
	Interest        decimal.Decimal
	Staking         decimal.Decimal
	Fees            decimal.Decimal
	RealizedPnl     decimal.Decimal
}

// Disposal is a sale (base currency amounts)
type Disposal struct {
	TxID      uuid.UUID
	Date      time.Time
	AccountID uuid.UUID
	AssetID   uuid.UUID
	Quantity  decimal.Decimal // quantity actually sold (capped to the quantity held)
	Currency  string          // currency of the sale (fiat or crypto-asset)
	Proceeds  decimal.Decimal // gross proceeds
	Fees      decimal.Decimal
	CostBasis decimal.Decimal // quantity × PRU
	// AverageCost is the PRU of the position before the sale
	AverageCost decimal.Decimal
	Realized    decimal.Decimal // Proceeds − Fees − CostBasis
	// CryptoPortfolioValue is the value of every crypto-asset held (all accounts) on the day, before the sale
	// (crypto-assets only, form 2086)
	CryptoPortfolioValue decimal.Decimal
}

// Acquisition is a purchase (or an unmatched incoming transfer with a declared price) of an asset, fees included
type Acquisition struct {
	TxID      uuid.UUID
	Date      time.Time
	AccountID uuid.UUID
	AssetID   uuid.UUID
	Currency  string
	Amount    decimal.Decimal // base currency, fees included
}

// IncomeEvent is a dividend, an interest or a staking reward (gross amount, base currency)
type IncomeEvent struct {
	TxID      uuid.UUID
	Date      time.Time
	AccountID uuid.UUID
	AssetID   uuid.UUID
	Type      models.TransactionType
	Amount    decimal.Decimal
	Fees      decimal.Decimal
}

// FlowTotals are the cumulative external flows of an account (base currency)
type FlowTotals struct {
	Inflows  decimal.Decimal
	Outflows decimal.Decimal
}

// Warning codes
const (
	WarnRateMissing  = "rate-missing"
	WarnOversold     = "oversold"
	WarnUnpriced     = "price-missing"
	WarnSplitNoQty   = "split-without-position"
	WarnSplitExceeds = "split-exceeds-position"
	WarnTransferCost = "transfer-without-cost"
)

// Warning is a data quality issue met during a run
type Warning struct {
	Code    string
	TxID    uuid.UUID
	AssetID uuid.UUID
	Detail  string
}

// Result is the output of a run
type Result struct {
	Positions    []PositionSnapshot
	Accounts     []AccountSnapshot
	Disposals    []Disposal
	Acquisitions []Acquisition
	Incomes      []IncomeEvent
	// Flows are the cumulative external flows per account up to the end of the run
	Flows    map[uuid.UUID]FlowTotals
	Warnings []Warning
}

type posKey struct{ account, asset uuid.UUID }

// position is the running state of a position (weighted average cost)
type position struct {
	key          posKey
	currency     string
	quantity     decimal.Decimal
	cost         decimal.Decimal // in currency
	costBase     decimal.Decimal
	realized     decimal.Decimal // base, cumulative
	income       decimal.Decimal // base, cumulative
	fees         decimal.Decimal // base, cumulative
	lastUnit     decimal.Decimal // last transaction unit price (valuation fallback)
	lastUnitCcy  string
	touchedOnDay bool
}

// relieve removes quantity at the average cost: it returns the quantity removed (capped to the quantity held) and
// the cost removed in the position currency and in the base currency. The PRU of the rest is unchanged.
//
//	relief = cost × removed / quantity      (everything when the whole position is removed, no rounding residue)
func (p *position) relieve(quantity decimal.Decimal) (removed, cost, costBase decimal.Decimal) {
	if !p.quantity.IsPositive() || !quantity.IsPositive() {
		return decimal.Zero, decimal.Zero, decimal.Zero
	}
	if quantity.GreaterThanOrEqual(p.quantity) {
		removed, cost, costBase = p.quantity, p.cost, p.costBase
		p.quantity, p.cost, p.costBase = decimal.Zero, decimal.Zero, decimal.Zero
		return removed, cost, costBase
	}
	cost = p.cost.Mul(quantity).Div(p.quantity)
	costBase = p.costBase.Mul(quantity).Div(p.quantity)
	p.quantity = p.quantity.Sub(quantity)
	p.cost = p.cost.Sub(cost)
	p.costBase = p.costBase.Sub(costBase)
	return quantity, cost, costBase
}

// peek returns the cost of quantity at the average cost without changing the position
func (p *position) peek(quantity decimal.Decimal) (cost, costBase decimal.Decimal) {
	if !p.quantity.IsPositive() || !quantity.IsPositive() {
		return decimal.Zero, decimal.Zero
	}
	if quantity.GreaterThanOrEqual(p.quantity) {
		return p.cost, p.costBase
	}
	return p.cost.Mul(quantity).Div(p.quantity), p.costBase.Mul(quantity).Div(p.quantity)
}

// accountDay holds the amounts of the day of an account
type accountDay struct {
	flow, dividends, interest, staking, fees, realized decimal.Decimal
}

// moved is the cost basis carried by a matched transfer
type moved struct {
	currency       string
	cost, costBase decimal.Decimal
}

type engine struct {
	cfg       Config
	accounts  map[uuid.UUID]Account
	assets    map[uuid.UUID]Asset
	positions map[posKey]*position
	keys      []posKey
	cash      map[uuid.UUID]map[string]decimal.Decimal
	days      map[uuid.UUID]*accountDay
	active    []uuid.UUID
	isActive  map[uuid.UUID]bool
	pairs     map[uuid.UUID]uuid.UUID // TRANSFER_OUT id <-> TRANSFER_IN id (both directions)
	txs       map[uuid.UUID]Tx
	carried   map[uuid.UUID]moved // keyed by the TRANSFER_IN id
	warned    map[string]bool
	result    Result
}

// Run replays the transactions and returns the daily snapshots of every day between from and to (inclusive),
// plus the disposals, acquisitions and incomes of the whole history up to to. The whole history is always
// replayed (the cost basis depends on it); from only limits the snapshots returned.
//
// Rules (weighted average cost, "PRU"):
//   - BUY: quantity += q; cost += gross + fee (fees are part of the acquisition cost)
//   - SELL: removes q at the PRU; realized = proceeds − fee − q × PRU; the PRU of the rest is unchanged. Selling
//     more than held is capped (proceeds and fee prorated) and reported (oversold). Selling everything resets the
//     position: a later buy starts a new PRU.
//   - SPLIT: quantity += q (Quantity is the number of shares received, or removed when negative: reverse split),
//     cost unchanged, so the PRU is divided (multiplied by a reverse split). A reverse split removing every held share
//     (or more) is ignored and reported (split-exceeds-position): the position never goes negative.
//   - TRANSFER_OUT / TRANSFER_IN: move the quantity AND the cost basis between accounts when they are matched
//     (same asset, other account, dates at most 3 days apart, received quantity between 98 % and 100 % of the
//     sent quantity: network fees). An unmatched TRANSFER_IN enters at its declared price, else at its market
//     value; an unmatched TRANSFER_OUT leaves at the PRU. No P&L is realized by a transfer. Transfers are external
//     flows of the account at market value (matched legs cancel out at portfolio level).
//   - STAKING_REWARD: quantity += q at its market value (or its declared price), which is income and cost
//   - DIVIDEND, INTEREST: income (gross amount; the fee field is treated as a fee / withholding)
//   - FEE: a cash fee (Price, else Fee); on a non cash asset with a quantity and no price, a fee paid in units
//     (quantity removed at the PRU, the cost removed is counted as fee)
//   - DEPOSIT / WITHDRAWAL: cash movements; on a non cash asset with a quantity they are unmatched transfers
//
// Cash and external flows (TWR, XIRR) depend on Account.TracksCash:
//   - tracked: the cash balance per currency is valued; external flows are the deposits and withdrawals
//     (and the transfers); buys and sells move cash; dividends and interest are credited to the cash;
//   - not tracked: no cash; every BUY (gross + fee) is an external inflow, every SELL (proceeds − fee) an external
//     outflow, every dividend / interest is paid out (outflow) and every cash fee is paid from outside (inflow);
//     deposits and withdrawals are ignored.
func Run(cfg Config, txs []Tx, from, to time.Time) Result {
	e := &engine{
		cfg:       cfg,
		accounts:  map[uuid.UUID]Account{},
		assets:    map[uuid.UUID]Asset{},
		positions: map[posKey]*position{},
		cash:      map[uuid.UUID]map[string]decimal.Decimal{},
		days:      map[uuid.UUID]*accountDay{},
		isActive:  map[uuid.UUID]bool{},
		txs:       map[uuid.UUID]Tx{},
		carried:   map[uuid.UUID]moved{},
		warned:    map[string]bool{},
		result:    Result{Flows: map[uuid.UUID]FlowTotals{}},
	}
	for _, a := range cfg.Accounts {
		e.accounts[a.ID] = a
	}
	for _, a := range cfg.Assets {
		e.assets[a.ID] = a
	}
	from, to = Day(from), Day(to)

	sorted := make([]Tx, 0, len(txs))
	for _, t := range txs {
		if !Day(t.Date).After(to) {
			sorted = append(sorted, t)
			e.txs[t.ID] = t
		}
	}
	SortTxs(sorted)
	if len(sorted) == 0 {
		return e.result
	}
	e.pairs = MatchTransfers(sorted)

	i := 0
	for d := Day(sorted[0].Date); !d.After(to); d = d.AddDate(0, 0, 1) {
		for _, p := range e.positions {
			p.touchedOnDay = false
		}
		for i < len(sorted) && Day(sorted[i].Date).Equal(d) {
			e.apply(sorted[i], d)
			i++
		}
		if !d.Before(from) {
			e.snapshot(d)
		}
		for _, id := range e.active {
			e.days[id] = &accountDay{}
		}
	}
	return e.result
}

func (e *engine) warn(code string, t Tx, detail string) {
	key := code + "|" + t.ID.String() + "|" + detail
	if e.warned[key] {
		return
	}
	e.warned[key] = true
	e.result.Warnings = append(e.result.Warnings, Warning{Code: code, TxID: t.ID, AssetID: t.AssetID, Detail: detail})
}

// conv converts an amount on a day (zero, with a warning, when the rate is unknown)
func (e *engine) conv(amount decimal.Decimal, from, to string, day time.Time, t Tx) decimal.Decimal {
	if amount.IsZero() || from == to || from == "" {
		return amount
	}
	rate, ok := e.cfg.Market.Rate(from, to, day)
	if !ok {
		e.warn(WarnRateMissing, t, from+"/"+to)
		return decimal.Zero
	}
	return amount.Mul(rate)
}

func (e *engine) account(id uuid.UUID) Account {
	if a, ok := e.accounts[id]; ok {
		return a
	}
	return Account{ID: id, Type: models.AccountTypeOther}
}

func (e *engine) asset(id uuid.UUID) Asset {
	if a, ok := e.assets[id]; ok {
		return a
	}
	return Asset{ID: id, Type: models.AssetOther}
}

func (e *engine) activate(accountID uuid.UUID) *accountDay {
	if !e.isActive[accountID] {
		e.isActive[accountID] = true
		e.active = append(e.active, accountID)
		sort.Slice(e.active, func(i, j int) bool { return e.active[i].String() < e.active[j].String() })
		e.days[accountID] = &accountDay{}
		e.cash[accountID] = map[string]decimal.Decimal{}
	}
	return e.days[accountID]
}

func (e *engine) position(t Tx) *position {
	k := posKey{t.AccountID, t.AssetID}
	p := e.positions[k]
	if p == nil {
		ccy := e.asset(t.AssetID).QuoteCurrency
		if ccy == "" {
			ccy = t.Currency
		}
		if ccy == "" {
			ccy = e.cfg.Base
		}
		p = &position{key: k, currency: ccy}
		e.positions[k] = p
		e.keys = append(e.keys, k)
	}
	p.touchedOnDay = true
	return p
}

// unitValue returns the unit value of a position on a day: the close, else the last transaction unit price,
// else the PRU (priced is false for the fallbacks)
func (e *engine) unitValue(p *position, day time.Time) (price decimal.Decimal, currency string, priced bool) {
	if c, ccy, ok := e.cfg.Market.Close(p.key.asset, day); ok {
		if ccy == "" {
			ccy = p.currency
		}
		return c, ccy, true
	}
	if p.lastUnit.IsPositive() {
		return p.lastUnit, p.lastUnitCcy, false
	}
	if p.quantity.IsPositive() {
		return p.cost.Div(p.quantity), p.currency, false
	}
	return decimal.Zero, p.currency, false
}

// valueBase returns the market value of quantity units of a position on a day, in the base currency
func (e *engine) valueBase(p *position, quantity decimal.Decimal, day time.Time, t Tx) decimal.Decimal {
	price, ccy, _ := e.unitValue(p, day)
	return e.conv(quantity.Mul(price), ccy, e.cfg.Base, day, t)
}

func (e *engine) addCash(accountID uuid.UUID, currency string, amount decimal.Decimal) {
	if amount.IsZero() {
		return
	}
	e.cash[accountID][currency] = e.cash[accountID][currency].Add(amount)
}

// debitCash pays amount from the cash of a tracked account. When the cash in that currency is not enough (the
// deposits were not recorded), the shortfall is an implicit deposit: an external inflow, so the cash never goes
// negative and the market value, net invested and performance stay meaningful.
func (e *engine) debitCash(accountID uuid.UUID, currency string, amount decimal.Decimal, day time.Time, t Tx) {
	if !amount.IsPositive() {
		e.addCash(accountID, currency, amount.Neg())
		return
	}
	available := decimal.Max(e.cash[accountID][currency], decimal.Zero)
	if shortfall := amount.Sub(available); shortfall.IsPositive() {
		e.addCash(accountID, currency, shortfall)
		e.flow(accountID, e.conv(shortfall, currency, e.cfg.Base, day, t))
	}
	e.addCash(accountID, currency, amount.Neg())
}

func (e *engine) flow(accountID uuid.UUID, amount decimal.Decimal) {
	if amount.IsZero() {
		return
	}
	e.days[accountID].flow = e.days[accountID].flow.Add(amount)
	totals := e.result.Flows[accountID]
	if amount.IsPositive() {
		totals.Inflows = totals.Inflows.Add(amount)
	} else {
		totals.Outflows = totals.Outflows.Sub(amount)
	}
	e.result.Flows[accountID] = totals
}

// apply replays a transaction on its day
func (e *engine) apply(t Tx, day time.Time) {
	acc := e.account(t.AccountID)
	asset := e.asset(t.AssetID)
	ad := e.activate(t.AccountID)
	base := e.cfg.Base
	tracks := acc.TracksCash()
	feeCcy := t.feeCurrency()
	feeBase := e.conv(t.Fee, feeCcy, base, day, t)

	typ := t.Type
	// a deposit / withdrawal of a security or crypto-asset is a transfer from / to outside the portfolio
	if (typ == models.DEPOSIT || typ == models.WITHDRAWAL) && t.Quantity.IsPositive() && !asset.isCashLike(t.Currency) &&
		asset.Type != models.AssetCash {
		if typ == models.DEPOSIT {
			typ = models.TransferIn
		} else {
			typ = models.TransferOut
		}
	}
	// a transfer of cash (e.g. between two bank accounts) moves the cash balance like a deposit / withdrawal
	if (typ == models.TransferIn || typ == models.TransferOut) && asset.Type == models.AssetCash {
		if typ == models.TransferIn {
			typ = models.DEPOSIT
		} else {
			typ = models.WITHDRAWAL
		}
	}

	switch typ {
	case models.BUY:
		if asset.isCashLike(t.Currency) {
			return
		}
		p := e.position(t)
		gross := t.gross()
		p.quantity = p.quantity.Add(t.Quantity)
		p.cost = p.cost.Add(e.conv(gross, t.Currency, p.currency, day, t)).Add(e.conv(t.Fee, feeCcy, p.currency, day, t))
		addBase := e.conv(gross, t.Currency, base, day, t).Add(feeBase)
		p.costBase = p.costBase.Add(addBase)
		p.fees = p.fees.Add(feeBase)
		if u := t.unitPrice(); u.IsPositive() {
			p.lastUnit, p.lastUnitCcy = u, t.Currency
		}
		ad.fees = ad.fees.Add(feeBase)
		if tracks {
			e.debitCash(t.AccountID, t.Currency, gross, day, t)
			e.debitCash(t.AccountID, feeCcy, t.Fee, day, t)
		} else {
			e.flow(t.AccountID, addBase)
		}
		e.result.Acquisitions = append(e.result.Acquisitions, Acquisition{TxID: t.ID, Date: day, AccountID: t.AccountID,
			AssetID: t.AssetID, Currency: t.Currency, Amount: addBase})

	case models.SELL:
		if asset.isCashLike(t.Currency) {
			return
		}
		p := e.position(t)
		gross := t.gross()
		cryptoValue := decimal.Zero
		if asset.Type == models.AssetCrypto {
			cryptoValue = e.cryptoValue(day, t)
		}
		held := p.quantity
		pruBase := decimal.Zero
		if held.IsPositive() {
			pruBase = p.costBase.Div(held)
		}
		sold, _, reliefBase := p.relieve(t.Quantity)
		if t.Quantity.GreaterThan(held) {
			e.warn(WarnOversold, t, held.String())
		}
		// proceeds and fee are prorated when the quantity sold is capped
		ratio := decimal.NewFromInt(1)
		if t.Quantity.IsPositive() && sold.LessThan(t.Quantity) {
			ratio = sold.Div(t.Quantity)
		}
		proceedsBase := e.conv(gross, t.Currency, base, day, t).Mul(ratio)
		saleFeeBase := feeBase.Mul(ratio)
		realized := proceedsBase.Sub(saleFeeBase).Sub(reliefBase)
		p.realized = p.realized.Add(realized)
		p.fees = p.fees.Add(saleFeeBase)
		if u := t.unitPrice(); u.IsPositive() {
			p.lastUnit, p.lastUnitCcy = u, t.Currency
		}
		ad.realized = ad.realized.Add(realized)
		ad.fees = ad.fees.Add(saleFeeBase)
		if tracks {
			e.addCash(t.AccountID, t.Currency, gross.Mul(ratio))
			e.addCash(t.AccountID, feeCcy, t.Fee.Mul(ratio).Neg())
		} else {
			e.flow(t.AccountID, proceedsBase.Sub(saleFeeBase).Neg())
		}
		e.result.Disposals = append(e.result.Disposals, Disposal{TxID: t.ID, Date: day, AccountID: t.AccountID,
			AssetID: t.AssetID, Quantity: sold, Currency: t.Currency, Proceeds: proceedsBase, Fees: saleFeeBase,
			CostBasis: reliefBase, AverageCost: pruBase, Realized: realized, CryptoPortfolioValue: cryptoValue})

	case models.SPLIT:
		p := e.position(t)
		if !p.quantity.IsPositive() {
			e.warn(WarnSplitNoQty, t, "")
			if t.Quantity.IsNegative() {
				break // nothing to remove
			}
		}
		q := t.Quantity
		if q.IsNegative() && q.Neg().GreaterThanOrEqual(p.quantity) {
			// a reverse split must leave shares (the cost basis would be orphaned): ignored and reported
			e.warn(WarnSplitExceeds, t, "")
			break
		}
		if p.quantity.IsPositive() && p.lastUnit.IsPositive() && !q.IsZero() {
			// the last traded unit price is divided by the split ratio (multiplied by a reverse split)
			p.lastUnit = p.lastUnit.Mul(p.quantity).Div(p.quantity.Add(q))
		}
		p.quantity = p.quantity.Add(q)

	case models.StakingReward:
		p := e.position(t)
		var value, valueBase decimal.Decimal
		if g := t.gross(); g.IsPositive() {
			value = e.conv(g, t.Currency, p.currency, day, t)
			valueBase = e.conv(g, t.Currency, base, day, t)
		} else {
			price, ccy, priced := e.unitValue(p, day)
			if !priced {
				e.warn(WarnUnpriced, t, "")
			}
			value = e.conv(t.Quantity.Mul(price), ccy, p.currency, day, t)
			valueBase = e.conv(t.Quantity.Mul(price), ccy, base, day, t)
		}
		p.quantity = p.quantity.Add(t.Quantity)
		p.cost = p.cost.Add(value)
		p.costBase = p.costBase.Add(valueBase)
		p.income = p.income.Add(valueBase)
		ad.staking = ad.staking.Add(valueBase)
		e.result.Incomes = append(e.result.Incomes, IncomeEvent{TxID: t.ID, Date: day, AccountID: t.AccountID,
			AssetID: t.AssetID, Type: models.StakingReward, Amount: valueBase})

	case models.DIVIDEND, models.INTEREST:
		amount := t.cashAmount(asset)
		amountBase := e.conv(amount, t.Currency, base, day, t)
		if !asset.isCashLike(t.Currency) {
			p := e.position(t)
			p.income = p.income.Add(amountBase)
			p.fees = p.fees.Add(feeBase)
		}
		if typ == models.DIVIDEND {
			ad.dividends = ad.dividends.Add(amountBase)
		} else {
			ad.interest = ad.interest.Add(amountBase)
		}
		ad.fees = ad.fees.Add(feeBase)
		if tracks {
			e.addCash(t.AccountID, t.Currency, amount)
			e.addCash(t.AccountID, feeCcy, t.Fee.Neg())
		} else {
			// paid out of the portfolio
			e.flow(t.AccountID, amountBase.Sub(feeBase).Neg())
		}
		e.result.Incomes = append(e.result.Incomes, IncomeEvent{TxID: t.ID, Date: day, AccountID: t.AccountID,
			AssetID: t.AssetID, Type: typ, Amount: amountBase, Fees: feeBase})

	case models.FEE:
		if !asset.isCashLike(t.Currency) && t.Quantity.IsPositive() && !t.gross().IsPositive() {
			// fee paid in units of the asset
			p := e.position(t)
			_, _, reliefBase := p.relieve(t.Quantity)
			p.fees = p.fees.Add(reliefBase)
			ad.fees = ad.fees.Add(reliefBase)
			return
		}
		amount, ccy := t.cashAmount(asset), t.Currency
		if !amount.IsPositive() {
			amount, ccy = t.Fee, feeCcy
		} else {
			amount = amount.Add(e.conv(t.Fee, feeCcy, t.Currency, day, t))
		}
		amountBase := e.conv(amount, ccy, base, day, t)
		if !asset.isCashLike(t.Currency) {
			p := e.position(t)
			p.fees = p.fees.Add(amountBase)
		}
		ad.fees = ad.fees.Add(amountBase)
		if tracks {
			e.addCash(t.AccountID, ccy, amount.Neg())
		} else {
			e.flow(t.AccountID, amountBase)
		}

	case models.DEPOSIT, models.WITHDRAWAL:
		if !tracks {
			return
		}
		amount := t.cashAmount(asset)
		amountBase := e.conv(amount, t.Currency, base, day, t)
		ad.fees = ad.fees.Add(feeBase)
		e.addCash(t.AccountID, feeCcy, t.Fee.Neg())
		if typ == models.DEPOSIT {
			e.addCash(t.AccountID, t.Currency, amount)
			e.flow(t.AccountID, amountBase)
		} else {
			e.addCash(t.AccountID, t.Currency, amount.Neg())
			e.flow(t.AccountID, amountBase.Neg())
		}

	case models.TransferOut:
		p := e.position(t)
		if t.Quantity.GreaterThan(p.quantity) {
			e.warn(WarnOversold, t, p.quantity.String())
		}
		valueOut := e.valueBase(p, decimal.Min(t.Quantity, decimal.Max(p.quantity, decimal.Zero)), day, t)
		removed, cost, costBase := p.relieve(t.Quantity)
		if inID, ok := e.pairs[t.ID]; ok {
			if _, done := e.carried[inID]; !done {
				e.carried[inID] = moved{currency: p.currency, cost: cost, costBase: costBase}
			}
		}
		_ = removed
		e.flow(t.AccountID, valueOut.Neg())

	case models.TransferIn:
		p := e.position(t)
		var cost, costBase decimal.Decimal
		outID, matched := e.pairs[t.ID]
		if matched {
			if m, ok := e.carried[t.ID]; ok {
				cost, costBase = e.conv(m.cost, m.currency, p.currency, day, t), m.costBase
			} else if out, ok := e.txs[outID]; ok {
				// received before it was sent (dates of the two legs): the cost is taken at the current PRU of the source
				src := e.positions[posKey{out.AccountID, out.AssetID}]
				if src != nil {
					c, cb := src.peek(out.Quantity)
					cost, costBase = e.conv(c, src.currency, p.currency, day, t), cb
				}
				e.carried[t.ID] = moved{currency: p.currency, cost: cost, costBase: costBase}
			}
		} else if g := t.gross(); g.IsPositive() {
			cost = e.conv(g, t.Currency, p.currency, day, t)
			costBase = e.conv(g, t.Currency, base, day, t)
			e.result.Acquisitions = append(e.result.Acquisitions, Acquisition{TxID: t.ID, Date: day, AccountID: t.AccountID,
				AssetID: t.AssetID, Currency: t.Currency, Amount: costBase})
		} else {
			price, ccy, priced := e.unitValue(p, day)
			if !priced {
				e.warn(WarnTransferCost, t, "")
			}
			cost = e.conv(t.Quantity.Mul(price), ccy, p.currency, day, t)
			costBase = e.conv(t.Quantity.Mul(price), ccy, base, day, t)
		}
		p.quantity = p.quantity.Add(t.Quantity)
		p.cost = p.cost.Add(cost)
		p.costBase = p.costBase.Add(costBase)
		if u := t.unitPrice(); u.IsPositive() {
			p.lastUnit, p.lastUnitCcy = u, t.Currency
		}
		e.flow(t.AccountID, e.valueBase(p, t.Quantity, day, t))
	}
}

// cryptoValue is the market value of every crypto-asset held on a day (all accounts), in the base currency
func (e *engine) cryptoValue(day time.Time, t Tx) decimal.Decimal {
	total := decimal.Zero
	for _, k := range e.keys {
		p := e.positions[k]
		if p.quantity.IsPositive() && e.asset(k.asset).Type == models.AssetCrypto {
			total = total.Add(e.valueBase(p, p.quantity, day, t))
		}
	}
	return total
}

// snapshot appends the snapshots of the end of a day
func (e *engine) snapshot(day time.Time) {
	base := e.cfg.Base
	type totals struct{ value, cost decimal.Decimal }
	byAccount := map[uuid.UUID]*totals{}
	keys := append([]posKey(nil), e.keys...)
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].account != keys[j].account {
			return keys[i].account.String() < keys[j].account.String()
		}
		return keys[i].asset.String() < keys[j].asset.String()
	})
	for _, k := range keys {
		p := e.positions[k]
		tot := byAccount[k.account]
		if tot == nil {
			tot = &totals{}
			byAccount[k.account] = tot
		}
		if p.quantity.IsZero() && !p.touchedOnDay {
			continue
		}
		price, ccy, priced := e.unitValue(p, day)
		mv := p.quantity.Mul(price)
		mvBase := e.conv(mv, ccy, base, day, Tx{AssetID: k.asset})
		tot.value = tot.value.Add(mvBase)
		tot.cost = tot.cost.Add(p.costBase)
		s := PositionSnapshot{
			Date: day, AccountID: k.account, AssetID: k.asset, Quantity: p.quantity, Currency: p.currency,
			CostBasis: p.cost, CostBasisBase: p.costBase, Price: price, PriceCurrency: ccy, Priced: priced,
			MarketValue: mv, MarketValueBase: mvBase, UnrealizedBase: mvBase.Sub(p.costBase),
			RealizedBase: p.realized, IncomeBase: p.income, FeesBase: p.fees,
		}
		if p.quantity.IsPositive() {
			s.AverageCost = p.cost.Div(p.quantity)
			s.AverageCostBase = p.costBase.Div(p.quantity)
		}
		e.result.Positions = append(e.result.Positions, s)
	}
	for _, id := range e.active {
		ad := e.days[id]
		cashBase := decimal.Zero
		cash := map[string]decimal.Decimal{}
		for ccy, amount := range e.cash[id] {
			if amount.IsZero() {
				continue
			}
			cash[ccy] = amount
			cashBase = cashBase.Add(e.conv(amount, ccy, base, day, Tx{}))
		}
		tot := byAccount[id]
		if tot == nil {
			tot = &totals{}
		}
		income := ad.dividends.Add(ad.interest).Add(ad.staking)
		e.result.Accounts = append(e.result.Accounts, AccountSnapshot{
			Date: day, AccountID: id, MarketValue: tot.value.Add(cashBase), Cash: cashBase, CashByCurrency: cash,
			CostBasis: tot.cost, NetExternalFlow: ad.flow, Income: income, Dividends: ad.dividends,
			Interest: ad.interest, Staking: ad.staking, Fees: ad.fees, RealizedPnl: ad.realized,
		})
	}
}

// transferWindow is the maximum distance between the two legs of a matched transfer
const transferWindow = 3 * 24 * time.Hour

// transferTolerance is the minimum share of the sent quantity which must be received (network fees)
var transferTolerance = decimal.RequireFromString("0.98")

// MatchTransfers pairs the TRANSFER_OUT with the TRANSFER_IN of the same asset in another account: dates at most
// 3 days apart, received quantity between 98 % and 100 % of the sent one. The closest quantity, then the closest
// date wins; each leg is used once. The result maps each leg id to the other one.
func MatchTransfers(txs []Tx) map[uuid.UUID]uuid.UUID {
	pairs := map[uuid.UUID]uuid.UUID{}
	var ins []Tx
	for _, t := range txs {
		if t.Type == models.TransferIn {
			ins = append(ins, t)
		}
	}
	for _, out := range txs {
		if out.Type != models.TransferOut || !out.Quantity.IsPositive() {
			continue
		}
		best := -1
		var bestQty decimal.Decimal
		var bestGap time.Duration
		for i, in := range ins {
			if _, used := pairs[in.ID]; used || in.AssetID != out.AssetID || in.AccountID == out.AccountID {
				continue
			}
			gap := in.Date.Sub(out.Date)
			if gap < 0 {
				gap = -gap
			}
			if gap > transferWindow || in.Quantity.GreaterThan(out.Quantity) ||
				in.Quantity.LessThan(out.Quantity.Mul(transferTolerance)) {
				continue
			}
			diff := out.Quantity.Sub(in.Quantity)
			if best < 0 || diff.LessThan(bestQty) || (diff.Equal(bestQty) && gap < bestGap) {
				best, bestQty, bestGap = i, diff, gap
			}
		}
		if best >= 0 {
			pairs[out.ID] = ins[best].ID
			pairs[ins[best].ID] = out.ID
		}
	}
	return pairs
}
