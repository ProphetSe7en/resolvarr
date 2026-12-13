package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
	"resolvarr/internal/core/engine"
)

func unionTags(sets ...tagSet) tagSet {
	out := tagSet{}
	for _, s := range sets {
		for id, tags := range s {
			for _, tag := range tags {
				out.add(id, tag)
			}
		}
	}
	return out
}

// TestTagParity_Both: release group tags and the one tag for everything
// in the same run give exactly what the two separate runs give, on every
// path that tags.
func TestTagParity_Both(t *testing.T) {
	labels := append(allGroupLabels(), parityFilterOnlyTag)
	for _, pf := range parityFilters {
		fc := pf.Cfg
		decoy := decoyFor(pf.Cfg)
		scan := func(global bool, req scanRunRequest) tagSet {
			f := newParityArr(t, labels, false)
			cfg := fc
			if !global {
				cfg = decoy
				req.OverlayFilters = &fc
			}
			req.InstanceID, req.Action = "radarr-1", "tag"
			if req.Mode == "" {
				req.Mode = "preview"
			}
			return desiredFromScan(t, postScanRun(t, newParityServer(t, f, cfg), req))
		}
		want := unionTags(
			scan(true, scanRunRequest{}),
			scan(true, scanRunRequest{TagSource: "filter-only", FilterOnlyTag: parityFilterOnlyTag}),
		)
		both := scanRunRequest{AlsoFilterTag: true, FilterOnlyTag: parityFilterOnlyTag}
		assertSame(t, "Library scan (both)", pf.Name, scan(true, both), want)
		assertSame(t, "Quick fix-all overlay (both)", pf.Name, scan(false, both), want)
		apply := both
		apply.Mode = "apply"
		assertSame(t, "Library scan apply (both)", pf.Name, scan(true, apply), want)

		f := newParityArr(t, labels, false)
		got := desiredFromScan(t, runParitySchedule(t, newParityServer(t, f, decoy), core.ScheduledJob{
			ID: "job-both", Mode: core.JobModeTag, InstanceID: "radarr-1", Filters: &fc,
			Options: core.JobOptions{RunMode: "preview", AlsoFilterTag: true, FilterOnlyTag: parityFilterOnlyTag},
		}))
		assertSame(t, "Scheduled Tag (both)", pf.Name, got, want)

		// Webhook: from untagged it adds exactly the wanted tags; from
		// fully tagged it takes off exactly the managed ones not wanted.
		rule := &core.WebhookRule{
			ID: "rule-both", InstanceID: "radarr-1", AppType: "radarr",
			Functions: []core.WebhookFunction{core.WebhookFnTagReleaseGroups},
			Filters:   &fc, ReleaseGroupIDs: allGroupIDs(), AlsoFilterTag: true, FilterOnlyTag: parityFilterOnlyTag,
		}
		clean := newParityArr(t, labels, false)
		tagged := newParityArr(t, labels, true)
		sClean, sTagged := newParityServer(t, clean, decoy), newParityServer(t, tagged, decoy)
		got = tagSet{}
		managed := []string{"flux", "ntb", "hone", parityFilterOnlyTag}
		for _, m := range parityLibrary {
			if m.NoFile {
				continue
			}
			for _, tag := range tagDetailOf(fireTagWebhook(t, sClean, clean, rule, m)).Added {
				got.add(m.ID, tag)
			}
			removed := tagDetailOf(fireTagWebhook(t, sTagged, tagged, rule, m)).Removed
			for _, tag := range managed {
				if wanted := contains(want[m.ID], tag); contains(removed, tag) == wanted {
					t.Errorf("%s movie %d: %q wanted=%v but removed=%v", pf.Name, m.ID, tag, wanted, removed)
				}
			}
		}
		assertSame(t, "Webhook (both)", pf.Name, got, want)
	}
}

// A rule saved before this choice existed can carry a tag name from an
// earlier "Filters only" setting. Only the explicit choice turns it on.
func TestTagRun_StaleFilterTagIsIgnored(t *testing.T) {
	labels := append(allGroupLabels(), parityFilterOnlyTag)
	f := newParityArr(t, labels, true)
	resp := postScanRun(t, newParityServer(t, f, parityFilters[0].Cfg), scanRunRequest{
		InstanceID: "radarr-1", Mode: "preview", Action: "tag", TagSource: "active", FilterOnlyTag: parityFilterOnlyTag,
	})
	for _, it := range resp.Items {
		for _, d := range it.Decisions {
			if d.GroupTag == parityFilterOnlyTag {
				t.Fatalf("movie %d got a decision for the stale tag", it.ID)
			}
		}
	}
}

