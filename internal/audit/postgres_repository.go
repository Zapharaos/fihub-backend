package audit

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/utils"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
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

// HashEmail returns the hex SHA-256 of an email address (lower-cased): failed logins of unknown accounts
// are correlated through it without storing the address.
func HashEmail(email string) string {
	if strings.TrimSpace(email) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(sum[:])
}

const eventColumns = `e.id, e.user_id, u.email AS user_email,
	NULLIF(TRIM(CONCAT(u.first_name, ' ', u.last_name)), '') AS user_name,
	e.email_hash, e.event_type, e.resource_type, e.resource_id, e.status, e.ip_address, e.user_agent,
	e.country_code, e.metadata, e.occurred_at`

const eventFrom = ` FROM audit_events AS e LEFT JOIN users AS u ON u.id = e.user_id`

// Create stores an event
func (r *PostgresRepository) Create(event models.AuditEvent) error {
	if event.ID == uuid.Nil {
		event.ID = uuid.New()
	}
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now()
	}
	if event.Status == "" {
		event.Status = models.AuditStatusSuccess
	}
	metadata := string(event.Metadata)
	if metadata == "" {
		metadata = "{}"
	}

	query := `INSERT INTO audit_events (id, user_id, email_hash, event_type, resource_type, resource_id, status,
	                                    ip_address, user_agent, country_code, metadata, occurred_at)
			  VALUES (:id, :user_id, :email_hash, :event_type, :resource_type, :resource_id, :status,
			          :ip_address, :user_agent, :country_code, :metadata, :occurred_at)`
	_, err := r.conn.NamedExec(query, map[string]interface{}{
		"id":            event.ID,
		"user_id":       event.UserID,
		"email_hash":    event.EmailHash,
		"event_type":    event.EventType,
		"resource_type": event.ResourceType,
		"resource_id":   truncate(event.ResourceID, 64),
		"status":        event.Status,
		"ip_address":    truncate(event.IPAddress, 64),
		"user_agent":    truncate(event.UserAgent, models.AuditUserAgentMaxLength),
		"country_code":  event.CountryCode,
		"metadata":      metadata,
		"occurred_at":   event.OccurredAt.UTC(),
	})
	return err
}

func truncate(value string, max int) string {
	runes := []rune(value)
	if len(runes) > max {
		return string(runes[:max])
	}
	return value
}

// whereBuilder accumulates the conditions and the arguments of a query
type whereBuilder struct {
	conditions []string
	args       []interface{}
}

func (w *whereBuilder) add(condition string, arg interface{}) {
	w.args = append(w.args, arg)
	w.conditions = append(w.conditions, strings.ReplaceAll(condition, "?", fmt.Sprintf("$%d", len(w.args))))
}

func (w *whereBuilder) clause() string {
	if len(w.conditions) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.conditions, " AND ")
}

// List returns a page of events (newest first) and the total matching the filter
func (r *PostgresRepository) List(filter models.AuditEventFilter) ([]models.AuditEvent, int64, error) {
	var w whereBuilder
	if filter.UserID != nil {
		w.add("e.user_id = ?", *filter.UserID)
	}
	if len(filter.Types) > 0 {
		w.add("e.event_type = ANY(?)", pq.Array(filter.Types))
	}
	if filter.Status != "" {
		w.add("e.status = ?", filter.Status)
	}
	if filter.From != nil {
		w.add("e.occurred_at >= ?", filter.From.UTC())
	}
	if filter.To != nil {
		w.add("e.occurred_at <= ?", filter.To.UTC())
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		w.add(`(u.email ILIKE ? ESCAPE '\' OR e.ip_address ILIKE ? ESCAPE '\' OR e.resource_id ILIKE ? ESCAPE '\')`, "%"+escapeLike(search)+"%")
	}

	var total int64
	if err := r.conn.Get(&total, `SELECT COUNT(*)`+eventFrom+w.clause(), w.args...); err != nil {
		return nil, 0, err
	}

	args := append(append([]interface{}{}, w.args...), filter.PageSize, models.Offset(filter.Page, filter.PageSize))
	query := `SELECT ` + eventColumns + eventFrom + w.clause() +
		fmt.Sprintf(` ORDER BY e.occurred_at DESC, e.id LIMIT $%d OFFSET $%d`, len(args)-1, len(args))
	rows, err := r.conn.Queryx(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	items, err := utils.ScanAllStruct[models.AuditEvent](rows)
	return items, total, err
}

// ListSuspiciousLogins returns a page of the login_suspicious events (newest first)
func (r *PostgresRepository) ListSuspiciousLogins(from, to *time.Time, page, pageSize int) ([]models.AuditEvent, int64, error) {
	return r.List(models.AuditEventFilter{
		Types: []string{models.AuditLoginSuspicious}, From: from, To: to, Page: page, PageSize: pageSize,
	})
}

// CountLoginsByCountry counts the successful logins per country (every user, or the given one)
func (r *PostgresRepository) CountLoginsByCountry(userID *uuid.UUID) ([]models.LoginCountryStats, error) {
	query := `SELECT country_code,
	                 COUNT(*) AS count,
	                 COUNT(*) FILTER (WHERE event_type = 'login_suspicious') AS suspicious_count
			  FROM audit_events
			  WHERE country_code <> '' AND event_type IN ('login_success', 'login_suspicious')`
	args := []interface{}{}
	if userID != nil {
		query += ` AND user_id = $1`
		args = append(args, *userID)
	}
	query += ` GROUP BY country_code ORDER BY count DESC, country_code`

	rows, err := r.conn.Queryx(query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	return utils.ScanAllStruct[models.LoginCountryStats](rows)
}

// DeleteOlderThan removes the events older than the given date
func (r *PostgresRepository) DeleteOlderThan(before time.Time) (int64, error) {
	result, err := r.conn.Exec(`DELETE FROM audit_events WHERE occurred_at < $1`, before.UTC())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// escapeLike escapes the wildcards of a LIKE pattern
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
