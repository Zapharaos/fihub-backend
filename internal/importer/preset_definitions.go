package importer

import (
	"strings"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
)

// --- Binance "Trade History" (Orders > Spot order > Trade history > Export) ---
//
// Assumed headers (not validated on a real file):
//   current:  Date(UTC), Pair, Side, Price, Executed, Amount, Fee
//             (Executed "0.0012BTC", Amount "45.60USDT", Fee "0.0000012BNB")
//   legacy:   Date(UTC), Market, Type, Price, Amount, Total, Fee, Fee Coin

// binanceQuotes are the quote assets used to split legacy "Market" pairs (longest first)
var binanceQuotes = []string{
	"FDUSD", "USDT", "USDC", "BUSD", "TUSD", "USDP", "DAI", "EUR", "GBP", "TRY", "BRL", "AUD", "RUB",
	"UAH", "BIDR", "IDRT", "NGN", "ZAR", "PLN", "RON", "ARS", "JPY", "MXN", "COP", "CZK", "BTC", "ETH",
	"BNB", "XRP", "TRX", "DOGE", "DOT", "SOL",
}

var binanceTradesPreset = &Preset{
	Info: models.ImportPresetInfo{
		ID:          PresetBinanceTrades,
		Name:        "Binance – Trade History",
		Description: "Spot trade history export of Binance (Orders > Spot Order > Trade History > Export).",
		Formats:     bothFormats,
		Validated:   false,
		Columns: columns(
			col("Date(UTC)", "Date (UTC)", true),
			col("Pair", "Pair (or Market)", true),
			col("Side", "Side (or Type): BUY / SELL", true),
			col("Price", "Unit price", true),
			col("Executed", "Executed quantity with asset (or Amount)", true),
			col("Amount", "Total with quote asset (or Total)", true),
			col("Fee", "Fee with asset (or Fee + Fee Coin)", false),
		),
	},
	AssetType: models.AssetCrypto,
	detect: func(h headers) bool {
		return h.has("date(utc)") && (h.has("pair", "side", "executed", "amount") || h.has("market", "type", "amount", "total", "fee coin"))
	},
	convert: convertBinanceTrade,
}

func convertBinanceTrade(r record, opts Options) (Normalized, []string) {
	var (
		n    Normalized
		errs []string
		err  error
	)
	if n.Date, err = ParseDate(r.get("date(utc)"), DateAuto); err != nil {
		errs = append(errs, ErrCodeDate)
	}
	switch strings.ToUpper(r.get("side|type")) {
	case "BUY":
		n.Type = models.BUY
	case "SELL":
		n.Type = models.SELL
	default:
		errs = append(errs, ErrCodeType)
	}
	n.PriceUnit = decimal.NullDecimal{}
	if price := r.get("price"); price != "" {
		if d, err := ParseDecimal(price, DecimalDot); err == nil {
			n.PriceUnit = decimal.NewNullDecimal(d.Abs())
		} else {
			errs = append(errs, ErrCodePrice)
		}
	}

	if r.h.has("executed") {
		// current format: values carry their unit
		qty, base, err := SplitAmountUnit(r.get("executed"), DecimalDot)
		if err != nil {
			errs = append(errs, ErrCodeQuantity)
		}
		total, quote, err := SplitAmountUnit(r.get("amount"), DecimalDot)
		if err != nil {
			errs = append(errs, ErrCodePrice)
		}
		n.AssetSymbol, n.Quantity, n.Price, n.Currency = base, qty.Abs(), total.Abs(), quote
		if fee := r.get("fee"); fee != "" {
			f, unit, err := SplitAmountUnit(fee, DecimalDot)
			if err != nil {
				errs = append(errs, ErrCodeFee)
			}
			n.Fee, n.FeeCurrency = f.Abs(), unit
		}
	} else {
		// legacy format: "BTCUSDT" market, plain numbers
		market := strings.ToUpper(strings.ReplaceAll(r.get("market"), "/", ""))
		for _, quote := range binanceQuotes {
			if strings.HasSuffix(market, quote) && len(market) > len(quote) {
				n.AssetSymbol, n.Currency = strings.TrimSuffix(market, quote), quote
				break
			}
		}
		n.Quantity = parseAmount(r.get("amount"), DecimalDot, ErrCodeQuantity, &errs)
		n.Price = parseAmount(r.get("total"), DecimalDot, ErrCodePrice, &errs)
		n.Fee = parseAmount(r.get("fee"), DecimalDot, ErrCodeFee, &errs)
		n.FeeCurrency = strings.ToUpper(r.get("fee coin"))
	}
	return n, errs
}

