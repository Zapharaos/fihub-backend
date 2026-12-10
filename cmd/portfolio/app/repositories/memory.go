package repositories

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
)

// Memory is an in-memory Repository (tests)
type Memory struct {
	mu        sync.Mutex
	Bases     map[uuid.UUID]string
	Data      map[uuid.UUID]Inputs
	CloseRows []Close
	Dirty     map[uuid.UUID]*memoryMark
	Positions map[uuid.UUID][]portfolio.PositionSnapshot
	Accounts  map[uuid.UUID][]portfolio.AccountSnapshot
	// Err is returned by every method when set
	Err error
}

type memoryMark struct {
	DirtyMark
	claimed bool
}

// NewMemory returns an empty Memory repository
func NewMemory() *Memory {
	return &Memory{
		Bases:     map[uuid.UUID]string{},
		Data:      map[uuid.UUID]Inputs{},
		Dirty:     map[uuid.UUID]*memoryMark{},
		Positions: map[uuid.UUID][]portfolio.PositionSnapshot{},
		Accounts:  map[uuid.UUID][]portfolio.AccountSnapshot{},
	}
}

// Mark marks an account dirty (as the database triggers do)
func (m *Memory) Mark(userID, accountID uuid.UUID, from time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mark(userID, accountID, from)
}

func (m *Memory) mark(userID, accountID uuid.UUID, from time.Time) {
	from = portfolio.Day(from)
	if mk, ok := m.Dirty[accountID]; ok {
		if from.Before(mk.FromDate) {
			mk.FromDate = from
		}
		mk.Version++
		return
	}
	m.Dirty[accountID] = &memoryMark{DirtyMark: DirtyMark{AccountID: accountID, UserID: userID, FromDate: from, Version: 1}}
}

// BaseCurrency implements Repository
func (m *Memory) BaseCurrency(_ context.Context, userID uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, ok := m.Bases[userID]; ok {
		return b, m.Err
	}
	return "EUR", m.Err
}

// Inputs implements Repository
func (m *Memory) Inputs(_ context.Context, userID uuid.UUID) (Inputs, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Data[userID], m.Err
}

// Catalog implements Repository
func (m *Memory) Catalog(_ context.Context, userID uuid.UUID) (Inputs, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in := m.Data[userID]
	in.Txs = nil
	return in, m.Err
}

// Closes implements Repository
func (m *Memory) Closes(_ context.Context, assetIDs []uuid.UUID, from time.Time) ([]Close, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wanted := map[uuid.UUID]bool{}
	for _, id := range assetIDs {
		wanted[id] = true
	}
	out := []Close{}
	for _, c := range m.CloseRows {
		if wanted[c.AssetID] && !c.Date.Before(portfolio.Day(from)) {
			out = append(out, c)
		}
	}
	return out, m.Err
}

// Asset implements Repository
func (m *Memory) Asset(_ context.Context, assetID uuid.UUID) (portfolio.Asset, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, in := range m.Data {
		for _, a := range in.Assets {
			if a.ID == assetID {
				return a, true, m.Err
			}
		}
	}
	return portfolio.Asset{}, false, m.Err
}

// ClaimDirty implements Repository (the lease is ignored)
func (m *Memory) ClaimDirty(_ context.Context, _ time.Duration) (*Claim, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return nil, m.Err
	}
	var user uuid.UUID
	for _, mk := range m.Dirty {
		if !mk.claimed && (user == uuid.Nil || mk.UserID.String() < user.String()) {
			user = mk.UserID
		}
	}
	if user == uuid.Nil {
		return nil, nil
	}
	claim := &Claim{UserID: user}
	for _, mk := range m.Dirty {
		if mk.UserID == user {
			mk.claimed = true
			claim.Marks = append(claim.Marks, mk.DirtyMark)
		}
	}
	return claim, nil
}

// ReleaseDirty implements Repository
func (m *Memory) ReleaseDirty(_ context.Context, claim Claim) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range claim.Marks {
		if mk, ok := m.Dirty[c.AccountID]; ok && mk.Version == c.Version {
			delete(m.Dirty, c.AccountID)
		}
	}
	for _, mk := range m.Dirty {
		if mk.UserID == claim.UserID {
			mk.claimed = false
		}
	}
	return m.Err
}

// MarkUserDirty implements Repository
func (m *Memory) MarkUserDirty(_ context.Context, userID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	first := map[uuid.UUID]time.Time{}
	for _, t := range m.Data[userID].Txs {
		if f, ok := first[t.AccountID]; !ok || t.Date.Before(f) {
			first[t.AccountID] = t.Date
		}
	}
	for account, from := range first {
		m.mark(userID, account, from)
	}
	return m.Err
}

