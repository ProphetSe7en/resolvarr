package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// schedule_chain_char_test.go: characterization of how a schedule runs,
// standalone and combined. It records, per scenario, which phases ran
// and in what order (the scan audit lines), the run status, the error,
// the summary line, which result slots were filled, and the set of
// requests sent to the Arr / Plex / qBit fake. The golden file
// testdata/parity/schedule_chain.json was written from the code before
// the phase loop was moved into the action registry; the refactor must
// leave it byte-identical.
//
// The fake answers every request with an empty but well-formed body, so
// phases run their real orchestration (gating, ordering, error
// short-circuit, summary building) without needing per-feature data.
// Tag decisions themselves are covered by the parity tests.

type chainFake struct {
	mu     sync.Mutex
	reqs   map[string]int
	fail   []string   // path substrings that answer HTTP 500
	movies []arr.Item // served on GET /api/v3/movie; empty list when nil
	// get overrides the JSON body of a GET path (exact match).
	get map[string]string
	// bodies records request bodies per "METHOD path".
	bodies map[string][]string
	// hold makes a GET of this exact path wait until the client gives
	// up (used to test cancelling a run).
	hold string
}

func (f *chainFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + r.URL.Path
	f.mu.Lock()
	f.reqs[key]++
	if r.Method != http.MethodGet && r.Body != nil {
		b, _ := io.ReadAll(r.Body)
		if f.bodies == nil {
			f.bodies = map[string][]string{}
		}
		f.bodies[key] = append(f.bodies[key], string(b))
	}
	f.mu.Unlock()
	for _, p := range f.fail {
		if strings.Contains(r.URL.Path, p) {
			http.Error(w, "boom", 500)
			return
		}
	}
	p := r.URL.Path
	if f.hold != "" && p == f.hold {
		<-r.Context().Done()
		return
	}
	if body, ok := f.get[p]; ok && r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
		return
	}
	switch {
	case r.Method == http.MethodGet && p == "/api/v3/movie" && f.movies != nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(f.movies)
	case strings.HasPrefix(p, "/api/v2/auth/login"):
		_, _ = w.Write([]byte("Ok."))
	case strings.HasPrefix(p, "/api/v2/app/"):
		_, _ = w.Write([]byte("v5.0.0"))
	case strings.HasPrefix(p, "/api/v2/"):
		_, _ = w.Write([]byte("[]"))
	case strings.HasPrefix(p, "/library") || strings.HasPrefix(p, "/identity"):
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"MediaContainer":{"size":0}}`))
	case strings.Contains(p, "/queue") || strings.Contains(p, "/history"):
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"page":1,"pageSize":1000,"totalRecords":0,"records":[]}`))
	case r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}
}

type chainScenario struct {
	Name  string
	Inst  string
	Mode  core.JobMode
	Modes []core.JobMode
	Run   string // preview / apply / "" (default)
	Fail  []string
	Edit  func(j *core.ScheduledJob)
	// NoGroups leaves release groups unconfigured, which makes the tag
	// phase fail: used to check that a failing phase stops the rest.
	NoGroups bool
	// Movies gives the Radarr fake a library, so Discover finds groups
	// and the Tag phase after it acts on them.
	Movies []arr.Item
	// RecordGroups adds the configured release groups after the run to
	// the record (Discover write-back).
	RecordGroups bool
	// Get overrides fake GET bodies by exact path.
	Get map[string]string
	// Hold makes requests to this path hang until cancelled.
	Hold string
}

type chainRecord struct {
	Status   string   `json:"status"`
	Err      string   `json:"err,omitempty"`
	Summary  string   `json:"summary"`
	Slots    []string `json:"slots,omitempty"`
	Phases   []string `json:"phases"`
	Requests []string `json:"requests"`
	Groups   []string `json:"groups,omitempty"`
}

