package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

type fakeWaitingRemover struct {
	longest  int
	delayErr error
	failIDs  map[int]bool
	goneIDs  map[int]bool // failed to remove, but gone from the queue after
	removed  []int
}

// ListQueueWithUnknown: the rows that failed to remove are still
// waiting, unless goneIDs says the Arr took them out anyway.
func (f *fakeWaitingRemover) ListQueueWithUnknown(context.Context) ([]arr.QueueItem, error) {
	var out []arr.QueueItem
	for id := range f.failIDs {
		if !f.goneIDs[id] {
			out = append(out, arr.QueueItem{ID: id, Status: "delay", Protocol: "torrent"})
		}
	}
	return out, nil
}

func (f *fakeWaitingRemover) LongestDelayMinutes(context.Context) (int, error) {
	return f.longest, f.delayErr
}

func (f *fakeWaitingRemover) RemoveQueueItem(_ context.Context, id int) error {
	if f.failIDs[id] {
		return errors.New("HTTP 500")
	}
	f.removed = append(f.removed, id)
	return nil
}

var waitNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func waitingResp() *scanResponse {
	return &scanResponse{ReconcileWaiting: []scanReconcileWaiting{
		{QueueID: 1, Title: "old", Status: "delay", Added: waitNow.Add(-72 * time.Hour).Format(time.RFC3339)},
		{QueueID: 2, Title: "fresh", Status: "delay", Added: waitNow.Add(-2 * time.Hour).Format(time.RFC3339)},
		{QueueID: 3, Title: "older", Status: "Fallback", Added: waitNow.Add(-30 * 24 * time.Hour).Format(time.RFC3339)},
		{QueueID: 4, Title: "no date", Status: "delay"},
		// Waiting for an unreachable client: a real grab, never removed.
		{QueueID: 5, Title: "client down", Status: "downloadClientUnavailable", Added: waitNow.Add(-30 * 24 * time.Hour).Format(time.RFC3339)},
	}}
}

func TestRemoveOverdueWaiting(t *testing.T) {
	t.Run("apply removes only overdue rows", func(t *testing.T) {
		f := &fakeWaitingRemover{longest: 60}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 24, true, waitNow)
		if len(f.removed) != 2 || f.removed[0] != 1 || f.removed[1] != 3 {
			t.Fatalf("removed %v, want [1 3]", f.removed)
		}
		if resp.Totals.ReconcileWaitingOverdue != 2 || resp.Totals.ReconcileWaitingRemoved != 2 || resp.ReconcileWaitingNote != "" {
			t.Errorf("totals %+v note %q", resp.Totals, resp.ReconcileWaitingNote)
		}
		if !resp.ReconcileWaiting[0].Removed || resp.ReconcileWaiting[1].Overdue || resp.ReconcileWaiting[3].Overdue {
			t.Errorf("rows %+v", resp.ReconcileWaiting)
		}
	})
	t.Run("preview only marks", func(t *testing.T) {
		f := &fakeWaitingRemover{}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 24, false, waitNow)
		if len(f.removed) != 0 || resp.Totals.ReconcileWaitingOverdue != 2 || resp.Totals.ReconcileWaitingRemoved != 0 {
			t.Errorf("removed %v totals %+v", f.removed, resp.Totals)
		}
	})
	t.Run("limit shorter than longest delay plus one hour is refused", func(t *testing.T) {
		f := &fakeWaitingRemover{longest: 24 * 60}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 24, true, waitNow)
		if len(f.removed) != 0 || resp.Totals.ReconcileWaitingOverdue != 0 {
			t.Fatalf("must not remove: %v %+v", f.removed, resp.Totals)
		}
		if !strings.Contains(resp.ReconcileWaitingNote, "1 day") {
			t.Errorf("note %q", resp.ReconcileWaitingNote)
		}
	})
	t.Run("limit equal to longest delay plus one hour runs", func(t *testing.T) {
		f := &fakeWaitingRemover{longest: 23 * 60}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 24, true, waitNow)
		if len(f.removed) != 2 {
			t.Errorf("removed %v", f.removed)
		}
	})
	t.Run("unreadable delay profiles stop the removal", func(t *testing.T) {
		f := &fakeWaitingRemover{delayErr: errors.New("HTTP 401")}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 24, true, waitNow)
		if len(f.removed) != 0 || !strings.Contains(resp.ReconcileWaitingNote, "could not be read") {
			t.Errorf("removed %v note %q", f.removed, resp.ReconcileWaitingNote)
		}
	})
	t.Run("a failed removal is counted", func(t *testing.T) {
		f := &fakeWaitingRemover{failIDs: map[int]bool{3: true}}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 24, true, waitNow)
		if resp.Totals.ReconcileWaitingRemoved != 1 || resp.Totals.ReconcileWaitingFailed != 1 || resp.ReconcileWaiting[2].Error == "" {
			t.Errorf("totals %+v rows %+v", resp.Totals, resp.ReconcileWaiting)
		}
		if summarizeReconcileResponse(resp).Status != "partial" {
			t.Errorf("a failed removal must make the run partial")
		}
	})
	t.Run("nothing overdue: no delay check, no note", func(t *testing.T) {
		f := &fakeWaitingRemover{longest: 7 * 24 * 60}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 24*90, true, waitNow)
		if resp.ReconcileWaitingNote != "" || resp.ReconcileParkedRemoval != "" || resp.Totals.ReconcileWaitingOverdue != 0 {
			t.Errorf("note %q marker %q totals %+v", resp.ReconcileWaitingNote, resp.ReconcileParkedRemoval, resp.Totals)
		}
	})
	t.Run("parked removal marker follows apply, not the stuck part", func(t *testing.T) {
		f := &fakeWaitingRemover{}
		resp := &scanResponse{Mode: "preview", ReconcileWaiting: waitingResp().ReconcileWaiting}
		removeOverdueWaiting(t.Context(), f, resp, 24, true, waitNow)
		if resp.ReconcileParkedRemoval != "apply" || !reconcileWaitingApplied(resp) {
			t.Errorf("marker %q", resp.ReconcileParkedRemoval)
		}
	})
	t.Run("off", func(t *testing.T) {
		f := &fakeWaitingRemover{}
		resp := waitingResp()
		removeOverdueWaiting(t.Context(), f, resp, 0, true, waitNow)
		if len(f.removed) != 0 || resp.Totals.ReconcileWaitingOverdue != 0 {
			t.Errorf("off must do nothing")
		}
	})
}

