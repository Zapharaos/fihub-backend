package models

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AssetType is the category of an asset
type AssetType string

// Declare constants of type AssetType
const (
	AssetCrypto AssetType = "crypto"
	AssetStock  AssetType = "stock"
	AssetETF    AssetType = "etf"
	AssetFund   AssetType = "fund"
	AssetBond   AssetType = "bond"
	AssetCash   AssetType = "cash"
	AssetOther  AssetType = "other"
)

// AssetTypes lists every valid AssetType
var AssetTypes = []AssetType{AssetCrypto, AssetStock, AssetETF, AssetFund, AssetBond, AssetCash, AssetOther}

const (
	assetSymbolMaxLength = 100
	assetNameMaxLength   = 255
)

var (
	ErrAssetInvalid = errors.New("asset-invalid")
	ErrAssetExists  = errors.New("asset-exists")
	ErrAssetInUse   = errors.New("asset-in-use")

	isinRegex = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{9}[0-9]$`)
)

// Asset represents a financial asset (crypto, stock, etf...)
type Asset struct {
	ID        uuid.UUID `json:"id" db:"id"`
	Symbol    string    `json:"symbol" db:"symbol"`
	Name      string    `json:"name" db:"name"`
	Type      AssetType `json:"type" db:"type"`
	ISIN      *string   `json:"isin" db:"isin"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// AssetInput is the writable part of an Asset
type AssetInput struct {
	Symbol string    `json:"symbol"`
	Name   string    `json:"name"`
	Type   AssetType `json:"type"`
	ISIN   *string   `json:"isin,omitempty"`
}

// AssetFilter holds the list parameters for assets
type AssetFilter struct {
	Search   string
	Type     AssetType
	Page     int
	PageSize int
}

// IsValid checks if an AssetType is valid
func (t AssetType) IsValid() bool {
	for _, v := range AssetTypes {
		if t == v {
			return true
		}
	}
	return false
}

// Normalize trims the input values and upper-cases the ISIN (an empty ISIN becomes nil)
func (a *AssetInput) Normalize() {
	a.Symbol = strings.TrimSpace(a.Symbol)
	a.Name = strings.TrimSpace(a.Name)
	a.Type = AssetType(strings.ToLower(strings.TrimSpace(string(a.Type))))
	if a.ISIN != nil {
		isin := strings.ToUpper(strings.TrimSpace(*a.ISIN))
		if isin == "" {
			a.ISIN = nil
		} else {
			a.ISIN = &isin
		}
	}
}

// IsValid checks if an AssetInput is valid
// * Symbol is mandatory (max 100 characters)
// * Name is mandatory (max 255 characters)
// * Type must be valid (see AssetType)
// * ISIN, when present, must be a 12 characters ISIN code
func (a *AssetInput) IsValid() (bool, error) {
	if a.Symbol == "" || len(a.Symbol) > assetSymbolMaxLength {
		return false, ErrAssetInvalid
	}
	if a.Name == "" || len(a.Name) > assetNameMaxLength {
		return false, ErrAssetInvalid
	}
	if !a.Type.IsValid() {
		return false, ErrAssetInvalid
	}
	if a.ISIN != nil && !isinRegex.MatchString(*a.ISIN) {
		return false, ErrAssetInvalid
	}
	return true, nil
}