// With no group switched on, the one tag for everything still runs.
func TestTagRun_BothWithoutGroups(t *testing.T) {
	f := newParityArr(t, []string{parityFilterOnlyTag}, false)
	s := newParityServer(t, f, parityFilters[0].Cfg)
	if err := s.App.Config.Update(func(c *core.Config) { c.ReleaseGroups = nil }); err != nil {
		t.Fatal(err)
	}
	resp := postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "preview", Action: "tag", AlsoFilterTag: true, FilterOnlyTag: parityFilterOnlyTag})
	if resp.Totals.ToAdd == 0 || resp.Totals.Groups != 0 {
		t.Fatalf("totals = %+v", resp.Totals)
	}
}

// groupsRunLibrary: a known group, a new group with two movies, and a
// movie without a file. The files pass the audio filter.
var groupsRunLibrary = []arr.Item{
	{ID: 1, Title: "Known", TmdbID: 101, MovieFile: &arr.MovieFile{ID: 11, RelativePath: "known.2020.1080p.bluray.TrueHD.Atmos.x264-FLUX.mkv", ReleaseGroup: "FLUX"}},
	{ID: 2, Title: "Fresh", TmdbID: 102, MovieFile: &arr.MovieFile{ID: 12, RelativePath: "fresh.2021.1080p.webdl.TrueHD.Atmos.h264-NEWGRP.mkv", ReleaseGroup: "NEWGRP"}},
	{ID: 3, Title: "Fresh Two", TmdbID: 103, MovieFile: &arr.MovieFile{ID: 13, RelativePath: "fresh.two.2022.2160p.webdl.TrueHD.Atmos.h265-NEWGRP.mkv", ReleaseGroup: "NEWGRP"}},
	{ID: 4, Title: "No File", TmdbID: 104},
}

func groupsRunServer(t *testing.T) chainRun {
	t.Helper()
	cr := newChainServer(t, chainScenario{Inst: "r1", Movies: groupsRunLibrary})
	setAudioFilter(t, cr.s, true)
	return cr
}

func setAudioFilter(t *testing.T, s *Server, on bool) {
	t.Helper()
	if err := s.App.Config.Update(func(c *core.Config) {
		c.Filters.Radarr = engine.FilterConfig{Audio: on, TrueHD: true, TrueHDAtmos: true}
	}); err != nil {
		t.Fatal(err)
	}
}

// Without a filter every file passes, so only Simple groups can be tagged.
func TestGroupsRun_NeedsAFilter(t *testing.T) {
	cr := groupsRunServer(t)
	setAudioFilter(t, cr.s, false)
	setMode := func(mode string) {
		if err := cr.s.App.Config.Update(func(c *core.Config) {
			for i := range c.ReleaseGroups {
				c.ReleaseGroups[i].Mode = mode
			}
		}); err != nil {
			t.Fatal(err)
		}
	}
	setMode("filtered")
	for name, q := range map[string]groupsRunRequest{
		"shared tag":     {FilterTag: "lossless-web"},
		"new groups":     {NewGroups: "off"},
		"filtered group": {GroupTags: true},
	} {
		q.InstanceID, q.Mode = "r1", "apply"
		if code, _, raw := postGroupsRun(t, cr.s, q); code != 400 {
			t.Errorf("%s: %d %s, want 400", name, code, raw)
		}
	}
	setMode("simple")
	if code, _, raw := postGroupsRun(t, cr.s, groupsRunRequest{InstanceID: "r1", Mode: "preview", GroupTags: true}); code != 200 {
		t.Errorf("only Simple groups: %d %s, want 200", code, raw)
	}
}

func postGroupsRun(t *testing.T, s *Server, req groupsRunRequest) (int, groupsRunResponse, string) {
	t.Helper()
	body, _ := json.Marshal(req)
	w := httptest.NewRecorder()
	s.handleScanGroupsRun(w, httptest.NewRequest(http.MethodPost, "/api/scan/release-groups", bytes.NewReader(body)))
	var out groupsRunResponse
	raw := w.Body.String()
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, raw
}