// --- Binance "Transaction History" (Wallet > Transaction History > Generate all statements) ---
//
// Assumed headers (not validated on a real file): User_ID, UTC_Time, Account, Operation, Coin, Change, Remark
// Each row is a balance change of one coin. Trade legs are imported as BUY (positive change) / SELL (negative
// change) without price: the "Trade History" preset is preferred for trades.

var binanceOperations = map[string]models.TransactionType{
	"deposit":                       models.DEPOSIT,
	"fiat deposit":                  models.DEPOSIT,
	"crypto deposit":                models.TransferIn,
	"withdraw":                      models.WITHDRAWAL,
	"fiat withdraw":                 models.WITHDRAWAL,
	"fiat withdrawal":               models.WITHDRAWAL,
	"crypto withdrawal":             models.TransferOut,
	"fee":                           models.FEE,
	"transaction fee":               models.FEE,
	"commission rebate":             models.INTEREST,
	"referral commission":           models.INTEREST,
	"referral kickback":             models.INTEREST,
	"simple earn flexible interest": models.StakingReward,
	"simple earn locked rewards":    models.StakingReward,
	"staking rewards":               models.StakingReward,
	"eth 2.0 staking rewards":       models.StakingReward,
	"pos savings interest":          models.StakingReward,
	"savings interest":              models.StakingReward,
	"launchpool interest":           models.StakingReward,
	"bnb vault rewards":             models.StakingReward,
	"distribution":                  models.StakingReward,
	"airdrop assets":                models.StakingReward,
	"cash voucher distribution":     models.StakingReward,
}

// binanceTradeOperations are trade legs: BUY when the change is positive, SELL otherwise
var binanceTradeOperations = map[string]bool{
	"buy": true, "sell": true, "transaction buy": true, "transaction spend": true, "transaction sold": true,
	"transaction revenue": true, "small assets exchange bnb": true, "binance convert": true,
	"large otc trading": true, "auto-invest transaction": true, "buy crypto": true,
}

var binanceTransactionsPreset = &Preset{
	Info: models.ImportPresetInfo{
		ID:          PresetBinanceTransactions,
		Name:        "Binance – Transaction History",
		Description: "Binance transaction history statement (Wallet > Transaction History > Export). One row per balance change; trade legs are imported without price.",
		Formats:     bothFormats,
		Validated:   false,
		Columns: columns(
			col("UTC_Time", "Date (UTC)", true),
			col("Operation", "Operation", true),
			col("Coin", "Coin", true),
			col("Change", "Balance change", true),
			col("Account", "Binance wallet", false),
			col("Remark", "Remark", false),
		),
	},
	AssetType: models.AssetCrypto,
	detect: func(h headers) bool {
		return h.has("utc_time", "operation", "coin", "change")
	},
	convert: func(r record, opts Options) (Normalized, []string) {
		var (
			n    Normalized
			errs []string
			err  error
		)
		if n.Date, err = ParseDate(r.get("utc_time"), DateAuto); err != nil {
			errs = append(errs, ErrCodeDate)
		}
		change, err := ParseDecimal(r.get("change"), DecimalDot)
		if err != nil {
			errs = append(errs, ErrCodeQuantity)
		}
		op := strings.ToLower(r.get("operation"))
		if t, ok := binanceOperations[op]; ok {
			n.Type = t
		} else if binanceTradeOperations[op] {
			n.Type = models.BUY
			if change.IsNegative() {
				n.Type = models.SELL
			}
		} else {
			errs = append(errs, ErrCodeType)
		}
		n.AssetSymbol = strings.ToUpper(r.get("coin"))
		n.Quantity = change.Abs()
		n.Currency = opts.DefaultCurrency
		n.PriceUnit = decimal.NewNullDecimal(decimal.Zero)
		notes := strings.TrimSpace(r.get("operation") + " " + r.get("account") + " " + r.get("remark"))
		n.Notes = optional(notes)
		return n, errs
	},
}

