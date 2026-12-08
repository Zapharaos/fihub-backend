package repositories

import (
	"sort"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// Memory is an in-memory Repository with the queue semantics of Postgres (tests, local experiments)
type Memory struct {
	mu           sync.Mutex
	Accounts     map[uuid.UUID]Account
	Credentials  map[uuid.UUID]StoredCredentials
	States       map[uuid.UUID]State
	Runs         []models.SyncRun
	Transactions map[uuid.UUID]map[string]bool // account -> external ids
	Balances     map[uuid.UUID][]models.AccountBalance
	Now          func() time.Time
}

// NewMemory returns an empty in-memory repository
func NewMemory() *Memory {
	return &Memory{
		Accounts:     map[uuid.UUID]Account{},
		Credentials:  map[uuid.UUID]StoredCredentials{},
		States:       map[uuid.UUID]State{},
		Transactions: map[uuid.UUID]map[string]bool{},
		Balances:     map[uuid.UUID][]models.AccountBalance{},
		Now:          time.Now,
	}
}

func (m *Memory) now() time.Time { return m.Now().UTC() }

// GetAccount returns an account of a user
func (m *Memory) GetAccount(userID, accountID uuid.UUID) (Account, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.Accounts[accountID]
	if !ok || a.UserID != userID {
		return Account{}, false, nil
	}
	return a, true, nil
}

// GetAccountByID returns an account
func (m *Memory) GetAccountByID(accountID uuid.UUID) (Account, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.Accounts[accountID]
	return a, ok, nil
}

// HasCredentials reports whether an account has credentials
func (m *Memory) HasCredentials(accountID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.Credentials[accountID]
	return ok, nil
}

// GetCredentials returns the credentials of an account
func (m *Memory) GetCredentials(accountID uuid.UUID) (StoredCredentials, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.Credentials[accountID]
	return c, ok, nil
}

// SaveSettings stores the settings (state reset on change)
func (m *Memory) SaveSettings(accountID uuid.UUID, provider string, config []byte, autoSync bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.Accounts[accountID]
	if a.SyncProvider == nil || *a.SyncProvider != provider || string(a.SyncConfig) != string(config) {
		if s, ok := m.States[accountID]; ok {
			s.Cursor, s.LastSuccessAt = nil, nil
			m.States[accountID] = s
		}
	}
	a.SyncProvider, a.SyncConfig, a.AutoSync = &provider, config, autoSync
	m.Accounts[accountID] = a
	return nil
}

// DisableSync clears the settings and deletes the queued runs
func (m *Memory) DisableSync(accountID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.Accounts[accountID]
	a.SyncProvider, a.SyncConfig, a.AutoSync = nil, []byte("{}"), false
	m.Accounts[accountID] = a
	runs := m.Runs[:0]
	for _, r := range m.Runs {
		if r.AccountID != accountID || r.Status != models.SyncRunQueued {
			runs = append(runs, r)
		}
	}
	m.Runs = runs
	return nil
}

// GetState returns the state of an account
func (m *Memory) GetState(accountID uuid.UUID) (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.States[accountID], nil
}

// LastRun returns the latest run of an account
func (m *Memory) LastRun(accountID uuid.UUID) (*models.SyncRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.Runs) - 1; i >= 0; i-- {
		if m.Runs[i].AccountID == accountID {
			r := m.Runs[i]
			return &r, nil
		}
	}
	return nil, nil
}

func active(r models.SyncRun) bool {
	return r.Status == models.SyncRunQueued || r.Status == models.SyncRunRunning
}

// ActiveRun returns the active run of an account
func (m *Memory) ActiveRun(accountID uuid.UUID) (*models.SyncRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.Runs {
		if r.AccountID == accountID && active(r) {
			return &r, nil
		}
	}
	return nil, nil
}

// ListRuns returns a page of runs, latest first
func (m *Memory) ListRuns(accountID uuid.UUID, page, pageSize int) ([]models.SyncRun, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []models.SyncRun
	for i := len(m.Runs) - 1; i >= 0; i-- {
		if m.Runs[i].AccountID == accountID {
			all = append(all, m.Runs[i])
		}
	}
	result := []models.SyncRun{}
	offset := models.Offset(page, pageSize)
	for i := offset; i < len(all) && i < offset+pageSize; i++ {
		result = append(result, all[i])
	}
	return result, int64(len(all)), nil
}

// ListBalances returns the latest non zero balances
func (m *Memory) ListBalances(accountID uuid.UUID) ([]models.AccountBalance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []models.AccountBalance{}
	for _, b := range m.Balances[accountID] {
		if !b.Quantity.IsZero() {
			result = append(result, b)
		}
	}
	return result, nil
}

// Enqueue creates a queued run
func (m *Memory) Enqueue(accountID uuid.UUID, trigger models.SyncTrigger) (models.SyncRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.enqueue(accountID, trigger)
}

