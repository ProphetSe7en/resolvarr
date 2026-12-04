package api

// parity_tag_test.go locks release-group tagging across every entry
// point that can write a release-group tag:
//
//   - Library scan (global filters, all groups), preview AND apply
//   - Quick fix-all / Run-now (per-request overlay filters + group subset)
//   - Scheduled Tag rule (job snapshot filters + group subset)
//   - Combined schedule with a Tag phase
//   - Webhook Tag release groups (rule snapshot, and the nil-snapshot
//     fallback to globals), from an untagged and from a fully tagged start
//   - Filter-only mode on all of the above
//
// The same library and the same filter configs go through every path.
// Two things are checked:
//
//  1. Every path agrees with the Library scan preview for the same
//     filters and groups (cross-path parity).
//  2. The Library scan preview itself matches the golden file in
//     testdata/parity/, so a change to the quality or audio rules
//     shows up as a diff instead of silently retagging a library.
//
// Rule-scoped paths are fed a DIFFERENT global filter config (the
// decoy) than their own snapshot, so a path that falls back to the
// globals by mistake fails loudly instead of passing by coincidence.
//
// To regenerate the golden after an intended behaviour change:
//
//	go test ./internal/api -run TestTagParity -update-parity-golden
//
// and review the diff of testdata/parity/*.json before committing.