func chainScenarios() []chainScenario {
	all := []core.JobMode{core.JobModeDiscover, core.JobModeRecover, core.JobModeTag,
		core.JobModeAudioTags, core.JobModeVideoTags, core.JobModeDvDetail,
		core.JobModeMissingEpisodes, core.JobModePlexSync, core.JobModeTbaRefresh, core.JobModeQbitSeTag}
	// The DV phase fails here (no ffmpeg / dovi_tool in the test
	// environment) and would stop every phase after it, so most chain
	// scenarios leave it out; dedicated scenarios keep it.
	noDV := []core.JobMode{}
	for _, m := range all {
		if m != core.JobModeDvDetail {
			noDV = append(noDV, m)
		}
	}
	withConfigs := func(j *core.ScheduledJob) {
		j.PlexSync = &core.PlexLabelSyncConfig{PlexInstanceID: "p1", LibraryKeys: []string{"1"}, Labels: []string{"4k"}}
		j.QbitSe = &core.QbitSeRules{QbitInstanceID: "q1", EpisodeEnabled: true, EpisodeTag: "Episode", SeasonEnabled: true, SeasonTag: "Season"}
		j.MissingEpisodes = &core.MissingEpisodesConfig{ThresholdPercent: 50, BufferHours: 1, IncludeContinuing: true, IncludeEnded: true, ActionTag: true, TagName: "gap", ActionSearch: true}
		j.TbaRefresh = &core.TbaRefreshConfig{IncludeContinuing: true, IncludeEnded: true}
		j.Reconcile = &core.ReconcileConfig{QbitInstanceID: "q1", PostCategory: "done"}
	}
	var out []chainScenario
	for _, inst := range []string{"r1", "s1"} {
		// Every mode on its own, standalone and as a one-phase chain.
		for _, m := range append(append([]core.JobMode{}, all...), core.JobModeReconcile) {
			for _, run := range []string{"preview", "apply"} {
				out = append(out, chainScenario{Name: fmt.Sprintf("%s/standalone/%s/%s", inst, m, run), Inst: inst, Mode: m, Run: run, Edit: withConfigs})
				if m != core.JobModeReconcile {
					out = append(out, chainScenario{Name: fmt.Sprintf("%s/combined/%s/%s", inst, m, run), Inst: inst, Mode: core.JobModeCombined, Modes: []core.JobMode{m}, Run: run, Edit: withConfigs})
				}
			}
		}
		for _, run := range []string{"preview", "apply", ""} {
			out = append(out, chainScenario{Name: fmt.Sprintf("%s/combined/all/%s", inst, run), Inst: inst, Mode: core.JobModeCombined, Modes: noDV, Run: run, Edit: withConfigs})
		}
		out = append(out, chainScenario{Name: inst + "/combined/all+dv/apply", Inst: inst, Mode: core.JobModeCombined, Modes: all, Run: "apply", Edit: withConfigs})
		// Phases whose snapshot config is missing.
		out = append(out, chainScenario{Name: inst + "/combined/all/no-configs", Inst: inst, Mode: core.JobModeCombined, Modes: noDV, Run: "apply"})
		// Secondary-instance targets for the auto-tag phases.
		for _, tgt := range []string{"primary", "secondary", "both"} {
			tgt := tgt
			out = append(out, chainScenario{Name: inst + "/combined/autotags/target-" + tgt, Inst: inst, Mode: core.JobModeCombined,
				Modes: []core.JobMode{core.JobModeAudioTags, core.JobModeVideoTags}, Run: "preview",
				Edit: func(j *core.ScheduledJob) {
					j.Options.AudioTagsTarget = core.JobTarget(tgt)
					j.Options.VideoTagsTarget = core.JobTarget(tgt)
					j.Options.DvDetailTarget = core.JobTarget(tgt)
				}})
			out = append(out, chainScenario{Name: inst + "/standalone/audiotags/target-" + tgt, Inst: inst, Mode: core.JobModeAudioTags, Run: "preview",
				Edit: func(j *core.ScheduledJob) { j.Options.AudioTagsTarget = core.JobTarget(tgt) }})
		}
		// A failing phase stops the phases after it.
		for _, fail := range []string{"/api/v3/history", "/api/v3/tag", "/api/v3/episode", "/api/v2/", "/library"} {
			out = append(out, chainScenario{Name: inst + "/combined/all/fail" + strings.ReplaceAll(fail, "/", "_"), Inst: inst, Mode: core.JobModeCombined,
				Modes: noDV, Run: "apply", Fail: []string{fail}, Edit: withConfigs})
		}
		for _, run := range []string{"preview", "apply"} {
			out = append(out, chainScenario{Name: inst + "/combined/all/tag-fails/" + run, Inst: inst, Mode: core.JobModeCombined,
				Modes: noDV, Run: run, NoGroups: true, Edit: withConfigs})
		}
		// Order in CombinedModes does not decide run order.
		rev := append([]core.JobMode{}, noDV...)
		sort.Slice(rev, func(a, b int) bool { return rev[a] > rev[b] })
		out = append(out, chainScenario{Name: inst + "/combined/all/reversed", Inst: inst, Mode: core.JobModeCombined, Modes: rev, Run: "preview", Edit: withConfigs})
		// Tag phase with secondary sync and filter-only.
		out = append(out, chainScenario{Name: inst + "/combined/tag/sync+filter-only", Inst: inst, Mode: core.JobModeCombined,
			Modes: []core.JobMode{core.JobModeDiscover, core.JobModeTag}, Run: "apply",
			Edit: func(j *core.ScheduledJob) {
				j.Options.SyncToSecondary = true
				j.Options.TagSource = "filter-only"
				j.Options.FilterOnlyTag = "good"
				j.Options.DiscoverWriteBack = true
			}})
	}
	// Discover finding a new group, then Tag acting on it in the same run:
	// preview injects it for this run only, apply with write-back saves
	// it (enabled or not) and tags with it.
	lib := []arr.Item{
		{ID: 1, Title: "Known", TmdbID: 101, MovieFile: &arr.MovieFile{ID: 11, RelativePath: "known.2020.1080p.bluray.x264-flux.mkv", SceneName: "known.2020.1080p.bluray.x264-flux", ReleaseGroup: "FLUX"}},
		{ID: 2, Title: "Fresh", TmdbID: 102, MovieFile: &arr.MovieFile{ID: 12, RelativePath: "fresh.2021.1080p.webdl.h264-NEWGRP.mkv", SceneName: "fresh.2021.1080p.webdl.h264-NEWGRP", ReleaseGroup: "NEWGRP"}},
		{ID: 3, Title: "Fresh Two", TmdbID: 103, MovieFile: &arr.MovieFile{ID: 13, RelativePath: "fresh.two.2022.2160p.webdl.h265-NEWGRP.mkv", SceneName: "fresh.two.2022.2160p.webdl.h265-NEWGRP", ReleaseGroup: "NEWGRP"}},
		{ID: 4, Title: "No File", TmdbID: 104},
	}
	dt := []core.JobMode{core.JobModeDiscover, core.JobModeTag}
	out = append(out,
		chainScenario{Name: "r1/discover+tag/preview", Inst: "r1", Mode: core.JobModeCombined, Modes: dt, Run: "preview", Movies: lib, RecordGroups: true},
		chainScenario{Name: "r1/discover+tag/preview-writeback", Inst: "r1", Mode: core.JobModeCombined, Modes: dt, Run: "preview", Movies: lib, RecordGroups: true,
			Edit: func(j *core.ScheduledJob) {
				j.Options.DiscoverWriteBack = true
				j.Options.AutoActivateDiscovered = true
			}},
		chainScenario{Name: "r1/discover+tag/apply-no-writeback", Inst: "r1", Mode: core.JobModeCombined, Modes: dt, Run: "apply", Movies: lib, RecordGroups: true},
		chainScenario{Name: "r1/discover+tag/apply-writeback-disabled", Inst: "r1", Mode: core.JobModeCombined, Modes: dt, Run: "apply", Movies: lib, RecordGroups: true,
			Edit: func(j *core.ScheduledJob) { j.Options.DiscoverWriteBack = true }},
		chainScenario{Name: "r1/discover+tag/apply-writeback-enabled", Inst: "r1", Mode: core.JobModeCombined, Modes: dt, Run: "apply", Movies: lib, RecordGroups: true,
			Edit: func(j *core.ScheduledJob) {
				j.Options.DiscoverWriteBack = true
				j.Options.AutoActivateDiscovered = true
			}},
		chainScenario{Name: "r1/discover-standalone/apply-writeback-enabled", Inst: "r1", Mode: core.JobModeDiscover, Run: "apply", Movies: lib, RecordGroups: true,
			Edit: func(j *core.ScheduledJob) {
				j.Options.DiscoverWriteBack = true
				j.Options.AutoActivateDiscovered = true
			}},
		chainScenario{Name: "r1/discover+all/apply-writeback-enabled", Inst: "r1", Mode: core.JobModeCombined,
			Modes: []core.JobMode{core.JobModeDiscover, core.JobModeRecover, core.JobModeTag, core.JobModeAudioTags, core.JobModeVideoTags}, Run: "apply", Movies: lib, RecordGroups: true,
			Edit: func(j *core.ScheduledJob) {
				j.Options.DiscoverWriteBack = true
				j.Options.AutoActivateDiscovered = true
			}},
	)
	out = append(out, chainScenario{Name: "r1/combined/empty", Inst: "r1", Mode: core.JobModeCombined, Modes: nil, Run: "apply"})
	return out
}