func (m *Memory) enqueue(accountID uuid.UUID, trigger models.SyncTrigger) (models.SyncRun, error) {
	for _, r := range m.Runs {
		if r.AccountID == accountID && active(r) {
			return models.SyncRun{}, models.ErrSyncAlreadyRunning
		}
	}
	now := m.now()
	run := models.SyncRun{ID: uuid.New(), AccountID: accountID, Status: models.SyncRunQueued, Trigger: trigger, CreatedAt: now, NextAttempt: now}
	m.Runs = append(m.Runs, run)
	return run, nil
}

func (m *Memory) find(runID uuid.UUID) *models.SyncRun {
	for i := range m.Runs {
		if m.Runs[i].ID == runID {
			return &m.Runs[i]
		}
	}
	return nil
}

// Expedite makes a queued run runnable now
func (m *Memory) Expedite(runID uuid.UUID) (models.SyncRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(runID)
	if r == nil || r.Status != models.SyncRunQueued {
		return models.SyncRun{}, models.ErrSyncAlreadyRunning
	}
	r.NextAttempt = m.now()
	return *r, nil
}

// ClaimNext claims the next runnable run
func (m *Memory) ClaimNext() (*models.SyncRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	var candidates []*models.SyncRun
	for i := range m.Runs {
		if m.Runs[i].Status == models.SyncRunQueued && !m.Runs[i].NextAttempt.After(now) {
			candidates = append(candidates, &m.Runs[i])
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].NextAttempt.Before(candidates[j].NextAttempt) })
	r := candidates[0]
	r.Status, r.StartedAt, r.FinishedAt = models.SyncRunRunning, &now, nil
	r.Attempt++
	claimed := *r
	return &claimed, nil
}

// Complete records a successful run
func (m *Memory) Complete(c Completion) (imported, duplicates int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(c.Run.ID)
	if r == nil || r.Status != models.SyncRunRunning {
		return 0, 0, errRunNotRunning
	}
	ids := m.Transactions[c.Account.ID]
	if ids == nil {
		ids = map[string]bool{}
		m.Transactions[c.Account.ID] = ids
	}
	for _, t := range c.Transactions {
		if ids[t.ExternalID] {
			duplicates++
			continue
		}
		ids[t.ExternalID] = true
		imported++
	}
	balances := make([]models.AccountBalance, 0, len(c.Balances))
	for _, b := range c.Balances {
		balances = append(balances, models.AccountBalance{Asset: models.Asset{Symbol: b.AssetSymbol}, Quantity: b.Quantity, AsOf: b.AsOf, Source: c.Provider})
	}
	m.Balances[c.Account.ID] = balances
	started := c.StartedAt
	cursor := c.Cursor
	m.States[c.Account.ID] = State{LastSuccessAt: &started, Cursor: &cursor}
	now := m.now()
	r.Status, r.FinishedAt, r.Imported, r.Duplicates, r.ErrorCode, r.ErrorDetail = models.SyncRunSuccess, &now, imported, duplicates, nil, nil
	return imported, duplicates, nil
}

// Retry requeues a run
func (m *Memory) Retry(runID uuid.UUID, code, detail string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(runID); r != nil && r.Status == models.SyncRunRunning {
		r.Status, r.NextAttempt, r.ErrorCode, r.ErrorDetail = models.SyncRunQueued, at.UTC(), &code, &detail
	}
	return nil
}

// Fail marks a run as failed
func (m *Memory) Fail(runID, accountID uuid.UUID, code, detail string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(runID); r != nil {
		now := m.now()
		r.Status, r.FinishedAt, r.ErrorCode, r.ErrorDetail = models.SyncRunError, &now, &code, &detail
	}
	s := m.States[accountID]
	s.LastErrorCode = &code
	m.States[accountID] = s
	return nil
}

// ScheduleDue enqueues the due automatic runs
func (m *Memory) ScheduleDue(interval time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	limit := m.now().Add(-interval)
	var count int64
	ids := make([]uuid.UUID, 0, len(m.Accounts))
	for id := range m.Accounts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	for _, id := range ids {
		a := m.Accounts[id]
		if !a.AutoSync || a.SyncProvider == nil || a.Archived {
			continue
		}
		if s := m.States[id]; s.LastSuccessAt != nil && !s.LastSuccessAt.Before(limit) {
			continue
		}
		recent := false
		for _, r := range m.Runs {
			if r.AccountID == id && (active(r) || r.CreatedAt.After(limit)) {
				recent = true
			}
		}
		if recent {
			continue
		}
		if _, err := m.enqueue(id, models.SyncTriggerSchedule); err == nil {
			count++
		}
	}
	return count, nil
}

// RecoverStale handles the runs running for longer than timeout
func (m *Memory) RecoverStale(timeout time.Duration, maxAttempts int, retryAt time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	limit := m.now().Add(-timeout)
	var count int64
	code := "timeout"
	for i := range m.Runs {
		r := &m.Runs[i]
		if r.Status != models.SyncRunRunning || r.StartedAt == nil || !r.StartedAt.Before(limit) {
			continue
		}
		count++
		r.ErrorCode = &code
		r.NextAttempt = retryAt
		if r.Attempt >= maxAttempts {
			now := m.now()
			r.Status, r.FinishedAt = models.SyncRunError, &now
		} else {
			r.Status = models.SyncRunQueued
		}
	}
	return count, nil
}

