package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

// fakeArrStuckQueue serves two stuck rows of one season pack (ids 31, 32,
// hash PACK), one stuck movie-style row (id 41, hash SOLO), one row still
// downloading (id 51) and one Usenet row (id 61), and records DELETEs.
func fakeArrStuckQueue(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	deletes := []string{}
	stuck := func(id int, hash string) map[string]any {
		return map[string]any{"id": id, "title": "Release " + hash, "status": "completed", "trackedDownloadState": "importBlocked", "downloadId": hash, "protocol": "torrent", "downloadClient": "qbit"}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v3/queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"records": []map[string]any{
				stuck(31, "PACK"), stuck(32, "PACK"), stuck(41, "SOLO"),
				{"id": 51, "title": "Busy", "status": "downloading", "trackedDownloadState": "downloading", "downloadId": "BUSY", "protocol": "torrent"},
				{"id": 61, "title": "Nzb", "status": "completed", "trackedDownloadState": "importBlocked", "downloadId": "NZB", "protocol": "usenet"},
			}})
		case r.URL.Path == "/api/v3/command":
			_, _ = w.Write([]byte(`{"id":1,"status":"completed"}`))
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

func blocklistServer(t *testing.T, arrURL string, qbitURL string) *Server {
	t.Helper()
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "a1", Name: "Sonarr", Type: "sonarr", URL: arrURL, APIKey: "k"}}
		if qbitURL != "" {
			c.QbitInstances = []core.QbitInstance{{ID: "q1", Name: "qBit", URL: qbitURL, Username: "u", Password: "p"}}
		}
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
}

