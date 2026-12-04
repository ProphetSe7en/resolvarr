package api

// Grab Rename behaviour lock.
//
// Grab Rename runs on one path only (the Grab webhook), so there is no
// second path to compare with. Instead this pins what it decides today:
// a corpus of torrent names and indexer release names runs through
// dispatchGrabRename for one rule per trigger, plus all triggers at
// once, against a fake qBittorrent. Every outcome (renamed to what,
// which triggers fired, which tokens were recovered, or why it skipped)
// is compared with testdata/parity/grab_rename.json.
//
// The rules are saved to disk and read back through a fresh config
// store before use, so a field that does not survive saving shows up
// as a changed outcome.
//
// On top of the golden, a few rules are written out by hand: a torrent
// named like its release is never renamed, each trigger renames the
// case built for it, and the all-triggers rule fires exactly the union
// of the single-trigger rules.
//
// Regenerate after an intended change:
//
//	go test ./internal/api/ -run GrabRenameParity -update-parity-golden

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"resolvarr/internal/core"
)

// grCase is one Grab event: the name qBittorrent shows for the torrent,
// the indexer's release name and the group Radarr/Sonarr parsed from it.
type grCase struct {
	Name    string
	Torrent string
	Grab    string
	RG      string
}

var grCorpus = []grCase{
	{"clean", "Movie.Title.2024.2160p.MA.WEB-DL.DDP5.1.Atmos.DV.HDR10Plus.H.265-FLUX", "Movie.Title.2024.2160p.MA.WEB-DL.DDP5.1.Atmos.DV.HDR10Plus.H.265-FLUX", "FLUX"},
	{"clean-spaces", "Movie Title 2024 1080p BluRay DTS-HD MA 5.1 x264-GRP", "Movie Title 2024 1080p BluRay DTS-HD MA 5.1 x264-GRP", "GRP"},
	{"missing-group", "Movie.Title.2024.1080p.WEB-DL.DDP5.1.H.264", "Movie.Title.2024.1080p.WEB-DL.DDP5.1.H.264-NTb", "NTb"},
	{"stripped-tokens", "Movie Title 2024 2160p WEB H265-GRP", "Movie.Title.2024.2160p.AMZN.WEB-DL.DDP5.1.Atmos.HDR10Plus.H.265-GRP", "GRP"},
	{"movie-version", "Movie.Title.1999.1080p.BluRay.x264-GRP", "Movie.Title.1999.Directors.Cut.Remastered.1080p.BluRay.x264-GRP", "GRP"},
	{"audio", "Movie.Title.2019.2160p.UHD.BluRay.x265-GRP", "Movie.Title.2019.2160p.UHD.BluRay.TrueHD.7.1.Atmos.x265-GRP", "GRP"},
	{"hdr", "Movie.Title.2022.2160p.WEB-DL.H.265-GRP", "Movie.Title.2022.2160p.WEB-DL.DV.HDR10Plus.H.265-GRP", "GRP"},
	{"language", "Movie.Title.2020.1080p.BluRay.x264-GRP", "Movie.Title.2020.MULTi.1080p.BluRay.x264-GRP", "GRP"},
	{"multi-subs-not-language", "Movie.Title.2020.1080p.BluRay.x264-GRP", "Movie.Title.2020.Multi-Subs.1080p.BluRay.x264-GRP", "GRP"},
	{"scene-unknown-group", "Movie.Title.2021.1080p.WEB.h264-GRP", "Movie.Title.2021.1080p.NF.WEB-DL.DDP5.1.H.264-GRP", "GRP"},
	{"scene-known-group", "Movie.Title.2021.1080p.WEB.h264-CAKES", "Movie.Title.2021.1080p.WEB.h264-CAKES", "CAKES"},
	{"foreign-bracket", "[测试名].Movie.Title.2020.1080p.WEB-DL-RG", "Movie.Title.2020.1080p.WEB-DL-RG", "RG"},
	{"duplicate-year", "Movie.2026.2026.1080p.AMZN.WEB-DL-KyoGo", "Movie.2026.2026.1080p.AMZN.WEB-DL-KyoGo", "KyoGo"},
	{"year-in-title-not-duplicate", "Movie.2049.2017.2160p.WEB-DL-FLUX", "Movie.2049.2017.2160p.WEB-DL-FLUX", "FLUX"},
	{"file-extension", "Movie.Title.2024.2160p.MA.WEB-DL-FLUX.mkv", "Movie.Title.2024.2160p.MA.WEB-DL-FLUX", "FLUX"},
	{"year-mismatch", "Movie.Title.1989.2160p.WEB-DL-GRP", "Movie.Title.1988.2160p.WEB-DL-GRP", "GRP"},
	{"custom-token", "Movie.Title.2018.2160p.BluRay.x265-GRP", "Movie.Title.2018.Hybrid.2160p.BluRay.x265-GRP", "GRP"},
	{"group-misparsed", "Movie Title (2010) 1080p BluRay x265", "Movie Title (2010) 1080p BluRay x265 - RG", ""},
	{"blocklisted-group", "Movie.Title.2024.1080p.WEB-DL", "Movie.Title.2024.1080p.WEB-DL-BADGRP", "BADGRP"},
}

