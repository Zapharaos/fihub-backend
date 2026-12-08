package repositories

import (
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"sync"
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
	FindExistingExternalIDs(userID, brokerID uuid.UUID, externalIDs []string) ([]string, error)
	StatsRows(filter models.TransactionStatsFilter) ([]models.TransactionStatsRow, error)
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
