package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

func newDiscoverNamesServer(t *testing.T) (*Server, *core.ConfigStore) {
	t.Helper()
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	return &Server{App: &core.App{Config: store}}, store
}

func putDiscoverName(t *testing.T, s *Server, appType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPut, "/api/discover/names/"+appType, strings.NewReader(body))
	req.SetPathValue("appType", appType)
	rec := httptest.NewRecorder()
	s.handleSetDiscoverName(rec, req)
	return rec
}

func TestDiscoverNamesHandler_RoundTrip(t *testing.T) {
	s, store := newDiscoverNamesServer(t)
	rec := putDiscoverName(t, s, "radarr", `{"name":"Downloaded From Some Site","status":"ignored"}`)
	if rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	var resp discoverNamesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Ignored) != 1 || resp.Ignored[0] != "downloaded from some site" {
		t.Fatalf("Ignored = %v", resp.Ignored)
	}
	if !store.Get().DiscoverNamesFor("radarr").IsIgnored("DOWNLOADED FROM SOME SITE") {
		t.Error("verdict not stored for radarr")
	}
	if store.Get().DiscoverNamesFor("sonarr").IsIgnored("Downloaded From Some Site") {
		t.Error("a radarr verdict must not apply to sonarr")
	}
	// Include again clears it and drops the empty entry.
	if rec := putDiscoverName(t, s, "radarr", `{"name":"Downloaded From Some Site","status":"none"}`); rec.Code != 200 {
		t.Fatalf("PUT none = %d", rec.Code)
	}
	if _, ok := store.Get().DiscoverNames["radarr"]; ok {
		t.Error("empty radarr entry should be removed")
	}
}

func TestDiscoverNamesHandler_RejectsBadInput(t *testing.T) {
	s, _ := newDiscoverNamesServer(t)
	cases := []struct{ appType, body string }{
		{"lidarr", `{"name":"x","status":"ignored"}`},
		{"radarr", `{"name":"","status":"ignored"}`},
		{"radarr", `{"name":"x","status":"maybe"}`},
		{"radarr", `{"name":"` + strings.Repeat("a", core.DiscoverNameMaxLen+1) + `","status":"ignored"}`},
		{"radarr", `not json`},
	}
	for _, c := range cases {
		if rec := putDiscoverName(t, s, c.appType, c.body); rec.Code != 400 {
			t.Errorf("%s %q: code %d, want 400", c.appType, c.body, rec.Code)
		}
	}
}

func TestApplyDiscoverWriteBack_SkipsIgnoredAndUnchecked(t *testing.T) {
	s, store := newDiscoverNamesServer(t)
	long := "Encoded By Someone For A Site"
	confirmedLong := "AVeryLongButRealGroupName"
	if err := store.Update(func(c *core.Config) {
		d := core.DiscoverNames{}
		d.SetStatus("NOISE", core.DiscoverNameIgnored)
		d.SetStatus(confirmedLong, core.DiscoverNameGroup)
		c.DiscoverNames = map[string]core.DiscoverNames{"radarr": d}
	}); err != nil {
		t.Fatal(err)
	}
	added, err := s.applyDiscoverWriteBack([]scanDiscoveredGroup{
		{Search: "GOOD"}, {Search: "noise"}, {Search: long}, {Search: confirmedLong},
	}, "radarr", true)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range added {
		got = append(got, a.Search)
	}
	if strings.Join(got, ",") != "GOOD,"+confirmedLong {
		t.Errorf("added = %v, want GOOD and the confirmed long name only", got)
	}
}

func TestDispatchDiscover_SkipsIgnoredAndUncheckedNames(t *testing.T) {
	s, store := newDiscoverNamesServer(t)
	if err := store.Update(func(c *core.Config) {
		d := core.DiscoverNames{}
		d.SetStatus("NOISE", core.DiscoverNameIgnored)
		c.DiscoverNames = map[string]core.DiscoverNames{"radarr": d}
	}); err != nil {
		t.Fatal(err)
	}
	rule := &core.WebhookRule{ID: "r1", AppType: "radarr", Filters: &engine.FilterConfig{}}
	env := &connectEventEnvelope{EventType: string(core.WebhookEventDownload)}
	for _, c := range []struct{ rg, want string }{
		{"noise", "skipped (noise is on the ignore list)"},
		{"Encoded By Someone For A Site", "skipped (Encoded By Someone For A Site looks like a message; mark it in Discover)"},
	} {
		body := []byte(`{"movie":{"id":42},"movieFile":{"id":100,"relativePath":"x.mkv","releaseGroup":"` + c.rg + `"}}`)
		res := s.dispatchDiscover(context.Background(), rule, store.Get(), env, body)
		if !res.OK || res.Summary != c.want {
			t.Errorf("%s: got %+v, want %q", c.rg, res, c.want)
		}
	}
	if n := len(store.Get().ReleaseGroups); n != 0 {
		t.Errorf("ReleaseGroups = %d, want 0", n)
	}
}

// TestRunDiscover_IgnoresAndFlagsNames runs Discover against a fake
// Radarr: an ignored name is left out and counted, an unchecked long
// name is flagged, a confirmed long name and a short name are not,
// and an apply-mode write-back adds only the unflagged names.
func TestRunDiscover_IgnoresAndFlagsNames(t *testing.T) {
	rel := func(name, rg string) arr.Item {
		return arr.Item{ID: len(rg), Title: name, MovieFile: &arr.MovieFile{
			RelativePath: name + ".2160p.MA.WEB-DL.TrueHD.Atmos.7.1-" + rg + ".mkv", ReleaseGroup: rg}}
	}
	long := "Downloaded From Some Site"
	confirmed := "AVeryLongButRealGroupName"
	items := []arr.Item{rel("One", "SHORTGRP"), rel("Two", "NOISE"), rel("Three", long), rel("Four", confirmed)}
	for i := range items {
		items[i].ID = i + 1
	}
	f := newFakeLibrary(t, items, nil, false)
	s := newParityServer(t, f, engine.FilterConfig{})
	if err := s.App.Config.Update(func(c *core.Config) {
		c.ReleaseGroups = nil
		d := core.DiscoverNames{}
		d.SetStatus("noise", core.DiscoverNameIgnored)
		d.SetStatus(confirmed, core.DiscoverNameGroup)
		c.DiscoverNames = map[string]core.DiscoverNames{"radarr": d}
	}); err != nil {
		t.Fatal(err)
	}
	cfg := s.App.Config.Get()
	inst := &cfg.Instances[0]
	resp, apiErr := s.runDiscover(context.Background(), cfg, inst, "radarr", engine.FilterConfig{},
		scanRunRequest{Mode: "apply", DiscoverWriteBack: true})
	if apiErr != nil {
		t.Fatal(apiErr)
	}
	flags := map[string]bool{}
	for _, d := range resp.Discovered {
		flags[d.Search] = d.LooksLikeMessage
	}
	if _, ok := flags["NOISE"]; ok {
		t.Error("an ignored name must not be listed")
	}
	if resp.Totals.DiscoverIgnored != 1 {
		t.Errorf("DiscoverIgnored = %d, want 1", resp.Totals.DiscoverIgnored)
	}
	if !flags[long] || flags[confirmed] || flags["SHORTGRP"] {
		t.Errorf("flags = %v, want only %q flagged", flags, long)
	}
	var added []string
	for _, g := range s.App.Config.Get().ReleaseGroups {
		added = append(added, g.Search)
	}
	sort.Strings(added)
	if strings.Join(added, ",") != confirmed+",SHORTGRP" {
		t.Errorf("write-back added %v, want the confirmed long name and SHORTGRP", added)
	}
}
