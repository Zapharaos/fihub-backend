// Package alerts evaluates the alerts of the users and delivers them as in-app notifications
// (internal/notifications, the client translates the type and its data):
//   - strong move: a held position (unit price) or the whole portfolio (value change net of the external flows)
//     moves by more than the threshold of the user over one day (alert_move_threshold, 5 % by default);
//   - broken sync: an auto_sync account has N consecutive failed runs, or no success for more than MaxSyncAge;
//   - missing price: a held asset priced by a provider (yahoo, coingecko) has no close for more than MaxPriceAge;
//   - expiring bank consent: ConsentExpiring is the hook for the bank aggregation (phase 4), nothing calls it yet.
//
// Each kind can be disabled in the preferences of the user. An alert is emitted at most once per
// (user, kind, target, day): the alerts_sent table records the alerts already emitted.
package alerts

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Kind identifies an alert kind (dedup key, the notification type is models.NotificationAlert*)
type Kind string

const (
	KindStrongMove      Kind = "strong_move"
	KindSyncBroken      Kind = "sync_broken"
	KindMissingPrice    Kind = "missing_price"
	KindConsentExpiring Kind = "consent_expiring"
)

// TargetPortfolio is the target of a strong move of the whole portfolio
const TargetPortfolio = "portfolio"

// Config is the configuration of the evaluator
type Config struct {
	// SyncFailures is the number of consecutive failed runs of an auto_sync account raising an alert
	SyncFailures int
	// MaxSyncAge is the age of the last successful sync of an auto_sync account above which it is broken
	MaxSyncAge time.Duration
	// MaxPriceAge is the age of the last close of a held priced asset above which it is missing
	MaxPriceAge time.Duration
	// MoveLookback is the number of days (before the current day) checked for strong moves: a close arrives
	// the day after, so the move of a day is only known once its close is cached
	MoveLookback int
}

// DefaultConfig returns the default configuration
func DefaultConfig() Config {
	return Config{SyncFailures: 3, MaxSyncAge: 48 * time.Hour, MaxPriceAge: 7 * 24 * time.Hour, MoveLookback: 3}
}

// Preferences are the alert preferences of a user
type Preferences struct {
	UserID          uuid.UUID `db:"id"`
	MoveThreshold   float64   `db:"alert_move_threshold"` // percent
	StrongMove      bool      `db:"alert_strong_move"`
	SyncBroken      bool      `db:"alert_sync_broken"`
	MissingPrice    bool      `db:"alert_missing_price"`
	ConsentExpiring bool      `db:"alert_consent_expiring"`
}

// DefaultPreferences returns the preferences of a user who never changed them
func DefaultPreferences(userID uuid.UUID) Preferences {
	return Preferences{UserID: userID, MoveThreshold: models.DefaultAlertMoveThreshold, StrongMove: true,
		SyncBroken: true, MissingPrice: true, ConsentExpiring: true}
}

// PortfolioDay is the value of the portfolio of a user at a day (base currency)
type PortfolioDay struct {
	Date     time.Time `db:"snapshot_date"`
	Value    float64   `db:"value"`    // market value + cash
	Flow     float64   `db:"flow"`     // net external flow of the day
	Currency string    `db:"currency"` // base currency
}

// PriceMove is the unit price of a held asset at a day and the day before
type PriceMove struct {
	Date      time.Time `db:"snapshot_date"`
	AssetID   uuid.UUID `db:"asset_id"`
	Symbol    string    `db:"symbol"`
	Name      string    `db:"name"`
	Price     float64   `db:"price"`
	PrevPrice float64   `db:"prev_price"`
	Currency  string    `db:"price_currency"`
}

// BrokenSync is an auto_sync account whose synchronisation is broken
type BrokenSync struct {
	UserID        uuid.UUID  `db:"user_id"`
	AccountID     uuid.UUID  `db:"account_id"`
	AccountName   string     `db:"account_name"`
	Failures      int        `db:"failures"`
	LastSuccessAt *time.Time `db:"last_success_at"`
	LastErrorCode *string    `db:"last_error_code"`
}

// MissingPrice is a held priced asset without a recent close
type MissingPrice struct {
	UserID      uuid.UUID  `db:"user_id"`
	AssetID     uuid.UUID  `db:"asset_id"`
	Symbol      string     `db:"symbol"`
	Name        string     `db:"name"`
	PriceSource string     `db:"price_source"`
	LastClose   *time.Time `db:"last_close"`
}

// Consent is a bank consent about to expire (phase 4: bank aggregation)
type Consent struct {
	UserID      uuid.UUID
	AccountID   uuid.UUID
	AccountName string
	ExpiresAt   time.Time
}

