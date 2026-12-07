package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// A rule that adds new groups switched on also ticks them in its own
// list of groups, so the next run keeps tagging them. Groups added
// switched off, and rules with no list of their own, are left alone.
func TestDiscoverAddSwitchedOn_TicksGroupInRule(t *testing.T) {
	lib := []arr.Item{
		{ID: 1, Title: "Known", TmdbID: 101, MovieFile: &arr.MovieFile{ID: 11, RelativePath: "known.2020.1080p.bluray.x264-flux.mkv", SceneName: "known.2020.1080p.bluray.x264-flux", ReleaseGroup: "FLUX"}},
		{ID: 2, Title: "Fresh", TmdbID: 102, MovieFile: &arr.MovieFile{ID: 12, RelativePath: "fresh.2021.1080p.webdl.h264-NEWGRP.mkv", SceneName: "fresh.2021.1080p.webdl.h264-NEWGRP", ReleaseGroup: "NEWGRP"}},
	}
	cases := []struct {
		name      string
		mode      core.JobMode
		modes     []core.JobMode
		activate  bool
		ruleIDs   []string
		wantTicks int
	}{
		{"chain, switched on, rule has list", core.JobModeCombined, []core.JobMode{core.JobModeDiscover, core.JobModeTag}, true, []string{"g1"}, 1},
		{"standalone, switched on, rule has list", core.JobModeDiscover, nil, true, []string{"g1"}, 1},
		{"chain, switched off", core.JobModeCombined, []core.JobMode{core.JobModeDiscover, core.JobModeTag}, false, []string{"g1"}, 0},
		{"chain, rule covers every group", core.JobModeCombined, []core.JobMode{core.JobModeDiscover, core.JobModeTag}, true, nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cr := newChainServer(t, chainScenario{Inst: "r1", Mode: tc.mode, Modes: tc.modes, Run: "apply", Movies: lib})
			cr.job.Options.DiscoverWriteBack = true
			cr.job.Options.AutoActivateDiscovered = tc.activate
			cr.job.ReleaseGroupIDs = append([]string(nil), tc.ruleIDs...)
			if err := cr.store.Update(func(c *core.Config) { c.Schedules = append(c.Schedules, cr.job) }); err != nil {
				t.Fatal(err)
			}
			if _, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.job); err != nil {
				t.Fatal(err)
			}
			cfg := cr.store.Get()
			var newID string
			for _, g := range cfg.ReleaseGroups {
				if g.Tag == "newgrp" {
					newID = g.ID
				}
			}
			if newID == "" {
				t.Fatal("NEWGRP was not added")
			}
			got := cfg.Schedules[0].ReleaseGroupIDs
			if len(got) != len(tc.ruleIDs)+tc.wantTicks {
				t.Fatalf("rule groups = %v, want %d new on top of %v", got, tc.wantTicks, tc.ruleIDs)
			}
			if tc.wantTicks == 1 && got[len(got)-1] != newID {
				t.Fatalf("rule groups = %v, want %s ticked", got, newID)
			}
			// A second run must not tick it twice.
			if _, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.store.Get().Schedules[0]); err != nil {
				t.Fatal(err)
			}
			if again := cr.store.Get().Schedules[0].ReleaseGroupIDs; len(again) != len(got) {
				t.Fatalf("second run changed rule groups: %v -> %v", got, again)
			}
		})
	}
}