// grRules: one rule per trigger, then all triggers together (without
// Always, so the union check below means something), then Always.
// Every rule carries the same blocklist and qBit instance.
var grRules = []struct {
	Name string
	Set  func(c *core.GrabRenameCriteria)
}{
	{"missing-group", func(c *core.GrabRenameCriteria) { c.TriggerOnMissingReleaseGroup = true }},
	{"movie-version", func(c *core.GrabRenameCriteria) { c.TriggerOnMovieVersionMismatch = true }},
	{"source", func(c *core.GrabRenameCriteria) { c.TriggerOnSourceMismatch = true }},
	{"audio", func(c *core.GrabRenameCriteria) { c.TriggerOnAudioMismatch = true }},
	{"hdr", func(c *core.GrabRenameCriteria) { c.TriggerOnHdrMismatch = true }},
	{"language", func(c *core.GrabRenameCriteria) { c.TriggerOnLanguageMismatch = true }},
	{"scene", func(c *core.GrabRenameCriteria) { c.TriggerOnSceneMismatch = true }},
	{"bad-naming", func(c *core.GrabRenameCriteria) { c.TriggerOnBadNaming = true }},
	{"file-extension", func(c *core.GrabRenameCriteria) { c.TriggerOnFileExtension = true }},
	{"year-mismatch", func(c *core.GrabRenameCriteria) { c.TriggerOnYearMismatch = true }},
	{"custom", func(c *core.GrabRenameCriteria) { c.CustomTokens = grCustomTokens }},
	{"all-triggers", func(c *core.GrabRenameCriteria) {
		c.TriggerOnMissingReleaseGroup = true
		c.TriggerOnMovieVersionMismatch = true
		c.TriggerOnSourceMismatch = true
		c.TriggerOnAudioMismatch = true
		c.TriggerOnHdrMismatch = true
		c.TriggerOnLanguageMismatch = true
		c.TriggerOnSceneMismatch = true
		c.TriggerOnBadNaming = true
		c.TriggerOnFileExtension = true
		c.TriggerOnYearMismatch = true
		c.CustomTokens = grCustomTokens
	}},
	{"always", func(c *core.GrabRenameCriteria) { c.TriggerAlways = true }},
	{"always-and-file-extension", func(c *core.GrabRenameCriteria) {
		c.TriggerAlways = true
		c.TriggerOnFileExtension = true
	}},
}

var grCustomTokens = []core.GrabRenameCustomToken{{Label: "Hybrid", Regex: `\bhybrid\b`}}

// grMustRename: the case built for each trigger, which that trigger's
// rule alone must rename.
var grMustRename = map[string]string{
	"missing-group":  "missing-group",
	"movie-version":  "movie-version",
	"source":         "stripped-tokens",
	"audio":          "audio",
	"hdr":            "hdr",
	"language":       "language",
	"scene":          "scene-unknown-group",
	"bad-naming":     "foreign-bracket",
	"file-extension": "file-extension",
	"year-mismatch":  "year-mismatch",
	"custom":         "custom-token",
}

// grOutcome is what one Grab event did.
type grOutcome struct {
	Result    string   `json:"result"` // renamed | skipped | error
	To        string   `json:"to,omitempty"`
	Summary   string   `json:"summary,omitempty"` // skips only; renames are described by the fields
	Triggers  []string `json:"triggers,omitempty"`
	Group     string   `json:"groupRecovered,omitempty"`
	Tokens    []string `json:"tokensRecovered,omitempty"`
	Cleanup   []string `json:"nameCleanup,omitempty"`
	InPlace   bool     `json:"cleanedInPlace,omitempty"`
	FileMoves []string `json:"fileMoves,omitempty"` // files mode: "old -> new"
}

