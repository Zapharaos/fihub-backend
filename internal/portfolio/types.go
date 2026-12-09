// Package portfolio is the portfolio engine: a pure Go replay of the transactions (no I/O) producing daily
// position and account snapshots valued in a base currency, performance measures (TWR, XIRR, benchmark) and
// French tax helpers (forms 2086 and 2074, PEA / life insurance information).
//
// Conventions shared by the whole package:
//   - a day is a UTC calendar day (time truncated to 00:00 UTC), see Day;
//   - Tx.Price is the TOTAL amount of the operation in Tx.Currency (Tx.PriceUnit = Price / Quantity), the fee is
//     expressed in Tx.FeeCurrency;
//   - every "Base" amount is expressed in the base currency of the run (the analysis currency of the user, or EUR
//     for the tax helpers), converted at the rate of the day of the operation (historical cost) or of the
//     valuation day (market values);
//   - a missing close is replaced by the last known one (Market implementations carry the last value over).
package portfolio

import (
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// DateLayout is the layout of the days (YYYY-MM-DD)
const DateLayout = "2006-01-02"

// Day truncates a time to its UTC day
func Day(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Account is the engine view of an account
type Account struct {
	ID        uuid.UUID
	Name      string
	Type      models.AccountType
	Currency  string
	TrackCash bool
	OpenedAt  *time.Time
	// BrokerID and BrokerName (catalog only, unused by the engine)
	BrokerID   uuid.UUID
	BrokerName string
}

// TracksCash indicates whether the cash of the account is valued and its external flows are the deposits and
// withdrawals. Savings and bank accounts always track their cash (they only hold cash).
func (a Account) TracksCash() bool {
	return a.TrackCash || a.Type == models.AccountTypeSavings || a.Type == models.AccountTypeBank
}

// Asset is the engine view of an asset
type Asset struct {
	ID            uuid.UUID
	Symbol        string
	Name          string
	Type          models.AssetType
	QuoteCurrency string
	// Country is the ISO 3166-1 alpha-2 country of the asset ("" when unknown or not applicable)
	Country string
}

// isCashLike indicates whether the asset of a transaction stands for the cash of the operation (a currency)
func (a Asset) isCashLike(currency string) bool {
	return a.Type == models.AssetCash || strings.EqualFold(a.Symbol, currency)
}

// Tx is a transaction replayed by the engine
type Tx struct {
	ID          uuid.UUID
	AccountID   uuid.UUID
	AssetID     uuid.UUID
	Date        time.Time
	Type        models.TransactionType
	Quantity    decimal.Decimal
	Price       decimal.Decimal // total amount, in Currency
	PriceUnit   decimal.Decimal // unit price, in Currency
	Currency    string
	Fee         decimal.Decimal // in FeeCurrency
	FeeCurrency string
}

// gross returns the total amount of a trade: Price, or Quantity × PriceUnit when Price is not given
func (t Tx) gross() decimal.Decimal {
	if t.Price.IsPositive() {
		return t.Price
	}
	if t.Quantity.IsPositive() && t.PriceUnit.IsPositive() {
		return t.Quantity.Mul(t.PriceUnit)
	}
	return decimal.Zero
}

// unitPrice returns the unit price of a trade (zero when unknown)
func (t Tx) unitPrice() decimal.Decimal {
	if t.PriceUnit.IsPositive() {
		return t.PriceUnit
	}
	if t.Quantity.IsPositive() && t.Price.IsPositive() {
		return t.Price.Div(t.Quantity)
	}
	return decimal.Zero
}

// feeCurrency returns the currency of the fee (the currency of the operation when absent)
func (t Tx) feeCurrency() string {
	if t.FeeCurrency == "" {
		return t.Currency
	}
	return t.FeeCurrency
}

// cashAmount returns the cash amount of a cash movement (deposit, withdrawal, dividend, interest, fee):
// Price, else Quantity × PriceUnit, else Quantity when the asset is the currency itself.
func (t Tx) cashAmount(asset Asset) decimal.Decimal {
	if g := t.gross(); g.IsPositive() {
		return g
	}
	if t.Quantity.IsPositive() && asset.isCashLike(t.Currency) {
		return t.Quantity
	}
	return decimal.Zero
}

// typeOrder orders the transactions of the same instant: the inflows before the outflows, so that a buy and a
// sell recorded at the same time never oversell
var typeOrder = map[models.TransactionType]int{
	models.DEPOSIT: 0, models.TransferIn: 1, models.BUY: 2, models.SPLIT: 3, models.StakingReward: 4,
	models.DIVIDEND: 5, models.INTEREST: 6, models.SELL: 7, models.TransferOut: 8, models.FEE: 9, models.WITHDRAWAL: 10,
}

// SortTxs sorts transactions chronologically (inflows first at the same instant, then by id)
func SortTxs(txs []Tx) {
	sort.SliceStable(txs, func(i, j int) bool {
		a, b := txs[i], txs[j]
		if !a.Date.Equal(b.Date) {
			return a.Date.Before(b.Date)
		}
		if typeOrder[a.Type] != typeOrder[b.Type] {
			return typeOrder[a.Type] < typeOrder[b.Type]
		}
		return a.ID.String() < b.ID.String()
	})
}

// fiatCurrencies are the ISO 4217 currencies recognized as fiat money (anything else, e.g. USDT, is a crypto-asset)
var fiatCurrencies = map[string]bool{
	"EUR": true, "USD": true, "GBP": true, "CHF": true, "JPY": true, "CAD": true, "AUD": true, "NZD": true,
	"SEK": true, "NOK": true, "DKK": true, "PLN": true, "CZK": true, "HUF": true, "RON": true, "BGN": true,
	"TRY": true, "ILS": true, "CNY": true, "HKD": true, "SGD": true, "KRW": true, "INR": true, "BRL": true,
	"MXN": true, "ZAR": true, "ISK": true, "IDR": true, "MYR": true, "PHP": true, "THB": true,
}

// IsFiat indicates whether a currency is fiat money
func IsFiat(currency string) bool {
	return fiatCurrencies[strings.ToUpper(currency)]
}
