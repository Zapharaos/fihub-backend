package scheduler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type countingJobs struct{ syncs, checks atomic.Int32 }

func (c *countingJobs) SyncAll(context.Context)           { c.syncs.Add(1) }
func (c *countingJobs) CheckExpiry(context.Context) error { c.checks.Add(1); return nil }

func TestBank_RunsUnderLock(t *testing.T) {
	jobs := &countingJobs{}
	var released atomic.Int32
	b := NewBank(jobs, 10*time.Millisecond, time.Hour)
	b.Lock = func(context.Context) (func(), bool, error) { return func() { released.Add(1) }, true, nil }

	ctx, cancel := context.WithCancel(context.Background())
	wait := b.Start(ctx)
	time.Sleep(60 * time.Millisecond)
	cancel()
	wait()

	assert.Equal(t, int32(1), jobs.checks.Load(), "expiry check at startup")
	assert.GreaterOrEqual(t, jobs.syncs.Load(), int32(2))
	assert.Equal(t, jobs.checks.Load()+jobs.syncs.Load(), released.Load())
}

func TestBank_SkipsWithoutLock(t *testing.T) {
	jobs := &countingJobs{}
	b := NewBank(jobs, 5*time.Millisecond, 5*time.Millisecond)
	b.Lock = func(context.Context) (func(), bool, error) { return nil, false, nil }

	ctx, cancel := context.WithCancel(context.Background())
	wait := b.Start(ctx)
	time.Sleep(30 * time.Millisecond)
	cancel()
	wait()
	assert.Zero(t, jobs.checks.Load()+jobs.syncs.Load())
}