// chainRun is one scenario set up and run.
type chainRun struct {
	s      *Server
	store  *core.ConfigStore
	fake   *chainFake
	logDir string
	job    core.ScheduledJob
	inst   *core.Instance
	sum    core.RunSummary
	err    error
}

// runChainJob sets up the fake and config for sc and runs its schedule.
func runChainJob(t *testing.T, sc chainScenario) chainRun {
	t.Helper()
	cr := newChainServer(t, sc)
	cr.sum, cr.err = newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.job)
	return cr
}

// newChainServer sets up the fake and config for sc without running
// anything.
func newChainServer(t *testing.T, sc chainScenario) chainRun {
	t.Helper()
	fake := &chainFake{reqs: map[string]int{}, fail: sc.Fail, movies: sc.Movies, get: sc.Get, hold: sc.Hold}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	store := core.NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = append(c.Instances,
			core.Instance{ID: "r1", Name: "Radarr", Type: "radarr", URL: srv.URL, APIKey: "k"},
			core.Instance{ID: "r2", Name: "Radarr 4K", Type: "radarr", URL: srv.URL, APIKey: "k"},
			core.Instance{ID: "s1", Name: "Sonarr", Type: "sonarr", URL: srv.URL, APIKey: "k"},
			core.Instance{ID: "s2", Name: "Sonarr 4K", Type: "sonarr", URL: srv.URL, APIKey: "k"},
		)
		if !sc.NoGroups {
			c.ReleaseGroups = append(c.ReleaseGroups,
				core.ReleaseGroup{ID: "g1", Search: "FLUX", Tag: "flux", Display: "FLUX", Mode: "simple", Type: "radarr", Enabled: true},
				core.ReleaseGroup{ID: "g2", Search: "NTb", Tag: "ntb", Display: "NTb", Mode: "simple", Type: "sonarr", Enabled: true},
			)
		}
		if sc.Movies != nil {
			// Filters off so Discover reports every unknown group.
			c.Filters.Radarr = engine.FilterConfig{}
		}
		c.AudioTags = core.AudioTagsConfig{Audio: core.TagBucket{Enabled: true, Prefix: "audio-"}}
		c.VideoTags = core.VideoTagsConfig{
			Resolution: core.TagBucket{Enabled: true, Prefix: "res-"},
			Codec:      core.TagBucket{Enabled: true, Prefix: "codec-"},
			HDR:        core.TagBucket{Enabled: true, Prefix: "hdr-"},
		}
		c.DvDetail = core.DvDetailConfig{Enabled: true, Prefix: "dv-"}
		c.QbitInstances = append(c.QbitInstances, core.QbitInstance{ID: "q1", Name: "qBit", URL: srv.URL, Username: "u", Password: "p"})
		c.PlexInstances = append(c.PlexInstances, core.PlexInstance{ID: "p1", Name: "Plex", URL: srv.URL, Token: "t",
			Libraries: []core.PlexLibrary{{Key: "1", Title: "Movies", Type: "movie"}, {Key: "2", Title: "TV", Type: "show"}}})
	}); err != nil {
		t.Fatal(err)
	}
	logDir := filepath.Join(dir, "logs")
	app := &core.App{Config: store, HTTPClient: srv.Client(), RunLog: core.NewRunLogger(logDir, nil)}
	s := &Server{App: app}

	job := core.ScheduledJob{ID: "job", Name: "job", InstanceID: sc.Inst, Mode: sc.Mode, Enabled: true}
	job.Options.RunMode = sc.Run
	job.Options.CombinedModes = sc.Modes
	if sc.Edit != nil {
		sc.Edit(&job)
	}

	var inst *core.Instance
	cfg := store.Get()
	for i := range cfg.Instances {
		if cfg.Instances[i].ID == sc.Inst {
			inst = &cfg.Instances[i]
		}
	}
	return chainRun{s: s, store: store, fake: fake, logDir: logDir, job: job, inst: inst}
}

