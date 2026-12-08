package repositories

import (
	"database/sql"
	"errors"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// PostgresRepository is a postgres implementation of Repository
type PostgresRepository struct {
	conn *sqlx.DB
}

// NewPostgresRepository returns a new instance of PostgresRepository
func NewPostgresRepository(dbClient *sqlx.DB) Repository {
	var repo Repository = &PostgresRepository{conn: dbClient}
	return repo
}

const sessionColumns = `s.id, s.user_id, s.user_agent, s.ip_address, s.country_code, s.created_at, s.last_seen_at, s.expires_at, s.revoked_at`

// CreateSession stores a new session
func (r *PostgresRepository) CreateSession(session models.Session) error {
	query := `INSERT INTO user_sessions (id, user_id, user_agent, ip_address, country_code, created_at, last_seen_at, expires_at)
			  VALUES (:id, :user_id, :user_agent, :ip_address, :country_code, :created_at, :last_seen_at, :expires_at)`
	_, err := r.conn.NamedExec(query, map[string]interface{}{
		"id":           session.ID,
		"user_id":      session.UserID,
		"user_agent":   session.UserAgent,
		"ip_address":   session.IPAddress,
		"country_code": session.CountryCode,
		"created_at":   session.CreatedAt,
		"last_seen_at": session.LastSeenAt,
		"expires_at":   session.ExpiresAt,
	})
	return err
}

// GetSession returns a session, whatever its state
func (r *PostgresRepository) GetSession(id uuid.UUID) (models.Session, bool, error) {
	rows, err := r.conn.Queryx(`SELECT `+sessionColumns+` FROM user_sessions as s WHERE s.id = $1`, id)
	if err != nil {
		return models.Session{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.Session](rows)
}

// TouchSession records the activity of a session (at most once per TouchInterval)
func (r *PostgresRepository) TouchSession(id uuid.UUID) error {
	_, err := r.conn.Exec(`UPDATE user_sessions SET last_seen_at = NOW() WHERE id = $1 AND last_seen_at < $2`,
		id, time.Now().Add(-TouchInterval))
	return err
}

// DeviceKnown reports whether the user already has sessions, and whether one has this user agent
func (r *PostgresRepository) DeviceKnown(userID uuid.UUID, userAgent string) (bool, bool, error) {
	var result struct {
		Total int64 `db:"total"`
		Match int64 `db:"match"`
	}
	err := r.conn.Get(&result, `SELECT COUNT(*) AS total, COUNT(*) FILTER (WHERE user_agent = $2) AS match
								FROM user_sessions WHERE user_id = $1`, userID, userAgent)
	if err != nil {
		return false, false, err
	}
	return result.Total > 0, result.Match > 0, nil
}

// ListSessions returns the active sessions of a user (most recent activity first)
func (r *PostgresRepository) ListSessions(userID uuid.UUID) ([]models.Session, error) {
	rows, err := r.conn.Queryx(`SELECT `+sessionColumns+` FROM user_sessions as s
								WHERE s.user_id = $1 AND s.revoked_at IS NULL AND s.expires_at > NOW()
								ORDER BY s.last_seen_at DESC, s.id`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanAllStruct[models.Session](rows)
}

// RevokeSession revokes an active session of a user
func (r *PostgresRepository) RevokeSession(userID, id uuid.UUID) error {
	result, err := r.conn.Exec(`UPDATE user_sessions SET revoked_at = NOW()
								WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL AND expires_at > NOW()`, id, userID)
	if err != nil {
		return err
	}
	return noRowAsNotFound(result, models.ErrSessionNotFound)
}

// RevokeOtherSessions revokes every active session of a user but the given one
func (r *PostgresRepository) RevokeOtherSessions(userID, keepID uuid.UUID) (int64, error) {
	result, err := r.conn.Exec(`UPDATE user_sessions SET revoked_at = NOW()
								WHERE user_id = $1 AND id <> $2 AND revoked_at IS NULL AND expires_at > NOW()`, userID, keepID)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

const mcpTokenColumns = `t.id, t.user_id, t.name, t.token_hash, t.created_at, t.expires_at, t.last_used_at, t.revoked_at`

// CreateMCPToken stores a new token (hash only)
func (r *PostgresRepository) CreateMCPToken(token models.MCPToken) error {
	query := `INSERT INTO mcp_tokens (id, user_id, name, token_hash, created_at, expires_at)
			  VALUES (:id, :user_id, :name, :token_hash, :created_at, :expires_at)`
	_, err := r.conn.NamedExec(query, map[string]interface{}{
		"id":         token.ID,
		"user_id":    token.UserID,
		"name":       token.Name,
		"token_hash": token.TokenHash,
		"created_at": token.CreatedAt,
		"expires_at": token.ExpiresAt,
	})
	return err
}

// GetMCPTokenByHash returns a token by its hash, whatever its state
func (r *PostgresRepository) GetMCPTokenByHash(hash string) (models.MCPToken, bool, error) {
	rows, err := r.conn.Queryx(`SELECT `+mcpTokenColumns+` FROM mcp_tokens as t WHERE t.token_hash = $1`, hash)
	if err != nil {
		return models.MCPToken{}, false, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanFirstStruct[models.MCPToken](rows)
}

// ListMCPTokens returns the tokens of a user, newest first
func (r *PostgresRepository) ListMCPTokens(userID uuid.UUID) ([]models.MCPToken, error) {
	rows, err := r.conn.Queryx(`SELECT `+mcpTokenColumns+` FROM mcp_tokens as t
								WHERE t.user_id = $1 AND t.revoked_at IS NULL
								ORDER BY t.created_at DESC, t.id`, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanAllStruct[models.MCPToken](rows)
}

// RevokeMCPToken revokes an active token of a user
func (r *PostgresRepository) RevokeMCPToken(userID, id uuid.UUID) error {
	result, err := r.conn.Exec(`UPDATE mcp_tokens SET revoked_at = NOW()
								WHERE id = $1 AND user_id = $2 AND revoked_at IS NULL`, id, userID)
	if err != nil {
		return err
	}
	return noRowAsNotFound(result, models.ErrMCPTokenNotFound)
}

// TouchMCPToken records the usage of a token (at most once per TouchInterval)
func (r *PostgresRepository) TouchMCPToken(id uuid.UUID) error {
	_, err := r.conn.Exec(`UPDATE mcp_tokens SET last_used_at = NOW()
						   WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < $2)`, id, time.Now().Add(-TouchInterval))
	return err
}

func noRowAsNotFound(result interface{ RowsAffected() (int64, error) }, notFound error) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return notFound
	}
	return nil
}

// LastSessionCountry returns the country of the most recent session of a user having one ("" when none)
func (r *PostgresRepository) LastSessionCountry(userID uuid.UUID) (string, error) {
	var country string
	err := r.conn.Get(&country, `SELECT country_code FROM user_sessions
								 WHERE user_id = $1 AND country_code <> ''
								 ORDER BY created_at DESC LIMIT 1`, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return country, err
}
