package repositories

import (
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// Repository is a storage interface which can be implemented by multiple backend
// (in-memory map, sql database, in-memory cache, file system, ...)
// It allows standard CRUD operation on Transaction
type Repository interface {
	Create(transactionInput models.TransactionInput) (uuid.UUID, error)
	Get(transactionID uuid.UUID) (models.Transaction, bool, error)
	Update(transactionInput models.TransactionInput) error
	Delete(transaction models.Transaction) error
	DeleteByBroker(transaction models.Transaction) error
	Exists(transactionID uuid.UUID, userID uuid.UUID) (bool, error)
	List(filter models.TransactionFilter) ([]models.Transaction, int64, error)
	StatsRows(filter models.TransactionStatsFilter) ([]models.TransactionStatsRow, error)
	// CashFlowRows returns the transactions of the bank accounts of the filter, chronologically, and the number of
	// bank accounts of the user
	CashFlowRows(filter models.CashFlowFilter) ([]models.TransactionStatsRow, int64, error)
}

var (
	_globalRepositoryMu sync.RWMutex
	_globalRepository   Repository
)

// R is used to access the global repository singleton
func R() Repository {
	_globalRepositoryMu.RLock()
	defer _globalRepositoryMu.RUnlock()

	repository := _globalRepository
	return repository
}

// ReplaceGlobals affect a new repository to the global repository singleton
func ReplaceGlobals(repository Repository) func() {
	_globalRepositoryMu.Lock()
	defer _globalRepositoryMu.Unlock()

	prev := _globalRepository
	_globalRepository = repository
	return func() { ReplaceGlobals(prev) }
}

// AssetRepository is a storage interface for Asset
type AssetRepository interface {
	Create(input models.AssetInput) (uuid.UUID, error)
	Get(assetID uuid.UUID) (models.Asset, bool, error)
	Update(assetID uuid.UUID, input models.AssetInput) error
	Delete(assetID uuid.UUID) error
	List(filter models.AssetFilter) ([]models.Asset, int64, error)
	FindDuplicate(input models.AssetInput) (models.Asset, bool, error)
	// SetPriceMapping sets the price mapping of an asset which has none yet (false when unknown or already mapped)
	SetPriceMapping(assetID uuid.UUID, input models.AssetInput) (bool, error)
	// SetAlias sets the custom name of an asset for a user (an empty alias removes it; false: unknown asset)
	SetAlias(userID, assetID uuid.UUID, alias string) (bool, error)
	// ListAliases returns the assets a user gave a custom name to (Alias set), by alias
	ListAliases(userID uuid.UUID) ([]models.Asset, error)
}

var (
	_globalAssetRepositoryMu sync.RWMutex
	_globalAssetRepository   AssetRepository
)

// A is used to access the global asset repository singleton
func A() AssetRepository {
	_globalAssetRepositoryMu.RLock()
	defer _globalAssetRepositoryMu.RUnlock()

	return _globalAssetRepository
}

// ReplaceAssetGlobals affect a new repository to the global asset repository singleton
func ReplaceAssetGlobals(repository AssetRepository) func() {
	_globalAssetRepositoryMu.Lock()
	defer _globalAssetRepositoryMu.Unlock()

	prev := _globalAssetRepository
	_globalAssetRepository = repository
	return func() { ReplaceAssetGlobals(prev) }
}

// AccountRepository is a storage interface for accounts and their encrypted credentials.
// Every account method is scoped by the owner user id.
type AccountRepository interface {
	Create(userID uuid.UUID, input models.AccountInput) (uuid.UUID, error)
	Get(userID, accountID uuid.UUID) (models.Account, bool, error)
	Update(userID, accountID uuid.UUID, input models.AccountInput) error
	Delete(userID, accountID uuid.UUID, cascade bool) error
	List(filter models.AccountFilter) ([]models.Account, error)
	UpsertCredentials(c StoredCredentials) (time.Time, error)
	GetCredentials(accountID uuid.UUID) (StoredCredentials, bool, error)
	DeleteCredentials(accountID uuid.UUID) error
}

var (
	_globalAccountRepositoryMu sync.RWMutex
	_globalAccountRepository   AccountRepository
)

// Accounts is used to access the global account repository singleton
func Accounts() AccountRepository {
	_globalAccountRepositoryMu.RLock()
	defer _globalAccountRepositoryMu.RUnlock()
	return _globalAccountRepository
}

// ReplaceAccountGlobals affect a new repository to the global account repository singleton
func ReplaceAccountGlobals(repository AccountRepository) func() {
	_globalAccountRepositoryMu.Lock()
	defer _globalAccountRepositoryMu.Unlock()
	prev := _globalAccountRepository
	_globalAccountRepository = repository
	return func() { ReplaceAccountGlobals(prev) }
}

// ImportRepository is a storage interface for file imports. Every method taking a user id is scoped by it.
type ImportRepository interface {
	ResolveAsset(symbol string, isin *string) (uuid.UUID, bool, error)
	ExistingExternalIDs(accountID uuid.UUID, externalIDs []string) (map[string]bool, error)
	SavePreview(userID uuid.UUID, preview models.ImportPreview) error
	Commit(userID, importID uuid.UUID, skip map[int]bool, assetTypeOf func(preset string) models.AssetType) (models.ImportResult, error)
	List(userID uuid.UUID, page, pageSize int) ([]models.ImportRecord, int64, error)
	Delete(userID, importID uuid.UUID) (int64, error)
}

var (
	_globalImportRepositoryMu sync.RWMutex
	_globalImportRepository   ImportRepository
)

// Imports is used to access the global import repository singleton
func Imports() ImportRepository {
	_globalImportRepositoryMu.RLock()
	defer _globalImportRepositoryMu.RUnlock()
	return _globalImportRepository
}

// ReplaceImportGlobals affect a new repository to the global import repository singleton
func ReplaceImportGlobals(repository ImportRepository) func() {
	_globalImportRepositoryMu.Lock()
	defer _globalImportRepositoryMu.Unlock()
	prev := _globalImportRepository
	_globalImportRepository = repository
	return func() { ReplaceImportGlobals(prev) }
}
