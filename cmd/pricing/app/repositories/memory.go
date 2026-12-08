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
	// Err is returned by every method when set
	Err error
}

// NewMemory returns an empty in memory repository
func NewMemory() *Memory {
	return &Memory{
		Assets:     map[uuid.UUID]models.Asset{},
		FirstDates: map[uuid.UUID]time.Time{},
		Holders:    map[uuid.UUID]map[uuid.UUID]bool{},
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
