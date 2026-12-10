package repositories

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/shopspring/decimal"
)

// Target dimensions
const (
	TargetDimensionAssetType = "asset_type"
	TargetDimensionCountry   = "country"
	TargetDimensionCurrency  = "currency"
	TargetDimensionAsset     = "asset"
)

// ErrTargetsInvalid is returned when a set of targets is invalid (unknown dimension, empty or too long key, target
// outside [0, 1], duplicate key, or a dimension summing above 1)
var ErrTargetsInvalid = errors.New("targets-invalid")

// AllocationTarget is an allocation target of a user
type AllocationTarget struct {
	Dimension string          `db:"dimension"`
	Key       string          `db:"key"`
	Target    decimal.Decimal `db:"target"`
	UpdatedAt time.Time       `db:"updated_at"`
}

// TargetsRepository stores the allocation targets
type TargetsRepository interface {
	// ListTargets returns the targets of a user
	ListTargets(ctx context.Context, userID uuid.UUID) ([]AllocationTarget, error)
	// ReplaceTargets replaces the full set of targets of a user (ErrTargetsInvalid when invalid)
	ReplaceTargets(ctx context.Context, userID uuid.UUID, targets []AllocationTarget) error
}

// NormalizeTargets validates a set of targets and normalizes the keys (country and currency upper-cased, asset
// uuid lower-cased): per dimension the sum must be ≤ 1
func NormalizeTargets(targets []AllocationTarget) ([]AllocationTarget, error) {
	out := make([]AllocationTarget, 0, len(targets))
	sums := map[string]decimal.Decimal{}
	seen := map[string]bool{}
	for _, t := range targets {
		t.Key = strings.TrimSpace(t.Key)
		switch t.Dimension {
		case TargetDimensionAssetType:
			t.Key = strings.ToLower(t.Key)
		case TargetDimensionCountry, TargetDimensionCurrency:
			t.Key = strings.ToUpper(t.Key)
		case TargetDimensionAsset:
			id, err := uuid.Parse(t.Key)
			if err != nil {
				return nil, ErrTargetsInvalid
			}
			t.Key = id.String()
		default:
			return nil, ErrTargetsInvalid
		}
		if t.Key == "" || len(t.Key) > 100 || t.Target.IsNegative() || t.Target.GreaterThan(decimal.NewFromInt(1)) {
			return nil, ErrTargetsInvalid
		}
		id := t.Dimension + "\x00" + t.Key
		if seen[id] {
			return nil, ErrTargetsInvalid
		}
		seen[id] = true
		sums[t.Dimension] = sums[t.Dimension].Add(t.Target)
		if sums[t.Dimension].GreaterThan(decimal.NewFromInt(1)) {
			return nil, ErrTargetsInvalid
		}
		out = append(out, t)
	}
	return out, nil
}

// TargetsPostgres is the postgres implementation of TargetsRepository
type TargetsPostgres struct {
	conn *sqlx.DB
}

// NewTargetsPostgres returns a new postgres targets repository
func NewTargetsPostgres(conn *sqlx.DB) TargetsRepository {
	return &TargetsPostgres{conn: conn}
}

// ListTargets implements TargetsRepository
func (r *TargetsPostgres) ListTargets(ctx context.Context, userID uuid.UUID) ([]AllocationTarget, error) {
	out := []AllocationTarget{}
	err := r.conn.SelectContext(ctx, &out, `SELECT dimension, key, target, updated_at FROM allocation_targets
		WHERE user_id = $1 ORDER BY dimension, target DESC, key`, userID)
	return out, err
}

// ReplaceTargets implements TargetsRepository
func (r *TargetsPostgres) ReplaceTargets(ctx context.Context, userID uuid.UUID, targets []AllocationTarget) error {
	targets, err := NormalizeTargets(targets)
	if err != nil {
		return err
	}
	tx, err := r.conn.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `DELETE FROM allocation_targets WHERE user_id = $1`, userID); err != nil {
		return err
	}
	for _, t := range targets {
		if _, err = tx.ExecContext(ctx, `INSERT INTO allocation_targets (user_id, dimension, key, target, updated_at)
			VALUES ($1, $2, $3, $4, NOW())`, userID, t.Dimension, t.Key, t.Target); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var (
	_targetsMu sync.RWMutex
	_targets   TargetsRepository
)

// TargetsR is used to access the global targets repository singleton
func TargetsR() TargetsRepository {
	_targetsMu.RLock()
	defer _targetsMu.RUnlock()
	return _targets
}

// ReplaceTargetsGlobals affects a new repository to the global targets repository singleton
func ReplaceTargetsGlobals(r TargetsRepository) func() {
	_targetsMu.Lock()
	defer _targetsMu.Unlock()
	prev := _targets
	_targets = r
	return func() { ReplaceTargetsGlobals(prev) }
}

// TargetsMemory is an in-memory TargetsRepository (tests)
type TargetsMemory struct {
	mu      sync.Mutex
	targets map[uuid.UUID][]AllocationTarget
}

// NewTargetsMemory returns an empty in-memory targets repository
func NewTargetsMemory() *TargetsMemory {
	return &TargetsMemory{targets: map[uuid.UUID][]AllocationTarget{}}
}

// ListTargets implements TargetsRepository
func (m *TargetsMemory) ListTargets(_ context.Context, userID uuid.UUID) ([]AllocationTarget, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]AllocationTarget{}, m.targets[userID]...), nil
}

// ReplaceTargets implements TargetsRepository
func (m *TargetsMemory) ReplaceTargets(_ context.Context, userID uuid.UUID, targets []AllocationTarget) error {
	targets, err := NormalizeTargets(targets)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.targets[userID] = targets
	return nil
}