// RollForward implements Repository
func (m *Memory) RollForward(_ context.Context, day time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for user, snaps := range m.Accounts {
		last := map[uuid.UUID]time.Time{}
		for _, s := range snaps {
			if s.Date.After(last[s.AccountID]) {
				last[s.AccountID] = s.Date
			}
		}
		for account, d := range last {
			if d.Before(portfolio.Day(day)) {
				m.mark(user, account, d.AddDate(0, 0, 1))
				n++
			}
		}
	}
	return n, m.Err
}

// ComputedAt implements Repository (the memory repository does not track it)
func (m *Memory) ComputedAt(_ context.Context, _ uuid.UUID) (*time.Time, error) {
	return nil, m.Err
}

// Pending implements Repository
func (m *Memory) Pending(_ context.Context, userID uuid.UUID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mk := range m.Dirty {
		if mk.UserID == userID {
			return true, m.Err
		}
	}
	return false, m.Err
}

// SaveSnapshots implements Repository
func (m *Memory) SaveSnapshots(_ context.Context, userID uuid.UUID, from time.Time, _ string, result portfolio.Result) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	from = portfolio.Day(from)
	var positions []portfolio.PositionSnapshot
	for _, p := range m.Positions[userID] {
		if p.Date.Before(from) {
			positions = append(positions, p)
		}
	}
	var accounts []portfolio.AccountSnapshot
	for _, a := range m.Accounts[userID] {
		if a.Date.Before(from) {
			accounts = append(accounts, a)
		}
	}
	m.Positions[userID] = append(positions, result.Positions...)
	m.Accounts[userID] = append(accounts, result.Accounts...)
	return nil
}

func (m *Memory) bound(userID uuid.UUID, last bool) *time.Time {
	var out *time.Time
	for _, a := range m.Accounts[userID] {
		d := a.Date
		if out == nil || (last && d.After(*out)) || (!last && d.Before(*out)) {
			out = &d
		}
	}
	return out
}

// LastSnapshotDate implements Repository
func (m *Memory) LastSnapshotDate(_ context.Context, userID uuid.UUID) (*time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bound(userID, true), m.Err
}

// FirstSnapshotDate implements Repository
func (m *Memory) FirstSnapshotDate(_ context.Context, userID uuid.UUID) (*time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bound(userID, false), m.Err
}

func (f SnapshotFilter) match(accountID, assetID uuid.UUID, day time.Time) bool {
	if len(f.AccountIDs) > 0 {
		found := false
		for _, id := range f.AccountIDs {
			found = found || id == accountID
		}
		if !found {
			return false
		}
	}
	if f.AssetID != uuid.Nil && assetID != uuid.Nil && f.AssetID != assetID {
		return false
	}
	return (f.From.IsZero() || !day.Before(portfolio.Day(f.From))) && (f.To.IsZero() || !day.After(portfolio.Day(f.To)))
}

// AccountSnapshots implements Repository
func (m *Memory) AccountSnapshots(_ context.Context, filter SnapshotFilter) ([]portfolio.AccountSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []portfolio.AccountSnapshot{}
	for _, a := range m.Accounts[filter.UserID] {
		if filter.match(a.AccountID, uuid.Nil, a.Date) {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Date.Equal(out[j].Date) {
			return out[i].Date.Before(out[j].Date)
		}
		return out[i].AccountID.String() < out[j].AccountID.String()
	})
	return out, m.Err
}

func (m *Memory) positions(filter SnapshotFilter) []portfolio.PositionSnapshot {
	out := []portfolio.PositionSnapshot{}
	for _, p := range m.Positions[filter.UserID] {
		if filter.match(p.AccountID, p.AssetID, p.Date) {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Date.Equal(out[j].Date) {
			return out[i].Date.Before(out[j].Date)
		}
		if out[i].AccountID != out[j].AccountID {
			return out[i].AccountID.String() < out[j].AccountID.String()
		}
		return out[i].AssetID.String() < out[j].AssetID.String()
	})
	return out
}

// PositionSnapshots implements Repository
func (m *Memory) PositionSnapshots(_ context.Context, filter SnapshotFilter) ([]portfolio.PositionSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.positions(filter), m.Err
}

// LatestPositions implements Repository
func (m *Memory) LatestPositions(_ context.Context, filter SnapshotFilter) ([]portfolio.PositionSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type key struct{ account, asset uuid.UUID }
	latest := map[key]portfolio.PositionSnapshot{}
	var order []key
	for _, p := range m.positions(filter) {
		k := key{p.AccountID, p.AssetID}
		if _, ok := latest[k]; !ok {
			order = append(order, k)
		}
		latest[k] = p
	}
	out := make([]portfolio.PositionSnapshot, 0, len(order))
	for _, k := range order {
		out = append(out, latest[k])
	}
	return out, m.Err
}