// SetBalance is a test helper adding a balance
func (m *Memory) SetBalance(accountID uuid.UUID, b models.AccountBalance) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Balances[accountID] = append(m.Balances[accountID], b)
}

var _ Repository = (*Memory)(nil)

// withAccount fills the account context of a run
func (m *Memory) withAccount(run models.SyncRun) models.SyncRun {
	a := m.Accounts[run.AccountID]
	userID, brokerID := a.UserID, a.BrokerID
	run.AccountName, run.UserID, run.BrokerID, run.Provider = a.Name, &userID, &brokerID, a.SyncProvider
	run.ComputeDuration()
	return run
}

func containsValue[T comparable](values []T, v T) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return len(values) == 0
}

// matches indicates whether a run matches a filter (the search is ignored)
func (m *Memory) matches(run models.SyncRun, f models.SyncRunFilter) bool {
	a, ok := m.Accounts[run.AccountID]
	if !ok || (f.UserID != uuid.Nil && a.UserID != f.UserID) {
		return false
	}
	provider := ""
	if a.SyncProvider != nil {
		provider = *a.SyncProvider
	}
	code := ""
	if run.ErrorCode != nil {
		code = *run.ErrorCode
	}
	return containsValue(f.UserIDs, a.UserID) && containsValue(f.AccountIDs, run.AccountID) &&
		containsValue(f.Statuses, run.Status) && containsValue(f.Triggers, run.Trigger) &&
		containsValue(f.Providers, provider) && containsValue(f.ErrorCodes, code) &&
		(f.From == nil || !run.CreatedAt.Before(*f.From)) && (f.To == nil || !run.CreatedAt.After(*f.To))
}

// SearchRuns returns a page of runs with their account context, latest first
func (m *Memory) SearchRuns(f models.SyncRunFilter) ([]models.SyncRun, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []models.SyncRun
	for i := len(m.Runs) - 1; i >= 0; i-- {
		if m.matches(m.Runs[i], f) {
			all = append(all, m.withAccount(m.Runs[i]))
		}
	}
	result := []models.SyncRun{}
	offset := models.Offset(f.Page, f.PageSize)
	for i := offset; i < len(all) && i < offset+f.PageSize; i++ {
		result = append(result, all[i])
	}
	return result, int64(len(all)), nil
}

// GetRun returns a run with its account context (scoped by userID when set)
func (m *Memory) GetRun(userID, runID uuid.UUID) (models.SyncRun, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, run := range m.Runs {
		if run.ID == runID && m.matches(run, models.SyncRunFilter{UserID: userID}) {
			return m.withAccount(run), true, nil
		}
	}
	return models.SyncRun{}, false, nil
}

// Stats returns the statistics of the runs created between from and to
func (m *Memory) Stats(from, to time.Time) (models.SyncStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stats := models.SyncStats{From: from.UTC(), To: to.UTC()}
	providers, codes, days := map[string]*models.SyncStatsCount{}, map[string]*models.SyncStatsCount{}, map[string]*models.SyncStatsCount{}
	count := func(index map[string]*models.SyncStatsCount, key string, run models.SyncRun) {
		c := index[key]
		if c == nil {
			c = &models.SyncStatsCount{Key: key}
			index[key] = c
		}
		c.Total++
		switch run.Status {
		case models.SyncRunSuccess:
			c.Success++
		case models.SyncRunError:
			c.Error++
		}
	}
	var durations, finished int64
	for _, run := range m.Runs {
		if run.CreatedAt.Before(from) || run.CreatedAt.After(to) {
			continue
		}
		run = m.withAccount(run)
		stats.Total++
		stats.Imported += int64(run.Imported)
		switch run.Status {
		case models.SyncRunSuccess:
			stats.Success++
		case models.SyncRunError:
			stats.Error++
			code := "unknown"
			if run.ErrorCode != nil {
				code = *run.ErrorCode
			}
			count(codes, code, run)
		default:
			stats.Active++
		}
		if run.DurationMs != nil {
			durations += *run.DurationMs
			finished++
		}
		provider := "none"
		if run.Provider != nil {
			provider = *run.Provider
		}
		count(providers, provider, run)
		count(days, run.CreatedAt.UTC().Format(time.DateOnly), run)
	}
	if finished > 0 {
		stats.AverageDurationMs = durations / finished
	}
	if done := stats.Success + stats.Error; done > 0 {
		stats.SuccessRate = float64(stats.Success) / float64(done)
	}
	sorted := func(index map[string]*models.SyncStatsCount, byKey bool) []models.SyncStatsCount {
		result := make([]models.SyncStatsCount, 0, len(index))
		for _, c := range index {
			result = append(result, *c)
		}
		sort.Slice(result, func(i, j int) bool {
			if !byKey && result[i].Total != result[j].Total {
				return result[i].Total > result[j].Total
			}
			return result[i].Key < result[j].Key
		})
		return result
	}
	stats.ByProvider, stats.ByErrorCode, stats.ByDay = sorted(providers, false), sorted(codes, false), sorted(days, true)
	return stats, nil
}
