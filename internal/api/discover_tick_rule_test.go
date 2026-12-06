package api

import (
	"context"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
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
