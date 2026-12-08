package models

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

const (
	// ImportMaxFileSize is the maximum size of an imported file (10 MiB)
	ImportMaxFileSize = 10 << 20
	// ImportMaxRows is the maximum number of data rows of an imported file
	ImportMaxRows = 50000
	// ImportPreviewTTL is the validity of an import preview
	ImportPreviewTTL = 30 * time.Minute
	// DefaultImportPageSize is the default page size of the imports history
	DefaultImportPageSize = 25
)

// ImportRowStatus is the status of a previewed row
type ImportRowStatus string

// Declare constants of type ImportRowStatus
const (
	ImportRowNew       ImportRowStatus = "new"
	ImportRowDuplicate ImportRowStatus = "duplicate"
	ImportRowError     ImportRowStatus = "error"
)

var (
	ErrImportNotFound         = errors.New("import-not-found")
	ErrImportAlreadyCommitted = errors.New("import-already-committed")
	ErrImportFileInvalid      = errors.New("file-invalid")
	ErrImportFileTooLarge     = errors.New("file-too-large")
	ErrImportTooManyRows      = errors.New("file-too-many-rows")
	ErrImportPresetInvalid    = errors.New("preset-invalid")
	ErrImportPresetUndetected = errors.New("preset-not-detected")
	ErrImportMappingInvalid   = errors.New("mapping-invalid")
	ErrImportMappingRequired  = errors.New("mapping-required")
)

// ImportPresetColumn describes a column expected by a preset
type ImportPresetColumn struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Required bool   `json:"required"`
}

// ImportPresetInfo is the public description of an import preset
type ImportPresetInfo struct {
	ID          string               `json:"id" example:"binance_trades"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Formats     []string             `json:"formats" example:"csv,xlsx"`
	Validated   bool                 `json:"validated"`
	Columns     []ImportPresetColumn `json:"columns"`
}

// ImportMapping is the manual mapping of the generic preset: transaction field -> file column name,
// plus parsing options
type ImportMapping struct {
	Date             string                     `json:"date"`
	Type             string                     `json:"type,omitempty"`
	AssetSymbol      string                     `json:"asset_symbol"`
	AssetISIN        string                     `json:"asset_isin,omitempty"`
	AssetName        string                     `json:"asset_name,omitempty"`
	Quantity         string                     `json:"quantity"`
	Price            string                     `json:"price,omitempty"`
	PriceUnit        string                     `json:"price_unit,omitempty"`
	Currency         string                     `json:"currency,omitempty"`
	Fee              string                     `json:"fee,omitempty"`
	FeeCurrency      string                     `json:"fee_currency,omitempty"`
	ExternalID       string                     `json:"external_id,omitempty"`
	Notes            string                     `json:"notes,omitempty"`
	DateFormat       string                     `json:"date_format,omitempty" example:"auto"`
	DecimalSeparator string                     `json:"decimal_separator,omitempty" example:"."`
	DefaultType      TransactionType            `json:"default_type,omitempty"`
	DefaultCurrency  string                     `json:"default_currency,omitempty"`
	TypeValues       map[string]TransactionType `json:"type_values,omitempty"`
}

// ImportTransaction is the transaction built from an imported row:
// the TransactionInput fields plus the asset to resolve (asset_id is null when the asset will be created)
type ImportTransaction struct {
	AccountID   uuid.UUID       `json:"account_id"`
	AssetID     *uuid.UUID      `json:"asset_id"`
	Date        time.Time       `json:"date"`
	Type        TransactionType `json:"transaction_type"`
	Quantity    decimal.Decimal `json:"quantity" swaggertype:"string" example:"0.5"`
	Price       decimal.Decimal `json:"price" swaggertype:"string" example:"19.5"`
	PriceUnit   decimal.Decimal `json:"price_unit" swaggertype:"string" example:"39"`
	Currency    string          `json:"currency" example:"EUR"`
	Fee         decimal.Decimal `json:"fee" swaggertype:"string" example:"0"`
	FeeCurrency string          `json:"fee_currency" example:"EUR"`
	Notes       *string         `json:"notes"`
	AssetSymbol string          `json:"asset_symbol"`
	AssetISIN   *string         `json:"asset_isin"`
	AssetName   *string         `json:"asset_name"`
}

// ImportRow is a previewed row
type ImportRow struct {
	Line        int                `json:"line"`
	Status      ImportRowStatus    `json:"status" enums:"new,duplicate,error"`
	Errors      []string           `json:"errors"`
	Transaction *ImportTransaction `json:"transaction"`
	ExternalID  string             `json:"external_id"`
}

// ImportSummary counts the previewed rows
type ImportSummary struct {
	Total          int `json:"total"`
	New            int `json:"new"`
	Duplicate      int `json:"duplicate"`
	Error          int `json:"error"`
	AssetsToCreate int `json:"assets_to_create"`
}

// ImportPreview is the result of POST /import/preview
type ImportPreview struct {
	ID             uuid.UUID     `json:"id"`
	AccountID      uuid.UUID     `json:"account_id"`
	Preset         string        `json:"preset"`
	Filename       string        `json:"filename"`
	Format         string        `json:"format" enums:"csv,xlsx"`
	DetectedPreset *string       `json:"detected_preset"`
	Columns        []string      `json:"columns"`
	Rows           []ImportRow   `json:"rows"`
	Summary        ImportSummary `json:"summary"`
	ExpiresAt      time.Time     `json:"expires_at"`
}

// ImportCommitInput is the body of POST /import/{id}/commit
type ImportCommitInput struct {
	SkipLines []int `json:"skip_lines"`
}

// ImportResult is the result of POST /import/{id}/commit
type ImportResult struct {
	ID            uuid.UUID `json:"id"`
	Imported      int       `json:"imported"`
	Skipped       int       `json:"skipped"`
	Duplicates    int       `json:"duplicates"`
	Errors        int       `json:"errors"`
	AssetsCreated int       `json:"assets_created"`
}

// ImportRecord is an entry of the imports history
type ImportRecord struct {
	ID          uuid.UUID `json:"id" db:"id"`
	AccountID   uuid.UUID `json:"account_id" db:"account_id"`
	AccountName string    `json:"account_name" db:"account_name"`
	Filename    string    `json:"filename" db:"filename"`
	Preset      string    `json:"preset" db:"preset"`
	Imported    int       `json:"imported" db:"imported"`
	Skipped     int       `json:"skipped" db:"skipped"`
	Duplicates  int       `json:"duplicates" db:"duplicates"`
	Errors      int       `json:"errors" db:"errors"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
}

// ImportRecordPage documents Page[ImportRecord] in the swagger specification
type ImportRecordPage struct {
	Items    []ImportRecord `json:"items"`
	Total    int64          `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}