// grQbit is a fake qBittorrent holding one torrent per hash.
type grQbit struct {
	mu      sync.Mutex
	srv     *httptest.Server
	names   map[string]string   // hash → display name
	files   map[string][]string // hash → file paths
	renames map[string]string   // hash → new display name
	moves   map[string][]string // hash → "old -> new"
}

func newGrQbit(t *testing.T) *grQbit {
	t.Helper()
	q := &grQbit{names: map[string]string{}, files: map[string][]string{}, renames: map[string]string{}, moves: map[string][]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		q.mu.Lock()
		defer q.mu.Unlock()
		hash := r.URL.Query().Get("hashes")
		out := []map[string]string{}
		if n, ok := q.names[hash]; ok {
			out = append(out, map[string]string{"hash": hash, "name": n})
		}
		writeJSONTest(w, out)
	})
	mux.HandleFunc("/api/v2/torrents/files", func(w http.ResponseWriter, r *http.Request) {
		q.mu.Lock()
		defer q.mu.Unlock()
		out := []map[string]any{}
		for i, f := range q.files[r.URL.Query().Get("hash")] {
			out = append(out, map[string]any{"index": i, "name": f, "size": 1})
		}
		writeJSONTest(w, out)
	})
	mux.HandleFunc("/api/v2/torrents/rename", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q.mu.Lock()
		q.renames[r.Form.Get("hash")] = r.Form.Get("name")
		q.mu.Unlock()
	})
	mux.HandleFunc("/api/v2/torrents/renameFile", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q.mu.Lock()
		h := r.Form.Get("hash")
		q.moves[h] = append(q.moves[h], r.Form.Get("oldPath")+" -> "+r.Form.Get("newPath"))
		q.mu.Unlock()
	})
	q.srv = httptest.NewServer(mux)
	t.Cleanup(q.srv.Close)
	return q
}

// grServer saves the rules to disk and returns a server whose config
// was read back from that file by a second store.
func grServer(t *testing.T, q *grQbit, appType string, rules map[string]*core.GrabRenameCriteria) (*Server, map[string]*core.WebhookRule) {
	t.Helper()
	dir := t.TempDir()
	store := core.NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	names := make([]string, 0, len(rules))
	for n := range rules {
		names = append(names, n)
	}
	sort.Strings(names)
	if err := store.Update(func(c *core.Config) {
		c.QbitInstances = []core.QbitInstance{{ID: "q1", Name: "qBit", URL: q.srv.URL}}
		for _, n := range names {
			if apiErr := validateGrabRenameCriteria(rules[n], appType); apiErr != nil {
				t.Fatalf("rule %s does not pass validation: %v", n, apiErr.Message)
			}
			c.WebhookRules = append(c.WebhookRules, core.WebhookRule{
				ID: "rule-" + n, Name: n, AppType: appType, Enabled: true,
				Functions:  []core.WebhookFunction{core.WebhookFnGrabRename},
				GrabRename: rules[n],
			})
		}
	}); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	reread := core.NewConfigStore(dir)
	if err := reread.Load(); err != nil {
		t.Fatalf("reload: %v", err)
	}
	byName := map[string]*core.WebhookRule{}
	cfg := reread.Get()
	for i := range cfg.WebhookRules {
		r := cfg.WebhookRules[i]
		byName[r.Name] = &r
	}
	if len(byName) != len(rules) {
		t.Fatalf("saved %d rules, read back %d", len(rules), len(byName))
	}
	for n, want := range rules {
		if got := byName[n].GrabRename; !reflect.DeepEqual(got, want) {
			t.Errorf("rule %s changed on save:\n got %+v\nwant %+v", n, got, want)
		}
	}
	return &Server{App: &core.App{Config: reread, HTTPClient: http.DefaultClient}}, byName
}

func grCriteria(set func(c *core.GrabRenameCriteria), target string) *core.GrabRenameCriteria {
	c := &core.GrabRenameCriteria{QbitInstanceID: "q1", GroupBlocklist: []string{"BADGRP"}, RenameTarget: target}
	set(c)
	return c
}