// --- Ledger Live "Export operations" (Settings > Accounts > Export operations history) ---
//
// Assumed headers (not validated on a real file): Operation Date, [Status,] Currency Ticker, Operation Type,
// Operation Amount, Operation Fees, Operation Hash, Account Name, Account xpub, Countervalue Ticker,
// Countervalue at Operation Date, Countervalue at CSV Export

var ledgerOperationTypes = typeAliases{
	"in":             models.TransferIn,
	"out":            models.TransferOut,
	"fees":           models.FEE,
	"reward":         models.StakingReward,
	"reward_payout":  models.StakingReward,
	"withdraw_unbon": models.TransferIn,
}

var ledgerLivePreset = &Preset{
	Info: models.ImportPresetInfo{
		ID:          PresetLedgerLive,
		Name:        "Ledger Live – Operations",
		Description: "Ledger Live operations history export (Settings > Accounts > Export operations).",
		Formats:     []string{FormatCSV},
		Validated:   false,
		Columns: columns(
			col("Operation Date", "Date", true),
			col("Currency Ticker", "Asset", true),
			col("Operation Type", "Type (IN, OUT, FEES, REWARD...)", true),
			col("Operation Amount", "Amount", true),
			col("Operation Fees", "Fees", false),
			col("Operation Hash", "Transaction hash", false),
			col("Countervalue Ticker", "Countervalue currency", false),
			col("Countervalue at Operation Date", "Countervalue", false),
			col("Status", "Status", false),
		),
	},
	AssetType: models.AssetCrypto,
	detect: func(h headers) bool {
		return h.has("operation date", "currency ticker", "operation type", "operation amount")
	},
	convert: func(r record, opts Options) (Normalized, []string) {
		var (
			n    Normalized
			errs []string
			err  error
		)
		if status := r.get("status"); status != "" && !strings.EqualFold(status, "confirmed") {
			errs = append(errs, ErrCodeNotConfirmed)
		}
		if n.Date, err = ParseDate(r.get("operation date"), DateAuto); err != nil {
			errs = append(errs, ErrCodeDate)
		}
		opType := r.get("operation type")
		t, ok := ledgerOperationTypes.lookup(opType)
		if !ok {
			errs = append(errs, ErrCodeType)
		}
		n.Type = t
		n.AssetSymbol = strings.ToUpper(r.get("currency ticker"))
		n.Quantity = parseAmount(r.get("operation amount"), DecimalDot, ErrCodeQuantity, &errs)
		n.Fee = parseAmount(r.get("operation fees"), DecimalDot, ErrCodeFee, &errs)
		n.FeeCurrency = n.AssetSymbol
		n.Price = parseAmount(r.get("countervalue at operation date"), DecimalDot, ErrCodePrice, &errs)
		n.Currency = strings.ToUpper(r.get("countervalue ticker"))
		if n.Currency == "" {
			n.Currency = opts.DefaultCurrency
		}
		if hash := r.get("operation hash"); hash != "" {
			n.ExternalID = hash + ":" + strings.ToUpper(opType) + ":" + n.AssetSymbol
		}
		n.Notes = optional(r.get("account name"))
		return n, errs
	},
}

// --- Trade Republic (transactions export, app > Profile > Transactions export) ---
//
// Assumed headers (not validated on a real file), English or German labels:
//   datetime|date|Datum, type|Typ, symbol|isin|ISIN, name|Name, shares|quantity|Anzahl, price|Kurs,
//   amount|total|Betrag, fee|Gebühr, currency|Währung, transaction_id|id

var tradeRepublicTypes = typeAliases{
	"buy": models.BUY, "kauf": models.BUY, "achat": models.BUY, "savings_plan": models.BUY,
	"savings plan": models.SavingsPlan, "sparplan": models.SavingsPlan, "plan d'investissement": models.SavingsPlan,
	"sell": models.SELL, "verkauf": models.SELL, "vente": models.SELL,
	"dividend": models.DIVIDEND, "dividende": models.DIVIDEND, "distribution": models.DIVIDEND,
	"interest": models.INTEREST, "interest_payment": models.INTEREST, "zinsen": models.INTEREST, "intérêts": models.INTEREST,
	"deposit": models.DEPOSIT, "customer_inbound": models.DEPOSIT, "einzahlung": models.DEPOSIT, "dépôt": models.DEPOSIT, "virement entrant": models.DEPOSIT,
	"withdrawal": models.WITHDRAWAL, "customer_outbound": models.WITHDRAWAL, "auszahlung": models.WITHDRAWAL, "retrait": models.WITHDRAWAL,
	"fee": models.FEE, "gebühr": models.FEE, "frais": models.FEE,
	"split": models.SPLIT, "saveback": models.SAVEBACK, "roundup": models.RoundUp,
}

