package alerts

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/notifications"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Recap periods
const (
	PeriodDaily   = "daily"
	PeriodWeekly  = "weekly"
	PeriodMonthly = "monthly"
	PeriodYearly  = "yearly"
)

// recapKinds are the dedup kinds (alerts_sent) and notification types of each period
var recapKinds = map[string]struct {
	kind             Kind
	notificationType string
}{
	PeriodDaily:   {"recap_daily", models.NotificationRecapDaily},
	PeriodWeekly:  {"recap_weekly", models.NotificationRecapWeekly},
	PeriodMonthly: {"recap_monthly", models.NotificationRecapMonthly},
	PeriodYearly:  {"recap_yearly", models.NotificationRecapYearly},
}

// RecapPreferences are the recap toggles of a user
type RecapPreferences struct {
	UserID  uuid.UUID `db:"id"`
	Daily   bool      `db:"recap_daily"`
	Weekly  bool      `db:"recap_weekly"`
	Monthly bool      `db:"recap_monthly"`
	Yearly  bool      `db:"recap_yearly"`
}

// AssetMove is the unit price of a position held at the start and at the end of a period
type AssetMove struct {
	AssetID    uuid.UUID `db:"asset_id"`
	Symbol     string    `db:"symbol"`
	Name       string    `db:"name"`
	StartPrice float64   `db:"start_price"`
	EndPrice   float64   `db:"end_price"`
}

// RecapRepository is the storage needed by the recaps (implemented by Postgres)
type RecapRepository interface {
	// RecapUsers returns the users with at least one recap enabled
	RecapUsers(ctx context.Context) ([]RecapPreferences, error)
	PortfolioDays(ctx context.Context, userID uuid.UUID, from time.Time) ([]PortfolioDay, error)
	// AssetMoves returns the positions held (and priced in the same currency) on both days
	AssetMoves(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]AssetMove, error)
	MarkSent(ctx context.Context, userID uuid.UUID, kind Kind, target string, day time.Time) (bool, error)
}

// Period is a recap period: from the end of the day before From (reference value) to the end of To
type Period struct {
	Name     string
	From, To time.Time
}

// DuePeriods returns the periods whose recap is due on a day: yesterday every day, the previous week
// (Monday to Sunday) on Mondays, the previous month on the first day of a month, the previous year on January 1.
func DuePeriods(today time.Time) []Period {
	yesterday := today.AddDate(0, 0, -1)
	due := []Period{{Name: PeriodDaily, From: yesterday, To: yesterday}}
	if today.Weekday() == time.Monday {
		due = append(due, Period{Name: PeriodWeekly, From: today.AddDate(0, 0, -7), To: yesterday})
	}
	if today.Day() == 1 {
		due = append(due, Period{Name: PeriodMonthly, From: today.AddDate(0, -1, 0), To: yesterday})
	}
	if today.Day() == 1 && today.Month() == time.January {
		due = append(due, Period{Name: PeriodYearly, From: today.AddDate(-1, 0, 0), To: yesterday})
	}
	return due
}

// BuildRecap computes the recap of a period from the portfolio days (from the day before the period, ordered)
// and the asset moves of the period. ok is false when the portfolio has no value to compare.
func BuildRecap(p Period, days []PortfolioDay, moves []AssetMove) (map[string]any, bool) {
	ref := p.From.AddDate(0, 0, -1)
	var start, end *PortfolioDay
	flows := 0.0
	for i := range days {
		d := &days[i]
		switch {
		case !d.Date.After(ref):
			start = d // last day up to the reference day
		case !d.Date.After(p.To):
			flows += d.Flow
			end = d
		}
	}
	if start == nil || end == nil || (start.Value == 0 && end.Value == 0) {
		return nil, false
	}
	change := end.Value - start.Value - flows
	data := map[string]any{
		"period": p.Name, "from": p.From.Format(portfolio.DateLayout), "to": p.To.Format(portfolio.DateLayout),
		"value": round2(end.Value), "change": round2(change), "flows": round2(flows), "currency": end.Currency,
	}
	// the base is the starting value plus the money added during the period (a withdrawal does not shrink it)
	base := start.Value + math.Max(flows, 0)
	if base > 0 {
		data["change_percent"] = round2(change / base * 100)
	}
	best, worst := extremes(moves)
	if best != nil {
		data["best"] = best
	}
	if worst != nil {
		data["worst"] = worst
	}
	data["summary"] = recapSummary(data)
	addURL(data)
	return data, true
}

// extremes returns the best and the worst position of the period (worst only when it differs from best)
func extremes(moves []AssetMove) (best, worst map[string]any) {
	var b, w *AssetMove
	pct := func(m *AssetMove) float64 { return (m.EndPrice/m.StartPrice - 1) * 100 }
	for i := range moves {
		m := &moves[i]
		if m.StartPrice <= 0 {
			continue
		}
		if b == nil || pct(m) > pct(b) {
			b = m
		}
		if w == nil || pct(m) < pct(w) {
			w = m
		}
	}
	asMap := func(m *AssetMove) map[string]any {
		return map[string]any{"asset_id": m.AssetID.String(), "symbol": m.Symbol, "name": m.Name, "change_percent": round2(pct(m))}
	}
	if b != nil {
		best = asMap(b)
	}
	if w != nil && w != b {
		worst = asMap(w)
	}
	return best, worst
}

