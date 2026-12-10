// Package insights wires the portfolio analysis (internal/analysis) into the portfolio service: it loads the
// snapshots, benchmarks and settings of a user, builds the analysis inputs, and evaluates and stores the signals
// after each recomputation of the snapshots (notifying the new critical ones).
package insights

import (
	"context"
	"sync"

	"github.com/Zapharaos/fihub-backend/internal/analysis"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
)

// Repository is the storage of the analysis
type Repository interface {
	// Settings returns the thresholds of a user (defaults without a row)
	Settings(ctx context.Context, userID uuid.UUID) (analysis.Settings, error)
	// SaveSettings stores the thresholds of a user
	SaveSettings(ctx context.Context, userID uuid.UUID, s analysis.Settings) error
	// BenchmarkIndices returns the benchmark indices (assets flagged is_benchmark)
	BenchmarkIndices(ctx context.Context) ([]portfolio.Asset, error)
	// Overrides returns the benchmark chosen by a user per asset
	Overrides(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]uuid.UUID, error)
	// SetOverride stores (benchmark not nil) or removes the benchmark of an asset
	SetOverride(ctx context.Context, userID, assetID uuid.UUID, benchmark *uuid.UUID) error
	// Targets returns the allocation targets of a user (none when the table does not exist)
	Targets(ctx context.Context, userID uuid.UUID) ([]analysis.Target, error)
	// PriceStatuses returns the price source and last close day of assets
	PriceStatuses(ctx context.Context, assetIDs []uuid.UUID) ([]analysis.PriceStatus, error)
	// Signals returns the stored signals of a user
	Signals(ctx context.Context, userID uuid.UUID) ([]analysis.Signal, error)
	// ReplaceSignals replaces the stored signals of a user
	ReplaceSignals(ctx context.Context, userID uuid.UUID, signals []analysis.Signal) error
}

var (
	_globalMu sync.RWMutex
	_global   Repository
)

// R is used to access the global repository singleton
func R() Repository {
	_globalMu.RLock()
	defer _globalMu.RUnlock()
	return _global
}

// ReplaceGlobals affect a new repository to the global repository singleton
func ReplaceGlobals(r Repository) func() {
	_globalMu.Lock()
	defer _globalMu.Unlock()
	prev := _global
	_global = r
	return func() { ReplaceGlobals(prev) }
}

// Memory is an in-memory Repository (tests)
type Memory struct {
	mu          sync.Mutex
	SettingsMap map[uuid.UUID]analysis.Settings
	Indices     []portfolio.Asset
	OverrideMap map[uuid.UUID]map[uuid.UUID]uuid.UUID
	TargetMap   map[uuid.UUID][]analysis.Target
	Prices      []analysis.PriceStatus
	SignalMap   map[uuid.UUID][]analysis.Signal
}

// NewMemory returns an empty in-memory repository
func NewMemory() *Memory {
	return &Memory{SettingsMap: map[uuid.UUID]analysis.Settings{}, OverrideMap: map[uuid.UUID]map[uuid.UUID]uuid.UUID{},
		TargetMap: map[uuid.UUID][]analysis.Target{}, SignalMap: map[uuid.UUID][]analysis.Signal{}}
}

// Settings implements Repository
func (m *Memory) Settings(_ context.Context, userID uuid.UUID) (analysis.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.SettingsMap[userID]; ok {
		return s, nil
	}
	return analysis.DefaultSettings(), nil
}

// SaveSettings implements Repository
func (m *Memory) SaveSettings(_ context.Context, userID uuid.UUID, s analysis.Settings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.SettingsMap[userID] = s
	return nil
}

// BenchmarkIndices implements Repository
func (m *Memory) BenchmarkIndices(context.Context) ([]portfolio.Asset, error) {
	return append([]portfolio.Asset{}, m.Indices...), nil
}

// Overrides implements Repository
func (m *Memory) Overrides(_ context.Context, userID uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[uuid.UUID]uuid.UUID{}
	for k, v := range m.OverrideMap[userID] {
		out[k] = v
	}
	return out, nil
}

// SetOverride implements Repository
func (m *Memory) SetOverride(_ context.Context, userID, assetID uuid.UUID, benchmark *uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.OverrideMap[userID] == nil {
		m.OverrideMap[userID] = map[uuid.UUID]uuid.UUID{}
	}
	if benchmark == nil {
		delete(m.OverrideMap[userID], assetID)
	} else {
		m.OverrideMap[userID][assetID] = *benchmark
	}
	return nil
}

// Targets implements Repository
func (m *Memory) Targets(_ context.Context, userID uuid.UUID) ([]analysis.Target, error) {
	return m.TargetMap[userID], nil
}

// PriceStatuses implements Repository
func (m *Memory) PriceStatuses(_ context.Context, assetIDs []uuid.UUID) ([]analysis.PriceStatus, error) {
	want := map[string]bool{}
	for _, id := range assetIDs {
		want[id.String()] = true
	}
	var out []analysis.PriceStatus
	for _, p := range m.Prices {
		if want[p.AssetID] {
			out = append(out, p)
		}
	}
	return out, nil
}

// Signals implements Repository
func (m *Memory) Signals(_ context.Context, userID uuid.UUID) ([]analysis.Signal, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]analysis.Signal{}, m.SignalMap[userID]...), nil
}

// ReplaceSignals implements Repository
func (m *Memory) ReplaceSignals(_ context.Context, userID uuid.UUID, signals []analysis.Signal) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.SignalMap[userID] = append([]analysis.Signal{}, signals...)
	return nil
}
