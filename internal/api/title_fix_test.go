package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// fakeTitleArr is a fake Radarr/Sonarr for the title fix: items with
// titles, and a parser that maps a name to the item whose cleaned title
// equals the name's cleaned title part, the way the Arrs match titles.
type fakeTitleArr struct {
	mu     sync.Mutex
	series bool
	// years: a movie name only matches with the movie's own year, the
	// way Radarr matches (off by default for the title-only cases).
	years  bool
	items  map[int]arr.ItemTitles
	parses int
}

var cleanTitleRE = regexp.MustCompile(`[^a-z0-9]+`)

func cleanTitle(s string) string { return cleanTitleRE.ReplaceAllString(strings.ToLower(s), "") }

func (f *fakeTitleArr) match(name string) (int, string) {
	end, ok := engine.TitlePartEnd(name, f.series)
	if !ok {
		return 0, ""
	}
	part := name[:end]
	rest := strings.TrimLeft(name[end:], " ._-([")
	for id, it := range f.items {
		if f.years && !strings.HasPrefix(rest, strconv.Itoa(it.Year)) {
			continue
		}
		for _, t := range append([]string{it.Title}, it.Alternates...) {
			if cleanTitle(t) == cleanTitle(part) {
				return id, part
			}
		}
	}
	return 0, part
}

func (f *fakeTitleArr) GetItemTitles(_ context.Context, _ string, id int) (arr.ItemTitles, error) {
	it, ok := f.items[id]
	if !ok {
		return arr.ItemTitles{}, arr.ErrItemNotFound
	}
	return it, nil
}

func (f *fakeTitleArr) ParseTitle(_ context.Context, _ string, title string) (arr.ParseMatch, error) {
	f.mu.Lock()
	f.parses++
	f.mu.Unlock()
	id, part := f.match(title)
	return arr.ParseMatch{ItemID: id, ParsedTitle: part}, nil
}

// handler serves the same fake over HTTP for the full grab-rename path.
func (f *fakeTitleArr) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v3/parse", func(w http.ResponseWriter, r *http.Request) {
		m, _ := f.ParseTitle(r.Context(), "", r.URL.Query().Get("title"))
		out := map[string]any{}
		if f.series {
			if m.ItemID > 0 {
				out["series"] = map[string]any{"id": m.ItemID}
			}
			out["parsedEpisodeInfo"] = map[string]any{"seriesTitle": m.ParsedTitle}
		} else {
			if m.ItemID > 0 {
				out["movie"] = map[string]any{"id": m.ItemID}
			}
			out["parsedMovieInfo"] = map[string]any{"movieTitle": m.ParsedTitle}
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	item := func(w http.ResponseWriter, r *http.Request) {
		var id int
		for _, c := range r.PathValue("id") {
			id = id*10 + int(c-'0')
		}
		it, ok := f.items[id]
		if !ok {
			w.WriteHeader(404)
			return
		}
		alts := []map[string]string{}
		for _, a := range it.Alternates {
			alts = append(alts, map[string]string{"title": a})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "title": it.Title, "year": it.Year, "alternateTitles": alts})
	}
	mux.HandleFunc("/api/v3/movie/{id}", item)
	mux.HandleFunc("/api/v3/series/{id}", item)
	return mux
}

