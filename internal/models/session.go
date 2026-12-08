package models

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrSessionNotFound is returned when a session does not exist, is already revoked or belongs to another user
	ErrSessionNotFound = errors.New("session-not-found")
	// ErrMCPTokenNotFound is returned when a token does not exist, is already revoked or belongs to another user
	ErrMCPTokenNotFound = errors.New("mcp-token-not-found")
	// ErrMCPTokenNameInvalid is returned when the name of a token is too long
	ErrMCPTokenNameInvalid = errors.New("mcp-token-name-invalid")
)

// MCPTokenNameMaxLength is the maximum length of the name of a personal access token
const MCPTokenNameMaxLength = 120

// Session is a login session: one per issued JWT (its jti claim is the session ID)
type Session struct {
	ID          uuid.UUID  `json:"id" db:"id"`
	UserID      uuid.UUID  `json:"-" db:"user_id"`
	UserAgent   string     `json:"user_agent" db:"user_agent"`
	IPAddress   string     `json:"ip_address" db:"ip_address"`
	CountryCode string     `json:"country_code" db:"country_code" example:"FR"` // ISO 3166-1 alpha-2, empty when unknown
	CreatedAt   time.Time  `json:"created_at" db:"created_at"`
	LastSeenAt  time.Time  `json:"last_seen_at" db:"last_seen_at"`
	ExpiresAt   time.Time  `json:"expires_at" db:"expires_at"`
	RevokedAt   *time.Time `json:"-" db:"revoked_at"`
	Current     bool       `json:"current" db:"-"`
}

// IsActive reports whether the session can still authenticate requests
func (s Session) IsActive(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt)
}

// MCPToken is a personal access token (MCP clients). Only a keyed hash is stored, the plaintext is shown once.
type MCPToken struct {
	ID         uuid.UUID  `json:"id" db:"id"`
	UserID     uuid.UUID  `json:"-" db:"user_id"`
	Name       string     `json:"name" db:"name"`
	TokenHash  string     `json:"-" db:"token_hash"`
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at" db:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at" db:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at" db:"revoked_at"`
}

// IsActive reports whether the token can still authenticate requests
func (t MCPToken) IsActive(now time.Time) bool {
	return t.RevokedAt == nil && (t.ExpiresAt == nil || now.Before(*t.ExpiresAt))
}

// MCPTokenCreated is the response of a token creation: the plaintext token is only returned here
type MCPTokenCreated struct {
	MCPToken
	Token string `json:"token"`
}