func groupState(s *Server, search string) string {
	for _, g := range s.App.Config.Get().ReleaseGroups {
		if g.Search == search {
			if g.Enabled {
				return "on"
			}
			return "off"
		}
	}
	return "absent"
}

func TestGroupsRun_NewGroupChoices(t *testing.T) {
	rowFor := func(r *scanResponse, tag string) *scanGroupStat {
		if r == nil {
			return nil
		}
		for i := range r.GroupStats {
			if r.GroupStats[i].Tag == tag {
				return &r.GroupStats[i]
			}
		}
		return nil
	}
	cases := []struct {
		name, mode, newGroups string
		state                 string // NEWGRP on the list after the run
		tagged                int    // movies with the newgrp tag after the run, -1 = no row
		added                 int
	}{
		{"don't look", "apply", "", "absent", -1, 0},
		{"preview off", "preview", "off", "absent", -1, 0},
		{"preview tag", "preview", "tag", "absent", 2, 0},
		{"apply off", "apply", "off", "off", -1, 1},
		{"apply tag", "apply", "tag", "on", 2, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cr := groupsRunServer(t)
			code, out, raw := postGroupsRun(t, cr.s, groupsRunRequest{InstanceID: "r1", Mode: c.mode, GroupTags: true, FilterTag: "lossless-web", NewGroups: c.newGroups})
			if code != 200 || out.Error != "" {
				t.Fatalf("code %d: %s", code, raw)
			}
			if got := groupState(cr.s, "NEWGRP"); got != c.state {
				t.Errorf("NEWGRP is %s, want %s", got, c.state)
			}
			got := -1
			if row := rowFor(out.Tag, "newgrp"); row != nil {
				got = row.Tagged
			}
			if got != c.tagged {
				t.Errorf("newgrp tagged = %d, want %d", got, c.tagged)
			}
			if out.GroupsAdded != c.added {
				t.Errorf("groupsAdded = %d, want %d", out.GroupsAdded, c.added)
			}
			if row := rowFor(out.Tag, "lossless-web"); row == nil || row.Tagged != 3 || row.GroupID != "" {
				t.Errorf("shared tag row = %+v, want 3 movies and no group ID", row)
			}
			if (out.Discover != nil) != (c.newGroups != "") {
				t.Errorf("discover result present = %v", out.Discover != nil)
			}
		})
	}
}

func TestGroupsRun_OnlyCount(t *testing.T) {
	cr := groupsRunServer(t)
	code, out, raw := postGroupsRun(t, cr.s, groupsRunRequest{InstanceID: "r1", Mode: "apply", NewGroups: "off"})
	if code != 200 || out.Tag != nil || out.Discover == nil || groupState(cr.s, "NEWGRP") != "off" {
		t.Fatalf("code %d %s", code, raw)
	}
}

func TestGroupsRun_Refuses(t *testing.T) {
	cr := groupsRunServer(t)
	for name, c := range map[string]struct {
		req  groupsRunRequest
		code int
	}{
		"nothing picked":    {groupsRunRequest{InstanceID: "r1", Mode: "preview"}, 400},
		"bad mode":          {groupsRunRequest{InstanceID: "r1", GroupTags: true}, 400},
		"bad new groups":    {groupsRunRequest{InstanceID: "r1", Mode: "preview", GroupTags: true, NewGroups: "x"}, 400},
		"underscore in tag": {groupsRunRequest{InstanceID: "r1", Mode: "preview", FilterTag: "lossless_web"}, 400},
		"bad tag":           {groupsRunRequest{InstanceID: "r1", Mode: "preview", FilterTag: "Not OK"}, 400},
		"tag used by group": {groupsRunRequest{InstanceID: "r1", Mode: "apply", GroupTags: true, FilterTag: "flux", NewGroups: "tag"}, 409},
		"sonarr":            {groupsRunRequest{InstanceID: "s1", Mode: "preview", GroupTags: true}, 501},
		"unknown instance":  {groupsRunRequest{InstanceID: "nope", Mode: "preview", GroupTags: true}, 404},
	} {
		if code, _, raw := postGroupsRun(t, cr.s, c.req); code != c.code {
			t.Errorf("%s: %d %s, want %d", name, code, raw, c.code)
		}
	}
	if groupState(cr.s, "NEWGRP") != "absent" {
		t.Error("a refused run added a group")
	}
}

