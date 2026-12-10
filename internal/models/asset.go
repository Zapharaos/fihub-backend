package models

import (
	"errors"
	"net/url"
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

// PriceSource is the provider of the daily closes of an asset
type PriceSource string

// Declare constants of type PriceSource
const (
	PriceSourceYahoo     PriceSource = "yahoo"
	PriceSourceCoinGecko PriceSource = "coingecko"
	PriceSourceManual    PriceSource = "manual"
	PriceSourceNone      PriceSource = "none"
)

// PriceSources lists every valid PriceSource
var PriceSources = []PriceSource{PriceSourceYahoo, PriceSourceCoinGecko, PriceSourceManual, PriceSourceNone}

// IsValid checks if a PriceSource is valid
func (p PriceSource) IsValid() bool {
	for _, v := range PriceSources {
		if p == v {
			return true
		}
	}
	return false
}

// IsProvider indicates whether the closes are fetched from an external provider
func (p PriceSource) IsProvider() bool {
	return p == PriceSourceYahoo || p == PriceSourceCoinGecko
}

const (
	assetSymbolMaxLength = 100
	assetNameMaxLength   = 255
	// AssetExchangeMaxLength is the maximum length of the exchange (place of quotation) of an asset
	AssetExchangeMaxLength = 50
	// AssetPriceSourceIDMaxLength is the maximum length of the identifier of an asset at its price provider
	AssetPriceSourceIDMaxLength = 100
	// AssetLogoURLMaxLength is the maximum length of the logo URL of an asset
	AssetLogoURLMaxLength = 500
)

var (
	ErrAssetInvalid = errors.New("asset-invalid")
	// ErrAssetAliasInvalid is returned for an alias longer than AssetAliasMaxLength
	ErrAssetAliasInvalid = errors.New("asset-alias-invalid")
	ErrAssetExists       = errors.New("asset-exists")
	ErrAssetInUse        = errors.New("asset-in-use")
	// ErrAssetPriceMappingInvalid: invalid price source, missing source id or quote currency
	ErrAssetPriceMappingInvalid = errors.New("asset-price-mapping-invalid")
	// ErrAssetLogoInvalid: the logo is not an https URL of at most AssetLogoURLMaxLength characters
	ErrAssetLogoInvalid = errors.New("asset-logo-invalid")

	// ErrAssetCountryInvalid: the country is not an ISO 3166-1 alpha-2 code
	ErrAssetCountryInvalid = errors.New("asset-country-invalid")

	isinRegex    = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{9}[0-9]$`)
	countryRegex = regexp.MustCompile(`^[A-Z]{2}$`)

	// isinInternationalPrefixes are ISIN prefixes which do not name a country (Euroclear/Clearstream, EU...)
	isinInternationalPrefixes = map[string]bool{"XS": true, "EU": true, "XA": true, "XB": true, "XC": true,
		"XD": true, "QS": true, "QT": true}
)

// CountryFromISIN returns the country of a stock from the prefix of its ISIN (the country of the issuer).
// Only a stock is derived: the ISIN prefix of an ETF or fund is its domicile, not its exposure. Returns nil for
// the other types, a missing ISIN or an international prefix.
func CountryFromISIN(t AssetType, isin *string) *string {
	if t != AssetStock || isin == nil || !isinRegex.MatchString(*isin) {
		return nil
	}
	prefix := (*isin)[:2]
	if isinInternationalPrefixes[prefix] {
		return nil
	}
	return &prefix
}

// IsValidCountry checks if a value is an ISO 3166-1 alpha-2 code (two upper-case letters)
func IsValidCountry(value string) bool {
	return countryRegex.MatchString(value)
}

// Asset represents a financial asset (crypto, stock, etf...)
type Asset struct {
	ID     uuid.UUID `json:"id" db:"id"`
	Symbol string    `json:"symbol" db:"symbol"`
	Name   string    `json:"name" db:"name"`
	Type   AssetType `json:"type" db:"type"`
	ISIN   *string   `json:"isin" db:"isin"`
	// QuoteCurrency is the currency of the quotation (and of the closes)
	QuoteCurrency *string `json:"quote_currency" db:"quote_currency" example:"EUR"`
	// Exchange is the place of quotation (e.g. EPA, NMS)
	Exchange *string `json:"exchange" db:"exchange" example:"EPA"`
	// PriceSource is the provider of the daily closes
	PriceSource PriceSource `json:"price_source" db:"price_source" enums:"yahoo,coingecko,manual,none"`
	// PriceSourceID is the identifier of the asset at its provider (e.g. CW8.PA, bitcoin)
	PriceSourceID *string `json:"price_source_id" db:"price_source_id" example:"CW8.PA"`
	// LastPriceDate is the day of the last known close
	LastPriceDate *time.Time `json:"last_price_date" db:"last_price_date" swaggertype:"string" format:"date"`
	// LogoURL is the logo of the asset (null: the UI shows the initials)
	LogoURL *string `json:"logo_url" db:"logo_url" example:"https://coin-images.coingecko.com/coins/images/1/large/bitcoin.png"`
	// Country is the ISO 3166-1 alpha-2 country of the issuer (stocks) or the domicile (funds, set by an
	// administrator); null for the crypto-assets and when unknown
	Country *string `json:"country" db:"country" example:"FR"`
	// Alias is the custom name the current user gave to the asset (only set by the alias endpoints)
	Alias     *string   `json:"alias,omitempty" db:"alias" example:"PEA S&P 500"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// AssetInput is the writable part of an Asset
type AssetInput struct {
	Symbol string    `json:"symbol"`
	Name   string    `json:"name"`
	Type   AssetType `json:"type"`
	ISIN   *string   `json:"isin,omitempty"`
	// QuoteCurrency is required for a yahoo or manual price source (coingecko defaults to USD)
	QuoteCurrency *string     `json:"quote_currency,omitempty" example:"EUR"`
	Exchange      *string     `json:"exchange,omitempty" example:"EPA"`
	PriceSource   PriceSource `json:"price_source,omitempty" enums:"yahoo,coingecko,manual,none"`
	// PriceSourceID is required for the yahoo and coingecko price sources
	PriceSourceID *string `json:"price_source_id,omitempty" example:"CW8.PA"`
	// LogoURL (https URL, max 500 characters). On update: absent keeps the logo, an empty string clears it.
	// On creation, only a CoinGecko image is accepted (the administrators set the other logos).
	LogoURL *string `json:"logo_url,omitempty" example:"https://coin-images.coingecko.com/coins/images/1/large/bitcoin.png"`
	// Country (ISO 3166-1 alpha-2). On update: absent keeps the country, an empty string clears it.
	// On creation, absent: derived from the ISIN prefix for a stock (see CountryFromISIN).
	Country *string `json:"country,omitempty" example:"FR"`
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
	a.PriceSource = PriceSource(strings.ToLower(strings.TrimSpace(string(a.PriceSource))))
	if a.PriceSource == "" {
		a.PriceSource = PriceSourceNone
	}
	a.QuoteCurrency = trimOptional(a.QuoteCurrency)
	if a.QuoteCurrency != nil {
		currency := NormalizeCurrency(*a.QuoteCurrency)
		a.QuoteCurrency = &currency
	}
	// an asset priced by CoinGecko is a crypto-asset (CoinGecko only lists those)
	if a.PriceSource == PriceSourceCoinGecko && (a.Type == "" || a.Type == AssetOther) {
		a.Type = AssetCrypto
	}
	if a.QuoteCurrency == nil && a.PriceSource == PriceSourceCoinGecko {
		usd := "USD"
		a.QuoteCurrency = &usd
	}
	a.Exchange = trimOptional(a.Exchange)
	a.PriceSourceID = trimOptional(a.PriceSourceID)
	if a.PriceSource == PriceSourceNone {
		a.PriceSourceID = nil
	}
	if a.LogoURL != nil {
		logo := strings.TrimSpace(*a.LogoURL)
		a.LogoURL = &logo
	}
	if a.Country != nil {
		country := strings.ToUpper(strings.TrimSpace(*a.Country))
		a.Country = &country
	}
}

// trimOptional trims an optional string (an empty string becomes nil)
func trimOptional(s *string) *string {
	if s == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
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
	if a.LogoURL != nil && *a.LogoURL != "" && !IsValidLogoURL(*a.LogoURL) {
		return false, ErrAssetLogoInvalid
	}
	if a.Country != nil && *a.Country != "" && !IsValidCountry(*a.Country) {
		return false, ErrAssetCountryInvalid
	}
	return a.isPriceMappingValid()
}

// isPriceMappingValid checks the price mapping of an AssetInput (an empty source means none)
func (a *AssetInput) isPriceMappingValid() (bool, error) {
	source := a.PriceSource
	if source == "" {
		source = PriceSourceNone
	}
	if !source.IsValid() {
		return false, ErrAssetPriceMappingInvalid
	}
	if a.QuoteCurrency != nil && !IsValidCurrency(*a.QuoteCurrency) {
		return false, ErrAssetPriceMappingInvalid
	}
	if a.Exchange != nil && len(*a.Exchange) > AssetExchangeMaxLength {
		return false, ErrAssetPriceMappingInvalid
	}
	if a.PriceSourceID != nil && len(*a.PriceSourceID) > AssetPriceSourceIDMaxLength {
		return false, ErrAssetPriceMappingInvalid
	}
	if source.IsProvider() && a.PriceSourceID == nil {
		return false, ErrAssetPriceMappingInvalid
	}
	if source != PriceSourceNone && a.QuoteCurrency == nil {
		return false, ErrAssetPriceMappingInvalid
	}
	return true, nil
}

// IsValidISIN checks if a value is a 12 characters ISIN code
func IsValidISIN(value string) bool {
	return isinRegex.MatchString(value)
}

// IsValidLogoURL checks that a logo is an absolute https URL of at most AssetLogoURLMaxLength characters
func IsValidLogoURL(value string) bool {
	if len(value) > AssetLogoURLMaxLength {
		return false
	}
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// IsCoinGeckoLogoURL indicates whether a logo is hosted by CoinGecko (accepted on the asset creation)
func IsCoinGeckoLogoURL(value string) bool {
	if !IsValidLogoURL(value) {
		return false
	}
	u, _ := url.Parse(value)
	host := strings.ToLower(u.Hostname())
	return host == "coingecko.com" || strings.HasSuffix(host, ".coingecko.com")
}

// AssetAliasMaxLength is the maximum length (characters) of the custom name of an asset
const AssetAliasMaxLength = 100

// NormalizeAssetAlias trims an alias and checks its length (an empty alias removes it)
func NormalizeAssetAlias(alias string) (string, error) {
	alias = strings.TrimSpace(alias)
	if len([]rune(alias)) > AssetAliasMaxLength {
		return "", ErrAssetAliasInvalid
	}
	return alias, nil
}