func TestSuggestMatchingName(t *testing.T) {
	movies := &fakeTitleArr{items: map[int]arr.ItemTitles{
		840: {Title: "Varg Veum - Woman in the Fridge", Year: 2008},
		7:   {Title: "Some Film", Year: 2020, Alternates: []string{"Den Store Filmen"}},
	}}
	shows := &fakeTitleArr{series: true, items: map[int]arr.ItemTitles{
		427954: {Title: "24-stjerners julekalender (NO)", Year: 2022},
	}}
	cases := []struct {
		name    string
		f       *fakeTitleArr
		app     string
		id      int
		in      string
		outcome string
		want    string
	}{
		{"movie local title", movies, "radarr", 840, "Varg.Veum.Kvinnen.I.Kjoeleskapet.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE", titleFixFound, "Varg.Veum.Woman.in.the.Fridge.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE"},
		{"series country suffix", shows, "sonarr", 427954, "24.Stjerners.Julekalender.S04E05.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE", titleFixFound, "24.stjerners.julekalender.NO.S04E05.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE"},
		{"already matches", movies, "radarr", 7, "Den.Store.Filmen.2020.1080p.WEB-DL-GRP", titleFixMatches, ""},
		{"no year", movies, "radarr", 840, "Kvinnen.I.Kjoeleskapet.1080p.WEB-DL-GRP", titleFixNoTitle, ""},
		{"item gone", movies, "radarr", 99, "Whatever.2020.1080p-GRP", titleFixNoItem, ""},
	}
	for _, c := range cases {
		res := suggestMatchingName(context.Background(), c.f, c.app, c.id, c.in)
		if res.Outcome != c.outcome || res.Suggested != c.want {
			t.Errorf("%s: got %s %q, want %s %q", c.name, res.Outcome, res.Suggested, c.outcome, c.want)
		}
	}
	// A title the Arr never confirms gives no suggestion.
	strict := &fakeTitleArr{items: map[int]arr.ItemTitles{1: {Title: "Wrong Title Entirely", Year: 2020}}}
	strict.items[2] = arr.ItemTitles{Title: "Other", Year: 2020}
	res := suggestMatchingName(context.Background(), &neverMatches{strict}, "radarr", 1, "Local.Title.2020.1080p-GRP")
	if res.Outcome != titleFixNone || res.Suggested != "" {
		t.Errorf("unconfirmed: got %s %q", res.Outcome, res.Suggested)
	}
}

// A movie whose name carries the wrong year gets Radarr's year, with its
// own title when that is enough and a known title when it is not.
func TestSuggestMatchingName_WrongYear(t *testing.T) {
	movies := &fakeTitleArr{years: true, items: map[int]arr.ItemTitles{
		1348: {Title: "Two Buddies and a Badger 2: The Great Big Beast", Year: 2020, Alternates: []string{"Two Buddies and a Badger - The Great Big Beast"}},
		1024: {Title: "Kurt Turns Evil", Year: 2009, Alternates: []string{"Kurt blir grusom"}},
		960:  {Title: "Two Buddies and a Badger", Year: 2015},
		5:    {Title: "Local Film", Year: 2011, Alternates: []string{"English Film"}},
	}}
	cases := []struct {
		id       int
		in, want string
	}{
		{1348, "Two.Buddies.and.a.Badger.-.The.Great.Big.Beast.2022.1080p.WEB-DL.DD5.1.H.264-EVO", "Two.Buddies.and.a.Badger.-.The.Great.Big.Beast.2020.1080p.WEB-DL.DD5.1.H.264-EVO"},
		{1024, "Kurt.blir.grusom.2008.NORDiC.1080p.WEB-DL.H.264.DD5.1-TWA", "Kurt.blir.grusom.2009.NORDiC.1080p.WEB-DL.H.264.DD5.1-TWA"},
		{960, "Two.Buddies.and.a.Badger.2017.1080p.PCOK.WEB-DL.AAC2.0.H.264-GPRS", "Two.Buddies.and.a.Badger.2015.1080p.PCOK.WEB-DL.AAC2.0.H.264-GPRS"},
		// Wrong title and wrong year: both are fixed.
		{5, "Lokal.Film.2010.1080p.WEB-DL-GRP", "Local.Film.2011.1080p.WEB-DL-GRP"},
	}
	for _, c := range cases {
		res := suggestMatchingName(context.Background(), movies, "radarr", c.id, c.in)
		if res.Outcome != titleFixFound || res.Suggested != c.want || !res.YearFixed {
			t.Errorf("%d: got %s %q yearFixed=%v, want %q", c.id, res.Outcome, res.Suggested, res.YearFixed, c.want)
		}
	}
	// A right year is never changed: the title fix alone answers.
	if res := suggestMatchingName(context.Background(), movies, "radarr", 1024, "Kurt.Turns.Evil.2009.1080p-GRP"); res.Outcome != titleFixMatches {
		t.Errorf("right year: got %s %q", res.Outcome, res.Suggested)
	}
	// Not confirmed by the parser: no suggestion, even with the year.
	if res := suggestMatchingName(context.Background(), &neverMatches{movies}, "radarr", 960, "Two.Buddies.and.a.Badger.2017.1080p-GRP"); res.Outcome != titleFixNone || res.Suggested != "" {
		t.Errorf("unconfirmed: got %s %q", res.Outcome, res.Suggested)
	}
}

