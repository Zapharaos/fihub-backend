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
