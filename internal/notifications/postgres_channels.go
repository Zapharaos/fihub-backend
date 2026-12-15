package notifications

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// channelRow is a notification_channels row
type channelRow struct {
	ID        uuid.UUID      `db:"id"`
	UserID    uuid.UUID      `db:"user_id"`
	Type      string         `db:"type"`
	Name      string         `db:"name"`
	Config    sql.NullString `db:"config"`
	Username  string         `db:"username"`
	AvatarURL string         `db:"avatar_url"`
	IconURL   string         `db:"icon_url"`
	Enabled   bool           `db:"enabled"`
	CreatedAt time.Time      `db:"created_at"`
}

// channelConfig is the encrypted part of a channel
type channelConfig struct {
	URL string `json:"url"`
}

// sealChannelURL encrypts the url of a channel, bound to its id
func sealChannelURL(id uuid.UUID, url string) (sql.NullString, error) {
	if url == "" {
		return sql.NullString{}, nil
	}
	keyring := crypto.K()
	if keyring == nil {
		return sql.NullString{}, crypto.ErrMissingKey
	}
	plaintext, _ := json.Marshal(channelConfig{URL: url})
	env, err := keyring.Encrypt(plaintext, []byte(id.String()))
	if err != nil {
		return sql.NullString{}, err
	}
	raw, err := json.Marshal(env)
	return sql.NullString{String: string(raw), Valid: true}, err
}

func (row channelRow) toModel() models.NotificationChannel {
	c := models.NotificationChannel{ID: row.ID, UserID: row.UserID, Type: row.Type, Name: row.Name, Username: row.Username,
		AvatarURL: row.AvatarURL, IconURL: row.IconURL, Enabled: row.Enabled, CreatedAt: row.CreatedAt}
	if keyring := crypto.K(); row.Config.Valid && keyring != nil {
		var env crypto.Envelope
		if json.Unmarshal([]byte(row.Config.String), &env) == nil {
			if plaintext, err := keyring.Decrypt(env, []byte(row.ID.String())); err == nil {
				var cfg channelConfig
				_ = json.Unmarshal(plaintext, &cfg)
				c.URL = cfg.URL
			}
		}
	}
	c.URLMasked = MaskURL(c.URL)
	return c
}

const channelColumns = `id, user_id, type, name, config, username, avatar_url, icon_url, enabled, created_at`

// ListChannels implements Repository
func (r *PostgresRepository) ListChannels(userID uuid.UUID) ([]models.NotificationChannel, error) {
	var rows []channelRow
	if err := r.conn.Select(&rows, `SELECT `+channelColumns+` FROM notification_channels WHERE user_id = $1 ORDER BY created_at`, userID); err != nil {
		return nil, err
	}
	out := make([]models.NotificationChannel, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toModel())
	}
	return out, nil
}

// GetChannel implements Repository
func (r *PostgresRepository) GetChannel(userID, id uuid.UUID) (models.NotificationChannel, error) {
	var row channelRow
	err := r.conn.Get(&row, `SELECT `+channelColumns+` FROM notification_channels WHERE user_id = $1 AND id = $2`, userID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return models.NotificationChannel{}, models.ErrNotificationNotFound
	}
	if err != nil {
		return models.NotificationChannel{}, err
	}
	return row.toModel(), nil
}

// CreateChannel implements Repository
func (r *PostgresRepository) CreateChannel(c models.NotificationChannel) error {
	config, err := sealChannelURL(c.ID, c.URL)
	if err != nil {
		return err
	}
	_, err = r.conn.Exec(`INSERT INTO notification_channels (id, user_id, type, name, config, username, avatar_url, icon_url, enabled, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
		c.ID, c.UserID, c.Type, c.Name, config, c.Username, c.AvatarURL, c.IconURL, c.Enabled, c.CreatedAt)
	return err
}

// UpdateChannel implements Repository
func (r *PostgresRepository) UpdateChannel(c models.NotificationChannel) error {
	config, err := sealChannelURL(c.ID, c.URL)
	if err != nil {
		return err
	}
	result, err := r.conn.Exec(`UPDATE notification_channels SET name = $3, config = COALESCE($4, config), username = $5,
		avatar_url = $6, icon_url = $7, enabled = $8 WHERE user_id = $1 AND id = $2`,
		c.UserID, c.ID, c.Name, config, c.Username, c.AvatarURL, c.IconURL, c.Enabled)
	if err != nil {
		return err
	}
	return notFoundIfNoRow(result)
}

// DeleteChannel implements Repository (its rules and queued deliveries are cascaded)
func (r *PostgresRepository) DeleteChannel(userID, id uuid.UUID) error {
	result, err := r.conn.Exec(`DELETE FROM notification_channels WHERE user_id = $1 AND id = $2`, userID, id)
	if err != nil {
		return err
	}
	return notFoundIfNoRow(result)
}

// ListRules implements Repository
func (r *PostgresRepository) ListRules(userID uuid.UUID) ([]models.NotificationRule, error) {
	rules := []models.NotificationRule{}
	err := r.conn.Select(&rules, `SELECT scope_kind, scope_key, channel_id, enabled, frequency FROM notification_rules
		WHERE user_id = $1 ORDER BY scope_kind, scope_key, channel_id`, userID)
	return rules, err
}

// ReplaceRules implements Repository (the channels must belong to the user)
func (r *PostgresRepository) ReplaceRules(userID uuid.UUID, rules []models.NotificationRule) error {
	tx, err := r.conn.Beginx()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(`DELETE FROM notification_rules WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for _, rule := range rules {
		result, err := tx.Exec(`INSERT INTO notification_rules (user_id, scope_kind, scope_key, channel_id, enabled, frequency)
			SELECT $1, $2, $3, id, $5, $6 FROM notification_channels WHERE id = $4 AND user_id = $1
			ON CONFLICT DO NOTHING`, userID, rule.ScopeKind, rule.ScopeKey, rule.ChannelID, rule.Enabled, rule.Frequency)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return models.ErrNotificationChannelInvalid
		}
	}
	return tx.Commit()
}

// Enqueue implements Repository
func (r *PostgresRepository) Enqueue(item QueuedNotification) error {
	_, err := r.conn.Exec(`INSERT INTO notification_digest_queue (user_id, channel_id, type, data, frequency, due_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, item.UserID, item.ChannelID, item.Type, string(item.Data), item.Frequency, item.DueAt, item.CreatedAt)
	return err
}

// PopDue implements Repository: deleting with RETURNING claims the rows atomically
func (r *PostgresRepository) PopDue(now time.Time) ([]QueuedNotification, error) {
	items := []QueuedNotification{}
	err := r.conn.Select(&items, `DELETE FROM notification_digest_queue WHERE due_at <= $1
		RETURNING user_id, channel_id, type, data, frequency, due_at, created_at`, now)
	return items, err
}

// UserEmail implements Repository
func (r *PostgresRepository) UserEmail(userID uuid.UUID) (string, error) {
	var email string
	err := r.conn.Get(&email, `SELECT email FROM users WHERE id = $1`, userID)
	return email, err
}
