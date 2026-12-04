package api

import (
	"strings"
	"testing"

	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
)

func fieldNames(fields []agents.PayloadField) []string {
	var out []string
	for _, f := range fields {
		out = append(out, f.Name)
	}
	return out
}

func fieldValue(fields []agents.PayloadField, name string) string {
	for _, f := range fields {
		if f.Name == name {
			return f.Value
		}
	}
	return ""
}

// End to end through a real combined run: only the phases that found
// something get a block, in run order, followed by Runtime.
func TestCombinedNotify_OnlyPhasesThatFoundSomething(t *testing.T) {
	lib := chainScenarios() // reuse the Discover library scenario
	var sc chainScenario
	for _, c := range lib {
		if c.Name == "r1/discover+tag/preview" {
			sc = c
		}
	}
	if sc.Name == "" {
		t.Fatal("scenario r1/discover+tag/preview not found")
	}
	// Add phases that will find nothing in this library.
	sc.Modes = []core.JobMode{core.JobModeDiscover, core.JobModeRecover, core.JobModeTag, core.JobModeAudioTags}
	run := runChainJob(t, sc)
	if run.err != nil {
		t.Fatalf("run failed: %v", run.err)
	}
	if scheduleRunFoundNothing(run.job.Mode, run.sum) {
		t.Fatal("a run that discovered a group and would tag 3 items was treated as found-nothing")
	}
	got := fieldNames(buildScheduleFields(run.inst, run.job, run.sum, nil, 0))
	want := []string{"Discover", "Primary (Radarr)", "Runtime"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("fields = %v, want %v", got, want)
	}
}

// A combined run where no phase found anything sends no notification.
func TestCombinedNotify_NothingFoundIsSilent(t *testing.T) {
	sc := chainScenario{Name: "quiet", Inst: "s1", Mode: core.JobModeCombined, Run: "apply",
		Modes: []core.JobMode{core.JobModeRecover, core.JobModeTag, core.JobModeAudioTags, core.JobModeVideoTags,
			core.JobModeMissingEpisodes, core.JobModeTbaRefresh, core.JobModeQbitSeTag, core.JobModePlexSync}}
	for _, c := range chainScenarios() {
		if c.Name == "s1/combined/all/apply" {
			sc.Edit = c.Edit
		}
	}
	run := runChainJob(t, sc)
	if run.err != nil {
		t.Fatalf("run failed: %v", run.err)
	}
	cr, ok := run.sum.Result.(combinedScheduleResult)
	if !ok {
		t.Fatalf("result is %T", run.sum.Result)
	}
	// Every phase ran and recorded an outcome; none found anything.
	if len(cr.outcomes) != 8 {
		t.Fatalf("outcomes = %d, want 8 (one per phase)", len(cr.outcomes))
	}
	if !scheduleRunFoundNothing(run.job.Mode, run.sum) {
		t.Fatalf("empty library run should be silent; fields would be %v",
			fieldNames(buildScheduleFields(run.inst, run.job, run.sum, nil, 0)))
	}
}

// A failed combined run always notifies, with the error, whatever the
// phases before it found.
func TestCombinedNotify_ErrorAlwaysNotifies(t *testing.T) {
	var sc chainScenario
	for _, c := range chainScenarios() {
		if c.Name == "s1/combined/all/tag-fails/apply" {
			sc = c
		}
	}
	run := runChainJob(t, sc)
	if run.err == nil {
		t.Fatal("expected the tag phase to fail")
	}
	fields := buildScheduleFields(run.inst, run.job, run.sum, run.err, 0)
	if got := fieldNames(fields); strings.Join(got, "|") != "Error|Runtime" {
		t.Fatalf("fields = %v", got)
	}
}

