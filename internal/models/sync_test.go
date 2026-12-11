package models

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestSyncRunComputeDuration tests the duration of a run
func TestSyncRunComputeDuration(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(1500 * time.Millisecond)
	run := SyncRun{StartedAt: &start}
	run.ComputeDuration()
	assert.Nil(t, run.DurationMs, "not finished")
	run.FinishedAt = &end
	run.ComputeDuration()
	assert.Equal(t, int64(1500), *run.DurationMs)
	before := start.Add(-time.Second)
	run.FinishedAt = &before
	run.ComputeDuration()
	assert.Nil(t, run.DurationMs)
}

// TestSyncRunStatusTrigger tests the validation of the statuses and triggers
func TestSyncRunStatusTrigger(t *testing.T) {
	assert.True(t, SyncRunError.IsValid())
	assert.False(t, SyncRunStatus("done").IsValid())
	assert.True(t, SyncTriggerSchedule.IsValid())
	assert.True(t, SyncTriggerInitial.IsValid())
	assert.False(t, SyncTrigger("cron").IsValid())
}