func runChainScenario(t *testing.T, sc chainScenario) chainRecord {
	t.Helper()
	cr := runChainJob(t, sc)
	sum, err, store, app, logDir, fake := cr.sum, cr.err, cr.store, cr.s.App, cr.logDir, cr.fake
	rec := chainRecord{Status: sum.Status, Summary: sum.Summary}
	if err != nil {
		rec.Err = err.Error()
	}
	if sum.Result != nil {
		data, _ := json.Marshal(sum.Result)
		var m map[string]json.RawMessage
		if json.Unmarshal(data, &m) == nil {
			for k := range m {
				rec.Slots = append(rec.Slots, k)
			}
			sort.Strings(rec.Slots)
		} else {
			rec.Slots = []string{fmt.Sprintf("%T", sum.Result)}
		}
	}
	if sc.RecordGroups {
		for _, g := range store.Get().ReleaseGroups {
			rec.Groups = append(rec.Groups, fmt.Sprintf("%s %s enabled=%v", g.Type, g.Search, g.Enabled))
		}
	}
	app.RunLog.Close()
	logData, _ := os.ReadFile(filepath.Join(logDir, "runs.log"))
	for _, line := range strings.Split(string(logData), "\n") {
		i := strings.Index(line, "AUDIT  ")
		if i < 0 {
			continue
		}
		f := strings.Fields(line[i+len("AUDIT  "):])
		entry := f[0]
		for _, kv := range f[1:] {
			if strings.HasPrefix(kv, "instance=") || strings.HasPrefix(kv, "mode=") || kv == "ERROR" {
				entry += " " + kv
			}
		}
		rec.Phases = append(rec.Phases, entry)
	}
	for k, n := range fake.reqs {
		rec.Requests = append(rec.Requests, fmt.Sprintf("%s x%d", k, n))
	}
	sort.Strings(rec.Requests)
	return rec
}

func TestScheduleChain_Characterization(t *testing.T) {
	got := map[string]chainRecord{}
	for _, sc := range chainScenarios() {
		got[sc.Name] = runChainScenario(t, sc)
	}
	path := filepath.Join("testdata", "parity", "schedule_chain.json")
	data, _ := json.MarshalIndent(got, "", "  ")
	data = append(data, '\n')
	if *updateParityGolden {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run with -update-parity-golden to create it)", path, err)
	}
	var wantMap map[string]chainRecord
	if err := json.Unmarshal(want, &wantMap); err != nil {
		t.Fatal(err)
	}
	for name, w := range wantMap {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s: scenario missing", name)
			continue
		}
		gj, _ := json.MarshalIndent(g, "", "  ")
		wj, _ := json.MarshalIndent(w, "", "  ")
		if string(gj) != string(wj) {
			t.Errorf("%s changed:\n got  %s\n want %s", name, gj, wj)
		}
	}
	for name := range got {
		if _, ok := wantMap[name]; !ok {
			t.Errorf("%s: scenario not in golden", name)
		}
	}
}