// A webhook rule that adds a group switched on ticks it in its own
// list; one switched off, or a rule with no list, is left alone.
func TestWebhookDiscoverAddSwitchedOn_TicksGroupInRule(t *testing.T) {
	cases := []struct {
		name     string
		activate bool
		ruleIDs  []string
		want     int
	}{
		{"switched on, rule has list", true, []string{"g0"}, 2},
		{"switched off", false, []string{"g0"}, 1},
		{"rule covers every group", true, nil, 0},
		{"rule list at the limit", true, fullList(webhookRuleTokenListMaxLen), webhookRuleTokenListMaxLen},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := core.NewConfigStore(t.TempDir())
			if err := store.Load(); err != nil {
				t.Fatal(err)
			}
			rule := core.WebhookRule{ID: "w1", AppType: "radarr", DiscoverAutoEnable: tc.activate,
				Filters: &engine.FilterConfig{}, ReleaseGroupIDs: append([]string(nil), tc.ruleIDs...)}
			if err := store.Update(func(c *core.Config) { c.WebhookRules = append(c.WebhookRules, rule) }); err != nil {
				t.Fatal(err)
			}
			s := &Server{App: &core.App{Config: store}}
			body := []byte(`{"movie": {"id": 42}, "movieFile": {"id": 100, "releaseGroup": "AUTOGROUP"}}`)
			env := &connectEventEnvelope{EventType: string(core.WebhookEventDownload)}
			if res := s.dispatchDiscover(context.Background(), &rule, store.Get(), env, body); !res.OK {
				t.Fatalf("dispatch: %+v", res)
			}
			cfg := store.Get()
			got := cfg.WebhookRules[0].ReleaseGroupIDs
			if len(got) != tc.want {
				t.Fatalf("rule groups = %v, want %d", got, tc.want)
			}
			if tc.want == 2 && got[1] != cfg.ReleaseGroups[0].ID {
				t.Fatalf("rule groups = %v, want new group %s ticked", got, cfg.ReleaseGroups[0].ID)
			}
		})
	}
}

// Ticking the same group twice leaves one entry.
func TestTickAddedGroupsInRule_NoDuplicates(t *testing.T) {
	cr := newChainServer(t, chainScenario{Inst: "r1", Mode: core.JobModeTag, Run: "apply"})
	cr.job.ReleaseGroupIDs = []string{"g1"}
	if err := cr.store.Update(func(c *core.Config) { c.Schedules = append(c.Schedules, cr.job) }); err != nil {
		t.Fatal(err)
	}
	added := []core.ReleaseGroup{{ID: "gN", Enabled: true}, {ID: "gOff", Enabled: false}}
	r := newSchedulerRunner(cr.s)
	for i, want := range []int{1, 0} {
		n, err := r.tickAddedGroupsInRule("job", added)
		if err != nil || n != want {
			t.Fatalf("run %d: ticked %d (err %v), want %d", i, n, err, want)
		}
	}
	if got := cr.store.Get().Schedules[0].ReleaseGroupIDs; len(got) != 2 || got[1] != "gN" {
		t.Fatalf("rule groups = %v, want [g1 gN]", got)
	}
}