// neverMatches answers every parse with no item.
type neverMatches struct{ *fakeTitleArr }

func (n *neverMatches) ParseTitle(context.Context, string, string) (arr.ParseMatch, error) {
	return arr.ParseMatch{}, nil
}

// The trigger renames a grab whose title the Arr does not know, keeps
// every other token, and leaves names it already knows alone.
func TestGrabRenameTitleMismatchTrigger(t *testing.T) {
	for _, tc := range []struct {
		app, name, grab, want string
		f                     *fakeTitleArr
		itemID                int
	}{
		{"radarr", "Varg.Veum.Kvinnen.I.Kjoeleskapet.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE",
			"Varg.Veum.Kvinnen.I.Kjøleskapet.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE",
			"Varg.Veum.Woman.in.the.Fridge.2008.NORWEGiAN.1080p.AMZN.WEB-DL.H.264-NORViNE",
			&fakeTitleArr{items: map[int]arr.ItemTitles{1: {Title: "Varg Veum - Woman in the Fridge", Year: 2008}}}, 1},
		{"sonarr", "24.Stjerners.Julekalender.S04E06.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE",
			"24.Stjerners.Julekalender.S04E06.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE",
			"24.stjerners.julekalender.NO.S04E06.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE",
			&fakeTitleArr{series: true, items: map[int]arr.ItemTitles{1: {Title: "24-stjerners julekalender (NO)", Year: 2022}}}, 1},
		{"radarr", "Known.Title.2020.1080p.WEB-DL-GRP", "Known Title 2020 1080p WEB-DL-GRP", "",
			&fakeTitleArr{items: map[int]arr.ItemTitles{1: {Title: "Known Title", Year: 2020}}}, 1},
	} {
		q := newGrQbit(t)
		arrSrv := httptest.NewServer(tc.f.handler())
		t.Cleanup(arrSrv.Close)
		crit := grCriteria(func(c *core.GrabRenameCriteria) { c.TriggerOnTitleMismatch = true }, "")
		s, rules := grServer(t, q, tc.app, map[string]*core.GrabRenameCriteria{"title": crit})
		if err := s.App.Config.Update(func(c *core.Config) {
			c.Instances = append(c.Instances, core.Instance{ID: "i1", Name: "Arr", Type: tc.app, URL: arrSrv.URL, APIKey: "k"})
		}); err != nil {
			t.Fatal(err)
		}
		rule := rules["title"]
		rule.InstanceID = "i1"
		q.names["h1"] = tc.name
		out := grFire(t, s, q, rule, "h1", tc.grab, "NORViNE", tc.app)
		if tc.want == "" {
			if out.Result != "skipped" {
				t.Errorf("%s: known title was renamed: %+v", tc.name, out)
			}
			continue
		}
		if out.Result != "renamed" || out.To != tc.want {
			t.Errorf("%s: got %s %q, want rename to %q (%s)", tc.name, out.Result, out.To, tc.want, out.Summary)
		}
		if len(out.Cleanup) != 1 || out.Cleanup[0] != "title swapped" {
			t.Errorf("%s: cleanup = %v, want [title swapped]", tc.name, out.Cleanup)
		}
	}
}