// The notification is the one a rule sends: every group with its count,
// the new ones marked, and what was tagged.
func TestGroupsRun_NotificationContent(t *testing.T) {
	cr := groupsRunServer(t)
	q := groupsRunRequest{InstanceID: "r1", Mode: "apply", GroupTags: true, NewGroups: "tag", Notify: true}
	job := q.job()
	cfg := cr.s.App.Config.Get()
	sum, err := newSchedulerRunner(cr.s).runCombinedSchedule(t.Context(), cfg, cr.inst, "radarr", cfg.Filters.Radarr, job)
	if err != nil {
		t.Fatal(err)
	}
	text := buildPlainScheduleMessage(buildScheduleFields(cr.inst, job, sum, nil, 0)) + "\n" + buildScheduleDetail(job, sum, nil)
	for _, want := range []string{
		"2 release groups pass the filters, 1 of them new",
		"NEWGRP               2 movies   new",
		"FLUX                 1 movie\n",
		"Fresh Two",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("notification lacks %q:\n%s", want, text)
		}
	}
	// Asked for, so it is sent even when nothing was found.
	quiet := groupsRunRequest{InstanceID: "r1", Mode: "preview", GroupTags: true, Notify: true}.job()
	empty := core.RunSummary{Status: "ok", Result: combinedScheduleResult{outcomes: []chainOutcome{{fields: []agents.PayloadField{{Name: "Tag", Value: "0"}}}}}}
	if f := buildScheduleFields(cr.inst, quiet, empty, nil, 0); len(f) != 2 {
		t.Errorf("a run that found nothing lists %d fields, want the count and the runtime", len(f))
	}
	quiet.Options.NotifyAlways = false
	if f := buildScheduleFields(cr.inst, quiet, empty, nil, 0); len(f) != 1 {
		t.Errorf("a saved rule lists %d fields for a run that found nothing, want only the runtime", len(f))
	}
}