import (
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

var updateParityGolden = flag.Bool("update-parity-golden", false, "rewrite testdata/parity golden files from the current Library scan output")

// ---------------------------------------------------------------------
// Fixture: library, groups, filter configs
// ---------------------------------------------------------------------

type parityMovie struct {
	ID, Tmdb       int
	Rel, Scene, RG string
	NoFile         bool
}

// parityLibrary covers every branch of CheckQuality / CheckAudio /
// MatchReleaseGroup that a real library hits: each quality source,
// each lossless audio codec with and without Atmos, the reject words,
// the group found in each of the three fields, word boundaries, a
// simple-mode group, a disabled group and a movie with no file.
// All names are synthetic.
var parityLibrary = []parityMovie{
	{ID: 1, Tmdb: 1001, Rel: "Movie.One.2019.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.H.265-FLUX.mkv", Scene: "Movie.One.2019.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.H.265-FLUX", RG: "FLUX"},
	{ID: 2, Tmdb: 1002, Rel: "Movie.Two.2020.2160p.PLAY.WEB-DL.DTS-X.7.1.H.265-FLUX.mkv", Scene: "Movie.Two.2020.2160p.PLAY.WEB-DL.DTS-X.7.1.H.265-FLUX", RG: "FLUX"},
	{ID: 3, Tmdb: 1003, Rel: "Movie.Three.2021.2160p.AMZN.WEB-DL.DDP5.1.Atmos.H.265-FLUX.mkv", Scene: "Movie.Three.2021.2160p.AMZN.WEB-DL.DDP5.1.Atmos.H.265-FLUX", RG: "FLUX"},
	{ID: 4, Tmdb: 1004, Rel: "Movie.Four.2021.2160p.MA.WEB-DL.DDP5.1.Atmos.H.265-FLUX.mkv", Scene: "Movie.Four.2021.2160p.MA.WEB-DL.DDP5.1.Atmos.H.265-FLUX", RG: "FLUX"},
	{ID: 5, Tmdb: 1005, Rel: "Movie.Five.2017.1080p.MA.WEB-DL.TrueHD.5.1.H.264-FLUX.mkv", Scene: "Movie.Five.2017.1080p.MA.WEB-DL.TrueHD.5.1.H.264-FLUX", RG: "FLUX"},
	{ID: 6, Tmdb: 1006, Rel: "Movie.Six.2016.2160p.MA.WEB-DL.DTS-HD.MA.7.1.Upmix.H.265-FLUX.mkv", Scene: "Movie.Six.2016.2160p.MA.WEB-DL.DTS-HD.MA.7.1.Upmix.H.265-FLUX", RG: "FLUX"},
	// Group only in sceneName (releaseGroup blank, file renamed).
	{ID: 7, Tmdb: 1007, Rel: "Movie Seven (2018).mkv", Scene: "Movie.Seven.2018.1080p.MA.WEB-DL.DTS-HD.MA.5.1.H.264-FLUX", RG: ""},
	// Group only in relativePath.
	{ID: 8, Tmdb: 1008, Rel: "Movie.Eight.2015.2160p.PLAY.WEB-DL.TrueHD.Atmos.7.1.H.265-FLUX.mkv", Scene: "", RG: ""},
	// Simple-mode group: tagged whatever the quality or audio.
	{ID: 9, Tmdb: 1009, Rel: "Movie.Nine.2022.1080p.AMZN.WEB-DL.DDP5.1.H.264-NTb.mkv", Scene: "Movie.Nine.2022.1080p.AMZN.WEB-DL.DDP5.1.H.264-NTb", RG: "NTb"},
	{ID: 10, Tmdb: 1010, Rel: "Movie.Ten.2023.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.DV.H.265-HONE.mkv", Scene: "Movie.Ten.2023.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.DV.H.265-HONE", RG: "HONE"},
	// Word boundary: FLUXUS must not match FLUX.
	{ID: 11, Tmdb: 1011, Rel: "Movie.Eleven.2019.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.H.265-FLUXUS.mkv", Scene: "Movie.Eleven.2019.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.H.265-FLUXUS", RG: "FLUXUS"},
	// Disabled group: never tagged, never removed.
	{ID: 12, Tmdb: 1012, Rel: "Movie.Twelve.2014.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.H.265-CiNEPHiLES.mkv", Scene: "Movie.Twelve.2014.2160p.MA.WEB-DL.TrueHD.Atmos.7.1.H.265-CiNEPHiLES", RG: "CiNEPHiLES"},
	{ID: 13, Tmdb: 1013, NoFile: true},
	// Bracketed naming scheme.
	{ID: 14, Tmdb: 1014, Rel: "Movie Fourteen (2020) [MA WEB-DL 2160p][TrueHD Atmos 7.1]-FLUX.mkv", Scene: "", RG: "FLUX"},
	// Dotted DTS-HD MA spelling, lowercase webdl.
	{ID: 15, Tmdb: 1015, Rel: "movie.fifteen.2012.1080p.ma.webdl.dts.hd.ma.5.1.h264-flux.mkv", Scene: "movie.fifteen.2012.1080p.ma.webdl.dts.hd.ma.5.1.h264-flux", RG: "flux"},
	// Lossless audio on a source the quality filter rejects.
	{ID: 16, Tmdb: 1016, Rel: "Movie.Sixteen.2018.2160p.AMZN.WEB-DL.TrueHD.Atmos.7.1.H.265-FLUX.mkv", Scene: "Movie.Sixteen.2018.2160p.AMZN.WEB-DL.TrueHD.Atmos.7.1.H.265-FLUX", RG: "FLUX"},
}

var parityGroups = []core.ReleaseGroup{
	{ID: "g-flux", Search: "FLUX", Tag: "flux", Display: "FLUX", Mode: "filtered", Type: "radarr", Enabled: true},
	{ID: "g-ntb", Search: "NTb", Tag: "ntb", Display: "NTb", Mode: "simple", Type: "radarr", Enabled: true},
	{ID: "g-hone", Search: "HONE", Tag: "hone", Display: "HONE", Mode: "filtered", Type: "radarr", Enabled: true},
	{ID: "g-off", Search: "CiNEPHiLES", Tag: "cinephiles", Display: "CiNEPHiLES", Mode: "filtered", Type: "radarr", Enabled: false},
	// Same search on the other Arr type: must never reach a Radarr run.
	{ID: "g-tv", Search: "FLUX", Tag: "flux-tv", Display: "FLUX TV", Mode: "simple", Type: "sonarr", Enabled: true},
}

// paritySubset is the rule-scoped group selection. It leaves out the
// simple-mode NTb group and includes the disabled one, which must
// stay inert even when explicitly selected.
var paritySubset = []string{"g-flux", "g-hone", "g-off"}

const parityFilterOnlyTag = "quality-ok"

type parityFilter struct {
	Name string
	Cfg  engine.FilterConfig
}

var parityFilters = []parityFilter{
	{"all-on", engine.DefaultFilterConfig()},
	{"quality-off", engine.FilterConfig{Quality: false, Audio: true, TrueHD: true, TrueHDAtmos: true, DTSX: true, DTSHDMA: true}},
	{"audio-off", engine.FilterConfig{Quality: true, MAWebDL: true, PlayWebDL: true, Audio: false}},
	{"both-off", engine.FilterConfig{}},
	{"ma-only", engine.FilterConfig{Quality: true, MAWebDL: true, Audio: true, TrueHD: true, TrueHDAtmos: true, DTSX: true, DTSHDMA: true}},
	{"play-dtsx-only", engine.FilterConfig{Quality: true, PlayWebDL: true, Audio: true, DTSX: true}},
	{"atmos-only", engine.FilterConfig{Quality: true, MAWebDL: true, PlayWebDL: true, Audio: true, TrueHDAtmos: true}},
	{"truehd-no-atmos", engine.FilterConfig{Quality: true, MAWebDL: true, PlayWebDL: true, Audio: true, TrueHD: true}},
	{"nothing-accepted", engine.FilterConfig{Quality: true, Audio: true}},
}

// decoyFor returns a global filter config that disagrees with fc, so a
// rule-scoped path reading the globals by mistake gives other tags.
func decoyFor(fc engine.FilterConfig) engine.FilterConfig {
	if fc == (engine.FilterConfig{}) {
		return engine.FilterConfig{Quality: true, Audio: true}
	}
	return engine.FilterConfig{}
}

// ---------------------------------------------------------------------
// Fake Radarr serving the whole library
// ---------------------------------------------------------------------

type parityArr struct {
	server *httptest.Server
	mu     sync.Mutex
	items  []arr.Item
	tags   []arr.TagDetail
	nextID int
	// edits["add:flux"] = set of movie IDs the editor was asked to tag.
	edits map[string]map[int]bool
	// fileReadFails makes GET /api/v3/moviefile/{id} answer 500.
	fileReadFails bool
}

// newParityArr serves parityLibrary through newFakeLibrary.
func newParityArr(t *testing.T, labels []string, preTag bool) *parityArr {
	t.Helper()
	var items []arr.Item
	for _, m := range parityLibrary {
		it := arr.Item{ID: m.ID, TmdbID: m.Tmdb, Title: "Movie " + strconv.Itoa(m.ID)}
		if !m.NoFile {
			it.MovieFile = &arr.MovieFile{ID: 100 + m.ID, RelativePath: m.Rel, SceneName: m.Scene, ReleaseGroup: m.RG}
		}
		items = append(items, it)
	}
	return newFakeLibrary(t, items, labels, preTag)
}

// newFakeLibrary serves items as a Radarr library. Every label is
// created up front; with preTag every movie that has a file carries
// all of them, which is the "fully tagged" starting state.
func newFakeLibrary(t *testing.T, items []arr.Item, labels []string, preTag bool) *parityArr {
	t.Helper()
	f := &parityArr{edits: map[string]map[int]bool{}}
	var allIDs []int
	for _, l := range labels {
		f.nextID++
		f.tags = append(f.tags, arr.TagDetail{ID: f.nextID, Label: l})
		allIDs = append(allIDs, f.nextID)
	}
	for _, it := range items {
		it.Tags = []int{}
		if preTag && it.MovieFile != nil {
			it.Tags = append([]int(nil), allIDs...)
		}
		f.items = append(f.items, it)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/tag/detail", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		writeJSONTest(w, f.tags)
	})
	mux.HandleFunc("/api/v3/tag", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPost {
			var body struct {
				Label string `json:"label"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.nextID++
			f.tags = append(f.tags, arr.TagDetail{ID: f.nextID, Label: body.Label})
			writeJSONTest(w, arr.Tag{ID: f.nextID, Label: body.Label})
			return
		}
		out := make([]arr.Tag, 0, len(f.tags))
		for _, t := range f.tags {
			out = append(out, arr.Tag{ID: t.ID, Label: t.Label})
		}
		writeJSONTest(w, out)
	})
	mux.HandleFunc("/api/v3/movie", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if q := r.URL.Query().Get("tmdbId"); q != "" {
			out := []arr.Item{}
			for _, it := range f.items {
				if strconv.Itoa(it.TmdbID) == q {
					out = append(out, it)
				}
			}
			writeJSONTest(w, out)
			return
		}
		writeJSONTest(w, f.items)
	})
	mux.HandleFunc("/api/v3/movie/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/editor") {
			var body struct {
				MovieIDs  []int  `json:"movieIds"`
				Tags      []int  `json:"tags"`
				ApplyTags string `json:"applyTags"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			for _, tid := range body.Tags {
				key := body.ApplyTags + ":" + f.labelOf(tid)
				if f.edits[key] == nil {
					f.edits[key] = map[int]bool{}
				}
				for _, id := range body.MovieIDs {
					f.edits[key][id] = true
				}
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		id, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/v3/movie/"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		for _, it := range f.items {
			if it.ID == id {
				writeJSONTest(w, it)
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/api/v3/moviefile/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.fileReadFails {
			http.Error(w, "unavailable", http.StatusInternalServerError)
			return
		}
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/api/v3/moviefile/"))
		for _, it := range f.items {
			if it.MovieFile != nil && it.MovieFile.ID == id {
				writeJSONTest(w, it.MovieFile)
				return
			}
		}
		http.NotFound(w, r)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *parityArr) labelOf(id int) string {
	for _, t := range f.tags {
		if t.ID == id {
			return t.Label
		}
	}
	return "#" + strconv.Itoa(id)
}

func writeJSONTest(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ---------------------------------------------------------------------
// Server + config plumbing
// ---------------------------------------------------------------------

func newParityServer(t *testing.T, f *parityArr, globalFilters engine.FilterConfig) *Server {
	t.Helper()
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "radarr-1", Type: "radarr", Name: "Radarr", URL: f.server.URL, APIKey: "test-key"}}
		c.ReleaseGroups = append([]core.ReleaseGroup(nil), parityGroups...)
		c.Filters.Radarr = globalFilters
		c.Filters.Sonarr = globalFilters
	}); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	return &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
}

// tagSet is movie ID → sorted tags the path decided the movie should carry.
type tagSet map[int][]string

func (ts tagSet) add(id int, tag string) {
	ts[id] = append(ts[id], tag)
	sort.Strings(ts[id])
}

// only keeps the given tags, dropping movies left with none.
func (ts tagSet) only(keep map[string]bool) tagSet {
	out := tagSet{}
	for id, tags := range ts {
		for _, t := range tags {
			if keep[t] {
				out.add(id, t)
			}
		}
	}
	return out
}

func subsetTags() map[string]bool {
	in := map[string]bool{}
	for _, id := range paritySubset {
		for _, g := range parityGroups {
			if g.ID == id && g.Enabled {
				in[g.Tag] = true
			}
		}
	}
	return in
}

func allGroupLabels() []string {
	var out []string
	for _, g := range parityGroups {
		out = append(out, g.Tag)
	}
	return out
}

func desiredFromScan(t *testing.T, resp *scanResponse) tagSet {
	t.Helper()
	out := tagSet{}
	for _, it := range resp.Items {
		for _, d := range it.Decisions {
			if d.ShouldHave {
				out.add(it.ID, d.GroupTag)
			}
		}
	}
	return out
}

func postScanRun(t *testing.T, s *Server, req scanRunRequest) *scanResponse {
	t.Helper()
	body, _ := json.Marshal(req)
	rec := httptest.NewRecorder()
	s.handleScanRun(rec, httptest.NewRequest(http.MethodPost, "/api/scan/run", strings.NewReader(string(body))))
	if rec.Code != 200 {
		t.Fatalf("scan run %+v: HTTP %d: %s", req, rec.Code, rec.Body.String())
	}
	var resp scanResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode scan response: %v", err)
	}
	return &resp
}

func runParitySchedule(t *testing.T, s *Server, job core.ScheduledJob) *scanResponse {
	t.Helper()
	sum, err := newSchedulerRunner(s).RunSchedule(context.Background(), job)
	if err != nil {
		t.Fatalf("schedule %s: %v", job.ID, err)
	}
	var resp *scanResponse
	switch v := sum.Result.(type) {
	case *scanResponse:
		resp = v
	case combinedScheduleResult:
		resp = v.Tag
	case *combinedScheduleResult:
		resp = v.Tag
	}
	if resp == nil {
		t.Fatalf("schedule %s: no tag result in %T (summary %q)", job.ID, sum.Result, sum.Summary)
	}
	return resp
}

func fireTagWebhook(t *testing.T, s *Server, f *parityArr, rule *core.WebhookRule, m parityMovie) functionResult {
	t.Helper()
	payload := map[string]any{
		"eventType":          "Download",
		"downloadClientType": "qBittorrent",
		"movie":              map[string]any{"id": m.ID, "tmdbId": m.Tmdb, "title": "Movie " + strconv.Itoa(m.ID)},
		"movieFile":          map[string]any{"id": 100 + m.ID, "relativePath": m.Rel, "sceneName": m.Scene, "releaseGroup": m.RG},
	}
	body, _ := json.Marshal(payload)
	f.mu.Lock()
	tags := append([]arr.TagDetail(nil), f.tags...)
	f.mu.Unlock()
	env := &connectEventEnvelope{EventType: string(core.WebhookEventDownload)}
	res := s.dispatchTagReleaseGroups(context.Background(), rule, s.App.Config.Get(), tags, env, body)
	if !res.OK {
		t.Fatalf("webhook movie %d: %s (%v)", m.ID, res.Summary, res.Err)
	}
	return res
}

func tagDetailOf(res functionResult) TagDetail {
	if td, ok := res.Detail.(TagDetail); ok {
		return td
	}
	return TagDetail{}
}

// ---------------------------------------------------------------------
// Golden
// ---------------------------------------------------------------------

func parityGoldenPath(name string) string {
	return filepath.Join("testdata", "parity", name)
}

// checkGolden compares got (filter name → tagSet) with the golden
// file, or rewrites it under -update-parity-golden.
func checkGolden(t *testing.T, file string, got map[string]tagSet) {
	t.Helper()
	path := parityGoldenPath(file)
	// JSON object keys must be strings; keep movie IDs readable.
	enc := map[string]map[string][]string{}
	for fname, ts := range got {
		enc[fname] = map[string][]string{}
		for id, tags := range ts {
			enc[fname][strconv.Itoa(id)] = tags
		}
	}
	if *updateParityGolden {
		data, _ := json.MarshalIndent(enc, "", "  ")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s", path)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update-parity-golden to create it)", path, err)
	}
	var want map[string]map[string][]string
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatalf("parse golden %s: %v", path, err)
	}
	for _, pf := range parityFilters {
		if !reflect.DeepEqual(nonNil(enc[pf.Name]), nonNil(want[pf.Name])) {
			t.Errorf("golden %s, filters %q:\n got  %v\n want %v", file, pf.Name, enc[pf.Name], want[pf.Name])
		}
	}
}

