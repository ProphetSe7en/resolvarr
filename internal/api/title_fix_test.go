package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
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
	for id, it := range f.items {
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
