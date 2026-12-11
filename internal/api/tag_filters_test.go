package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func tagFiltersCall(t *testing.T, s *Server, method, appType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/tag-filters/"+appType, strings.NewReader(body))
	req.SetPathValue("appType", appType)
	rec := httptest.NewRecorder()
	if method == http.MethodGet {
		s.handleGetTagFilters(rec, req)
	} else {
		s.handleSetTagFilters(rec, req)
	}
	return rec
}

func TestTagFiltersHandler_RoundTrip(t *testing.T) {
	s, store := newDiscoverNamesServer(t)
	rec := tagFiltersCall(t, s, http.MethodPut, "radarr", `{"filters":[{"id":"a1","name":" Old groups ","search":"*-old"},{"id":"b2","name":"Audio","setBy":"audio"}]}`)
	if rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	got := store.Get().TagFilters["radarr"]
	if len(got) != 2 || got[0].Name != "Old groups" || got[1].SetBy != "audio" {
		t.Fatalf("stored = %+v", got)
	}
	if len(store.Get().TagFilters["sonarr"]) != 0 {
		t.Error("radarr filters must not show up for sonarr")
	}
	rec = tagFiltersCall(t, s, http.MethodGet, "sonarr", "")
	var body tagFiltersBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Filters == nil || len(body.Filters) != 0 {
		t.Fatalf("GET sonarr = %s", rec.Body.String())
	}
	// An empty list removes the entry.
	if rec := tagFiltersCall(t, s, http.MethodPut, "radarr", `{"filters":[]}`); rec.Code != 200 {
		t.Fatalf("PUT empty = %d", rec.Code)
	}
	if _, ok := store.Get().TagFilters["radarr"]; ok {
		t.Error("empty radarr entry should be removed")
	}
}

func TestTagFiltersHandler_RejectsBadInput(t *testing.T) {
	s, _ := newDiscoverNamesServer(t)
	cases := []struct{ appType, body string }{
		{"lidarr", `{"filters":[]}`},
		{"radarr", `not json`},
		{"radarr", `{"filters":[{"id":"a","name":"","search":"x"}]}`},
		{"radarr", `{"filters":[{"id":"A!","name":"x","search":"x"}]}`},
		{"radarr", `{"filters":[{"id":"a","name":"x"}]}`},
		{"radarr", `{"filters":[{"id":"a","name":"x","setBy":"plex"}]}`},
		{"radarr", `{"filters":[{"id":"a","name":"x","search":"x"},{"id":"b","name":"X","search":"y"}]}`},
		{"radarr", `{"filters":[{"id":"a","name":"x","search":"x"},{"id":"a","name":"y","search":"y"}]}`},
		{"radarr", `{"filters":[{"id":"a","name":"` + strings.Repeat("n", 41) + `","search":"x"}]}`},
	}
	for _, c := range cases {
		if rec := tagFiltersCall(t, s, http.MethodPut, c.appType, c.body); rec.Code != 400 {
			t.Errorf("%s %s: code %d, want 400", c.appType, c.body, rec.Code)
		}
	}
}
