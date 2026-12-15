package worker

import (
	"context"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew_Defaults(t *testing.T) {
	e := New(Config{})
	assert.Equal(t, DefaultConfig(), e.Config)
	e = New(Config{PollEvery: time.Second, BatchSize: 3, Lease: time.Minute, RunTimeout: time.Hour})
	assert.Equal(t, 3, e.Config.BatchSize)
	// Wake never blocks
	e.Wake()
	e.Wake()
}

func TestEngine_StartProcessesMarks(t *testing.T) {
	repo := repositories.NewMemory()
	user, account, asset := uuid.New(), uuid.New(), uuid.New()
	start := time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC)
	repo.Data[user] = repositories.Inputs{
		Accounts: []portfolio.Account{{ID: account, Type: models.AccountTypeCTO}},
		Assets:   []portfolio.Asset{{ID: asset, Symbol: "X", Type: models.AssetStock, QuoteCurrency: "EUR"}},
		Txs: []portfolio.Tx{{ID: uuid.New(), AccountID: account, AssetID: asset, Date: start, Type: models.BUY,
			Quantity: decimal.NewFromInt(1), Price: decimal.NewFromInt(10), Currency: "EUR"}},
	}
	repo.Mark(user, account, start)
	defer repositories.ReplaceGlobals(repo)()

	e := New(Config{PollEvery: 10 * time.Millisecond})
	e.Now = func() time.Time { return start.AddDate(0, 0, 2) }
	e.FX = func() fx.Service { return nil }
	ctx, cancel := context.WithCancel(context.Background())
	wait := e.Start(ctx)
	require.Eventually(t, func() bool {
		pending, _ := repo.Pending(context.Background(), user)
		return !pending
	}, 2*time.Second, 10*time.Millisecond)
	cancel()
	wait()
	snapshots, _ := repo.AccountSnapshots(context.Background(), repositories.SnapshotFilter{UserID: user})
	assert.Len(t, snapshots, 3)
}

func TestEngine_RunOnceWithoutRepository(t *testing.T) {
	defer repositories.ReplaceGlobals(nil)()
	assert.Equal(t, 0, New(Config{}).RunOnce(context.Background()))
}

// fakeAlerts records the calls of the alert hooks
type fakeAlerts struct {
	daily int
	users []uuid.UUID
}

func (f *fakeAlerts) Daily(context.Context) int  { f.daily++; return 0 }
func (f *fakeAlerts) Recaps(context.Context) int { return 0 }
func (f *fakeAlerts) AfterRecompute(_ context.Context, userID uuid.UUID) int {
	f.users = append(f.users, userID)
	return 0
}

func TestEngine_RunOnceEvaluatesAlerts(t *testing.T) {
	repo := repositories.NewMemory()
	user, account, asset := uuid.New(), uuid.New(), uuid.New()
	start := time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC)
	repo.Data[user] = repositories.Inputs{
		Accounts: []portfolio.Account{{ID: account, Type: models.AccountTypeCTO}},
		Assets:   []portfolio.Asset{{ID: asset, Symbol: "X", Type: models.AssetStock, QuoteCurrency: "EUR"}},
		Txs: []portfolio.Tx{{ID: uuid.New(), AccountID: account, AssetID: asset, Date: start, Type: models.BUY,
			Quantity: decimal.NewFromInt(1), Price: decimal.NewFromInt(10), Currency: "EUR"}},
	}
	repo.Mark(user, account, start)
	defer repositories.ReplaceGlobals(repo)()

	alerts := &fakeAlerts{}
	e := New(Config{})
	e.Now = func() time.Time { return start.AddDate(0, 0, 2) }
	e.FX = func() fx.Service { return nil }
	e.Alerts = alerts
	assert.Equal(t, 1, e.RunOnce(context.Background()))
	assert.Equal(t, 0, e.RunOnce(context.Background()))
	assert.Equal(t, 1, alerts.daily, "the daily alerts run once a day")
	assert.Equal(t, []uuid.UUID{user}, alerts.users)
}
