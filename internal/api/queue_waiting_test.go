package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"resolvarr/internal/core"
)

// fakeArrQueue serves a queue with one parked release (id 11) and one
// finished download (id 22), and records every DELETE it receives.
func fakeArrQueue(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	deletes := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v3/queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"records": []map[string]any{
				{"id": 11, "title": "Parked.Release.2012.1080p-GRP", "status": "delay", "protocol": "torrent", "indexer": "IDX", "added": "2026-10-21T23:41:29Z"},
				{"id": 22, "title": "Real.Download.2012.1080p-GRP", "status": "downloading", "trackedDownloadState": "downloading", "downloadId": "ABC", "protocol": "torrent"},
			}})
		case r.Method == "DELETE":
			mu.Lock()
			deletes = append(deletes, r.URL.Path+"?"+r.URL.RawQuery)
			mu.Unlock()
			w.WriteHeader(200)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &deletes
}

// Only rows the Arr is still holding back may be removed: a real
// download's id is refused even when the client asks for it, and the
// removal never reaches the download client or the blocklist.
func TestRemoveWaitingQueueItems_OnlyRemovesParkedReleases(t *testing.T) {
	arrSrv, deletes := fakeArrQueue(t)
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "r1", Name: "Radarr", Type: "radarr", URL: arrSrv.URL, APIKey: "k"}}
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}

	body, _ := json.Marshal(removeWaitingRequest{QueueIDs: []int{11, 22, 11}})
	req := httptest.NewRequest("POST", "/api/instances/r1/queue/remove-waiting", bytes.NewReader(body))
	req.SetPathValue("id", "r1")
	rr := httptest.NewRecorder()
	s.handleRemoveWaitingQueueItems(rr, req)
	if rr.Code != 200 {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Results []removeWaitingResult `json:"results"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Results) != 2 {
		t.Fatalf("want 2 results (duplicate id collapsed), got %+v", out.Results)
	}
	if !out.Results[0].Removed || out.Results[0].QueueID != 11 {
		t.Errorf("parked release not removed: %+v", out.Results[0])
	}
	if out.Results[1].Removed || out.Results[1].Error == "" {
		t.Errorf("real download must be refused, got %+v", out.Results[1])
	}
	if len(*deletes) != 1 || (*deletes)[0] != "/api/v3/queue/11?removeFromClient=false&blocklist=false" {
		t.Errorf("unexpected DELETE calls: %v", *deletes)
	}
}

// A full reconcile run lists parked releases separately; they never
// appear as stuck downloads.
func TestRunReconcile_ListsWaitingReleasesSeparately(t *testing.T) {
	arrSrv, _ := fakeArrQueue(t)
	inst := &core.Instance{ID: "r1", Name: "Radarr", Type: "radarr", URL: arrSrv.URL, APIKey: "k"}
	s := &Server{App: &core.App{HTTPClient: http.DefaultClient}}
	resp, aerr := s.runReconcile(t.Context(), core.Config{Instances: []core.Instance{*inst}}, inst, "radarr", scanRunRequest{Mode: "preview"})
	if aerr != nil {
		t.Fatalf("runReconcile: %v", aerr.Message)
	}
	if len(resp.ReconcileWaiting) != 1 || resp.ReconcileWaiting[0].QueueID != 11 || resp.ReconcileWaiting[0].Indexer != "IDX" {
		t.Fatalf("want the parked release listed, got %+v", resp.ReconcileWaiting)
	}
	for _, row := range resp.Reconcile {
		if row.Title == "Parked.Release.2012.1080p-GRP" {
			t.Fatalf("parked release must not be a stuck row")
		}
	}
}

// Removing one episode row of a waiting season pack takes the whole pack
// out in Sonarr, so the next row's DELETE answers 404. Both rows are
// reported removed, since neither is in the queue any more.
func TestRemoveWaitingQueueItems_PackRemovedByFirstRow(t *testing.T) {
	var mu sync.Mutex
	present := map[int]bool{11: true, 12: true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v3/queue":
			recs := []map[string]any{}
			for _, id := range []int{11, 12} {
				if present[id] {
					recs = append(recs, map[string]any{"id": id, "title": "Show.S01.1080p-GRP", "status": "delay", "protocol": "torrent"})
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"records": recs})
		case r.Method == "DELETE" && r.URL.Path == "/api/v3/queue/11":
			present[11], present[12] = false, false
			w.WriteHeader(200)
		case r.Method == "DELETE":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "s1", Name: "Sonarr", Type: "sonarr", URL: srv.URL, APIKey: "k"}}
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
	body, _ := json.Marshal(removeWaitingRequest{QueueIDs: []int{11, 12}})
	req := httptest.NewRequest("POST", "/api/instances/s1/queue/remove-waiting", bytes.NewReader(body))
	req.SetPathValue("id", "s1")
	rr := httptest.NewRecorder()
	s.handleRemoveWaitingQueueItems(rr, req)
	var out struct {
		Results []removeWaitingResult `json:"results"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rr.Body.String())
	}
	for _, r := range out.Results {
		if !r.Removed || r.Error != "" {
			t.Errorf("row %d: want removed, got %+v", r.QueueID, r)
		}
	}
	if len(out.Results) != 2 {
		t.Fatalf("want 2 results, got %+v", out.Results)
	}
}