func postBlocklist(t *testing.T, s *Server, req blocklistStuckRequest) []blocklistStuckResult {
	t.Helper()
	body, _ := json.Marshal(req)
	hr := httptest.NewRequest("POST", "/api/instances/a1/queue/blocklist", bytes.NewReader(body))
	hr.SetPathValue("id", "a1")
	rr := httptest.NewRecorder()
	s.handleBlocklistStuckQueueItems(rr, hr)
	if rr.Code != 200 {
		t.Fatalf("status %d: %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Results []blocklistStuckResult `json:"results"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return out.Results
}

// Without a move: only stuck torrent rows are blocklisted, a season pack
// once, never removed from the download client.
func TestBlocklistStuck_NoMove(t *testing.T) {
	arrSrv, deletes := fakeArrStuckQueue(t)
	// The app could delete what nobody can check.
	for _, r := range postBlocklist(t, blocklistServer(t, arrSrv.URL, ""), blocklistStuckRequest{QueueIDs: []int{31, 32, 41}}) {
		if r.Blocklisted || r.Error == "" || len(*deletes) != 0 {
			t.Fatalf("without qBittorrent: %+v, %v", r, *deletes)
		}
	}
	s := blocklistServer(t, arrSrv.URL, newFakeQbitWithCategories(t, map[string]string{"pack": "tv", "solo": "tv"}).srv.URL)
	res := postBlocklist(t, s, blocklistStuckRequest{QueueIDs: []int{31, 32, 41, 51, 61, 41}})
	if len(res) != 5 {
		t.Fatalf("want 5 results (duplicate collapsed), got %+v", res)
	}
	want := map[int]struct{ ok, same bool }{31: {true, false}, 32: {true, true}, 41: {true, false}, 51: {false, false}, 61: {false, false}}
	for _, r := range res {
		w := want[r.QueueID]
		if r.Blocklisted != w.ok || r.SameDownload != w.same {
			t.Errorf("queue %d: got %+v", r.QueueID, r)
		}
		if !w.ok && r.Error == "" {
			t.Errorf("queue %d: refusal needs a reason", r.QueueID)
		}
		if r.Moved {
			t.Errorf("queue %d: moved without targets", r.QueueID)
		}
	}
	wantDel := []string{"/api/v3/queue/31?removeFromClient=false&blocklist=true", "/api/v3/queue/41?removeFromClient=false&blocklist=true"}
	if len(*deletes) != 2 || (*deletes)[0] != wantDel[0] || (*deletes)[1] != wantDel[1] {
		t.Errorf("unexpected DELETE calls: %v", *deletes)
	}
}

// With a move: the torrent is moved first, then blocklisted; a torrent
// the client doesn't have is not blocklisted.
func TestBlocklistStuck_MovesFirst(t *testing.T) {
	arrSrv, deletes := fakeArrStuckQueue(t)
	q := newFakeQbitWithCategories(t, map[string]string{"pack": "tv"})
	s := blocklistServer(t, arrSrv.URL, q.srv.URL)
	res := postBlocklist(t, s, blocklistStuckRequest{
		QueueIDs: []int{31, 41},
		Targets:  []scanReconcileTarget{{QbitInstanceID: "q1", PostCategory: "cleanup"}},
	})
	if len(res) != 2 {
		t.Fatalf("got %+v", res)
	}
	if !res[0].Blocklisted || !res[0].Moved || res[0].MovedTo != "cleanup" {
		t.Errorf("pack: got %+v", res[0])
	}
	if res[1].Blocklisted || res[1].Error == "" {
		t.Errorf("torrent missing from qBit must not be blocklisted: %+v", res[1])
	}
	if len(q.sets) != 1 || q.sets[0] != "PACK=cleanup" {
		t.Errorf("unexpected setCategory calls: %v", q.sets)
	}
	if len(*deletes) != 1 || (*deletes)[0] != "/api/v3/queue/31?removeFromClient=false&blocklist=true" {
		t.Errorf("unexpected DELETE calls: %v", *deletes)
	}
}

// A loop row carries LoopGrabs from the item's history.
func TestRunReconcile_MarksLoop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"records": []map[string]any{
				{"id": 7, "title": "Example.Movie.2024.2160p-GRP", "status": "completed", "trackedDownloadState": "importBlocked", "downloadId": "HASH", "protocol": "torrent", "movieId": 3},
			}})
		case "/api/v3/history/movie":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"eventType": "grabbed", "date": "2026-07-15T10:00:00Z", "sourceTitle": "Example.Movie.2024.2160p-GRP", "downloadId": "HASH"},
				{"eventType": "grabbed", "date": "2026-08-17T10:00:00Z", "sourceTitle": "Example.Movie.2024.2160p-GRP", "downloadId": "HASH"},
				{"eventType": "grabbed", "date": "2026-10-01T10:00:00Z", "sourceTitle": "Example.Movie.2024.2160p-GRP", "downloadId": "HASH"},
			})
		default:
			_, _ = w.Write([]byte("[]"))
		}
	}))
	t.Cleanup(srv.Close)
	inst := &core.Instance{ID: "r1", Name: "Radarr", Type: "radarr", URL: srv.URL, APIKey: "k"}
	s := &Server{App: &core.App{HTTPClient: http.DefaultClient}}
	resp, aerr := s.runReconcile(t.Context(), core.Config{Instances: []core.Instance{*inst}}, inst, "radarr", scanRunRequest{Mode: "preview"})
	if aerr != nil {
		t.Fatalf("runReconcile: %v", aerr.Message)
	}
	if len(resp.Reconcile) != 1 {
		t.Fatalf("want 1 row, got %+v", resp.Reconcile)
	}
	row := resp.Reconcile[0]
	if row.QueueID != 7 || row.LoopGrabs != 3 || row.LoopSince != "2026-07-15T10:00:00Z" || resp.Totals.ReconcileLoops != 1 {
		t.Errorf("got queueId=%d loopGrabs=%d loopSince=%q loops=%d", row.QueueID, row.LoopGrabs, row.LoopSince, resp.Totals.ReconcileLoops)
	}
}

// Sonarr: the loop is counted per episode, so an episode of the same pack
// that imported does not hide the stuck one, and its own grabs count.
func TestReconcileMarkLoop_PerEpisode(t *testing.T) {
	h := []arr.HistoryRecord{
		{EventType: "grabbed", Date: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), SourceTitle: "Show.S01.1080p-GRP", DownloadID: "PACK", EpisodeID: 1},
		{EventType: "grabbed", Date: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), SourceTitle: "Show.S01.1080p-GRP", DownloadID: "PACK", EpisodeID: 2},
		{EventType: "downloadFolderImported", Date: time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC), DownloadID: "PACK2", EpisodeID: 1},
		{EventType: "grabbed", Date: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), SourceTitle: "Show.S01.1080p-GRP", DownloadID: "PACK", EpisodeID: 2},
	}
	row := scanReconcileItem{DownloadID: "PACK"}
	reconcileMarkLoop(&row, h, 2)
	if row.LoopGrabs != 2 || row.LoopSince != "2026-07-01T00:00:00Z" {
		t.Errorf("episode 2: got %d since %q", row.LoopGrabs, row.LoopSince)
	}
	row = scanReconcileItem{DownloadID: "PACK"}
	reconcileMarkLoop(&row, h, 1)
	if row.LoopGrabs != 1 {
		t.Errorf("episode 1: got %d", row.LoopGrabs)
	}
}