// A run that only sets the one tag for everything is not a release group
// run: the page's time of the last group run stays.
func TestLastTagRun_FilterTagIsNotAGroupRun(t *testing.T) {
	old := releaseGroupRunsPath
	releaseGroupRunsPath = filepath.Join(t.TempDir(), "runs.json")
	defer func() { releaseGroupRunsPath = old }()
	cr := groupsRunServer(t)
	last := func() string {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.SetPathValue("id", "r1")
		w := httptest.NewRecorder()
		cr.s.handleLastTagRun(w, r)
		var v struct {
			At string `json:"at"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return v.At
	}
	run := func(q groupsRunRequest) {
		t.Helper()
		q.InstanceID, q.Mode = "r1", "apply"
		if code, out, raw := postGroupsRun(t, cr.s, q); code != 200 || out.Error != "" {
			t.Fatalf("%d %s", code, raw)
		}
	}
	run(groupsRunRequest{FilterTag: "lossless-web"})
	if _, err := os.Stat(releaseGroupRunsPath); err != nil {
		t.Fatal("the run's numbers were not stored")
	}
	if at := last(); at != "" {
		t.Errorf("only the shared tag was set, but the page shows a group run at %s", at)
	}
	run(groupsRunRequest{GroupTags: true})
	at := last()
	if at == "" {
		t.Fatal("a group run is not shown")
	}
	run(groupsRunRequest{FilterTag: "lossless-web"})
	if got := last(); got != at {
		t.Errorf("time moved from %s to %s after a run without group tags", at, got)
	}
}

func TestReleaseGroupMatches(t *testing.T) {
	cr := groupsRunServer(t)
	if err := cr.s.App.Config.Update(func(c *core.Config) {
		c.ReleaseGroups = append(c.ReleaseGroups, core.ReleaseGroup{ID: "g-new", Search: "NEWGRP", Tag: "newgrp", Mode: "filtered", Type: "radarr"})
		c.Schedules = []core.ScheduledJob{
			{ID: "s1", Options: core.JobOptions{TagSource: "filter-only", FilterOnlyTag: "lossless-web"}},
			{ID: "s2", Options: core.JobOptions{AlsoFilterTag: true, FilterOnlyTag: "lossless-web"}},
			{ID: "s3", Options: core.JobOptions{FilterOnlyTag: "not-in-use"}},
		}
	}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.SetPathValue("id", "r1")
	w := httptest.NewRecorder()
	cr.s.handleReleaseGroupMatches(w, r)
	var v struct {
		Library map[string]int `json:"library"`
		Matches map[string]int `json:"matches"`
		Missing map[string]int `json:"missing"`
		Total   int            `json:"total"`
		Files   int            `json:"files"`
		Shared  []sharedTag    `json:"shared"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Matches) != 2 || v.Matches["g1"] != 1 || v.Matches["g-new"] != 2 {
		t.Errorf("matches = %v", v.Matches)
	}
	if len(v.Shared) != 1 || v.Shared[0].Tag != "lossless-web" || v.Shared[0].Matches < 3 || v.Shared[0].Missing != v.Shared[0].Matches || v.Files < v.Shared[0].Matches {
		t.Errorf("shared = %+v, files = %d", v.Shared, v.Files)
	}
	if v.Total != v.Library["g1"]+v.Library["g-new"] {
		t.Errorf("total = %d, library = %v", v.Total, v.Library)
	}
	for id, n := range v.Matches {
		if v.Missing[id] != n {
			t.Errorf("%s: no movie has the tag, but %d of %d are missing it", id, v.Missing[id], n)
		}
		if v.Library[id] < n {
			t.Errorf("%s: %d in the library, %d of them pass", id, v.Library[id], n)
		}
	}
}

func TestFilterTagsInUse(t *testing.T) {
	groupsRunServer(t) // points the stored runs at an empty file
	cfg := core.Config{
		ReleaseGroups: []core.ReleaseGroup{{Tag: "flux", Type: "radarr"}},
		WebhookRules:  []core.WebhookRule{{TagSource: "filter-only", FilterOnlyTag: "web"}, {FilterOnlyTag: "off"}},
	}
	for picked, want := range map[string]string{
		"":       "web",
		"best":   "best web",
		"web":    "web",
		"flux":   "web", // a release group has it
		"<b>x":   "web",
		"My Tag": "web",
	} {
		var tags []string
		for _, s := range filterTagsInUse(cfg, nil, picked) {
			tags = append(tags, s.Tag)
		}
		if got := strings.Join(tags, " "); got != want {
			t.Errorf("picked %q: %q, want %q", picked, got, want)
		}
	}

	// A rule's own filters are used, from a rule that is on first; a tag
	// picked in Scan and tag uses the Filters page.
	cfg.Filters.Radarr = engine.FilterConfig{Quality: true}
	cfg.Schedules = []core.ScheduledJob{
		{Name: "Old", Options: core.JobOptions{TagSource: "filter-only", FilterOnlyTag: "best"}, Filters: &engine.FilterConfig{}},
		{Name: "Nightly", Enabled: true, Options: core.JobOptions{AlsoFilterTag: true, FilterOnlyTag: "best"}, Filters: &engine.FilterConfig{Audio: true}},
	}
	if s := filterTagsInUse(cfg, nil, "")[0]; s.Rule != "Nightly" || !s.filters.Audio || s.filters.Quality {
		t.Errorf("rule: %+v", s)
	}
	if s := filterTagsInUse(cfg, nil, "best")[0]; s.Rule != "" || s.filters.Audio || !s.filters.Quality {
		t.Errorf("picked: %+v", s)
	}
}

func TestOriginOf(t *testing.T) {
	base := core.Config{Instances: []core.Instance{{ID: "web", Type: "radarr"}, {ID: "remux", Type: "radarr"}, {ID: "tv", Type: "sonarr"}}}
	job := func(at string, on, copies bool, source, tag string, groups ...string) core.ScheduledJob {
		return core.ScheduledJob{Enabled: on, Mode: core.JobModeTag, InstanceID: at, ReleaseGroupIDs: groups,
			Options: core.JobOptions{SyncToSecondary: copies, TagSource: source, FilterOnlyTag: tag}}
	}
	both := job("web", true, true, "", "best")
	both.Options.AlsoFilterTag = true
	preview := both
	preview.Options.RunMode = "preview"
	audio := job("web", true, true, "", "")
	audio.Mode = core.JobModeAudioTags
	hook := core.WebhookRule{Enabled: true, InstanceID: "web", AppType: "radarr", Functions: []core.WebhookFunction{core.WebhookFnTagReleaseGroups, core.WebhookFnSyncToSecondary}}
	noGroups := hook
	noGroups.ReleaseGroupIDs = []string{}
	t1, t2 := time.Unix(1000, 0), time.Unix(2000, 0)
	row := func(id, tag, to string, at time.Time) scanGroupStat {
		return scanGroupStat{GroupID: id, Tag: tag, SecondaryInstanceID: to, At: &at}
	}
	runs := func(web ...scanGroupStat) map[string]lastTagRun {
		return map[string]lastTagRun{"web": {At: t2, Groups: web}}
	}
	for _, c := range []struct {
		name               string
		jobs               []core.ScheduledJob
		hooks              []core.WebhookRule
		runs               map[string]lastTagRun
		shown              shownRun
		inst               string
		wantGroup, wantTag string // an instance, "own" or ""
	}{
		{name: "nothing", inst: "remux"},
		{name: "groups copied", jobs: []core.ScheduledJob{job("web", true, true, "", "")}, inst: "remux", wantGroup: "web"},
		{name: "only the one tag copied", jobs: []core.ScheduledJob{job("web", true, true, "filter-only", "best")}, inst: "remux", wantTag: "web"},
		{name: "both copied", jobs: []core.ScheduledJob{both}, inst: "remux", wantGroup: "web", wantTag: "web"},
		{name: "the source", jobs: []core.ScheduledJob{both}, inst: "web", wantGroup: "own", wantTag: "own"},
		{name: "rule off", jobs: []core.ScheduledJob{job("web", false, true, "", "")}, inst: "remux"},
		{name: "rule that does not tag", jobs: []core.ScheduledJob{audio}, inst: "remux"},
		{name: "group not in the rule", jobs: []core.ScheduledJob{job("web", true, true, "", "", "g2")}, inst: "remux"},
		{name: "one tag copied, groups set here", jobs: []core.ScheduledJob{job("web", true, true, "filter-only", "best"), job("remux", true, false, "", "")}, inst: "remux", wantGroup: "own", wantTag: "web"},
		{name: "copies both ways", jobs: []core.ScheduledJob{both, job("remux", true, true, "", "")}, inst: "remux", wantGroup: "own", wantTag: "web"},
		{name: "webhook", hooks: []core.WebhookRule{hook}, inst: "remux", wantGroup: "web"},
		{name: "webhook without groups", hooks: []core.WebhookRule{noGroups}, inst: "remux"},
		{name: "last run copied the one tag, groups not", runs: runs(row("g1", "a", "", t1), row("", "best", "remux", t2)), inst: "remux", wantTag: "web"},
		{name: "group row left by an older run", runs: runs(row("g1", "a", "remux", t1), row("g2", "b", "", t2)), inst: "remux"},
		{name: "run left this group out", runs: runs(row("g2", "b", "remux", t2)), inst: "remux"},
		{name: "run left this group out, rule does too", jobs: []core.ScheduledJob{job("web", true, true, "", "", "g2")}, runs: runs(row("g2", "b", "remux", t2)), inst: "remux"},
		{name: "run copied this group", runs: runs(row("g1", "a", "remux", t2), row("g2", "b", "remux", t2)), inst: "remux", wantGroup: "web"},
		{name: "rule that only previews", jobs: []core.ScheduledJob{preview}, inst: "remux"},
		{name: "result on the page left this group out", shown: shownRun{from: "web", groups: true, skipped: []string{"a"}}, inst: "remux"},
		{name: "result on the page copied groups", shown: shownRun{from: "web", groups: true}, inst: "remux", wantGroup: "web"},
		{name: "result on the page ran here", jobs: []core.ScheduledJob{both}, shown: shownRun{from: "none", tag: "best"}, inst: "remux", wantGroup: "web", wantTag: "own"},
		{name: "another type", shown: shownRun{from: "tv", groups: true}, inst: "remux"},
	} {
		cfg := base
		cfg.Schedules, cfg.WebhookRules = c.jobs, c.hooks
		name := func(o tagOrigin) string {
			if o.from != nil {
				return o.from.ID
			}
			if o.own {
				return "own"
			}
			return ""
		}
		inst := byIDAny(cfg, c.inst)
		if got := name(originOf(cfg, inst, c.runs, c.shown, &core.ReleaseGroup{ID: "g1", Tag: "a", Enabled: true}, "")); got != c.wantGroup {
			t.Errorf("%s: group %q, want %q", c.name, got, c.wantGroup)
		}
		if got := name(originOf(cfg, inst, c.runs, c.shown, nil, "best")); got != c.wantTag {
			t.Errorf("%s: one tag %q, want %q", c.name, got, c.wantTag)
		}
	}
}
