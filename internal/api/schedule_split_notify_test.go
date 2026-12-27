package api

import (
	"errors"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/core"
)

func discoverTagRun(t *testing.T) chainRun {
	t.Helper()
	var sc chainScenario
	for _, c := range chainScenarios() {
		if c.Name == "r1/discover+tag/preview" {
			sc = c
		}
	}
	if sc.Name == "" {
		t.Fatal("scenario r1/discover+tag/preview not found")
	}
	sc.Modes = []core.JobMode{core.JobModeDiscover, core.JobModeRecover, core.JobModeTag, core.JobModeAudioTags}
	run := runChainJob(t, sc)
	if run.err != nil {
		t.Fatalf("run failed: %v", run.err)
	}
	return run
}

func payloadTitles(ps []core.NotificationPayload) []string {
	var out []string
	for _, p := range ps {
		out = append(out, p.Title)
	}
	return out
}

// A real combined run: one message per step that found something, in run
// order, each titled with its step, the run time only on the last one.
func TestSplitNotify_OneMessagePerStep(t *testing.T) {
	run := discoverTagRun(t)
	run.job.Name = "nightly"
	ps := allSchedulePayloads(run.inst, run.job, run.sum, nil, 0, core.NotificationSeverityInfo)
	want := []string{"Resolvarr: nightly · Discover new release groups", "Resolvarr: nightly · Tag quality releases"}
	if got := payloadTitles(ps); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("titles = %v, want %v", got, want)
	}
	if got := fieldNames(ps[0].Fields); strings.Join(got, "|") != "Discover" {
		t.Errorf("first message fields = %v", got)
	}
	if got := fieldNames(ps[1].Fields); strings.Join(got, "|") != "Primary (Radarr)|Runtime" {
		t.Errorf("last message fields = %v", got)
	}
	if !strings.Contains(ps[0].Detail, "Discovered") {
		t.Errorf("discover message should carry the discover list, got %q", ps[0].Detail)
	}
	if strings.Contains(ps[1].Detail, "Discovered") {
		t.Errorf("tag message must not carry the discover list, got %q", ps[1].Detail)
	}
	for _, p := range ps {
		if p.Message == "" {
			t.Errorf("%q has no plain-text message", p.Title)
		}
	}
}

// A muted step sends nothing; the others still do, and the run time moves
// to the last message that is sent.
func TestSplitNotify_MutedStep(t *testing.T) {
	run := discoverTagRun(t)
	run.job.Options.NotifyMutedSteps = []string{string(core.JobModeTag)}
	ps := allSchedulePayloads(run.inst, run.job, run.sum, nil, 0, core.NotificationSeverityInfo)
	if len(ps) != 1 || !strings.HasSuffix(ps[0].Title, "· Discover new release groups") {
		t.Fatalf("titles = %v", payloadTitles(ps))
	}
	if got := fieldNames(ps[0].Fields); strings.Join(got, "|") != "Discover|Runtime" {
		t.Errorf("fields = %v", got)
	}

	run.job.Options.NotifyMutedSteps = []string{string(core.JobModeTag), string(core.JobModeDiscover)}
	if ps := allSchedulePayloads(run.inst, run.job, run.sum, nil, 0, core.NotificationSeverityInfo); len(ps) != 0 {
		t.Fatalf("all steps muted should send nothing, got %v", payloadTitles(ps))
	}
}

// A failed run always sends its one error message, muted steps or not.
func TestSplitNotify_ErrorIgnoresMute(t *testing.T) {
	run := discoverTagRun(t)
	run.job.Options.NotifyMutedSteps = []string{string(core.JobModeTag), string(core.JobModeDiscover)}
	ps := allSchedulePayloads(run.inst, run.job, run.sum, errors.New("boom"), 0, core.NotificationSeverityCritical)
	if len(ps) != 1 || fieldValue(ps[0].Fields, "Error") != "boom" {
		t.Fatalf("got %+v", ps)
	}
}

// A rule with one step keeps its single message, and can be muted.
func TestSplitNotify_SingleStepRule(t *testing.T) {
	inst := &core.Instance{ID: "r", Name: "Radarr", Type: "radarr"}
	job := core.ScheduledJob{Name: "dv", Mode: core.JobModeDvDetail}
	sum := core.RunSummary{Result: newDvDetailResponse()}
	ps := allSchedulePayloads(inst, job, sum, nil, 0, core.NotificationSeverityInfo)
	if len(ps) != 1 || ps[0].Title != "Resolvarr: dv" || !strings.Contains(ps[0].Detail, "DV detail added") {
		t.Fatalf("got %+v", ps)
	}
	job.Options.NotifyMutedSteps = []string{string(core.JobModeDvDetail)}
	if ps := allSchedulePayloads(inst, job, sum, nil, 0, core.NotificationSeverityInfo); len(ps) != 0 {
		t.Fatalf("muted single step should send nothing, got %v", payloadTitles(ps))
	}
}

