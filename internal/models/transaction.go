package models

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// TransactionType is the kind of operation of a transaction
type TransactionType string

// Declare constants of type TransactionType
const (
	BUY           TransactionType = "BUY"
	SELL          TransactionType = "SELL"
	DEPOSIT       TransactionType = "DEPOSIT"
	WITHDRAWAL    TransactionType = "WITHDRAWAL"
	DIVIDEND      TransactionType = "DIVIDEND"
	INTEREST      TransactionType = "INTEREST"
	FEE           TransactionType = "FEE"
	TransferIn    TransactionType = "TRANSFER_IN"
	TransferOut   TransactionType = "TRANSFER_OUT"
	StakingReward TransactionType = "STAKING_REWARD"
	SPLIT         TransactionType = "SPLIT"
	// SAVEBACK is a reward paid in shares by the broker (e.g. a share of card spending): valued like STAKING_REWARD
	SAVEBACK TransactionType = "SAVEBACK"
	// RoundUp is a buy funded by the rounding of card payments: valued like BUY
	RoundUp TransactionType = "ROUND_UP"
	// SavingsPlan is a scheduled buy (savings plan / DCA): valued like BUY
	SavingsPlan TransactionType = "SAVINGS_PLAN"
)

// TransactionTypes lists every valid TransactionType
var TransactionTypes = []TransactionType{
	BUY, SELL, DEPOSIT, WITHDRAWAL, DIVIDEND, INTEREST, FEE, TransferIn, TransferOut, StakingReward, SPLIT,
	SAVEBACK, RoundUp, SavingsPlan,
}

// Base returns the type a transaction is valued as: the descriptive types (SAVEBACK, ROUND_UP, SAVINGS_PLAN)
// only tell where the operation comes from and behave like a core type in every computation
func (t TransactionType) Base() TransactionType {
	switch t {
	case SAVEBACK:
		return StakingReward
	case RoundUp, SavingsPlan:
		return BUY
	default:
		return t
	}
}

// TransactionSource is the origin of a transaction
type TransactionSource string

// Declare constants of type TransactionSource
const (
	SourceManual TransactionSource = "manual"
	SourceCSV    TransactionSource = "csv"
	SourceAPI    TransactionSource = "api"
)

const (
	// DefaultCurrency is the currency used when none is provided
	DefaultCurrency = "EUR"
	// NotesMaxLength is the maximum length of the notes
	NotesMaxLength = 500
	// ExternalIDMaxLength is the maximum length of an external id
	ExternalIDMaxLength = 255
)

var (
	errDateInvalid       = errors.New("date-invalid")
	errTypeInvalid       = errors.New("type-invalid")
	errQuantityInvalid   = errors.New("quantity-invalid")
	errPriceInvalid      = errors.New("price-invalid")
	errFeeInvalid        = errors.New("fee-invalid")
	errCurrencyInvalid   = errors.New("currency-invalid")
	errNotesInvalid      = errors.New("notes-invalid")
	errSourceInvalid     = errors.New("source-invalid")
	errExternalIDInvalid = errors.New("external-id-invalid")
	ErrTransactionDup    = errors.New("transaction-duplicate")
	ErrSortInvalid       = errors.New("sort-invalid")
	ErrFormatInvalid     = errors.New("format-invalid")
	// ErrAmountInvalid: an amount bound is not a decimal or the min is above the max
	ErrAmountInvalid = errors.New("amount-invalid")
	// ErrImportInvalid: the import id filter is not a uuid
	ErrImportInvalid      = errors.New("import-invalid")
	currencyRegex         = regexp.MustCompile(`^[A-Z0-9]{2,10}$`)
	transactionSortFields = []string{"date", "price", "quantity", "asset"}
)

// DefaultTransactionSort is the sort used when none is provided
const DefaultTransactionSort = "-date"

