package core

import (
	"context"
	"testing"
)

type cancelRunner struct{}

func (cancelRunner) RunSchedule(ctx context.Context, job ScheduledJob) (RunSummary, error) {
	return RunSummary{Status: "ok", Summary: "audio tags: 3 added"}, ErrRunCancelled
}

// A run the user cancelled is recorded as cancelled with what it had
// done, not as an error.
func TestSchedulerRecordsCancelledRun(t *testing.T) {
	dir := t.TempDir()
	store := NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *Config) {
		c.Schedules = append(c.Schedules, ScheduledJob{ID: "s", Name: "s", InstanceID: "i", Mode: JobModeAudioTags})
	}); err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(&App{Config: store}, cancelRunner{}, dir)
	s.fire("s", true)
	h := store.Get().Schedules[0].History
	if len(h) != 1 || h[0].Status != "cancelled" || h[0].Summary != "Cancelled: audio tags: 3 added" {
		t.Fatalf("history = %+v", h)
	}
}
