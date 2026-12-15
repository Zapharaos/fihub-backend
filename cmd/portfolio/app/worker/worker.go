// Package worker recomputes the portfolio snapshots of the accounts marked dirty (portfolio_dirty): new, changed
// or deleted transactions (manual, import, sync), new closes, changed settings. The marks of a user are claimed
// together (the transfers link the accounts of a user), the whole history is replayed and the snapshots are
// replaced from the earliest marked day, which makes a recomputation idempotent. Every day the snapshots are
// extended to the current day. The alerts are evaluated once a day after the roll-forward (broken syncs, missing
// prices) and after each recomputation (strong moves of the user).
package worker

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/compute"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Config is the configuration of the worker
type Config struct {
	// PollEvery is the period of the polling of the dirty marks
	PollEvery time.Duration
	// BatchSize is the maximum number of users recomputed per poll
	BatchSize int
	// Lease is the duration after which a claim is considered abandoned
	Lease time.Duration
	// RunTimeout bounds the recomputation of a user
	RunTimeout time.Duration
}

// DefaultConfig returns the default configuration
func DefaultConfig() Config {
	return Config{PollEvery: 10 * time.Second, BatchSize: 20, Lease: 10 * time.Minute, RunTimeout: 5 * time.Minute}
}

// Alerts evaluates the alerts (see cmd/portfolio/app/alerts)
type Alerts interface {
	// Daily evaluates the alerts of every user (once a day)
	Daily(ctx context.Context) int
	// Recaps emits the periodic portfolio recaps due today (once a day)
	Recaps(ctx context.Context) int
	// AfterRecompute evaluates the alerts of a user whose snapshots were recomputed
	AfterRecompute(ctx context.Context, userID uuid.UUID) int
}

// Signals evaluates the analysis signals of a user whose snapshots were recomputed (see cmd/portfolio/app/insights)
type Signals interface {
	AfterRecompute(ctx context.Context, userID uuid.UUID) int
}

// Engine runs the recomputations
type Engine struct {
	Config Config
	// Repository returns the storage
	Repository func() repositories.Repository
	// FX returns the exchange rates service (nil: no conversion)
	FX func() fx.Service
	// Now returns the current time (replaced in tests)
	Now func() time.Time
	// Alerts evaluates the alerts (nil: no alerts)
	Alerts Alerts
	// Signals evaluates the analysis signals (nil: none)
	Signals Signals

	wake     chan struct{}
	mu       sync.Mutex
	lastRoll string
}

// New returns an engine
func New(cfg Config) *Engine {
	def := DefaultConfig()
	if cfg.PollEvery <= 0 {
		cfg.PollEvery = def.PollEvery
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = def.BatchSize
	}
	if cfg.Lease <= 0 {
		cfg.Lease = def.Lease
	}
	if cfg.RunTimeout <= 0 {
		cfg.RunTimeout = def.RunTimeout
	}
	return &Engine{Config: cfg, Repository: repositories.R, FX: fx.S, Now: time.Now, wake: make(chan struct{}, 1)}
}

// Wake requests a poll without waiting for the next tick
func (e *Engine) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) fx() fx.Service {
	if e.FX == nil {
		return nil
	}
	return e.FX()
}

// Recompute replays the history of the user of a claim and replaces its snapshots from the earliest marked day
func (e *Engine) Recompute(ctx context.Context, claim repositories.Claim) error {
	ctx, cancel := context.WithTimeout(ctx, e.Config.RunTimeout)
	defer cancel()
	repo := e.Repository()
	base, err := repo.BaseCurrency(ctx, claim.UserID)
	if err != nil {
		return err
	}
	today := portfolio.Day(e.Now())
	from := claim.From()
	result, inputs, err := compute.Run(ctx, repo, e.fx(), claim.UserID, base, from, today)
	if err != nil {
		return err
	}
	// replacing from a day before the first transaction deletes the stale snapshots (first transactions deleted);
	// without any transaction left every snapshot is deleted
	if len(inputs.Txs) == 0 {
		from = time.Time{}
	}
	if err := repo.SaveSnapshots(ctx, claim.UserID, from, base, result); err != nil {
		return err
	}
	if len(result.Warnings) > 0 {
		zap.L().Debug("portfolio: data quality warnings", zap.String("user_id", claim.UserID.String()),
			zap.Int("count", len(result.Warnings)), zap.String("first", result.Warnings[0].Code))
	}
	return nil
}

// RunOnce extends the snapshots to the current day (once a day) and recomputes up to BatchSize users.
// It returns the number of users recomputed.
func (e *Engine) RunOnce(ctx context.Context) int {
	repo := e.Repository()
	if repo == nil {
		return 0
	}
	today := portfolio.Day(e.Now())
	e.mu.Lock()
	roll := e.lastRoll != today.Format(portfolio.DateLayout)
	e.mu.Unlock()
	if roll {
		if n, err := repo.RollForward(ctx, today); err != nil {
			zap.L().Error("portfolio: roll the snapshots forward", zap.Error(err))
		} else {
			e.mu.Lock()
			e.lastRoll = today.Format(portfolio.DateLayout)
			e.mu.Unlock()
			if n > 0 {
				zap.L().Info("portfolio: snapshots rolled forward", zap.Int64("accounts", n))
			}
			if e.Alerts != nil {
				if n := e.Alerts.Daily(ctx); n > 0 {
					zap.L().Info("portfolio: daily alerts emitted", zap.Int("alerts", n))
				}
				if n := e.Alerts.Recaps(ctx); n > 0 {
					zap.L().Info("portfolio: recaps emitted", zap.Int("recaps", n))
				}
			}
		}
	}

	done := 0
	for done < e.Config.BatchSize && ctx.Err() == nil {
		claim, err := repo.ClaimDirty(ctx, e.Config.Lease)
		if err != nil {
			zap.L().Error("portfolio: claim dirty accounts", zap.Error(err))
			return done
		}
		if claim == nil {
			return done
		}
		start := time.Now()
		if err := e.Recompute(ctx, *claim); err != nil {
			// the marks stay claimed until the lease expires, then they are retried
			zap.L().Error("portfolio: recompute", zap.String("user_id", claim.UserID.String()), zap.Error(err))
			return done
		}
		if err := repo.ReleaseDirty(ctx, *claim); err != nil {
			zap.L().Error("portfolio: release dirty accounts", zap.String("user_id", claim.UserID.String()), zap.Error(err))
			return done
		}
		if e.Alerts != nil {
			e.Alerts.AfterRecompute(ctx, claim.UserID)
		}
		if e.Signals != nil {
			e.Signals.AfterRecompute(ctx, claim.UserID)
		}
		zap.L().Debug("portfolio: recomputed", zap.String("user_id", claim.UserID.String()),
			zap.String("from", claim.From().Format(portfolio.DateLayout)), zap.Duration("duration", time.Since(start)))
		done++
	}
	return done
}

// Start polls the dirty marks until ctx is done. It returns a function waiting for the end of the worker.
func (e *Engine) Start(ctx context.Context) func() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(e.Config.PollEvery)
		defer ticker.Stop()
		for {
			// keep going while a full batch was processed
			for e.RunOnce(ctx) >= e.Config.BatchSize && ctx.Err() == nil {
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-e.wake:
			}
		}
	}()
	return wg.Wait
}