var tradeRepublicPreset = &Preset{
	Info: models.ImportPresetInfo{
		ID:          PresetTradeRepublic,
		Name:        "Trade Republic – Transactions",
		Description: "Trade Republic transactions export (securities identified by ISIN).",
		Formats:     bothFormats,
		Validated:   false,
		Columns: columns(
			col("datetime", "Date", true),
			col("type", "Type", true),
			col("symbol", "ISIN", true),
			col("name", "Security name", false),
			col("shares", "Quantity", true),
			col("price", "Unit price", false),
			col("amount", "Total amount", true),
			col("fee", "Fee", false),
			col("currency", "Currency", false),
			col("transaction_id", "Transaction id", false),
		),
	},
	AssetType: models.AssetOther,
	detect: func(h headers) bool {
		return h.has("datetime|date|datum", "type|typ", "symbol|isin", "shares|quantity|anzahl", "amount|total|betrag") &&
			(h.has("isin") || h.has("asset_class") || h.has("name"))
	},
	convert: func(r record, opts Options) (Normalized, []string) {
		var (
			n    Normalized
			errs []string
			err  error
		)
		if n.Date, err = ParseDate(r.get("datetime|date|datum"), DateAuto); err != nil {
			errs = append(errs, ErrCodeDate)
		}
		t, ok := tradeRepublicTypes.lookup(r.get("type|typ"))
		if !ok {
			errs = append(errs, ErrCodeType)
		}
		n.Type = t
		isin := strings.ToUpper(r.get("isin|symbol"))
		n.AssetSymbol = isin
		if len(isin) == 12 {
			n.AssetISIN = &isin
		}
		n.AssetName = optional(r.get("name"))
		if n.AssetSymbol == "" && (t == models.DEPOSIT || t == models.WITHDRAWAL || t == models.INTEREST || t == models.FEE) {
			// cash movements: the asset is the currency
			n.AssetSymbol = strings.ToUpper(r.get("currency|währung"))
			if n.AssetSymbol == "" {
				n.AssetSymbol = opts.DefaultCurrency
			}
			n.AssetISIN = nil
		}
		n.Quantity = parseAmount(r.get("shares|quantity|anzahl"), DecimalAuto, ErrCodeQuantity, &errs)
		n.Price = parseAmount(r.get("amount|total|betrag"), DecimalAuto, ErrCodePrice, &errs)
		if price := r.get("price|kurs"); price != "" {
			n.PriceUnit = decimal.NewNullDecimal(parseAmount(price, DecimalAuto, ErrCodePrice, &errs))
		}
		n.Fee = parseAmount(r.get("fee|gebühr"), DecimalAuto, ErrCodeFee, &errs)
		n.Currency = strings.ToUpper(r.get("currency|währung"))
		if n.Currency == "" {
			n.Currency = opts.DefaultCurrency
		}
		n.ExternalID = r.get("transaction_id|id")
		return n, errs
	},
}

// --- Generic (manual mapping) ---

var genericPreset = &Preset{
	Info: models.ImportPresetInfo{
		ID:          PresetGeneric,
		Name:        "Generic",
		Description: "Any CSV / XLSX file with a manual column mapping.",
		Formats:     bothFormats,
		Validated:   true,
		Columns: columns(
			col("date", "Date", true),
			col("type", "Type (or default_type)", false),
			col("asset_symbol", "Asset symbol", true),
			col("asset_isin", "Asset ISIN", false),
			col("asset_name", "Asset name", false),
			col("quantity", "Quantity", true),
			col("price", "Total price", false),
			col("price_unit", "Unit price", false),
			col("currency", "Currency", false),
			col("fee", "Fee", false),
			col("fee_currency", "Fee currency", false),
			col("external_id", "External id", false),
			col("notes", "Notes", false),
		),
	},
	AssetType: models.AssetOther,
	convert:   convertGeneric,
}