// Saving a rule keeps groups ticked on the server after the editor
// loaded it, and still drops the ones the user unticked.
func TestMergeRuleGroupIDs(t *testing.T) {
	eq := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	cases := []struct {
		name                     string
		current, requested, base []string
		want                     []string
	}{
		{"no base saves as sent", []string{"a", "b", "new"}, []string{"a"}, nil, []string{"a"}},
		{"keeps a group ticked since", []string{"a", "b", "new"}, []string{"a", "b"}, []string{"a", "b"}, []string{"a", "b", "new"}},
		{"user untick stays off", []string{"a", "b", "new"}, []string{"a"}, []string{"a", "b"}, []string{"a", "new"}},
		{"user tick kept once", []string{"a", "new"}, []string{"a", "new", "c"}, []string{"a"}, []string{"a", "new", "c"}},
	}
	for _, tc := range cases {
		if got := mergeRuleGroupIDs(tc.current, tc.requested, tc.base); !eq(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func fullList(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("g%d", i)
	}
	return out
}

// A group Discover added switched off, and so not ticked in the rule, is
// known from then on: the next run of the same rule does not report it
// as new again.
func TestDiscoverRule_DoesNotRediscoverAddedGroup(t *testing.T) {
	lib := []arr.Item{
		{ID: 1, Title: "Known", TmdbID: 101, MovieFile: &arr.MovieFile{ID: 11, RelativePath: "known.2020.1080p.bluray.x264-flux.mkv", SceneName: "known.2020.1080p.bluray.x264-flux", ReleaseGroup: "FLUX"}},
		{ID: 2, Title: "Fresh", TmdbID: 102, MovieFile: &arr.MovieFile{ID: 12, RelativePath: "fresh.2021.1080p.webdl.h264-NEWGRP.mkv", SceneName: "fresh.2021.1080p.webdl.h264-NEWGRP", ReleaseGroup: "NEWGRP"}},
	}
	cr := newChainServer(t, chainScenario{Inst: "r1", Mode: core.JobModeCombined, Modes: []core.JobMode{core.JobModeDiscover}, Run: "apply", Movies: lib})
	cr.job.Options.DiscoverWriteBack = true
	cr.job.ReleaseGroupIDs = []string{"g1"}
	if err := cr.store.Update(func(c *core.Config) { c.Schedules = append(c.Schedules, cr.job) }); err != nil {
		t.Fatal(err)
	}
	found := func(run int) int {
		t.Helper()
		sum, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.store.Get().Schedules[0])
		if err != nil {
			t.Fatal(err)
		}
		res, ok := sum.Result.(combinedScheduleResult)
		if !ok || res.Discover == nil {
			t.Fatalf("run %d: no discover result in %T", run, sum.Result)
		}
		return res.Discover.Totals.Discovered
	}
	if n := found(1); n != 1 {
		t.Fatalf("first run discovered %d, want 1", n)
	}
	if n := found(2); n != 0 {
		t.Fatalf("second run discovered %d again, want 0", n)
	}
}

// With "Also list groups you already have", every run lists all groups
// that pass the filters as an overview, marks the new ones, and still
// adds only the new ones, once.
func TestDiscoverRule_IncludeKnownOverview(t *testing.T) {
	lib := []arr.Item{
		{ID: 1, Title: "Known", TmdbID: 101, MovieFile: &arr.MovieFile{ID: 11, RelativePath: "known.2020.1080p.webdl.h264-FLUX.mkv", SceneName: "known.2020.1080p.webdl.h264-FLUX", ReleaseGroup: "FLUX"}},
		{ID: 2, Title: "Fresh", TmdbID: 102, MovieFile: &arr.MovieFile{ID: 12, RelativePath: "fresh.2021.1080p.webdl.h264-NEWGRP.mkv", SceneName: "fresh.2021.1080p.webdl.h264-NEWGRP", ReleaseGroup: "NEWGRP"}},
	}
	cr := newChainServer(t, chainScenario{Inst: "r1", Mode: core.JobModeCombined, Modes: []core.JobMode{core.JobModeDiscover}, Run: "apply", Movies: lib})
	cr.job.Options.DiscoverWriteBack = true
	cr.job.Options.DiscoverIncludeKnown = true
	cr.job.ReleaseGroupIDs = []string{"g1"}
	if err := cr.store.Update(func(c *core.Config) { c.Schedules = append(c.Schedules, cr.job) }); err != nil {
		t.Fatal(err)
	}
	run := func() (core.RunSummary, combinedScheduleResult) {
		t.Helper()
		sum, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.store.Get().Schedules[0])
		if err != nil {
			t.Fatal(err)
		}
		res, _ := sum.Result.(combinedScheduleResult)
		if res.Discover == nil {
			t.Fatal("no discover result")
		}
		return sum, res
	}
	groups := func() int { return len(cr.store.Get().ReleaseGroups) }
	before := groups()

	sum, res := run()
	if n := res.Discover.Totals.Discovered; n != 2 {
		t.Fatalf("first run listed %d, want 2 (FLUX and NEWGRP)", n)
	}
	// The saved result records what the run added: NEWGRP switched off
	// (auto-activate is off), FLUX nothing since it was already there.
	for _, d := range res.Discover.Discovered {
		switch d.Search {
		case "NEWGRP":
			if d.Added != "off" {
				t.Errorf("NEWGRP added = %q, want off", d.Added)
			}
		case "FLUX":
			if d.Added != "" || !d.Known {
				t.Errorf("FLUX added = %q known = %v, want nothing added and known", d.Added, d.Known)
			}
		}
	}
	detail := buildCombinedDiscoverDetail(sum)
	if !strings.Contains(detail, "NEWGRP") || !strings.Contains(detail, "FLUX") {
		t.Fatalf("detail misses a group:\n%s", detail)
	}
	for _, line := range strings.Split(detail, "\n") {
		if strings.HasPrefix(line, "FLUX") && strings.HasSuffix(line, "new") {
			t.Errorf("known FLUX marked new: %q", line)
		}
		if strings.HasPrefix(line, "NEWGRP") && !strings.HasSuffix(line, "new") {
			t.Errorf("NEWGRP not marked new: %q", line)
		}
	}
	if f := discoverModeField(core.RunSummary{Result: res.Discover}); !strings.Contains(f.Value, "1 of them new") {
		t.Errorf("field = %q", f.Value)
	}
	if got := groups(); got != before+1 {
		t.Fatalf("groups %d -> %d, want one added", before, got)
	}

	sum, res = run()
	if n := res.Discover.Totals.Discovered; n != 2 {
		t.Fatalf("second run listed %d, want the same 2", n)
	}
	if d := buildCombinedDiscoverDetail(sum); strings.Contains(d, "new") {
		t.Errorf("second run still marks a group new:\n%s", d)
	}
	if got := groups(); got != before+1 {
		t.Fatalf("second run changed the group count to %d", got)
	}
}