// The phases that used to have no block at all now report.
func TestCombinedNotify_NewPhaseBlocks(t *testing.T) {
	inst := &core.Instance{ID: "s1", Name: "Sonarr", Type: "sonarr"}
	sec := &core.Instance{ID: "s2", Name: "Sonarr 4K", Type: "sonarr"}
	st := &chainState{inst: inst}
	st.note(true, missingEpisodesField(&missingEpisodesPreviewResponse{SeriesScanned: 10, SeriesWithGaps: 2, TotalMissingEpisodes: 5}, []string{"Searched: 5 episodes"}))
	st.note(false, missingEpisodesField(&missingEpisodesPreviewResponse{SeriesScanned: 10}, nil))
	st.note(true, tbaRefreshModeField(core.RunSummary{Result: tbaRefreshScheduleResult{Found: 3, Series: 1, Applied: true, Queued: 3}}))
	f, found := qbitSeField(qbitSeBacklogApplyResponse{Applied: 4})
	st.note(found, f)
	resp2 := &scanResponse{Totals: scanTotals{ToAdd: 2}}
	st.note(scanChanged(resp2), autoTagsModeFields(sec, core.RunSummary{Result: resp2}, "Audio tags")...)

	job := core.ScheduledJob{Name: "nightly", Mode: core.JobModeCombined}
	fields := buildScheduleFields(inst, job, core.RunSummary{Result: st.result}, nil, 0)
	want := []string{"Missing episodes", "TBA refresh", "qBit Season/Episode tags", "Audio tags (Sonarr 4K)", "Runtime"}
	if got := fieldNames(fields); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("fields = %v, want %v", got, want)
	}
	if v := fieldValue(fields, "Missing episodes"); !strings.Contains(v, "Series with gaps: 2 of 10") || !strings.Contains(v, "Searched: 5 episodes") {
		t.Errorf("missing episodes block = %q", v)
	}
	if v := fieldValue(fields, "TBA refresh"); !strings.Contains(v, "Renamed: 3") {
		t.Errorf("TBA block = %q", v)
	}
	if v := fieldValue(fields, "qBit Season/Episode tags"); v != "Tagged: 4" {
		t.Errorf("qBit block = %q", v)
	}
}