// Repository is the storage of the alerts
type Repository interface {
	// Preferences returns the alert preferences of users (users without a row are omitted)
	Preferences(ctx context.Context, userIDs []uuid.UUID) ([]Preferences, error)
	// PortfolioDays returns the value of the portfolio of a user per day from a day (inclusive), ordered by day
	PortfolioDays(ctx context.Context, userID uuid.UUID, from time.Time) ([]PortfolioDay, error)
	// PriceMoves returns the unit price of the held priced positions of a user per day from a day (inclusive),
	// together with the price of the day before (positions held both days)
	PriceMoves(ctx context.Context, userID uuid.UUID, from time.Time) ([]PriceMove, error)
	// BrokenSyncs returns the auto_sync accounts with at least failures consecutive failed runs or without
	// success since before (never synced: created before)
	BrokenSyncs(ctx context.Context, failures int, before time.Time) ([]BrokenSync, error)
	// MissingPrices returns the held assets priced by a provider without a close since before
	MissingPrices(ctx context.Context, before time.Time) ([]MissingPrice, error)
	// MarkSent records an alert; it returns false when it was already recorded (no alert must be emitted)
	MarkSent(ctx context.Context, userID uuid.UUID, kind Kind, target string, day time.Time) (bool, error)
}

// Evaluator evaluates the alerts
type Evaluator struct {
	Config Config
	// Repository returns the storage (nil: alerts disabled)
	Repository func() Repository
	// Notify delivers a notification (notifications.Notify by default)
	Notify func(userID uuid.UUID, notificationType string, data any)
	// Now returns the current time (replaced in tests)
	Now func() time.Time
}

// New returns an evaluator
func New(cfg Config, repository func() Repository) *Evaluator {
	def := DefaultConfig()
	if cfg.SyncFailures <= 0 {
		cfg.SyncFailures = def.SyncFailures
	}
	if cfg.MaxSyncAge <= 0 {
		cfg.MaxSyncAge = def.MaxSyncAge
	}
	if cfg.MaxPriceAge <= 0 {
		cfg.MaxPriceAge = def.MaxPriceAge
	}
	if cfg.MoveLookback <= 0 {
		cfg.MoveLookback = def.MoveLookback
	}
	return &Evaluator{Config: cfg, Repository: repository, Notify: notifications.Notify, Now: time.Now}
}

func (e *Evaluator) repo() Repository {
	if e == nil || e.Repository == nil {
		return nil
	}
	return e.Repository()
}

// preferences returns the preferences of users, defaulted when missing
func (e *Evaluator) preferences(ctx context.Context, repo Repository, userIDs []uuid.UUID) (map[uuid.UUID]Preferences, error) {
	list, err := repo.Preferences(ctx, userIDs)
	if err != nil {
		return nil, err
	}
	prefs := make(map[uuid.UUID]Preferences, len(userIDs))
	for _, p := range list {
		if !models.IsValidAlertMoveThreshold(p.MoveThreshold) {
			p.MoveThreshold = models.DefaultAlertMoveThreshold
		}
		prefs[p.UserID] = p
	}
	return prefs, nil
}

// emit records the alert and delivers it once per (user, kind, target, day). It returns whether it was emitted.
func (e *Evaluator) emit(ctx context.Context, repo Repository, userID uuid.UUID, kind Kind, target string, day time.Time,
	notificationType string, data map[string]any) bool {
	fresh, err := repo.MarkSent(ctx, userID, kind, target, day)
	if err != nil {
		zap.L().Error("alerts: record alert", zap.String("kind", string(kind)), zap.Error(err))
		return false
	}
	if !fresh {
		return false
	}
	data["date"] = day.Format(portfolio.DateLayout)
	e.Notify(userID, notificationType, data)
	return true
}

// round2 rounds a percentage to 2 decimals
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// AfterRecompute evaluates the strong moves of a user over the last MoveLookback days (called after a
// recomputation of its snapshots, which happens at least once a day with the roll-forward). It returns the
// number of alerts emitted.
func (e *Evaluator) AfterRecompute(ctx context.Context, userID uuid.UUID) int {
	repo := e.repo()
	if repo == nil {
		return 0
	}
	prefs, err := e.preferences(ctx, repo, []uuid.UUID{userID})
	if err != nil {
		zap.L().Error("alerts: preferences", zap.Error(err))
		return 0
	}
	p, ok := prefs[userID]
	if !ok || !p.StrongMove {
		return 0
	}
	today := portfolio.Day(e.Now())
	from := today.AddDate(0, 0, -e.Config.MoveLookback)
	emitted := 0

	// the whole portfolio: change of the value net of the external flows of the day
	days, err := repo.PortfolioDays(ctx, userID, from.AddDate(0, 0, -1))
	if err != nil {
		zap.L().Error("alerts: portfolio days", zap.Error(err))
		return 0
	}
	for i := 1; i < len(days); i++ {
		prev, cur := days[i-1], days[i]
		if !cur.Date.Equal(prev.Date.AddDate(0, 0, 1)) || prev.Value <= 0 || cur.Date.Before(from) {
			continue
		}
		change := (cur.Value - cur.Flow - prev.Value) / prev.Value * 100
		if math.Abs(change) < p.MoveThreshold {
			continue
		}
		if e.emit(ctx, repo, userID, KindStrongMove, TargetPortfolio, cur.Date, models.NotificationAlertStrongMove, map[string]any{
			"target": TargetPortfolio, "change_percent": round2(change), "threshold": p.MoveThreshold,
			"value": cur.Value, "currency": cur.Currency,
		}) {
			emitted++
		}
	}

	// the positions: change of the unit price (independent of the trades of the day)
	moves, err := repo.PriceMoves(ctx, userID, from)
	if err != nil {
		zap.L().Error("alerts: price moves", zap.Error(err))
		return emitted
	}
	for _, m := range moves {
		if m.PrevPrice <= 0 {
			continue
		}
		change := (m.Price - m.PrevPrice) / m.PrevPrice * 100
		if math.Abs(change) < p.MoveThreshold {
			continue
		}
		if e.emit(ctx, repo, userID, KindStrongMove, m.AssetID.String(), m.Date, models.NotificationAlertStrongMove, map[string]any{
			"target": "asset", "asset_id": m.AssetID.String(), "symbol": m.Symbol, "name": m.Name,
			"change_percent": round2(change), "threshold": p.MoveThreshold, "price": m.Price, "currency": m.Currency,
		}) {
			emitted++
		}
	}
	return emitted
}