func nonNil(m map[string][]string) map[string][]string {
	if m == nil {
		return map[string][]string{}
	}
	return m
}

func assertSame(t *testing.T, path, filter string, got, want tagSet) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s, filters %q: differs from Library scan\n got  %v\n want %v", path, filter, got, want)
	}
}

// ---------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------

// TestTagParity_ReleaseGroups runs per-group tagging through every
// entry point and requires the same answer everywhere.
func TestTagParity_ReleaseGroups(t *testing.T) {
	labels := allGroupLabels()
	golden := map[string]tagSet{}
	subset := subsetTags()

	for _, pf := range parityFilters {
		pf := pf
		decoy := decoyFor(pf.Cfg)

		// A. Library scan, global filters, all groups. The reference.
		f := newParityArr(t, labels, false)
		s := newParityServer(t, f, pf.Cfg)
		ref := desiredFromScan(t, postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "preview", Action: "tag"}))
		golden[pf.Name] = ref
		refSubset := ref.only(subset)

		for id, tags := range ref {
			for _, tag := range tags {
				if tag == "cinephiles" || tag == "flux-tv" {
					t.Errorf("filters %q: movie %d got %q from a disabled or other-Arr group", pf.Name, id, tag)
				}
			}
		}

		// B. Library scan apply writes exactly what the preview said.
		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, pf.Cfg)
		postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "apply", Action: "tag"})
		applied := tagSet{}
		for key, ids := range f.edits {
			if !strings.HasPrefix(key, "add:") {
				t.Errorf("filters %q: apply on a clean library sent %q", pf.Name, key)
				continue
			}
			for id := range ids {
				applied.add(id, strings.TrimPrefix(key, "add:"))
			}
		}
		assertSame(t, "Library scan apply", pf.Name, applied, ref)

		// C. Quick fix-all / Run-now: overlay filters + group subset.
		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, decoy)
		got := desiredFromScan(t, postScanRun(t, s, scanRunRequest{
			InstanceID: "radarr-1", Mode: "preview", Action: "tag",
			OverlayFilters: &pf.Cfg, OverlayReleaseGroupIDs: paritySubset,
		}))
		assertSame(t, "Quick fix-all overlay", pf.Name, got, refSubset)

		// D. Scheduled Tag rule with its own snapshot.
		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, decoy)
		fc := pf.Cfg
		got = desiredFromScan(t, runParitySchedule(t, s, core.ScheduledJob{
			ID: "job-tag", Mode: core.JobModeTag, InstanceID: "radarr-1",
			Filters: &fc, ReleaseGroupIDs: paritySubset,
			Options: core.JobOptions{RunMode: "preview"},
		}))
		assertSame(t, "Scheduled Tag", pf.Name, got, refSubset)

		// E. Combined schedule with a Tag phase.
		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, decoy)
		got = desiredFromScan(t, runParitySchedule(t, s, core.ScheduledJob{
			ID: "job-combined", Mode: core.JobModeCombined, InstanceID: "radarr-1",
			Filters: &fc, ReleaseGroupIDs: paritySubset,
			Options: core.JobOptions{RunMode: "preview", CombinedModes: []core.JobMode{core.JobModeTag}},
		}))
		assertSame(t, "Combined schedule", pf.Name, got, refSubset)

		// F. Webhook with a rule snapshot, from a clean library: the
		// added tags are the desired set.
		rule := &core.WebhookRule{
			ID: "rule-1", InstanceID: "radarr-1", AppType: "radarr",
			Functions: []core.WebhookFunction{core.WebhookFnTagReleaseGroups},
			Filters:   &fc, ReleaseGroupIDs: paritySubset,
		}
		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, decoy)
		got = tagSet{}
		for _, m := range parityLibrary {
			if m.NoFile {
				continue
			}
			for _, tag := range tagDetailOf(fireTagWebhook(t, s, f, rule, m)).Added {
				got.add(m.ID, tag)
			}
		}
		assertSame(t, "Webhook (clean start)", pf.Name, got, refSubset)

		// F2. Same rule from a fully tagged library: what is left after
		// the removals is the desired set, and tags outside the rule's
		// groups are never touched.
		f = newParityArr(t, labels, true)
		s = newParityServer(t, f, decoy)
		got = tagSet{}
		for _, m := range parityLibrary {
			if m.NoFile {
				continue
			}
			td := tagDetailOf(fireTagWebhook(t, s, f, rule, m))
			removed := map[string]bool{}
			for _, tag := range td.Removed {
				removed[tag] = true
				if !subset[tag] {
					t.Errorf("filters %q: webhook removed %q from movie %d, which the rule does not manage", pf.Name, tag, m.ID)
				}
			}
			if len(td.Added) > 0 {
				t.Errorf("filters %q: webhook added %v to fully tagged movie %d", pf.Name, td.Added, m.ID)
			}
			for tag := range subset {
				if !removed[tag] {
					got.add(m.ID, tag)
				}
			}
		}
		assertSame(t, "Webhook (tagged start)", pf.Name, got, refSubset)

		// G. Webhook rule without snapshots falls back to the globals
		// and every enabled group, like the Library scan.
		legacy := &core.WebhookRule{
			ID: "rule-legacy", InstanceID: "radarr-1", AppType: "radarr",
			Functions: []core.WebhookFunction{core.WebhookFnTagReleaseGroups},
		}
		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, pf.Cfg)
		got = tagSet{}
		for _, m := range parityLibrary {
			if m.NoFile {
				continue
			}
			for _, tag := range tagDetailOf(fireTagWebhook(t, s, f, legacy, m)).Added {
				got.add(m.ID, tag)
			}
		}
		assertSame(t, "Webhook (global fallback)", pf.Name, got, ref)
	}

	checkGolden(t, "release_groups.json", golden)
}