// grFire sends one Grab event for torrent hash and reads back what qBit
// was asked to do.
func grFire(t *testing.T, s *Server, q *grQbit, rule *core.WebhookRule, hash, grab, rg, appType string) grOutcome {
	t.Helper()
	payload := map[string]any{
		"eventType":          "Grab",
		"downloadId":         hash,
		"downloadClientType": "qBittorrent",
		"release":            map[string]any{"releaseTitle": grab, "releaseGroup": rg},
	}
	if appType == "sonarr" {
		payload["series"] = map[string]any{"id": 1, "title": "Show"}
	} else {
		payload["movie"] = map[string]any{"id": 1, "title": "Movie"}
	}
	body, _ := json.Marshal(payload)
	env := &connectEventEnvelope{EventType: string(core.WebhookEventGrab)}
	res := s.dispatchGrabRename(context.Background(), rule, s.App.Config.Get(), env, body)

	q.mu.Lock()
	renamed, didRename := q.renames[hash]
	moves := append([]string(nil), q.moves[hash]...)
	q.mu.Unlock()

	out := grOutcome{Result: "skipped"}
	switch {
	case !res.OK:
		out.Result = "error"
		out.Summary = res.Summary
	case res.Changed:
		out.Result = "renamed"
	default:
		out.Summary = res.Summary
	}
	if d, ok := res.Detail.(GrabRenameDetail); ok {
		out.Triggers, out.Group, out.Tokens, out.Cleanup, out.InPlace = d.Triggers, d.GroupRecovered, d.TokensRecovered, d.NameCleanup, d.CleanedInPlace
		if out.Result == "renamed" && len(moves) == 0 {
			out.To = d.To
		}
	}
	// What the function says it did must be what qBit was asked to do.
	if out.Result == "renamed" && len(moves) == 0 && (!didRename || renamed != out.To) {
		t.Errorf("%s/%s: reported rename to %q, qBit got %q", rule.Name, hash, out.To, renamed)
	}
	if out.Result != "renamed" && (didRename || len(moves) > 0) {
		t.Errorf("%s/%s: reported %s but qBit was asked to rename", rule.Name, hash, out.Result)
	}
	out.FileMoves = moves
	return out
}

func TestGrabRenameParity_Torrent(t *testing.T) {
	q := newGrQbit(t)
	rules := map[string]*core.GrabRenameCriteria{}
	for _, r := range grRules {
		rules[r.Name] = grCriteria(r.Set, "")
	}
	s, byName := grServer(t, q, "radarr", rules)

	got := map[string]map[string]grOutcome{}
	for _, r := range grRules {
		got[r.Name] = map[string]grOutcome{}
		for _, c := range grCorpus {
			hash := r.Name + "-" + c.Name
			q.mu.Lock()
			q.names[hash] = c.Torrent
			q.mu.Unlock()
			got[r.Name][c.Name] = grFire(t, s, q, byName[r.Name], hash, c.Grab, c.RG, "radarr")
		}
	}

	// A torrent already named like its release is never renamed.
	for _, r := range grRules {
		for _, cname := range []string{"clean", "clean-spaces", "year-in-title-not-duplicate", "scene-known-group"} {
			if o := got[r.Name][cname]; o.Result != "skipped" {
				t.Errorf("rule %s renamed %s: %+v", r.Name, cname, o)
			}
		}
		if o := got[r.Name]["blocklisted-group"]; o.Result != "skipped" || !strings.Contains(o.Summary, "blocklist") {
			t.Errorf("rule %s did not skip the blocklisted group: %+v", r.Name, o)
		}
	}
	// Each trigger renames the case built for it, and the case for
	// Multi-Subs is not taken as a language.
	for rule, cname := range grMustRename {
		if o := got[rule][cname]; o.Result != "renamed" {
			t.Errorf("rule %s did not rename %s: %+v", rule, cname, o)
		}
	}
	if o := got["language"]["multi-subs-not-language"]; o.Result != "skipped" {
		t.Errorf("Multi-Subs counted as MULTi: %+v", o)
	}
	// Triggers are OR'd: the all-triggers rule fires exactly the triggers
	// the single rules fire, and renames whenever any of them does.
	for _, c := range grCorpus {
		var union []string
		anyRename := false
		for rule := range grMustRename {
			o := got[rule][c.Name]
			union = append(union, o.Triggers...)
			anyRename = anyRename || o.Result == "renamed"
		}
		sort.Strings(union)
		all := got["all-triggers"][c.Name]
		mine := append([]string(nil), all.Triggers...)
		sort.Strings(mine)
		if anyRename != (all.Result == "renamed") || (anyRename && !reflect.DeepEqual(union, mine)) {
			t.Errorf("%s: all-triggers %+v, single rules fired %v (any rename %v)", c.Name, all, union, anyRename)
		}
	}
	grCheckGolden(t, "grab_rename.json", got)
}

