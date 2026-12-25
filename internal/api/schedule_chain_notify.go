package api

import (
	"fmt"
	"strings"

	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
)

// schedule_chain_notify.go: what each phase of a combined schedule
// contributes to the run's notification.
//
// Every phase that ran records a chainOutcome right after it ran: its
// notification fields, and whether it found anything worth telling the
// user about. The notification for the run shows only the phases that
// found something; when none did, a successful run sends no
// notification at all. A failed run always notifies.
//
// "Found something" means the run changed something, or would in
// preview: tags added or removed, groups discovered, files to rename,
// series with gaps, torrents to tag, labels to sync, failures. A run
// that only confirms what is already in place says nothing.

// chainOutcome is one phase's share of the notification. Each phase
// that found something sends its own message (scheduler_notify.go).
type chainOutcome struct {
	mode core.JobMode // the step; "" in tests that build outcomes by hand
	// secondary names the second instance an auto-tag step ran on, or "".
	secondary string
	fields    []agents.PayloadField
	found     bool
}

func (st *chainState) note(found bool, fields ...agents.PayloadField) {
	st.result.outcomes = append(st.result.outcomes, chainOutcome{mode: st.phase, fields: fields, found: found})
}

// noteSecondary is note for an auto-tag step that ran on the second
// instance.
func (st *chainState) noteSecondary(inst *core.Instance, found bool, fields ...agents.PayloadField) {
	name := "second instance"
	if inst != nil && inst.Name != "" {
		name = inst.Name
	}
	st.result.outcomes = append(st.result.outcomes, chainOutcome{mode: st.phase, secondary: name, fields: fields, found: found})
}

// scanChanged reports whether a tag-writing scan (tag, audio, video,
// DV) changed or would change anything, on either instance.
func scanChanged(resp *scanResponse) bool {
	if resp == nil {
		return false
	}
	if a := resp.Applied; a != nil {
		if a.ItemsAdded+a.ItemsRemoved > 0 || len(a.TagsCreated) > 0 || len(a.TagsDeleted) > 0 {
			return true
		}
		if s := a.Secondary; s != nil && (s.ItemsAdded+s.ItemsRemoved+s.OrphansRemoved > 0 || len(s.TagsCreated) > 0 || len(s.TagsDeleted) > 0) {
			return true
		}
		return false
	}
	t := resp.Totals
	return t.ToAdd+t.ToRemove+t.SecondaryToAdd+t.SecondaryToRemove > 0 ||
		len(t.TagsToDelete)+len(t.SecondaryTagsToDelete) > 0
}

// dvFound adds extraction problems to scanChanged: a DV run whose files
// could not be read is worth a notification even with no tag change.
func dvFound(resp *scanResponse) bool {
	if scanChanged(resp) {
		return true
	}
	if resp == nil {
		return false
	}
	t := resp.Totals
	return t.DvExtractFailed+t.DvFileUnreachable+t.DvToolsMissing > 0
}

func recoverFound(resp *scanResponse) bool {
	if resp == nil {
		return false
	}
	t := resp.Totals
	return t.RecoverWouldFix+t.RecoverFixed+t.RecoverFixFailed+t.RecoverRenameFailed > 0
}

// plexSyncFound counts label changes and errors (a "partial" run whose
// label writes failed is worth a notification even with no change).
func plexSyncFound(run *core.PlexLabelRuleRun) bool {
	if run == nil {
		return false
	}
	if len(run.Errors) > 0 || (run.Status != "" && run.Status != "ok") {
		return true
	}
	for _, n := range run.Added {
		if n > 0 {
			return true
		}
	}
	for _, n := range run.Removed {
		if n > 0 {
			return true
		}
	}
	return false
}

// missingEpisodesFound decides whether a missing-episodes phase found
// something. Gaps alone count in preview, or when the schedule has no
// tag or search action. When it does, only an action that changed
// something or failed counts. With tagging alone, gaps that never close
// (an episode that will never be released) don't notify every night; a
// search action sends a search on every run, and that counts.
func missingEpisodesFound(gaps int, apply, hasActions, acted bool) bool {
	if apply && hasActions {
		// Includes a run with no gaps left that took the tag off.
		return acted
	}
	return gaps > 0
}

// missingEpisodesField reports gaps plus what the run did about them
// (tag / search lines, passed in by the phase).
func missingEpisodesField(resp *missingEpisodesPreviewResponse, actions []string) agents.PayloadField {
	lines := []string{
		fmt.Sprintf("Series with gaps: %d of %d", resp.SeriesWithGaps, resp.SeriesScanned),
		fmt.Sprintf("Missing episodes: %d", resp.TotalMissingEpisodes),
	}
	lines = append(lines, actions...)
	if n := len(resp.Errors); n > 0 {
		lines = append(lines, fmt.Sprintf("Could not read %d series, their tags were left as they are", n))
	}
	return agents.PayloadField{Name: "Missing episodes", Value: truncateField(strings.Join(lines, "\n")), Inline: false}
}