// TransactionInput represents the writable fields of a transaction
type TransactionInput struct {
	ID          uuid.UUID           `json:"-"`
	UserID      uuid.UUID           `json:"-"`
	AccountID   uuid.UUID           `json:"account_id"`
	BrokerID    uuid.UUID           `json:"-"` // filled by the backend from the account
	ImportID    uuid.NullUUID       `json:"-"`
	AssetID     uuid.UUID           `json:"asset_id"`
	Date        time.Time           `json:"date"`
	Type        TransactionType     `json:"transaction_type"`
	Quantity    decimal.Decimal     `json:"quantity" swaggertype:"string" example:"0.5"`
	Price       decimal.Decimal     `json:"price" swaggertype:"string" example:"19.5"`
	PriceUnit   decimal.NullDecimal `json:"price_unit" swaggertype:"string" example:"39"`
	Currency    string              `json:"currency" example:"EUR"`
	Fee         decimal.Decimal     `json:"fee" swaggertype:"string" example:"0"`
	FeeCurrency string              `json:"fee_currency" example:"EUR"`
	Source      TransactionSource   `json:"-"`
	ExternalID  *string             `json:"-"`
	Notes       *string             `json:"notes"`
	// ExcludeFromBalance keeps a historical transaction out of the computed balances
	ExcludeFromBalance bool `json:"exclude_from_balance"`
}

// Transaction represents a transaction entity in the system
type Transaction struct {
	ID          uuid.UUID         `json:"id" db:"id"`
	UserID      uuid.UUID         `json:"user_id" db:"user_id"`
	BrokerID    uuid.UUID         `json:"broker_id" db:"broker_id"`
	Broker      Broker            `json:"broker" db:"broker"`
	AccountID   uuid.UUID         `json:"account_id" db:"account_id"`
	Account     AccountSummary    `json:"account" db:"account"`
	AssetID     uuid.UUID         `json:"asset_id" db:"asset_id"`
	Asset       Asset             `json:"asset" db:"asset"`
	Date        time.Time         `json:"date" db:"date"`
	Type        TransactionType   `json:"transaction_type" db:"transaction_type"`
	Quantity    decimal.Decimal   `json:"quantity" db:"quantity" swaggertype:"string" example:"0.5"`
	Price       decimal.Decimal   `json:"price" db:"price" swaggertype:"string" example:"19.5"`
	PriceUnit   decimal.Decimal   `json:"price_unit" db:"price_unit" swaggertype:"string" example:"39"`
	Currency    string            `json:"currency" db:"currency" example:"EUR"`
	Fee         decimal.Decimal   `json:"fee" db:"fee" swaggertype:"string" example:"0"`
	FeeCurrency string            `json:"fee_currency" db:"fee_currency" example:"EUR"`
	Source      TransactionSource `json:"source" db:"source"`
	ExternalID  *string           `json:"external_id" db:"external_id"`
	Notes       *string           `json:"notes" db:"notes"`
	// ImportID is the file import which created the transaction (null otherwise)
	ImportID *uuid.UUID `json:"import_id" db:"import_id"`
	// ImportFilename is the name of the imported file
	ImportFilename *string `json:"import_filename" db:"import_filename"`
	// SyncRunID is the synchronization run which created the transaction (null otherwise)
	SyncRunID *uuid.UUID `json:"sync_run_id" db:"sync_run_id"`
	// Bank details (bank transactions only)
	CounterpartyName     *string `json:"counterparty_name" db:"counterparty_name"`
	CounterpartyIBAN     *string `json:"counterparty_iban" db:"counterparty_iban"`
	BankTxCode           *string `json:"bank_tx_code" db:"bank_tx_code"`
	BankTxDescription    *string `json:"bank_tx_description" db:"bank_tx_description"`
	MerchantCategoryCode *string `json:"merchant_category_code" db:"merchant_category_code"`
	RemittanceInfo       *string `json:"remittance_info" db:"remittance_info"`
	// TypeSource is "auto" (type computed by the bank classification) or "manual" (type chosen by the user)
	TypeSource string `json:"type_source" db:"type_source" example:"auto"`
	// PairedTransactionID is the other leg of an internal transfer between two accounts of the user
	PairedTransactionID *uuid.UUID `json:"paired_transaction_id" db:"paired_transaction_id"`
	ExcludeFromBalance  bool       `json:"exclude_from_balance" db:"exclude_from_balance"`
	CreatedAt           time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at" db:"updated_at"`
}