// TestGrabRenameParity_SeasonPackFiles covers the Sonarr "file" target:
// each episode file inside a pack is renamed to the release name with
// its own episode number, other files are left alone.
func TestGrabRenameParity_SeasonPackFiles(t *testing.T) {
	q := newGrQbit(t)
	packs := []struct {
		Name  string
		Grab  string
		RG    string
		Files []string
	}{
		{"stripped-pack", "Show.S01.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP", "GRP", []string{
			"Show.S01.1080p.WEB.h264-GRP/show.s01e01.1080p.web.h264-grp.mkv",
			"Show.S01.1080p.WEB.h264-GRP/show.s01e02.1080p.web.h264-grp.mkv",
			"Show.S01.1080p.WEB.h264-GRP/show.s01e01.1080p.web.h264-grp.nfo",
			"Show.S01.1080p.WEB.h264-GRP/sample.mkv",
		}},
		{"clean-pack", "Show.S02.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP", "GRP", []string{
			"Show.S02E01.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP.mkv",
			"Show.S02E02.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP.mkv",
		}},
		{"no-season-token", "Show.Complete.1080p.WEB-DL-GRP", "GRP", []string{
			"show.s01e01.1080p.web-grp.mkv",
		}},
	}
	rules := map[string]*core.GrabRenameCriteria{}
	for _, r := range grRules {
		if r.Name == "movie-version" {
			continue // Radarr-only, refused on a Sonarr rule
		}
		c := grCriteria(r.Set, core.GrabRenameTargetFile)
		c.TriggerOnMovieVersionMismatch = false
		rules[r.Name] = c
	}
	s, byName := grServer(t, q, "sonarr", rules)

	got := map[string]map[string]grOutcome{}
	for name := range rules {
		got[name] = map[string]grOutcome{}
		for _, p := range packs {
			hash := name + "-" + p.Name
			q.mu.Lock()
			q.names[hash] = path0(p.Files[0])
			q.files[hash] = p.Files
			q.mu.Unlock()
			got[name][p.Name] = grFire(t, s, q, byName[name], hash, p.Grab, p.RG, "sonarr")
		}
	}
	if o := got["source"]["stripped-pack"]; o.Result != "renamed" || len(o.FileMoves) != 2 {
		t.Errorf("source trigger on a stripped pack: %+v", o)
	}
	// Episode files end in .mkv by design; the file-extension trigger is
	// about the torrent name and must not rename them.
	if o := got["file-extension"]["stripped-pack"]; o.Result != "skipped" {
		t.Errorf("file-extension trigger renamed episode files: %+v", o)
	}
	for name := range rules {
		if o := got[name]["clean-pack"]; o.Result != "skipped" {
			t.Errorf("rule %s renamed files in a clean pack: %+v", name, o)
		}
		for _, mv := range got[name]["stripped-pack"].FileMoves {
			if strings.Contains(mv, ".nfo") || strings.Contains(mv, "sample") {
				t.Errorf("rule %s touched a non-episode file: %s", name, mv)
			}
		}
	}
	grCheckGolden(t, "grab_rename_files.json", got)
}

func path0(p string) string {
	if i := strings.Index(p, "/"); i > 0 {
		return p[:i]
	}
	return p
}

func grCheckGolden(t *testing.T, file string, got map[string]map[string]grOutcome) {
	t.Helper()
	path := parityGoldenPath(file)
	if *updateParityGolden {
		b, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s (run with -update-parity-golden): %v", path, err)
	}
	var want map[string]map[string]grOutcome
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatalf("parse golden: %v", err)
	}
	for rule, cases := range want {
		for c, w := range cases {
			if g := got[rule][c]; !reflect.DeepEqual(g, w) {
				t.Errorf("%s / %s changed:\n got %+v\nwant %+v", rule, c, g, w)
			}
		}
	}
	for rule, cases := range got {
		for c := range cases {
			if _, ok := want[rule][c]; !ok {
				t.Errorf("%s / %s not in golden (run with -update-parity-golden)", rule, c)
			}
		}
	}
}
