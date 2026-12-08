package alerts

import (
	"context"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeRepository is an in-memory Repository
type fakeRepository struct {
	prefs   []Preferences
	days    []PortfolioDay
	moves   []PriceMove
	syncs   []BrokenSync
	prices  []MissingPrice
	sent    map[string]bool
	failure bool
	// arguments of the last calls
	failures int
	before   time.Time
}

func (f *fakeRepository) Preferences(_ context.Context, _ []uuid.UUID) ([]Preferences, error) {
	return f.prefs, nil
}
func (f *fakeRepository) PortfolioDays(_ context.Context, _ uuid.UUID, _ time.Time) ([]PortfolioDay, error) {
	return f.days, nil
}
func (f *fakeRepository) PriceMoves(_ context.Context, _ uuid.UUID, _ time.Time) ([]PriceMove, error) {
	return f.moves, nil
}
func (f *fakeRepository) BrokenSyncs(_ context.Context, failures int, before time.Time) ([]BrokenSync, error) {
	f.failures, f.before = failures, before
	return f.syncs, nil
}
func (f *fakeRepository) MissingPrices(_ context.Context, _ time.Time) ([]MissingPrice, error) {
	return f.prices, nil
}
func (f *fakeRepository) MarkSent(_ context.Context, userID uuid.UUID, kind Kind, target string, day time.Time) (bool, error) {
	if f.sent == nil {
		f.sent = map[string]bool{}
	}
	key := userID.String() + string(kind) + target + day.Format(time.DateOnly)
	if f.sent[key] {
		return false, nil
	}
	f.sent[key] = true
	return true, nil
}

type notification struct {
	userID uuid.UUID
	typ    string
	data   map[string]any
}

var now = time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

func day(n int) time.Time {
	return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n)
}

func newEvaluator(repo *fakeRepository, sent *[]notification) *Evaluator {
	e := New(Config{}, func() Repository { return repo })
	e.Now = func() time.Time { return now }
	e.Notify = func(userID uuid.UUID, typ string, data any) {
		*sent = append(*sent, notification{userID, typ, data.(map[string]any)})
	}
	return e
}

// TestAfterRecompute_StrongMoves tests the strong moves of the portfolio and of the positions
func TestAfterRecompute_StrongMoves(t *testing.T) {
	userID, assetID := uuid.New(), uuid.New()
	repo := &fakeRepository{
		prefs: []Preferences{DefaultPreferences(userID)},
		days: []PortfolioDay{
			{Date: day(-3), Value: 1000, Currency: "EUR"},
			{Date: day(-2), Value: 1500, Flow: 480, Currency: "EUR"}, // +2 % net of the deposit
			{Date: day(-1), Value: 1400, Currency: "EUR"},            // −6.67 %
			{Date: day(0), Value: 1400, Currency: "EUR"},
		},
		moves: []PriceMove{
			{Date: day(-1), AssetID: assetID, Symbol: "AAA", Price: 106, PrevPrice: 100, Currency: "EUR"}, // +6 %
			{Date: day(0), AssetID: assetID, Symbol: "AAA", Price: 107, PrevPrice: 106, Currency: "EUR"},  // +0.9 %
		},
	}
	var sent []notification
	e := newEvaluator(repo, &sent)

	assert.Equal(t, 2, e.AfterRecompute(context.Background(), userID))
	require.Len(t, sent, 2)
	assert.Equal(t, models.NotificationAlertStrongMove, sent[0].typ)
	assert.Equal(t, TargetPortfolio, sent[0].data["target"])
	assert.Equal(t, -6.67, sent[0].data["change_percent"])
	assert.Equal(t, "2026-12-07", sent[0].data["date"])
	assert.Equal(t, "asset", sent[1].data["target"])
	assert.Equal(t, 6.0, sent[1].data["change_percent"])

	// deduplicated: at most one alert per (kind, target, day)
	assert.Equal(t, 0, e.AfterRecompute(context.Background(), userID))

	// a higher threshold silences the moves
	repo.sent = nil
	repo.prefs[0].MoveThreshold = 10
	assert.Equal(t, 0, e.AfterRecompute(context.Background(), userID))

	// disabled
	repo.prefs[0].MoveThreshold = 1
	repo.prefs[0].StrongMove = false
	assert.Equal(t, 0, e.AfterRecompute(context.Background(), userID))
}

// TestAfterRecompute_InvalidThreshold tests that an invalid threshold falls back to the default
func TestAfterRecompute_InvalidThreshold(t *testing.T) {
	userID := uuid.New()
	p := DefaultPreferences(userID)
	p.MoveThreshold = 0
	repo := &fakeRepository{prefs: []Preferences{p}, days: []PortfolioDay{
		{Date: day(-1), Value: 1000}, {Date: day(0), Value: 1040},
	}}
	var sent []notification
	assert.Equal(t, 0, newEvaluator(repo, &sent).AfterRecompute(context.Background(), userID), "4 % is below the default 5 %")
}

// TestDaily tests the broken syncs and the missing prices
func TestDaily(t *testing.T) {
	alice, bob := uuid.New(), uuid.New()
	accountID, assetID := uuid.New(), uuid.New()
	last := day(-10)
	code := "auth-failed"
	bobPrefs := DefaultPreferences(bob)
	bobPrefs.MissingPrice = false
	repo := &fakeRepository{
		prefs:  []Preferences{DefaultPreferences(alice), bobPrefs},
		syncs:  []BrokenSync{{UserID: alice, AccountID: accountID, AccountName: "Binance", Failures: 3, LastErrorCode: &code}},
		prices: []MissingPrice{{UserID: alice, AssetID: assetID, Symbol: "AAA", LastClose: &last}, {UserID: bob, AssetID: assetID}},
	}
	var sent []notification
	e := newEvaluator(repo, &sent)

	assert.Equal(t, 2, e.Daily(context.Background()))
	assert.Equal(t, 3, repo.failures)
	assert.Equal(t, now.Add(-48*time.Hour), repo.before)
	require.Len(t, sent, 2)
	assert.Equal(t, models.NotificationAlertSyncBroken, sent[0].typ)
	assert.Equal(t, "auth-failed", sent[0].data["error_code"])
	assert.Equal(t, models.NotificationAlertMissingPrice, sent[1].typ)
	assert.Equal(t, "2026-11-28", sent[1].data["last_close"])
	assert.Equal(t, alice, sent[1].userID, "bob disabled the missing price alerts")

	// deduplicated within the day
	assert.Equal(t, 0, e.Daily(context.Background()))
}

// TestConsentExpiring tests the hook of the expiring bank consents
func TestConsentExpiring(t *testing.T) {
	userID := uuid.New()
	repo := &fakeRepository{prefs: []Preferences{DefaultPreferences(userID)}}
	var sent []notification
	e := newEvaluator(repo, &sent)
	consents := []Consent{{UserID: userID, AccountID: uuid.New(), AccountName: "Bank", ExpiresAt: day(5)}}
	assert.Equal(t, 1, e.ConsentExpiring(context.Background(), consents))
	assert.Equal(t, models.NotificationAlertConsentExpiring, sent[0].typ)
	assert.Equal(t, 0, e.ConsentExpiring(context.Background(), consents))
}

// TestEvaluator_NoRepository tests that the alerts are disabled without storage
func TestEvaluator_NoRepository(t *testing.T) {
	e := New(Config{}, func() Repository { return nil })
	assert.Equal(t, 0, e.Daily(context.Background()))
	assert.Equal(t, 0, e.AfterRecompute(context.Background(), uuid.New()))
}