// TestTagParity_FilterOnly does the same for filter-only mode, where
// one tag marks every file that passes the quality and audio filters
// and the release group is ignored.
func TestTagParity_FilterOnly(t *testing.T) {
	labels := append(allGroupLabels(), parityFilterOnlyTag)
	golden := map[string]tagSet{}

	for _, pf := range parityFilters {
		pf := pf
		fc := pf.Cfg
		decoy := decoyFor(pf.Cfg)

		f := newParityArr(t, labels, false)
		s := newParityServer(t, f, pf.Cfg)
		ref := desiredFromScan(t, postScanRun(t, s, scanRunRequest{
			InstanceID: "radarr-1", Mode: "preview", Action: "tag",
			TagSource: "filter-only", FilterOnlyTag: parityFilterOnlyTag,
		}))
		golden[pf.Name] = ref

		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, decoy)
		got := desiredFromScan(t, postScanRun(t, s, scanRunRequest{
			InstanceID: "radarr-1", Mode: "preview", Action: "tag",
			TagSource: "filter-only", FilterOnlyTag: parityFilterOnlyTag,
			OverlayFilters: &fc,
		}))
		assertSame(t, "Quick fix-all overlay (filter-only)", pf.Name, got, ref)

		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, decoy)
		got = desiredFromScan(t, runParitySchedule(t, s, core.ScheduledJob{
			ID: "job-fo", Mode: core.JobModeTag, InstanceID: "radarr-1", Filters: &fc,
			Options: core.JobOptions{RunMode: "preview", TagSource: "filter-only", FilterOnlyTag: parityFilterOnlyTag},
		}))
		assertSame(t, "Scheduled Tag (filter-only)", pf.Name, got, ref)

		rule := &core.WebhookRule{
			ID: "rule-fo", InstanceID: "radarr-1", AppType: "radarr",
			Functions: []core.WebhookFunction{core.WebhookFnTagReleaseGroups},
			Filters:   &fc, TagSource: "filter-only", FilterOnlyTag: parityFilterOnlyTag,
		}
		f = newParityArr(t, labels, false)
		s = newParityServer(t, f, decoy)
		got = tagSet{}
		for _, m := range parityLibrary {
			if m.NoFile {
				continue
			}
			for _, tag := range tagDetailOf(fireTagWebhook(t, s, f, rule, m)).Added {
				got.add(m.ID, tag)
			}
		}
		assertSame(t, "Webhook (filter-only)", pf.Name, got, ref)
	}

	checkGolden(t, "filter_only.json", golden)
}