// A preview run with known groups listed does not tag with groups the
// rule would not use in apply: only new groups join the Tag phase.
func TestDiscoverRule_IncludeKnownPreviewInjectsOnlyNew(t *testing.T) {
	lib := []arr.Item{
		{ID: 1, Title: "Off", TmdbID: 101, MovieFile: &arr.MovieFile{ID: 11, RelativePath: "off.2020.1080p.webdl.h264-OFFGRP.mkv", SceneName: "off.2020.1080p.webdl.h264-OFFGRP", ReleaseGroup: "OFFGRP"}},
		{ID: 2, Title: "Fresh", TmdbID: 102, MovieFile: &arr.MovieFile{ID: 12, RelativePath: "fresh.2021.1080p.webdl.h264-NEWGRP.mkv", SceneName: "fresh.2021.1080p.webdl.h264-NEWGRP", ReleaseGroup: "NEWGRP"}},
	}
	cr := newChainServer(t, chainScenario{Inst: "r1", Mode: core.JobModeCombined, Modes: []core.JobMode{core.JobModeDiscover, core.JobModeTag}, Run: "preview", Movies: lib})
	cr.job.Options.DiscoverWriteBack = true
	cr.job.Options.DiscoverIncludeKnown = true
	cr.job.ReleaseGroupIDs = []string{"g1"}
	if err := cr.store.Update(func(c *core.Config) {
		c.ReleaseGroups = append(c.ReleaseGroups, core.ReleaseGroup{ID: "gOff", Search: "OFFGRP", Tag: "offgrp", Display: "OFFGRP", Mode: "simple", Type: "radarr", Enabled: false})
		c.Schedules = append(c.Schedules, cr.job)
	}); err != nil {
		t.Fatal(err)
	}
	sum, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.store.Get().Schedules[0])
	if err != nil {
		t.Fatal(err)
	}
	res, _ := sum.Result.(combinedScheduleResult)
	if res.Discover == nil || res.Discover.Totals.Discovered != 2 {
		t.Fatalf("discover result: %+v", res.Discover)
	}
	if res.Tag == nil {
		t.Fatal("no tag result")
	}
	b, _ := json.Marshal(res.Tag)
	if strings.Contains(string(b), `"groupTag":"offgrp"`) {
		t.Fatalf("preview tag phase used the switched-off known group OFFGRP: %s", b)
	}
	if !strings.Contains(string(b), `"groupTag":"newgrp"`) {
		t.Fatalf("preview tag phase did not use the new group: %s", b)
	}
}