// qbitSeField reports a qBit Season/Episode tagging run.
func qbitSeField(res any) (agents.PayloadField, bool) {
	switch v := res.(type) {
	case qbitSeBacklogApplyResponse:
		value := fmt.Sprintf("Tagged: %d", v.Applied)
		if v.Failed > 0 {
			value += fmt.Sprintf("\nFailed: %d", v.Failed)
		}
		return agents.PayloadField{Name: "qBit Season/Episode tags", Value: value, Inline: false}, v.Applied+v.Failed > 0
	case qbitSeBacklogPreviewResponse:
		value := fmt.Sprintf("To tag: %d\nAlready tagged: %d", v.TotalTaggable, v.TotalAlreadyOK)
		return agents.PayloadField{Name: "qBit Season/Episode tags", Value: value, Inline: false}, v.TotalTaggable > 0
	}
	return agents.PayloadField{}, false
}

// reconcileModeField reports a Stuck downloads run.
func reconcileModeField(summary core.RunSummary) agents.PayloadField {
	resp, _ := summary.Result.(*scanResponse)
	if resp == nil {
		return agents.PayloadField{Name: "Stuck downloads", Value: truncateField(summary.Summary), Inline: false}
	}
	t := resp.Totals
	lines := []string{
		fmt.Sprintf("Superseded: %d", t.ReconcileRedundant),
		fmt.Sprintf("Need attention: %d", t.ReconcileNeedsAttention),
	}
	if resp.Mode == "apply" {
		lines = append(lines, fmt.Sprintf("Moved: %d", t.ReconcileRecategorised))
		if t.ReconcileFailed > 0 {
			lines = append(lines, fmt.Sprintf("Failed: %d", t.ReconcileFailed))
		}
	}
	if t.ReconcileLoops > 0 {
		lines = append(lines, fmt.Sprintf("Looping (grabbed again and again, never imported): %d", t.ReconcileLoops))
	}
	if t.ReconcileWaitingLoops > 0 {
		lines = append(lines, fmt.Sprintf("Waiting, but already in qBittorrent: %d", t.ReconcileWaitingLoops))
	}
	if t.ReconcileBlocklisted > 0 {
		lines = append(lines, fmt.Sprintf("Blocklisted, so they are not grabbed again: %d", t.ReconcileBlocklisted))
	}
	if t.ReconcileBlocklistFailed > 0 {
		lines = append(lines, fmt.Sprintf("Not blocklisted, it failed: %d", t.ReconcileBlocklistFailed))
	}
	if t.ReconcileWaitingRemoved > 0 {
		lines = append(lines, fmt.Sprintf("Parked releases removed: %d", t.ReconcileWaitingRemoved))
	} else if t.ReconcileWaitingOverdue > 0 && !reconcileWaitingApplied(resp) {
		lines = append(lines, fmt.Sprintf("Parked releases overdue: %d", t.ReconcileWaitingOverdue))
	}
	if t.ReconcileWaitingFailed > 0 {
		lines = append(lines, fmt.Sprintf("Parked releases not removed: %d", t.ReconcileWaitingFailed))
	}
	if resp.ReconcileWaitingNote != "" {
		lines = append(lines, resp.ReconcileWaitingNote)
	}
	return agents.PayloadField{Name: "Stuck downloads", Value: truncateField(strings.Join(lines, "\n")), Inline: false}
}

func reconcileFound(resp *scanResponse) bool {
	if resp == nil {
		return false
	}
	t := resp.Totals
	return t.ReconcileRedundant+t.ReconcileNeedsAttention+t.ReconcileRecategorised+t.ReconcileFailed+
		t.ReconcileWaitingOverdue+t.ReconcileWaitingLoops > 0 || resp.ReconcileWaitingNote != ""
}

// reconcileWaitingApplied reports whether the run removed (or tried to
// remove) the overdue parked releases, as opposed to only listing them.
func reconcileWaitingApplied(resp *scanResponse) bool {
	return resp.ReconcileParkedRemoval == "apply"
}

// combinedFoundNothing reports whether a successful combined run had no
// phase that found anything.
func combinedFoundNothing(summary core.RunSummary) bool {
	cr, ok := summary.Result.(combinedScheduleResult)
	if !ok {
		// No phase produced a result at all.
		return summary.Result == nil
	}
	for _, o := range cr.outcomes {
		if o.found {
			return false
		}
	}
	return true
}

// combinedFields lists the fields of the phases that found something,
// in run order. all includes the phases that found nothing.
func combinedFields(cr combinedScheduleResult, all bool) []agents.PayloadField {
	var out []agents.PayloadField
	for _, o := range cr.outcomes {
		if o.found || all {
			out = append(out, o.fields...)
		}
	}
	return out
}
