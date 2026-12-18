package api

// reconcile_waiting_auto.go: automatic removal of releases the Arr
// parked in its queue, for schedules with Stuck downloads. A parked
// release (status delay and similar) was never sent to a download
// client, so removing it from the queue deletes nothing. A legitimate
// delay is never cut short: the limit must be at least the longest delay
// profile plus one hour, checked on every run.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

// waitingRemover is the part of the Arr client the removal needs.
type waitingRemover interface {
	LongestDelayMinutes(ctx context.Context) (int, error)
	RemoveQueueItem(ctx context.Context, id int) error
	queueLister
}

// removeOverdueWaiting marks parked releases that waited longer than
// hours and, when apply is set, removes them from the queue. Counts go
// to resp.Totals; a reason it did not run goes to ReconcileWaitingNote.
func removeOverdueWaiting(ctx context.Context, client waitingRemover, resp *scanResponse, hours int, apply bool, now time.Time) {
	if resp == nil || hours <= 0 {
		return
	}
	limit := time.Duration(hours) * time.Hour
	var overdue []int
	for i, w := range resp.ReconcileWaiting {
		// Only releases held back by a delay. A release waiting because
		// the download client is unreachable is a real grab that goes
		// through once the client is back, however long that takes.
		if !removableWaitingStatus(w.Status) {
			continue
		}
		added, perr := time.Parse(time.RFC3339, w.Added)
		if perr != nil || now.Sub(added) < limit {
			continue
		}
		overdue = append(overdue, i)
	}
	if len(overdue) == 0 {
		return
	}
	resp.ReconcileParkedRemoval = "preview"
	if apply {
		resp.ReconcileParkedRemoval = "apply"
	}
	longest, err := client.LongestDelayMinutes(ctx)
	if err != nil {
		resp.ReconcileWaitingNote = "Parked releases were not removed: the delay profiles could not be read (" + err.Error() + ")"
		return
	}
	if hours*60 < longest+60 {
		resp.ReconcileWaitingNote = fmt.Sprintf("Parked releases were not removed: %d hours is shorter than your longest delay profile (%s) plus one hour", hours, formatMinutes(longest))
		return
	}
	for _, i := range overdue {
		w := &resp.ReconcileWaiting[i]
		w.Overdue = true
		resp.Totals.ReconcileWaitingOverdue++
		if !apply {
			continue
		}
		if rerr := client.RemoveQueueItem(ctx, w.QueueID); rerr != nil {
			w.Error = rerr.Error()
			resp.Totals.ReconcileWaitingFailed++
			continue
		}
		w.Removed = true
		resp.Totals.ReconcileWaitingRemoved++
	}
	// Removing one episode row of a season pack can take the whole pack
	// out, so the other rows fail: rows gone from the queue count as removed.
	failed := map[int]bool{}
	for _, i := range overdue {
		if w := resp.ReconcileWaiting[i]; w.Error != "" {
			failed[w.QueueID] = true
		}
	}
	gone := queueRowsGone(ctx, client, failed)
	for _, i := range overdue {
		w := &resp.ReconcileWaiting[i]
		if w.Error != "" && gone[w.QueueID] {
			w.Error, w.Removed = "", true
			resp.Totals.ReconcileWaitingFailed--
			resp.Totals.ReconcileWaitingRemoved++
		}
	}
}

// removableWaitingStatus: the queue statuses automatic removal may act
// on (the Arr holding a release back for a delay or a preferred
// protocol). Not downloadClientUnavailable.
func removableWaitingStatus(status string) bool {
	switch strings.ToLower(status) {
	case "delay", "fallback":
		return true
	}
	return false
}

// formatMinutes renders a delay as "45 minutes", "6 hours" or "2 days".
func formatMinutes(m int) string {
	switch {
	case m <= 0:
		return "no delay"
	case m%1440 == 0:
		return unitCount(m/1440, "day")
	case m%60 == 0:
		return unitCount(m/60, "hour")
	default:
		return unitCount(m, "minute")
	}
}

func unitCount(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// reconcileRequestFromJob builds the reconcile request a schedule runs.
// Without any download client the stuck part can only report, so it
// runs as a preview; the parked-release removal follows mode on its own.
func reconcileRequestFromJob(job core.ScheduledJob, mode string) scanRunRequest {
	req := scanRunRequest{InstanceID: job.InstanceID, Mode: mode, Action: "reconcile"}
	req.reconcileSkipLoopCheck = true
	if rc := job.Reconcile; rc != nil {
		req.ReconcileBlocklistRegrabs = rc.BlocklistRegrabs
		req.reconcileSkipLoopCheck = !rc.BlocklistRegrabs
		req.ReconcileQbitInstanceID = rc.QbitInstanceID
		req.ReconcilePostCategory = rc.PostCategory
		for _, t := range rc.Targets {
			req.ReconcileTargets = append(req.ReconcileTargets, scanReconcileTarget{
				QbitInstanceID: t.QbitInstanceID,
				PostCategory:   t.PostCategory,
			})
		}
	}
	if mode == "apply" && !reconcileTargetsComplete(reconcileTargetsFromRequest(req)) {
		req.Mode = "preview"
	}
	return req
}

// reconcileTargetsComplete: at least one target, and every target has a
// client and a category (what moving needs).
func reconcileTargetsComplete(targets []scanReconcileTarget) bool {
	if len(targets) == 0 {
		return false
	}
	for _, t := range targets {
		if strings.TrimSpace(t.QbitInstanceID) == "" || strings.TrimSpace(t.PostCategory) == "" {
			return false
		}
	}
	return true
}

// runReconcileForJob runs a schedule's Stuck downloads step: the stuck
// downloads (moved in apply mode) and, when the rule asks for it, the
// removal of overdue parked releases.
func (s *Server) runReconcileForJob(ctx context.Context, cfg core.Config, inst *core.Instance, appType string, job core.ScheduledJob, mode string) (*scanResponse, scanRunRequest, *apiError) {
	req := reconcileRequestFromJob(job, mode)
	resp, apiErr := s.runReconcile(ctx, cfg, inst, appType, req)
	if apiErr != nil {
		return nil, req, apiErr
	}
	if rc := job.Reconcile; rc != nil && rc.BlocklistRegrabs && mode == "apply" {
		blocklistWaitingLoops(ctx, s.arrClientFor(inst), resp, time.Now())
	}
	if rc := job.Reconcile; rc != nil && rc.RemoveWaitingAfterHours > 0 {
		var client waitingRemover = s.arrClientFor(inst)
		removeOverdueWaiting(ctx, client, resp, rc.RemoveWaitingAfterHours, mode == "apply", time.Now())
	}
	return resp, req, nil
}

// handleLongestDelay: GET /api/instances/{id}/delay-profiles. The longest
// delay profile, so the rule editor can show it next to the parked-release
// limit and warn before saving a limit the run would refuse.
func (s *Server) handleLongestDelay(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	longest, err := s.arrClientFor(inst).LongestDelayMinutes(ctx)
	if err != nil {
		writeError(w, 502, "read delay profiles: "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"longestMinutes": longest, "label": formatMinutes(longest)})
}

var _ waitingRemover = (*arr.Client)(nil)
