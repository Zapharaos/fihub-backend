package models

import "errors"

const (
	// DefaultPage is the page used when none is provided
	DefaultPage = 1
	// DefaultAssetPageSize is the default page size for assets
	DefaultAssetPageSize = 20
	// DefaultTransactionPageSize is the default page size for transactions
	DefaultTransactionPageSize = 25
	// MaxPageSize is the maximum page size accepted by the REST API
	MaxPageSize = 200
	// MaxExportRows is the maximum number of rows of a transactions export
	MaxExportRows = 50000
)

var ErrPageInvalid = errors.New("page-invalid")

// Page is a generic paginated response
type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

// NewPage builds a Page, never returning a nil items slice
func NewPage[T any](items []T, total int64, page, pageSize int) Page[T] {
	if items == nil {
		items = []T{}
	}
	return Page[T]{Items: items, Total: total, Page: page, PageSize: pageSize}
}

// NormalizePagination applies defaults and validates page and pageSize against maxPageSize
func NormalizePagination(page, pageSize, defaultPageSize, maxPageSize int) (int, int, error) {
	if page == 0 {
		page = DefaultPage
	}
	if pageSize == 0 {
		pageSize = defaultPageSize
	}
	if page < 1 || pageSize < 1 || pageSize > maxPageSize {
		return 0, 0, ErrPageInvalid
	}
	return page, pageSize, nil
}

// Offset returns the SQL offset of a page
func Offset(page, pageSize int) int {
	return (page - 1) * pageSize
}

// TransactionPage documents Page[Transaction] in the swagger specification
type TransactionPage struct {
	Items    []Transaction `json:"items"`
	Total    int64         `json:"total"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
}

// AssetPage documents Page[Asset] in the swagger specification
type AssetPage struct {
	Items    []Asset `json:"items"`
	Total    int64   `json:"total"`
	Page     int     `json:"page"`
	PageSize int     `json:"page_size"`
}
