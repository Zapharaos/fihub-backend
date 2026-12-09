package models

import (
	"errors"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const (
	// AssetSearchMinLength is the minimum length of an asset search query
	AssetSearchMinLength = 1
	// AssetSearchMaxLength is the maximum length of an asset search query
	AssetSearchMaxLength = 100
	// AssetPricesMaxDays bounds the range of a price history request
	AssetPricesMaxDays = 366 * 30
)

var (
	ErrAssetNotFound          = errors.New("asset-not-found")
	ErrAssetSearchInvalid     = errors.New("search-query-invalid")
	ErrAssetPriceNotManual    = errors.New("asset-price-not-manual")
	ErrAssetNotHeld           = errors.New("asset-not-held")
	ErrAssetPriceDateInvalid  = errors.New("price-date-invalid")
	ErrAssetPriceCloseInvalid = errors.New("price-close-invalid")
	ErrAssetPriceNotFound     = errors.New("price-not-found")
	ErrPriceRefreshBusy       = errors.New("price-refresh-busy")
)

// AssetCandidate is an asset proposed by a price provider (Yahoo Finance, CoinGecko)
type AssetCandidate struct {
	Symbol        string      `json:"symbol" example:"CW8"`
	Name          string      `json:"name" example:"Amundi MSCI World UCITS ETF"`
	ISIN          *string     `json:"isin" example:"LU1681043599"`
	Exchange      *string     `json:"exchange" example:"PAR"`
	QuoteCurrency *string     `json:"quote_currency" example:"EUR"`
	Type          AssetType   `json:"type" enums:"crypto,stock,etf,fund,bond,cash,other"`
	Source        PriceSource `json:"source" enums:"yahoo,coingecko"`
	SourceID      string      `json:"source_id" example:"CW8.PA"`
	// LogoURL is the image of the asset at the provider (CoinGecko only)
	LogoURL *string `json:"logo_url" example:"https://coin-images.coingecko.com/coins/images/1/large/bitcoin.png"`
}

// AssetSearchResult is the result of an asset search: the local assets and the provider candidates (the
// candidates already known locally are omitted)
type AssetSearchResult struct {
	Assets     []Asset          `json:"assets"`
	Candidates []AssetCandidate `json:"candidates"`
}

// AssetPrice is the close of an asset on a day
type AssetPrice struct {
	Date     string          `json:"date" example:"2026-01-30"`
	Close    decimal.Decimal `json:"close" swaggertype:"string" example:"512.34"`
	Currency string          `json:"currency" example:"EUR"`
	Source   PriceSource     `json:"source" enums:"yahoo,coingecko,manual"`
}

// ManualPriceInput is a close entered by a user for an asset with a manual price source
type ManualPriceInput struct {
	Date  string          `json:"date" example:"2026-01-30"`
	Close decimal.Decimal `json:"close" swaggertype:"string" example:"104.2"`
}

// ParseDay parses a YYYY-MM-DD day (UTC)
func ParseDay(value string) (time.Time, error) {
	return time.Parse(time.DateOnly, strings.TrimSpace(value))
}

// IsValid checks a ManualPriceInput: a day which is not in the future and a positive close
func (m ManualPriceInput) IsValid(now time.Time) (time.Time, error) {
	day, err := ParseDay(m.Date)
	if err != nil || day.After(now.UTC()) || day.Year() < 1900 {
		return time.Time{}, ErrAssetPriceDateInvalid
	}
	if !m.Close.IsPositive() {
		return time.Time{}, ErrAssetPriceCloseInvalid
	}
	return day, nil
}
