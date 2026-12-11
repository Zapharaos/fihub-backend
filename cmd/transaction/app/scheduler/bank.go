// Package scheduler runs the periodic jobs of the transaction service.
package scheduler

import (
	"context"
	"sync"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"go.uber.org/zap"
)

// bankLockKey is the Postgres advisory lock held while a bank job runs (one instance at a time)
const bankLockKey int64 = 0x66696875_62616e6b // "fihubank"

// BankJobs is the part of the bank manager run by the scheduler
type BankJobs interface {
	SyncAll(ctx context.Context)
	CheckExpiry(ctx context.Context) error
}

// Bank runs the synchronization of the bank connections (every SyncEvery) and the consent expiry check
// (every CheckEvery). A job runs only when its instance holds the advisory lock.
type Bank struct {
	Jobs       BankJobs
	SyncEvery  time.Duration
	CheckEvery time.Duration
	// Lock takes the cluster wide lock (repositories.Banks().TryAdvisoryLock by default)
	Lock func(ctx context.Context) (release func(), ok bool, err error)
}

// NewBank returns a scheduler with the defaults (6h synchronization, daily expiry check)
func NewBank(jobs BankJobs, syncEvery, checkEvery time.Duration) *Bank {
	if syncEvery <= 0 {
		syncEvery = 6 * time.Hour
	}
	if checkEvery <= 0 {
		checkEvery = 24 * time.Hour
	}
	return &Bank{Jobs: jobs, SyncEvery: syncEvery, CheckEvery: checkEvery, Lock: func(ctx context.Context) (func(), bool, error) {
		repository := repositories.Banks()
		if repository == nil {
			return nil, false, nil
		}
		return repository.TryAdvisoryLock(ctx, bankLockKey)
	}}
}

// run executes a job under the lock
func (b *Bank) run(ctx context.Context, name string, job func(ctx context.Context)) {
	release, ok, err := b.Lock(ctx)
	if err != nil {
		zap.L().Warn("Bank scheduler lock", zap.String("job", name), zap.Error(err))
		return
	}
	if !ok {
		return // another instance runs the job
	}
	defer release()
	job(ctx)
}

// Start runs the jobs until ctx is done (the expiry check runs once at startup). It returns a function waiting
// for the end of the scheduler.
func (b *Bank) Start(ctx context.Context) func() {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		syncTicker := time.NewTicker(b.SyncEvery)
		checkTicker := time.NewTicker(b.CheckEvery)
		defer syncTicker.Stop()
		defer checkTicker.Stop()
		check := func(ctx context.Context) {
			if err := b.Jobs.CheckExpiry(ctx); err != nil {
				zap.L().Warn("Bank consent expiry check", zap.Error(err))
			}
		}
		b.run(ctx, "expiry", check)
		for {
			select {
			case <-ctx.Done():
				return
			case <-checkTicker.C:
				b.run(ctx, "expiry", check)
			case <-syncTicker.C:
				b.run(ctx, "sync", b.Jobs.SyncAll)
			}
		}
	}()
	return wg.Wait
}
