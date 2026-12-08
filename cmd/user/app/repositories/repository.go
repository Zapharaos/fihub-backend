package repositories

import (
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"sync"
)

// Repository is a storage interface which can be implemented by multiple backend
// (in-memory map, sql database, in-memory cache, file system, ...)
// It allows standard CRUD operation on User
type Repository interface {
	Create(user models.UserWithPassword) (uuid.UUID, error)
	Get(userID uuid.UUID) (models.User, bool, error)
	GetByEmail(email string) (models.User, bool, error)
	Exists(email string) (bool, error)
	Authenticate(email string, password string) (models.User, bool, error)
	Update(user models.User) error
	UpdateWithPassword(user models.UserWithPassword) error
	Delete(userID uuid.UUID) error
	List() (models.Users, error)
	UpdatePreferences(userID uuid.UUID, prefs models.UserPreferences) error
	SetAvatar(userID uuid.UUID, mimeType string, data []byte) error
	GetAvatar(userID uuid.UUID) (models.UserAvatar, bool, error)
	DeleteAvatar(userID uuid.UUID) error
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