// The second instance's auto-tag step gets its own title and its own list.
func TestSplitNotify_SecondInstanceStep(t *testing.T) {
	inst := &core.Instance{ID: "r", Name: "Radarr", Type: "radarr"}
	sec := &core.Instance{ID: "r2", Name: "Radarr 4K", Type: "radarr"}
	prim := &scanResponse{Applied: &scanApplied{ItemsAdded: 1}}
	prim.Totals.AutoTagRollups = []scanAutoTagRollup{{Bucket: "hdr", Tag: "dv", Action: "add", Count: 1}}
	second := &scanResponse{Applied: &scanApplied{ItemsAdded: 1}}
	second.Totals.AutoTagRollups = []scanAutoTagRollup{{Bucket: "hdr", Tag: "hdr10", Action: "add", Count: 2}}

	st := &chainState{inst: inst}
	st.phase = core.JobModeVideoTags
	st.result.VideoTags = prim
	st.note(true, autoTagsModeFields(inst, core.RunSummary{Result: prim}, "Video tags")...)
	st.result.VideoTagsSecondary = second
	st.noteSecondary(sec, true, autoTagsModeFields(sec, core.RunSummary{Result: second}, "Video tags")...)

	job := core.ScheduledJob{Name: "n", Mode: core.JobModeCombined}
	ps := allSchedulePayloads(inst, job, core.RunSummary{Result: st.result}, nil, 0, core.NotificationSeverityInfo)
	want := []string{"Resolvarr: n · Tag video", "Resolvarr: n · Tag video on Radarr 4K"}
	if got := payloadTitles(ps); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("titles = %v, want %v", got, want)
	}
	if !strings.Contains(ps[0].Detail, "dv ") || strings.Contains(ps[0].Detail, "hdr10") {
		t.Errorf("primary list = %q", ps[0].Detail)
	}
	if !strings.Contains(ps[1].Detail, "hdr10") {
		t.Errorf("second instance list = %q", ps[1].Detail)
	}
}

func TestStepMuted(t *testing.T) {
	o := core.JobOptions{NotifyMutedSteps: []string{"videotags"}}
	if !o.StepMuted(core.JobModeVideoTags) || o.StepMuted(core.JobModeDvDetail) {
		t.Fatal("StepMuted wrong")
	}
}

// The run summary: one more message, last, with every step's totals,
// muted steps included, and the run time.
func TestSplitNotify_RunSummary(t *testing.T) {
	run := discoverTagRun(t)
	run.job.Name = "nightly"
	run.job.Options.NotifyRunSummary = true
	ps := allSchedulePayloads(run.inst, run.job, run.sum, nil, 0, core.NotificationSeverityInfo)
	want := []string{"Resolvarr: nightly · Discover new release groups", "Resolvarr: nightly · Tag quality releases", "Resolvarr: nightly · Summary"}
	if got := payloadTitles(ps); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("titles = %v, want %v", got, want)
	}
	if got := fieldNames(ps[2].Fields); strings.Join(got, "|") != "Discover|Primary (Radarr)|Runtime" {
		t.Errorf("summary fields = %v", got)
	}
	if got := fieldNames(ps[1].Fields); strings.Join(got, "|") != "Primary (Radarr)" {
		t.Errorf("step message should lose the run time to the summary, fields = %v", got)
	}

	// Summary only: every step muted.
	run.job.Options.NotifyMutedSteps = []string{string(core.JobModeDiscover), string(core.JobModeTag)}
	ps = allSchedulePayloads(run.inst, run.job, run.sum, nil, 0, core.NotificationSeverityInfo)
	if len(ps) != 1 || ps[0].Title != "Resolvarr: nightly · Summary" {
		t.Fatalf("titles = %v", payloadTitles(ps))
	}
	if got := fieldNames(ps[0].Fields); strings.Join(got, "|") != "Discover|Primary (Radarr)|Runtime" {
		t.Errorf("summary-only fields = %v", got)
	}
	if ps[0].Detail != "" {
		t.Errorf("summary has no lists without group counts, got %q", ps[0].Detail)
	}
}

// allSchedulePayloads is what an agent that sends every action gets.
func allSchedulePayloads(inst *core.Instance, job core.ScheduledJob, sum core.RunSummary, runErr error, d time.Duration, sev core.NotificationSeverity) []core.NotificationPayload {
	return buildSchedulePayloads(inst, job, sum, runErr, d, sev).forAgent(core.NotificationAgent{})
}