// recapSummary is the short English text of a recap (external channels; the app translates the data and
// the link opens the detailed view)
func recapSummary(d map[string]any) string {
	s := fmt.Sprintf("Portfolio %.2f %s, %+.2f %s", d["value"], d["currency"], d["change"], d["currency"])
	if pct, ok := d["change_percent"]; ok {
		s += fmt.Sprintf(" (%+.2f%%)", pct)
	}
	if b, ok := d["best"].(map[string]any); ok {
		s += fmt.Sprintf(". Top: %s %+.2f%%", b["symbol"], b["change_percent"])
	}
	return s + "."
}

// dashboardPeriods is the dashboard period showing a recap period
var dashboardPeriods = map[string]string{PeriodDaily: "1D", PeriodWeekly: "7D", PeriodMonthly: "1M", PeriodYearly: "1Y"}

// addURL sets data["url"], the dashboard on the recap period (none when the app url is unknown)
// shortcut: a rolling dashboard period, not the exact recap dates; pass from/to if the dashboard gets them.
func addURL(data map[string]any) {
	if base := notifications.AppURL(); base != "" {
		data["url"] = base + "/dashboard?period=" + dashboardPeriods[data["period"].(string)]
	}
}

// Recaps emits the recaps due today (each at most once per user and period). It returns the number emitted.
// shortcut: built from the snapshots at the time of the daily pass, so a close cached later is not in
// yesterday's recap; move the daily recap later in the day if that matters.
func (e *Evaluator) Recaps(ctx context.Context) int {
	repo, ok := e.repo().(RecapRepository)
	if !ok {
		return 0
	}
	users, err := repo.RecapUsers(ctx)
	if err != nil {
		zap.L().Error("recaps: users", zap.Error(err))
		return 0
	}
	periods := DuePeriods(portfolio.Day(e.Now()))
	emitted := 0
	for _, u := range users {
		enabled := map[string]bool{PeriodDaily: u.Daily, PeriodWeekly: u.Weekly, PeriodMonthly: u.Monthly, PeriodYearly: u.Yearly}
		for _, p := range periods {
			if !enabled[p.Name] || ctx.Err() != nil {
				continue
			}
			if e.recap(ctx, repo, u.UserID, p) {
				emitted++
			}
		}
	}
	return emitted
}

// LastPeriod returns the last complete period of a kind before today (previews): yesterday, the previous
// Monday to Sunday week, the previous month, or the previous year
func LastPeriod(name string, today time.Time) Period {
	switch name {
	case PeriodYearly:
		first := time.Date(today.Year(), time.January, 1, 0, 0, 0, 0, today.Location())
		return Period{Name: name, From: first.AddDate(-1, 0, 0), To: first.AddDate(0, 0, -1)}
	case PeriodWeekly:
		monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7-7)
		return Period{Name: name, From: monday, To: monday.AddDate(0, 0, 6)}
	case PeriodMonthly:
		first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, today.Location())
		return Period{Name: name, From: first.AddDate(0, -1, 0), To: first.AddDate(0, 0, -1)}
	default:
		y := today.AddDate(0, 0, -1)
		return Period{Name: PeriodDaily, From: y, To: y}
	}
}

// Preview builds the recap of a user for a period from the stored snapshots (nothing is recorded)
func Preview(ctx context.Context, repo RecapRepository, userID uuid.UUID, p Period) (map[string]any, bool) {
	ref := p.From.AddDate(0, 0, -1)
	// a week of margin before the reference day: the last snapshot may be older (no activity)
	days, err := repo.PortfolioDays(ctx, userID, ref.AddDate(0, 0, -7))
	if err != nil {
		zap.L().Error("recaps: portfolio days", zap.Error(err))
		return nil, false
	}
	moves, err := repo.AssetMoves(ctx, userID, ref, p.To)
	if err != nil {
		zap.L().Error("recaps: asset moves", zap.Error(err))
		return nil, false
	}
	return BuildRecap(p, days, moves)
}

// SampleRecap is an example recap for a user without portfolio data (data["sample"] is true)
func SampleRecap(p Period) map[string]any {
	data := map[string]any{
		"period": p.Name, "from": p.From.Format(portfolio.DateLayout), "to": p.To.Format(portfolio.DateLayout),
		"value": 12500.0, "change": 310.5, "change_percent": 2.55, "flows": 500.0, "currency": "EUR", "sample": true,
		"best":  map[string]any{"symbol": "AAPL", "name": "Apple", "change_percent": 6.2},
		"worst": map[string]any{"symbol": "TTE.PA", "name": "TotalEnergies", "change_percent": -3.1},
	}
	data["summary"] = recapSummary(data)
	addURL(data)
	return data
}

// NotificationType returns the notification type of a recap period
func NotificationType(period string) string {
	return recapKinds[period].notificationType
}

func (e *Evaluator) recap(ctx context.Context, repo RecapRepository, userID uuid.UUID, p Period) bool {
	data, ok := Preview(ctx, repo, userID, p)
	if !ok {
		return false
	}
	k := recapKinds[p.Name]
	fresh, err := repo.MarkSent(ctx, userID, k.kind, TargetPortfolio, p.To)
	if err != nil || !fresh {
		return false
	}
	e.Notify(userID, k.notificationType, data)
	return true
}
