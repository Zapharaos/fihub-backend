package notifications

import (
	"encoding/json"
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

// Create inserts a notification (data is serialized as JSON, nil means an empty object)
func (r *PostgresRepository) Create(userID uuid.UUID, notificationType string, data any) error {
	if data == nil {
		data = map[string]any{}
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}

	query := `INSERT INTO notifications (id, user_id, type, data, created_at)
			  VALUES (:id, :user_id, :type, :data, :created_at)`
	params := map[string]interface{}{
		"id":         uuid.New(),
		"user_id":    userID,
		"type":       notificationType,
		"data":       string(payload),
		"created_at": time.Now().Truncate(1 * time.Millisecond).UTC(),
	}

	_, err = r.conn.NamedExec(query, params)
	return err
}

// List returns a page of notifications (newest first) and the total matching the filter
func (r *PostgresRepository) List(userID uuid.UUID, onlyUnread bool, limit, offset int) ([]models.Notification, int64, error) {
	filter := ""
	if onlyUnread {
		filter = " AND n.read_at IS NULL"
	}

	var total int64
	countQuery := `SELECT COUNT(*) FROM notifications as n WHERE n.user_id = $1` + filter
	if err := r.conn.Get(&total, countQuery, userID); err != nil {
		return nil, 0, err
	}

	query := `SELECT n.id, n.user_id, n.type, n.data, n.read_at, n.created_at
			  FROM notifications as n
			  WHERE n.user_id = $1` + filter + `
			  ORDER BY n.created_at DESC, n.id
			  LIMIT $2 OFFSET $3`
	rows, err := r.conn.Queryx(query, userID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items, err := utils.ScanAllStruct[models.Notification](rows)
	return items, total, err
}

// CountUnread returns the number of unread notifications of a user
func (r *PostgresRepository) CountUnread(userID uuid.UUID) (int64, error) {
	var count int64
	err := r.conn.Get(&count, `SELECT COUNT(*) FROM notifications WHERE user_id = $1 AND read_at IS NULL`, userID)
	return count, err
}

// MarkRead marks a notification as read (idempotent)
func (r *PostgresRepository) MarkRead(userID, id uuid.UUID) error {
	result, err := r.conn.Exec(`UPDATE notifications SET read_at = COALESCE(read_at, NOW()) WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	return notFoundIfNoRow(result)
}

// MarkAllRead marks every unread notification of a user as read and returns how many were updated
func (r *PostgresRepository) MarkAllRead(userID uuid.UUID) (int64, error) {
	result, err := r.conn.Exec(`UPDATE notifications SET read_at = NOW() WHERE user_id = $1 AND read_at IS NULL`, userID)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Delete removes a notification
func (r *PostgresRepository) Delete(userID, id uuid.UUID) error {
	result, err := r.conn.Exec(`DELETE FROM notifications WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	return notFoundIfNoRow(result)
}

func notFoundIfNoRow(result interface{ RowsAffected() (int64, error) }) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return models.ErrNotificationNotFound
	}
	return nil
}