// fakeStuckSonarr is a Sonarr whose queue holds one download stuck on
// its name (an unknown row, matched by ID), one unknown row stuck for
// another reason, and nothing else. Its grab history ties H1 to the show.
func fakeStuckSonarr(t *testing.T) *httptest.Server {
	t.Helper()
	f := &fakeTitleArr{series: true, items: map[int]arr.ItemTitles{792: {Title: "24-stjerners julekalender (NO)", Year: 2022}}}
	mux := http.NewServeMux()
	mux.Handle("/api/v3/parse", f.handler())
	mux.Handle("/api/v3/series/{id}", f.handler())
	mux.HandleFunc("/api/v3/queue", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("includeUnknownSeriesItems") != "true" {
			_ = json.NewEncoder(w).Encode(map[string]any{"records": []any{}})
			return
		}
		blocked := "Found matching series via grab history, but release was matched to series by ID. Automatic import is not possible. See the FAQ for details."
		_ = json.NewEncoder(w).Encode(map[string]any{"records": []map[string]any{
			{"id": 1, "downloadId": "H1", "title": "24.Stjerners.Julekalender.S04E06.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE",
				"status": "completed", "trackedDownloadState": "importBlocked", "protocol": "torrent",
				"statusMessages": []map[string]any{{"title": "24.Stjerners.Julekalender.S04E06.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE", "messages": []string{blocked}}}},
			{"id": 2, "downloadId": "H2", "title": "Unknown.Thing.S01E01.1080p-GRP",
				"status": "completed", "trackedDownloadState": "importBlocked", "protocol": "torrent",
				"statusMessages": []map[string]any{{"title": "Unknown.Thing", "messages": []string{"Unknown Series"}}}},
		}})
	})
	mux.HandleFunc("/api/v3/history", func(w http.ResponseWriter, r *http.Request) {
		recs := []map[string]any{}
		if r.URL.Query().Get("downloadId") == "H1" {
			recs = append(recs, map[string]any{"eventType": "grabbed", "downloadId": "H1", "seriesId": 792, "episodeId": 38708})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"records": recs})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// Stuck downloads finds the download Sonarr lists as unknown, ties it to
// the show from the grab history and suggests a name Sonarr confirms; a
// row stuck for another reason stays out. Fix name renames the torrent.
func TestStuckDownloads_NameDoesNotMatch(t *testing.T) {
	arrSrv := fakeStuckSonarr(t)
	q := newGrQbit(t)
	q.names["H1"] = "24.Stjerners.Julekalender.S04E06.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE"
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "s1", Name: "Sonarr", Type: "sonarr", URL: arrSrv.URL, APIKey: "k"}}
		c.QbitInstances = []core.QbitInstance{{ID: "q1", Name: "qBit", URL: q.srv.URL}}
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
	cfg := store.Get()
	resp, apiErr := s.runReconcile(context.Background(), cfg, &cfg.Instances[0], "sonarr", scanRunRequest{Mode: "preview"})
	if apiErr != nil {
		t.Fatal(apiErr.Message)
	}
	if len(resp.Reconcile) != 1 {
		t.Fatalf("rows = %+v, want only the name-blocked one", resp.Reconcile)
	}
	row := resp.Reconcile[0]
	want := "24.stjerners.julekalender.NO.S04E06.NORWEGiAN.1080p.NRK.WEB-DL.H.264-NORViNE"
	if !row.NameMismatch || row.SeriesID != 792 || row.EpisodeID != 38708 || row.SuggestedName != want {
		t.Fatalf("row = %+v", row)
	}
	if resp.Totals.ReconcileNameMismatch != 1 {
		t.Errorf("totals = %+v", resp.Totals)
	}
	if len(q.renames) != 0 {
		t.Fatalf("preview renamed something: %v", q.renames)
	}

	body, _ := json.Marshal(fixStuckNamesRequest{DownloadIDs: []string{"H1", "H2"}})
	req := httptest.NewRequest("POST", "/api/instances/s1/queue/fix-name", strings.NewReader(string(body)))
	req.SetPathValue("id", "s1")
	rr := httptest.NewRecorder()
	s.handleFixStuckNames(rr, req)
	var out struct{ Results []fixStuckNameResult }
	_ = json.NewDecoder(rr.Body).Decode(&out)
	if len(out.Results) != 2 || !out.Results[0].Renamed || out.Results[0].To != want || out.Results[1].Renamed || out.Results[1].Error == "" {
		t.Fatalf("results = %+v", out.Results)
	}
	if q.renames["H1"] != want || len(q.renames) != 1 {
		t.Errorf("qBit renames = %v", q.renames)
	}
}

// A download stuck on its name is never moved by the automatic paths.
func TestStuckDownloads_NameMismatchIsHeldFromAutoMove(t *testing.T) {
	arrSrv := fakeStuckSonarr(t)
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "s1", Name: "Sonarr", Type: "sonarr", URL: arrSrv.URL, APIKey: "k"}}
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
	cfg := store.Get()
	resp, apiErr := s.runReconcile(context.Background(), cfg, &cfg.Instances[0], "sonarr", scanRunRequest{Mode: "preview"})
	if apiErr != nil {
		t.Fatal(apiErr.Message)
	}
	if len(resp.Reconcile) != 1 || !strings.Contains(resp.Reconcile[0].AutoMoveHold, "name does not match") {
		t.Fatalf("rows = %+v", resp.Reconcile)
	}
}