// TransactionFilter holds the list parameters for transactions
type TransactionFilter struct {
	UserID     uuid.UUID
	AccountIDs []uuid.UUID
	BrokerIDs  []uuid.UUID
	AssetIDs   []uuid.UUID
	Types      []TransactionType
	Currency   string
	Currencies []string
	Sources    []TransactionSource
	// MinAmount / MaxAmount bound the amount (price) of the transactions (inclusive)
	MinAmount *decimal.Decimal
	MaxAmount *decimal.Decimal
	// MinQuantity / MaxQuantity bound the quantity of the transactions (inclusive)
	MinQuantity *decimal.Decimal
	MaxQuantity *decimal.Decimal
	SyncRunID   uuid.UUID // uuid.Nil: no filter
	ImportID    uuid.UUID // uuid.Nil: no filter
	From        *time.Time
	To          *time.Time
	Search      string
	Sort        string
	Page        int
	PageSize    int
}

// IsValid checks if a TransactionType is valid
func (t TransactionType) IsValid() (bool, error) {
	for _, v := range TransactionTypes {
		if t == v {
			return true, nil
		}
	}
	return false, errTypeInvalid
}

// IsValid checks if a TransactionSource is valid
func (s TransactionSource) IsValid() bool {
	return s == SourceManual || s == SourceCSV || s == SourceAPI
}

// IsValidCurrency checks if a currency code matches ^[A-Z0-9]{2,10}$
func IsValidCurrency(currency string) bool {
	return currencyRegex.MatchString(currency)
}

// NormalizeCurrency trims and upper-cases a currency code
func NormalizeCurrency(currency string) string {
	return strings.ToUpper(strings.TrimSpace(currency))
}

// IsValidTransactionSort checks if a sort key is allowed (date, -date, price, -price, quantity, -quantity, asset, -asset)
func IsValidTransactionSort(sort string) bool {
	field := strings.TrimPrefix(sort, "-")
	for _, f := range transactionSortFields {
		if field == f {
			return true
		}
	}
	return false
}

// Normalize applies defaults to a TransactionInput
// * Date is converted to UTC
// * Currency defaults to EUR, FeeCurrency defaults to Currency (both upper-cased)
// * Source defaults to manual
// * PriceUnit is computed as Price / Quantity when missing (0 when Quantity is 0)
// * Empty notes / external id become nil
func (t *TransactionInput) Normalize() {
	t.Date = t.Date.UTC()

	t.Currency = NormalizeCurrency(t.Currency)
	if t.Currency == "" {
		t.Currency = DefaultCurrency
	}
	t.FeeCurrency = NormalizeCurrency(t.FeeCurrency)
	if t.FeeCurrency == "" {
		t.FeeCurrency = t.Currency
	}

	if t.Source == "" {
		t.Source = SourceManual
	}

	if !t.PriceUnit.Valid {
		t.PriceUnit = decimal.NewNullDecimal(ComputePriceUnit(t.Price, t.Quantity))
	}

	if t.Notes != nil && strings.TrimSpace(*t.Notes) == "" {
		t.Notes = nil
	}
	if t.ExternalID != nil && strings.TrimSpace(*t.ExternalID) == "" {
		t.ExternalID = nil
	}
}

// ComputePriceUnit returns price / quantity, or 0 when quantity is not positive
func ComputePriceUnit(price, quantity decimal.Decimal) decimal.Decimal {
	if !quantity.IsPositive() {
		return decimal.Zero
	}
	return price.Div(quantity)
}

// DateFutureTolerance is the largest time zone offset (UTC+14): a time typed "now" anywhere is still accepted
const DateFutureTolerance = 14 * time.Hour

