package repositories

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// Memory is an in memory Repository (tests)
type Memory struct {
	mu sync.Mutex
	// Assets by id
	Assets map[uuid.UUID]models.Asset
	// FirstDates is the date of the first transaction of the held assets
	FirstDates map[uuid.UUID]time.Time
	// Holders lists the assets held by each user
	Holders map[uuid.UUID]map[uuid.UUID]bool
	// Pairs are the currency pairs used by the users
	Pairs []CurrencyPair
	// Pending are the assets marked for a prompt backfill (version of the mark)
	Pending map[uuid.UUID]int64
	// Claimed are the claim times of the pending assets
	Claimed map[uuid.UUID]time.Time
	// Runs are the last successful runs of the jobs
	Runs map[string]time.Time
	// Err is returned by every method when set
	Err error
}

// NewMemory returns an empty in memory repository
func NewMemory() *Memory {
	return &Memory{
		Assets:     map[uuid.UUID]models.Asset{},
		FirstDates: map[uuid.UUID]time.Time{},
		Holders:    map[uuid.UUID]map[uuid.UUID]bool{},
		Pending:    map[uuid.UUID]int64{},
		Claimed:    map[uuid.UUID]time.Time{},
		Runs:       map[string]time.Time{},
	}
}

// GetAsset implements Repository
func (m *Memory) GetAsset(_ context.Context, assetID uuid.UUID) (models.Asset, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return models.Asset{}, false, m.Err
	}
	a, ok := m.Assets[assetID]
	return a, ok, nil
}

// SearchAssets implements Repository
func (m *Memory) SearchAssets(_ context.Context, query string, limit int) ([]models.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	query = strings.ToLower(query)
	result := []models.Asset{}
	for _, a := range m.Assets {
		if len(result) < limit && (strings.Contains(strings.ToLower(a.Symbol), query) || strings.Contains(strings.ToLower(a.Name), query)) {
			result = append(result, a)
		}
	}
	return result, nil
}

// HeldAssets implements Repository
func (m *Memory) HeldAssets(_ context.Context) ([]HeldAsset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	result := []HeldAsset{}
	for id, first := range m.FirstDates {
		a := m.Assets[id]
		if !a.PriceSource.IsProvider() {
			continue
		}
		held := HeldAsset{FirstDate: first}
		held.ID, held.PriceSource, held.PriceSourceID, held.QuoteCurrency = a.ID, a.PriceSource, a.PriceSourceID, a.QuoteCurrency
		result = append(result, held)
	}
	return result, nil
}

// FirstTransactionDate implements Repository
func (m *Memory) FirstTransactionDate(_ context.Context, assetID uuid.UUID) (*time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	if first, ok := m.FirstDates[assetID]; ok {
		return &first, nil
	}
	return nil, nil
}

// HoldsAsset implements Repository
func (m *Memory) HoldsAsset(_ context.Context, userID, assetID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return false, m.Err
	}
	return m.Holders[userID][assetID], nil
}

// CurrencyPairs implements Repository
func (m *Memory) CurrencyPairs(_ context.Context) ([]CurrencyPair, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	return m.Pairs, nil
}

// AssetsWithoutLogo implements Repository
func (m *Memory) AssetsWithoutLogo(_ context.Context, source models.PriceSource, limit int) ([]models.Asset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	result := []models.Asset{}
	for _, a := range m.Assets {
		if len(result) < limit && a.PriceSource == source && a.PriceSourceID != nil && a.LogoURL == nil {
			result = append(result, a)
		}
	}
	return result, nil
}

// SetLogo implements Repository
func (m *Memory) SetLogo(_ context.Context, assetID uuid.UUID, logoURL string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	if a, ok := m.Assets[assetID]; ok && a.LogoURL == nil {
		a.LogoURL = &logoURL
		m.Assets[assetID] = a
	}
	return nil
}

// MarkPending marks an asset for a prompt backfill (what the database triggers do)
func (m *Memory) MarkPending(assetID uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Pending[assetID]++
}

// PendingCount returns the number of assets marked for a prompt backfill
func (m *Memory) PendingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Pending)
}

// ClaimPending implements Repository
func (m *Memory) ClaimPending(_ context.Context, limit int, lease time.Duration) ([]PendingAsset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	now := time.Now()
	result := []PendingAsset{}
	for id, version := range m.Pending {
		if len(result) >= limit {
			break
		}
		if claimed, ok := m.Claimed[id]; ok && now.Sub(claimed) < lease {
			continue
		}
		m.Claimed[id] = now
		result = append(result, PendingAsset{AssetID: id, Version: version})
	}
	return result, nil
}

// DonePending implements Repository
func (m *Memory) DonePending(_ context.Context, pending PendingAsset) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	delete(m.Claimed, pending.AssetID)
	if m.Pending[pending.AssetID] == pending.Version {
		delete(m.Pending, pending.AssetID)
	}
	return nil
}

// LastRun implements Repository
func (m *Memory) LastRun(_ context.Context, name string) (*time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	if at, ok := m.Runs[name]; ok {
		return &at, nil
	}
	return nil, nil
}

// SetLastRun implements Repository
func (m *Memory) SetLastRun(_ context.Context, name string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	if prev, ok := m.Runs[name]; !ok || at.After(prev) {
		m.Runs[name] = at
	}
	return nil
}
