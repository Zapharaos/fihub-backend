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

func recapDay(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}

func TestDuePeriods(t *testing.T) {
	// a regular Wednesday: only yesterday
	p := DuePeriods(recapDay("2026-12-16"))
	require.Len(t, p, 1)
	assert.Equal(t, Period{PeriodDaily, recapDay("2026-12-15"), recapDay("2026-12-15")}, p[0])

	// Monday 1 February 2027: day, previous week and previous month
	p = DuePeriods(recapDay("2027-02-01"))
	require.Len(t, p, 3)
	assert.Equal(t, Period{PeriodWeekly, recapDay("2027-01-25"), recapDay("2027-01-31")}, p[1])
	assert.Equal(t, Period{PeriodMonthly, recapDay("2027-01-01"), recapDay("2027-01-31")}, p[2])

	// Friday 1 January 2027: day, previous month and previous year
	p = DuePeriods(recapDay("2027-01-01"))
	require.Len(t, p, 3)
	assert.Equal(t, Period{PeriodYearly, recapDay("2026-01-01"), recapDay("2026-12-31")}, p[2])
}

func TestLastPeriod(t *testing.T) {
	today := recapDay("2027-02-03") // a Wednesday
	assert.Equal(t, Period{PeriodDaily, recapDay("2027-02-02"), recapDay("2027-02-02")}, LastPeriod(PeriodDaily, today))
	assert.Equal(t, Period{PeriodWeekly, recapDay("2027-01-25"), recapDay("2027-01-31")}, LastPeriod(PeriodWeekly, today))
	assert.Equal(t, Period{PeriodMonthly, recapDay("2027-01-01"), recapDay("2027-01-31")}, LastPeriod(PeriodMonthly, today))
	assert.Equal(t, Period{PeriodYearly, recapDay("2026-01-01"), recapDay("2026-12-31")}, LastPeriod(PeriodYearly, today))
	assert.Equal(t, recapDay("2027-01-25"), LastPeriod(PeriodWeekly, recapDay("2027-02-01")).From) // on a Monday
}

func TestBuildRecap(t *testing.T) {
	p := Period{PeriodWeekly, recapDay("2027-01-25"), recapDay("2027-01-31")}
	days := []PortfolioDay{
		{Date: recapDay("2027-01-23"), Value: 900, Currency: "EUR"},  // older than the reference: replaced
		{Date: recapDay("2027-01-24"), Value: 1000, Currency: "EUR"}, // reference (end of the previous week)
		{Date: recapDay("2027-01-27"), Value: 1300, Flow: 200, Currency: "EUR"},
		{Date: recapDay("2027-01-31"), Value: 1260, Currency: "EUR"},
	}
	moves := []AssetMove{
		{Symbol: "AAA", StartPrice: 10, EndPrice: 11},
		{Symbol: "BBB", StartPrice: 20, EndPrice: 19},
		{Symbol: "CCC", StartPrice: 0, EndPrice: 5}, // no start price: ignored
	}
	data, ok := BuildRecap(p, days, moves)
	require.True(t, ok)
	assert.Equal(t, 1260.0, data["value"])
	assert.Equal(t, 60.0, data["change"]) // 1260 - 1000 - 200 deposited
	assert.Equal(t, 200.0, data["flows"])
	assert.Equal(t, 5.0, data["change_percent"]) // 60 / (1000 + 200)
	assert.Equal(t, "AAA", data["best"].(map[string]any)["symbol"])
	assert.Equal(t, -5.0, data["worst"].(map[string]any)["change_percent"])
	assert.Equal(t, "Portfolio 1260.00 EUR, +60.00 EUR (+5.00%). Top: AAA +10.00%.", data["summary"])

	_, ok = BuildRecap(p, days[2:], moves) // no reference value
	assert.False(t, ok)
}

type fakeRecapRepository struct {
	fakeRepository
	users []RecapPreferences
	days  []PortfolioDay
}

func (f *fakeRecapRepository) RecapUsers(context.Context) ([]RecapPreferences, error) {
	return f.users, nil
}
func (f *fakeRecapRepository) PortfolioDays(context.Context, uuid.UUID, time.Time) ([]PortfolioDay, error) {
	return f.days, nil
}
func (f *fakeRecapRepository) AssetMoves(context.Context, uuid.UUID, time.Time, time.Time) ([]AssetMove, error) {
	return nil, nil
}

func TestRecapsEmitsEnabledPeriodsOnce(t *testing.T) {
	userID := uuid.New()
	repo := &fakeRecapRepository{users: []RecapPreferences{{UserID: userID, Weekly: true}}, days: []PortfolioDay{
		{Date: recapDay("2027-01-24"), Value: 1000, Currency: "EUR"}, {Date: recapDay("2027-01-31"), Value: 1100, Currency: "EUR"},
	}}
	var sent []string
	e := &Evaluator{Repository: func() Repository { return repo }, Now: func() time.Time { return recapDay("2027-02-01").Add(time.Hour) },
		Notify: func(_ uuid.UUID, notificationType string, _ any) { sent = append(sent, notificationType) }}

	assert.Equal(t, 1, e.Recaps(context.Background()))
	assert.Equal(t, 0, e.Recaps(context.Background())) // already sent
	assert.Equal(t, []string{models.NotificationRecapWeekly}, sent)
}