// Daily evaluates the broken syncs and the missing prices of every user (called once a day, after the
// roll-forward of the snapshots). It returns the number of alerts emitted.
func (e *Evaluator) Daily(ctx context.Context) int {
	repo := e.repo()
	if repo == nil {
		return 0
	}
	now := e.Now()
	today := portfolio.Day(now)
	emitted := 0

	syncs, err := repo.BrokenSyncs(ctx, e.Config.SyncFailures, now.Add(-e.Config.MaxSyncAge))
	if err != nil {
		zap.L().Error("alerts: broken syncs", zap.Error(err))
	}
	prices, err := repo.MissingPrices(ctx, today.Add(-e.Config.MaxPriceAge))
	if err != nil {
		zap.L().Error("alerts: missing prices", zap.Error(err))
	}

	seen := map[uuid.UUID]struct{}{}
	var userIDs []uuid.UUID
	for _, id := range append(syncUsers(syncs), priceUsers(prices)...) {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			userIDs = append(userIDs, id)
		}
	}
	if len(userIDs) == 0 {
		return 0
	}
	prefs, err := e.preferences(ctx, repo, userIDs)
	if err != nil {
		zap.L().Error("alerts: preferences", zap.Error(err))
		return 0
	}

	for _, s := range syncs {
		if p, ok := prefs[s.UserID]; !ok || !p.SyncBroken {
			continue
		}
		data := map[string]any{"account_id": s.AccountID.String(), "account_name": s.AccountName, "failures": s.Failures}
		if s.LastSuccessAt != nil {
			data["last_success_at"] = s.LastSuccessAt.UTC().Format(time.RFC3339)
		}
		if s.LastErrorCode != nil {
			data["error_code"] = *s.LastErrorCode
		}
		if e.emit(ctx, repo, s.UserID, KindSyncBroken, s.AccountID.String(), today, models.NotificationAlertSyncBroken, data) {
			emitted++
		}
	}
	for _, m := range prices {
		if p, ok := prefs[m.UserID]; !ok || !p.MissingPrice {
			continue
		}
		data := map[string]any{"asset_id": m.AssetID.String(), "symbol": m.Symbol, "name": m.Name, "price_source": m.PriceSource}
		if m.LastClose != nil {
			data["last_close"] = m.LastClose.Format(portfolio.DateLayout)
		}
		if e.emit(ctx, repo, m.UserID, KindMissingPrice, m.AssetID.String(), today, models.NotificationAlertMissingPrice, data) {
			emitted++
		}
	}
	return emitted
}

// ConsentExpiring is the hook of the expiring bank consents (phase 4). The bank aggregation will call it with
// the consents expiring soon (e.g. daily, 7 days before the expiry); nothing calls it yet. It returns the number
// of alerts emitted.
func (e *Evaluator) ConsentExpiring(ctx context.Context, consents []Consent) int {
	repo := e.repo()
	if repo == nil || len(consents) == 0 {
		return 0
	}
	userIDs := make([]uuid.UUID, 0, len(consents))
	for _, c := range consents {
		userIDs = append(userIDs, c.UserID)
	}
	prefs, err := e.preferences(ctx, repo, userIDs)
	if err != nil {
		zap.L().Error("alerts: preferences", zap.Error(err))
		return 0
	}
	today := portfolio.Day(e.Now())
	emitted := 0
	for _, c := range consents {
		if p, ok := prefs[c.UserID]; !ok || !p.ConsentExpiring {
			continue
		}
		if e.emit(ctx, repo, c.UserID, KindConsentExpiring, c.AccountID.String(), today, models.NotificationAlertConsentExpiring, map[string]any{
			"account_id": c.AccountID.String(), "account_name": c.AccountName, "expires_at": c.ExpiresAt.UTC().Format(time.RFC3339),
		}) {
			emitted++
		}
	}
	return emitted
}

func syncUsers(list []BrokenSync) []uuid.UUID {
	ids := make([]uuid.UUID, len(list))
	for i, s := range list {
		ids[i] = s.UserID
	}
	return ids
}

func priceUsers(list []MissingPrice) []uuid.UUID {
	ids := make([]uuid.UUID, len(list))
	for i, m := range list {
		ids[i] = m.UserID
	}
	return ids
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