// ValidateMapping checks a generic mapping against the file headers
func ValidateMapping(m *models.ImportMapping, hdrs []string) error {
	if m == nil || m.Date == "" || m.AssetSymbol == "" || m.Quantity == "" {
		return models.ErrImportMappingInvalid
	}
	if m.Type == "" && m.DefaultType == "" {
		return models.ErrImportMappingInvalid
	}
	if m.DefaultType != "" {
		if ok, _ := m.DefaultType.IsValid(); !ok {
			return models.ErrImportMappingInvalid
		}
	}
	for _, t := range m.TypeValues {
		if ok, _ := t.IsValid(); !ok {
			return models.ErrImportMappingInvalid
		}
	}
	if m.DecimalSeparator != "" && m.DecimalSeparator != DecimalDot && m.DecimalSeparator != DecimalComma {
		return models.ErrImportMappingInvalid
	}
	if m.DefaultCurrency != "" && !models.IsValidCurrency(models.NormalizeCurrency(m.DefaultCurrency)) {
		return models.ErrImportMappingInvalid
	}
	h := newHeaders(hdrs)
	for _, column := range []string{m.Date, m.Type, m.AssetSymbol, m.AssetISIN, m.AssetName, m.Quantity, m.Price,
		m.PriceUnit, m.Currency, m.Fee, m.FeeCurrency, m.ExternalID, m.Notes} {
		if column != "" && h.exact(column) < 0 {
			return models.ErrImportMappingInvalid
		}
	}
	return nil
}

func convertGeneric(r record, opts Options) (Normalized, []string) {
	var (
		n    Normalized
		errs []string
		err  error
	)
	m := opts.Mapping
	get := func(column string) string {
		return r.getExact(column)
	}
	sep := m.DecimalSeparator

	layout := m.DateFormat
	if layout == "" {
		layout = DateAuto
	}
	if n.Date, err = ParseDate(get(m.Date), layout); err != nil {
		errs = append(errs, ErrCodeDate)
	}

	n.Type = m.DefaultType
	if raw := strings.TrimSpace(get(m.Type)); raw != "" {
		if t, ok := m.TypeValues[raw]; ok {
			n.Type = t
		} else if t := models.TransactionType(strings.ToUpper(raw)); func() bool { ok, _ := t.IsValid(); return ok }() {
			n.Type = t
		} else {
			n.Type = ""
		}
	}
	if ok, _ := n.Type.IsValid(); !ok {
		errs = append(errs, ErrCodeType)
	}

	n.AssetSymbol = strings.ToUpper(strings.TrimSpace(get(m.AssetSymbol)))
	if isin := strings.ToUpper(strings.TrimSpace(get(m.AssetISIN))); isin != "" {
		n.AssetISIN = &isin
	}
	n.AssetName = optional(get(m.AssetName))

	n.Quantity = parseAmount(get(m.Quantity), sep, ErrCodeQuantity, &errs)
	if strings.TrimSpace(get(m.Quantity)) == "" {
		errs = append(errs, ErrCodeQuantity)
	}
	n.Price = parseAmount(get(m.Price), sep, ErrCodePrice, &errs)
	if unit := get(m.PriceUnit); strings.TrimSpace(unit) != "" {
		n.PriceUnit = decimal.NewNullDecimal(parseAmount(unit, sep, ErrCodePrice, &errs))
		if m.Price == "" {
			n.Price = n.PriceUnit.Decimal.Mul(n.Quantity)
		}
	}
	n.Fee = parseAmount(get(m.Fee), sep, ErrCodeFee, &errs)

	n.Currency = models.NormalizeCurrency(get(m.Currency))
	if n.Currency == "" {
		n.Currency = models.NormalizeCurrency(m.DefaultCurrency)
	}
	if n.Currency == "" {
		n.Currency = opts.DefaultCurrency
	}
	n.FeeCurrency = models.NormalizeCurrency(get(m.FeeCurrency))
	n.ExternalID = strings.TrimSpace(get(m.ExternalID))
	n.Notes = optional(get(m.Notes))
	return n, errs
}