func TestFormatMinutes(t *testing.T) {
	for m, want := range map[int]string{0: "no delay", 1: "1 minute", 45: "45 minutes", 60: "1 hour", 360: "6 hours", 1440: "1 day", 2880: "2 days"} {
		if got := formatMinutes(m); got != want {
			t.Errorf("formatMinutes(%d) = %q, want %q", m, got, want)
		}
	}
}

// Without a download client the stuck part can only report.
func TestReconcileRequestFromJob(t *testing.T) {
	job := core.ScheduledJob{InstanceID: "r1", Reconcile: &core.ReconcileConfig{RemoveWaitingAfterHours: 48}}
	if req := reconcileRequestFromJob(job, "apply"); req.Mode != "preview" {
		t.Errorf("no targets: mode %q, want preview", req.Mode)
	}
	job.Reconcile.Targets = []core.StuckReconcileTarget{{QbitInstanceID: "q1", PostCategory: "cleanup"}}
	if req := reconcileRequestFromJob(job, "apply"); req.Mode != "apply" || len(req.ReconcileTargets) != 1 {
		t.Errorf("with targets: %+v", req)
	}
	job.Reconcile.Targets = append(job.Reconcile.Targets, core.StuckReconcileTarget{QbitInstanceID: "q2"})
	if req := reconcileRequestFromJob(job, "apply"); req.Mode != "preview" {
		t.Errorf("a target without a category must not apply: mode %q", req.Mode)
	}
}

// The notification and the "found something" gate include loops and
// parked releases.
func TestReconcileNotifyIncludesLoopsAndParked(t *testing.T) {
	resp := &scanResponse{Mode: "apply", ReconcileParkedRemoval: "apply"}
	if reconcileFound(resp) {
		t.Fatal("empty run must be silent")
	}
	resp.Totals.ReconcileWaitingOverdue, resp.Totals.ReconcileWaitingRemoved = 2, 2
	if !reconcileFound(resp) {
		t.Fatal("removed parked releases must notify")
	}
	resp.Totals.ReconcileLoops = 1
	v := reconcileModeField(core.RunSummary{Result: resp}).Value
	if !strings.Contains(v, "Parked releases removed: 2") || !strings.Contains(v, "Looping") {
		t.Errorf("field %q", v)
	}
	note := &scanResponse{ReconcileWaitingNote: "Parked releases were not removed: x"}
	if !reconcileFound(note) {
		t.Error("a refused removal must notify")
	}
}

// A season pack waits as one row per episode. Sonarr can take the whole
// pack out on the first DELETE, so the next row fails; a row that is
// gone from the queue afterwards counts as removed, not failed.
func TestRemoveOverdueWaiting_PackRowGoneCountsAsRemoved(t *testing.T) {
	f := &fakeWaitingRemover{failIDs: map[int]bool{1: true, 3: true}, goneIDs: map[int]bool{3: true}}
	resp := waitingResp()
	removeOverdueWaiting(t.Context(), f, resp, 24, true, waitNow)
	if resp.Totals.ReconcileWaitingRemoved != 1 || resp.Totals.ReconcileWaitingFailed != 1 {
		t.Fatalf("removed=%d failed=%d, want 1 and 1", resp.Totals.ReconcileWaitingRemoved, resp.Totals.ReconcileWaitingFailed)
	}
	for _, w := range resp.ReconcileWaiting {
		switch w.QueueID {
		case 1:
			if w.Removed || w.Error == "" {
				t.Errorf("row 1 still waiting must stay failed: %+v", w)
			}
		case 3:
			if !w.Removed || w.Error != "" {
				t.Errorf("row 3 gone from the queue must count as removed: %+v", w)
			}
		}
	}
}