// IsValid checks if a TransactionInput is valid (call Normalize first)
//   - AccountID must not be empty (BrokerID is filled from the account; an empty AssetID means the cash of Currency)
//   - Date must not be empty nor in the future (with a margin of DateFutureTolerance: the time is the local wall
//     clock stored as UTC, so it may be ahead of the UTC now by the user's offset)
//   - Type must be valid (see TransactionType)
//   - Quantity, Price, PriceUnit and Fee must be >= 0, except the Quantity of a SPLIT: shares received (> 0, split)
//     or removed (< 0, reverse split), never 0
//   - Currency and FeeCurrency must match ^[A-Z0-9]{2,10}$
//   - Source must be valid, ExternalID max 255 characters, Notes max 500 characters
func (t *TransactionInput) IsValid() (bool, error) {
	if t.AccountID == uuid.Nil {
		return false, ErrAccountRequired
	}
	if t.Date.IsZero() || t.Date.After(time.Now().Add(DateFutureTolerance)) {
		return false, errDateInvalid
	}
	if ok, err := t.Type.IsValid(); !ok {
		return false, err
	}
	if t.Type == SPLIT {
		// a reverse split removes shares: the engine caps the removal at the held quantity
		if t.Quantity.IsZero() {
			return false, errQuantityInvalid
		}
	} else if t.Quantity.IsNegative() {
		return false, errQuantityInvalid
	}
	if t.Price.IsNegative() || (t.PriceUnit.Valid && t.PriceUnit.Decimal.IsNegative()) {
		return false, errPriceInvalid
	}
	if t.Fee.IsNegative() {
		return false, errFeeInvalid
	}
	if !IsValidCurrency(t.Currency) || !IsValidCurrency(t.FeeCurrency) {
		return false, errCurrencyInvalid
	}
	if !t.Source.IsValid() {
		return false, errSourceInvalid
	}
	if t.ExternalID != nil && len(*t.ExternalID) > ExternalIDMaxLength {
		return false, errExternalIDInvalid
	}
	if t.Notes != nil && len([]rune(*t.Notes)) > NotesMaxLength {
		return false, errNotesInvalid
	}
	return true, nil
}

// TransactionOrigin is where a transaction comes from
type TransactionOrigin struct {
	Source TransactionSource `json:"source" enums:"manual,csv,api"`
	// ImportID and ImportFilename: file import (source csv)
	ImportID       *uuid.UUID `json:"import_id"`
	ImportFilename *string    `json:"import_filename"`
	// SyncRunID and SyncRun: synchronization run (source api; null for the transactions synchronized before the
	// traceability was added)
	SyncRunID *uuid.UUID `json:"sync_run_id"`
	SyncRun   *SyncRun   `json:"sync_run"`
}

// TransactionEffect is the effect of a transaction on its position (account, asset), from the portfolio snapshots.
// The snapshots are daily: "before" is the end of the previous day with a change, "after" the end of the day of
// the transaction (other transactions of the same day are included).
type TransactionEffect struct {
	// Currency of the PRU (cost currency of the position)
	Currency          string `json:"currency" example:"EUR"`
	QuantityBefore    string `json:"quantity_before" example:"10"`
	QuantityAfter     string `json:"quantity_after" example:"5"`
	AverageCostBefore string `json:"average_cost_before" example:"101.5"`
	AverageCostAfter  string `json:"average_cost_after" example:"101.5"`
	CostBasisBefore   string `json:"cost_basis_before" example:"1015"`
	CostBasisAfter    string `json:"cost_basis_after" example:"507.5"`
	// RealizedPnl of a SELL: quantity × (unit price − PRU before) − fee, in Currency (null when not a sale or
	// when the transaction currency differs from Currency)
	RealizedPnl *string `json:"realized_pnl" example:"42.5"`
}

// TransactionDetail is the response of GET /transaction/{id}/detail
type TransactionDetail struct {
	// Transaction embeds its broker, account (id, name, type) and asset (logo included)
	Transaction Transaction       `json:"transaction"`
	Origin      TransactionOrigin `json:"origin"`
	// Effect is null when the portfolio has no snapshot of the position yet
	Effect *TransactionEffect `json:"effect"`
}