// TestTagParity_GoldenSanity pins a handful of verdicts by hand, so
// the golden file cannot quietly record a wrong answer.
func TestTagParity_GoldenSanity(t *testing.T) {
	data, err := os.ReadFile(parityGoldenPath("release_groups.json"))
	if err != nil {
		t.Skip("golden not generated yet")
	}
	var g map[string]map[string][]string
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		filter, movie string
		want          []string
		why           string
	}{
		{"all-on", "1", []string{"flux"}, "MA WEB-DL + TrueHD Atmos passes both filters"},
		{"all-on", "2", []string{"flux"}, "Play WEB-DL + DTS-X passes both filters"},
		{"all-on", "3", nil, "AMZN + DD+ fails quality and audio"},
		{"all-on", "4", nil, "MA with lossy DD+ fails audio"},
		{"all-on", "6", nil, "Upmix is rejected even with DTS-HD MA"},
		{"all-on", "7", []string{"flux"}, "group found in sceneName only"},
		{"all-on", "8", []string{"flux"}, "group found in relativePath only"},
		{"all-on", "9", []string{"ntb"}, "simple mode ignores the filters"},
		{"all-on", "11", nil, "FLUXUS is not FLUX"},
		{"all-on", "12", nil, "disabled group never tags"},
		{"all-on", "13", nil, "no file, no tag"},
		{"all-on", "16", nil, "AMZN fails quality even with TrueHD Atmos"},
		{"quality-off", "16", []string{"flux"}, "quality off lets AMZN through on lossless audio"},
		{"quality-off", "3", nil, "quality off still needs lossless audio"},
		{"audio-off", "4", []string{"flux"}, "audio off lets MA with DD+ through"},
		{"both-off", "3", []string{"flux"}, "both filters off tags every match"},
		{"both-off", "11", nil, "word boundary still applies with filters off"},
		{"atmos-only", "5", nil, "TrueHD without Atmos is not accepted when only Atmos is ticked"},
		{"truehd-no-atmos", "1", nil, "TrueHD Atmos is not accepted when only plain TrueHD is ticked"},
		{"truehd-no-atmos", "5", []string{"flux"}, "plain TrueHD accepted"},
		{"play-dtsx-only", "1", nil, "MA is not accepted when only Play is ticked"},
		{"play-dtsx-only", "2", []string{"flux"}, "Play + DTS-X accepted"},
		{"nothing-accepted", "1", nil, "no source ticked means nothing passes the quality filter"},
		{"nothing-accepted", "9", []string{"ntb"}, "simple mode still tags"},
	}
	for _, c := range cases {
		got := g[c.filter][c.movie]
		if !reflect.DeepEqual(got, c.want) && !(len(got) == 0 && len(c.want) == 0) {
			t.Errorf("filters %q movie %s: got %v, want %v (%s)", c.filter, c.movie, got, c.want, c.why)
		}
	}
}
