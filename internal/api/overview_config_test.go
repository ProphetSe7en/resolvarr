package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"resolvarr/internal/core"
)

func overviewReq(t *testing.T, s *Server, method, app, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/config/overview/cards/"+app, strings.NewReader(body))
	req.SetPathValue("app", app)
	rec := httptest.NewRecorder()
	s.handleSetOverviewCards(rec, req)
	return rec
}

func TestOverviewCards_SaveAndReload(t *testing.T) {
	dir := t.TempDir()
	store := core.NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store}}
	body := `[{"id":"c1","name":"Dolby Vision","props":["dv","dvfel"],"tags":["lossless-web"],"notProps":[],"notTags":[],"match":"any","base":"uhd","color":"purple","detail":"dvprofile"},
	          {"id":"c7","name":"","kind":"bars","props":[],"tags":[],"notProps":[],"notTags":[],"bars":["audio","source"]}]`
	if rec := overviewReq(t, s, http.MethodPut, "radarr", body); rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	got := store.Get().Overview.Cards["radarr"]
	if len(got) != 2 || got[0].Props[1] != "dvfel" || got[0].Tags[0] != "lossless-web" || got[1].Kind != "bars" || len(got[1].Bars) != 2 {
		t.Fatalf("stored cards = %+v", got)
	}
	// Lists that were empty come back as [] after a restart, never null:
	// the page calls .includes on them.
	if rec := overviewReq(t, s, http.MethodPut, "sonarr", `[{"id":"b","name":"`+strings.Repeat("é", 90)+`"}]`); rec.Code != 200 {
		t.Fatalf("PUT long name = %d %s", rec.Code, rec.Body.String())
	}
	if n := []rune(store.Get().Overview.Cards["sonarr"][0].Name); len(n) != 80 {
		t.Fatalf("long name kept %d runes, want 80", len(n))
	}
	// Survives a restart.
	again := core.NewConfigStore(dir)
	if err := again.Load(); err != nil {
		t.Fatal(err)
	}
	if n := len(again.Get().Overview.Cards["radarr"]); n != 2 {
		t.Fatalf("after reload: %d cards", n)
	}
	raw, _ := json.Marshal(again.Get().Overview)
	if strings.Contains(string(raw), "null") {
		t.Fatalf("empty list sent as null: %s", raw)
	}
	// An empty list is kept as "no cards", not as "use the defaults".
	if rec := overviewReq(t, s, http.MethodPut, "sonarr", `[]`); rec.Code != 200 {
		t.Fatalf("PUT empty = %d", rec.Code)
	}
	if c, ok := store.Get().Overview.Cards["sonarr"]; !ok || len(c) != 0 {
		t.Fatalf("empty sonarr list = %v %v", c, ok)
	}
}

// Number cards are stored, and a save marks the app as having had them
// offered, so a list with every number card removed stays that way.
func TestOverviewCards_NumberCards(t *testing.T) {
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store}}
	if store.Get().Overview.Numbers["radarr"] {
		t.Fatal("fresh config says number cards were offered")
	}
	body := `[{"id":"n-missing","name":"","kind":"num","set":"missing","show":"count","props":[],"tags":["kids"],"notProps":[],"notTags":[]},
	          {"id":"n-size","name":"","kind":"num","set":"file","show":"size"}]`
	if rec := overviewReq(t, s, http.MethodPut, "radarr", body); rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	cfg := store.Get().Overview
	got := cfg.Cards["radarr"]
	if len(got) != 2 || got[0].Kind != "num" || got[0].Set != "missing" || got[0].Tags[0] != "kids" || got[1].Show != "size" {
		t.Fatalf("stored = %+v", got)
	}
	if !cfg.Numbers["radarr"] || cfg.Numbers["sonarr"] {
		t.Fatalf("numbers = %v, want radarr only", cfg.Numbers)
	}
	// Get hands out a copy: changing it does not change the store.
	cfg.Numbers["sonarr"] = true
	if store.Get().Overview.Numbers["sonarr"] {
		t.Fatal("Numbers map is shared with the store")
	}
}

func TestOverviewCards_RejectsBadInput(t *testing.T) {
	s, _ := newDiscoverNamesServer(t)
	cases := map[string]string{
		"app":       "",
		"dup id":    `[{"id":"a"},{"id":"a"}]`,
		"no id":     `[{"name":"x"}]`,
		"kind":      `[{"id":"a","kind":"pie"}]`,
		"base":      `[{"id":"a","base":"everything"}]`,
		"bar":       `[{"id":"a","kind":"bars","bars":["colour"]}]`,
		"set":       `[{"id":"a","kind":"num","set":"everything"}]`,
		"show":      `[{"id":"a","kind":"num","show":"pie"}]`,
		"prop":      `[{"id":"a","props":["<script>"]}]`,
		"empty tag": `[{"id":"a","tags":[""]}]`,
		"not json":  `{`,
	}
	for name, body := range cases {
		app := "radarr"
		if name == "app" {
			app, body = "lidarr", `[]`
		}
		if rec := overviewReq(t, s, http.MethodPut, app, body); rec.Code != 400 {
			t.Errorf("%s: code %d, want 400", name, rec.Code)
		}
	}
	many := "[" + strings.TrimSuffix(strings.Repeat(`{"id":"x"},`, 61), ",") + "]"
	if rec := overviewReq(t, s, http.MethodPut, "radarr", many); rec.Code != 400 {
		t.Errorf("61 cards: code %d, want 400", rec.Code)
	}
}

func TestOverviewShown(t *testing.T) {
	s, store := newDiscoverNamesServer(t)
	req := httptest.NewRequest(http.MethodPut, "/api/config/overview", strings.NewReader(`{"hidden":true}`))
	rec := httptest.NewRecorder()
	s.handleSetOverviewShown(rec, req)
	if rec.Code != 200 || !store.Get().Overview.Hidden {
		t.Fatalf("hidden not stored: %d %v", rec.Code, store.Get().Overview.Hidden)
	}
}