func TestFoundRules(t *testing.T) {
	cases := []struct {
		name string
		got  bool
		want bool
	}{
		{"scan nil", scanChanged(nil), false},
		{"scan preview nothing", scanChanged(&scanResponse{Totals: scanTotals{ToKeep: 50}}), false},
		{"scan preview add", scanChanged(&scanResponse{Totals: scanTotals{ToAdd: 1}}), true},
		{"scan preview secondary remove", scanChanged(&scanResponse{Totals: scanTotals{SecondaryToRemove: 1}}), true},
		{"scan apply nothing (preview counts ignored)", scanChanged(&scanResponse{Totals: scanTotals{ToAdd: 3}, Applied: &scanApplied{}}), false},
		{"scan apply removed", scanChanged(&scanResponse{Applied: &scanApplied{ItemsRemoved: 1}}), true},
		{"scan apply tag cleaned up", scanChanged(&scanResponse{Applied: &scanApplied{TagsDeleted: []string{"x"}}}), true},
		{"scan apply secondary added", scanChanged(&scanResponse{Applied: &scanApplied{Secondary: &scanSecondaryApplied{ItemsAdded: 1}}}), true},
		{"dv extraction failed", dvFound(&scanResponse{Totals: scanTotals{DvExtractFailed: 1}}), true},
		{"dv clean", dvFound(&scanResponse{Totals: scanTotals{DvCandidates: 9, DvCacheHits: 9}}), false},
		{"recover flagged only", recoverFound(&scanResponse{Totals: scanTotals{RecoverFlagged: 4}}), false},
		{"recover would-fix", recoverFound(&scanResponse{Totals: scanTotals{RecoverWouldFix: 1}}), true},
		{"plex in sync", plexSyncFound(&core.PlexLabelRuleRun{InSync: map[string]int{"4k": 9}}), false},
		{"plex added", plexSyncFound(&core.PlexLabelRuleRun{Added: map[string]int{"4k": 1}}), true},
		{"plex partial with errors", plexSyncFound(&core.PlexLabelRuleRun{Status: "partial", Errors: []string{"add label: 401"}}), true},
		{"plex ok in sync", plexSyncFound(&core.PlexLabelRuleRun{Status: "ok", InSync: map[string]int{"4k": 2}}), false},
		{"scan preview cleanup only", scanChanged(&scanResponse{Totals: scanTotals{TagsToDelete: []scanCleanupCandidate{{}}}}), true},
		{"missing: no gaps", missingEpisodesFound(0, false, false, false), false},
		{"missing: preview gaps", missingEpisodesFound(3, false, true, false), true},
		{"missing: apply without actions", missingEpisodesFound(3, true, false, false), true},
		{"missing: apply, actions did nothing", missingEpisodesFound(3, true, true, false), false},
		{"missing: apply, actions acted", missingEpisodesFound(3, true, true, true), true},
		{"missing: apply, last gap closed, tag removed", missingEpisodesFound(0, true, true, true), true},
		{"missing: apply, no gaps, nothing to remove", missingEpisodesFound(0, true, true, false), false},
		{"reconcile none", reconcileFound(&scanResponse{}), false},
		{"reconcile needs attention", reconcileFound(&scanResponse{Totals: scanTotals{ReconcileNeedsAttention: 1}}), true},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	if _, found := qbitSeField(qbitSeBacklogPreviewResponse{TotalAlreadyOK: 7}); found {
		t.Error("qBit preview with nothing to tag counted as found")
	}
	if _, found := qbitSeField(qbitSeBacklogApplyResponse{Failed: 1}); !found {
		t.Error("qBit apply with a failure not counted as found")
	}
}

func TestScheduleRunFoundNothing_ReconcileAndCombined(t *testing.T) {
	if !scheduleRunFoundNothing(core.JobModeReconcile, core.RunSummary{Result: &scanResponse{}}) {
		t.Error("reconcile with no stuck downloads should be silent")
	}
	if scheduleRunFoundNothing(core.JobModeReconcile, core.RunSummary{Result: &scanResponse{Totals: scanTotals{ReconcileRedundant: 2}}}) {
		t.Error("reconcile with stuck downloads should notify")
	}
	if !scheduleRunFoundNothing(core.JobModeCombined, core.RunSummary{}) {
		t.Error("combined with no phase result should be silent")
	}
	cr := combinedScheduleResult{outcomes: []chainOutcome{{found: false}, {found: true}}}
	if scheduleRunFoundNothing(core.JobModeCombined, core.RunSummary{Result: cr}) {
		t.Error("combined with one phase that found something should notify")
	}
	// Standalone modes other than tba / reconcile keep notifying.
	if scheduleRunFoundNothing(core.JobModeAudioTags, core.RunSummary{Result: &scanResponse{}}) {
		t.Error("standalone audiotags should keep notifying")
	}
}

func TestReconcileModeField(t *testing.T) {
	f := reconcileModeField(core.RunSummary{Result: &scanResponse{Mode: "apply", Totals: scanTotals{ReconcileRedundant: 2, ReconcileNeedsAttention: 1, ReconcileRecategorised: 2}}})
	if f.Value != "Superseded: 2\nNeed attention: 1\nMoved: 2" {
		t.Errorf("apply value = %q", f.Value)
	}
	f = reconcileModeField(core.RunSummary{Result: &scanResponse{Mode: "preview", Totals: scanTotals{ReconcileRedundant: 2}}})
	if f.Value != "Superseded: 2\nNeed attention: 0" {
		t.Errorf("preview value = %q", f.Value)
	}
}

// When the last gap closes, an apply run with the tag action takes the
// tag off the series that still carries it, and notifies about it.
// Before, the tag step only ran with gaps, so the tag stayed forever.
func TestMissingEpisodes_LastGapClosedRemovesTag(t *testing.T) {
	edit := func(j *core.ScheduledJob) {
		j.MissingEpisodes = &core.MissingEpisodesConfig{ThresholdPercent: 50, BufferHours: 1,
			IncludeContinuing: true, IncludeEnded: true, ActionTag: true, TagName: "gap", ActionSearch: true}
	}
	get := map[string]string{"/api/v3/tag/detail": `[{"id":9,"label":"gap","seriesIds":[7]}]`}
	for _, sc := range []chainScenario{
		{Name: "standalone", Inst: "s1", Mode: core.JobModeMissingEpisodes, Run: "apply", Edit: edit, Get: get},
		{Name: "combined", Inst: "s1", Mode: core.JobModeCombined, Run: "apply", Edit: edit, Get: get,
			Modes: []core.JobMode{core.JobModeMissingEpisodes}},
	} {
		t.Run(sc.Name, func(t *testing.T) {
			run := runChainJob(t, sc)
			if run.err != nil {
				t.Fatalf("run failed: %v", run.err)
			}
			bodies := run.fake.bodies["PUT /api/v3/series/editor"]
			if len(bodies) != 1 || !strings.Contains(bodies[0], `"applyTags":"remove"`) || !strings.Contains(bodies[0], `[7]`) {
				t.Fatalf("expected one editor remove for series 7, got %v", bodies)
			}
			if !strings.Contains(run.sum.Summary, "removed 1") {
				t.Errorf("summary = %q", run.sum.Summary)
			}
			// No gaps, so no search.
			for k := range run.fake.reqs {
				if strings.Contains(k, "/command") {
					t.Errorf("unexpected search request %s", k)
				}
			}
			if sc.Mode == core.JobModeCombined {
				if scheduleRunFoundNothing(run.job.Mode, run.sum) {
					t.Error("removing the tag should notify")
				}
				if v := fieldValue(buildScheduleFields(run.inst, run.job, run.sum, nil, 0), "Missing episodes"); !strings.Contains(v, "untagged: 1") {
					t.Errorf("block = %q", v)
				}
			}
		})
	}
}

// A series whose episodes fail to load is left out of the scan result.
// It must keep its tag: no removal happens on a run with read errors.
func TestMissingEpisodes_ReadErrorsKeepTags(t *testing.T) {
	edit := func(j *core.ScheduledJob) {
		j.MissingEpisodes = &core.MissingEpisodesConfig{ThresholdPercent: 50, BufferHours: 1,
			IncludeContinuing: true, IncludeEnded: true, ActionTag: true, TagName: "gap"}
	}
	get := map[string]string{
		"/api/v3/tag/detail": `[{"id":9,"label":"gap","seriesIds":[7]}]`,
		"/api/v3/series":     `[{"id":7,"title":"Some Show","status":"continuing","monitored":true}]`,
	}
	for _, sc := range []chainScenario{
		{Name: "standalone", Inst: "s1", Mode: core.JobModeMissingEpisodes, Run: "apply", Edit: edit, Get: get, Fail: []string{"/api/v3/episode"}},
		{Name: "combined", Inst: "s1", Mode: core.JobModeCombined, Run: "apply", Edit: edit, Get: get, Fail: []string{"/api/v3/episode"},
			Modes: []core.JobMode{core.JobModeMissingEpisodes}},
	} {
		t.Run(sc.Name, func(t *testing.T) {
			run := runChainJob(t, sc)
			if run.err != nil {
				t.Fatalf("run failed: %v", run.err)
			}
			if n := run.fake.reqs["GET /api/v3/tag/detail"]; n == 0 {
				t.Fatal("tag step did not run")
			}
			if b := run.fake.bodies["PUT /api/v3/series/editor"]; len(b) != 0 {
				t.Fatalf("tag removed despite read errors: %v", b)
			}
			if sc.Mode == core.JobModeCombined {
				v := fieldValue(buildScheduleFields(run.inst, run.job, run.sum, nil, 0), "Missing episodes")
				if !strings.Contains(v, "Could not read 1 series") {
					t.Errorf("block = %q", v)
				}
			}
		})
	}
}
