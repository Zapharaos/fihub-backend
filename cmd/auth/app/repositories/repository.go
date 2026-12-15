package repositories

import (
	"errors"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// Repository stores the login sessions and the personal access tokens
type Repository interface {
	// CreateSession stores a new session
	CreateSession(session models.Session) error
	// GetSession returns a session, whatever its state (revoked or expired included)
	GetSession(id uuid.UUID) (models.Session, bool, error)
	// TouchSession records the activity of a session (throttled to one write per minute)
	TouchSession(id uuid.UUID) error
	// DeviceKnown reports whether the user already has sessions, and whether one has this user agent
	DeviceKnown(userID uuid.UUID, userAgent string) (hasSessions bool, known bool, err error)
	// LastSessionCountry returns the country of the most recent session of a user having one ("" when none)
	LastSessionCountry(userID uuid.UUID) (string, error)
	// ListSessions returns the active sessions of a user (most recent activity first)
	ListSessions(userID uuid.UUID) ([]models.Session, error)
	// RevokeSession revokes an active session of a user
	RevokeSession(userID, id uuid.UUID) error
	// RevokeOtherSessions revokes every active session of a user but the given one (uuid.Nil revokes all)
	RevokeOtherSessions(userID, keepID uuid.UUID) (int64, error)

	// GetSetting returns an instance setting (app_settings)
	GetSetting(key string) (string, bool, error)
	// SetSetting creates or replaces an instance setting
	SetSetting(key, value string) error

	// CreateMCPToken stores a new token (hash only)
	CreateMCPToken(token models.MCPToken) error
	// GetMCPTokenByHash returns a token by its hash, whatever its state
	GetMCPTokenByHash(hash string) (models.MCPToken, bool, error)
	// ListMCPTokens returns the tokens of a user, newest first
	ListMCPTokens(userID uuid.UUID) ([]models.MCPToken, error)
	// RevokeMCPToken revokes an active token of a user
	RevokeMCPToken(userID, id uuid.UUID) error
	// TouchMCPToken records the usage of a token (throttled to one write per minute)
	TouchMCPToken(id uuid.UUID) error

	// GetTwoFactor returns the TOTP configuration of a user (pending or enabled)
	GetTwoFactor(userID uuid.UUID) (models.TwoFactor, bool, error)
	// SavePendingTwoFactor stores (or replaces) a pending secret; ErrTwoFactorAlreadyEnabled when 2FA is enabled
	SavePendingTwoFactor(tf models.TwoFactor) error
	// EnableTwoFactor confirms a pending configuration and stores its recovery codes (hashes)
	EnableTwoFactor(userID uuid.UUID, step int64, recoveryCodeHashes []string) error
	// ConsumeTwoFactorStep records an accepted time step; false when it was already used (replay)
	ConsumeTwoFactorStep(userID uuid.UUID, step int64) (bool, error)
	// DeleteTwoFactor disables two-factor authentication and removes the recovery codes
	DeleteTwoFactor(userID uuid.UUID) error
	// ReplaceRecoveryCodes invalidates every recovery code of a user and stores new ones (hashes)
	ReplaceRecoveryCodes(userID uuid.UUID, hashes []string) error
	// ConsumeRecoveryCode marks an unused recovery code as used; false when none matches
	ConsumeRecoveryCode(userID uuid.UUID, hash string) (bool, error)
	// CountRecoveryCodes returns the number of unused recovery codes of a user
	CountRecoveryCodes(userID uuid.UUID) (int, error)
}

var (
	// ErrTwoFactorAlreadyEnabled is returned when a setup is started while 2FA is already enabled
	ErrTwoFactorAlreadyEnabled = errors.New("two-factor-already-enabled")
	// ErrTwoFactorNotFound is returned when no pending configuration exists
	ErrTwoFactorNotFound = errors.New("two-factor-not-found")
)

// TouchInterval is the minimum delay between two "last seen" writes
const TouchInterval = time.Minute

var (
	_globalRepositoryMu sync.RWMutex
	_globalRepository   Repository
)

// R is used to access the global repository singleton
func R() Repository {
	_globalRepositoryMu.RLock()
	defer _globalRepositoryMu.RUnlock()

	return _globalRepository
}

// ReplaceGlobals affect a new repository to the global repository singleton
func ReplaceGlobals(repository Repository) func() {
	_globalRepositoryMu.Lock()
	defer _globalRepositoryMu.Unlock()

	prev := _globalRepository
	_globalRepository = repository
	return func() { ReplaceGlobals(prev) }
}
