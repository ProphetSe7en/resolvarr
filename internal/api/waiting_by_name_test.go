package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// qbitListing serves a fixed torrent list, as a qBittorrent where another
// tool (cross-seed) added the release, so the Arr's history has no grab of
// it.
func qbitListing(t *testing.T, torrents []map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v2/torrents/info" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("hashes") != "" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_ = json.NewEncoder(w).Encode(torrents)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// noGrabSonarr is newLoopSonarr without the earlier grab in the history
// and with the indexer's size on the queue rows.
func noGrabSonarr(t *testing.T, size float64) *loopSonarr {
	l := newLoopSonarr(t)
	for _, r := range l.queue {
		r["size"] = size
	}
	l.indexer = "Somewhere else"
	return l
}

func TestWaitingLoop_AddedByAnotherTool(t *testing.T) {
	arrSrv := noGrabSonarr(t, 20991652659)
	q := qbitListing(t, []map[string]any{
		{"hash": "aaa", "name": "Other.Show.S01", "total_size": 5},
		{"hash": "bbb", "name": loopPack, "total_size": int64(20990534734), "category": "cross-seed", "state": "stalledUP"},
	})
	s, cfg, inst := loopServer(t, arrSrv.URL, q.URL)
	resp := runLoopJob(t, s, cfg, inst, "preview", true)
	if resp.Totals.ReconcileWaitingLoops != 1 {
		t.Fatalf("want 1 loop, got %d: %+v", resp.Totals.ReconcileWaitingLoops, resp.ReconcileWaiting)
	}
	if w := resp.ReconcileWaiting[0]; !w.Loop || !w.LoopByName || w.LoopCategory != "cross-seed" || w.Blocklisted {
		t.Fatalf("row: %+v", w)
	}
}

// A name match is a likely loop, not a certain one: a rule never
// blocklists it, even when asked to blocklist loops.
func TestWaitingLoop_RuleLeavesNameMatches(t *testing.T) {
	arrSrv := noGrabSonarr(t, 20991652659)
	q := qbitListing(t, []map[string]any{
		{"hash": "bbb", "name": loopPack, "total_size": int64(20990534734)},
	})
	s, cfg, inst := loopServer(t, arrSrv.URL, q.URL)
	resp := runLoopJob(t, s, cfg, inst, "apply", true)
	if !resp.ReconcileWaiting[0].Loop || len(arrSrv.deleted) != 0 || resp.Totals.ReconcileBlocklisted != 0 {
		t.Fatalf("a rule blocklisted a name match: %+v, deleted %v", resp.ReconcileWaiting[0], arrSrv.deleted)
	}
}

func TestWaitingLoop_ByNameNeedsBothSizes(t *testing.T) {
	for name, c := range map[string]struct {
		release float64
		torrent int64
	}{
		"the Arr gives no size":       {0, 20990534734},
		"the torrent has no metadata": {20991652659, 0},
	} {
		t.Run(name, func(t *testing.T) {
			arrSrv := noGrabSonarr(t, c.release)
			q := qbitListing(t, []map[string]any{{"hash": "bbb", "name": loopPack, "total_size": c.torrent}})
			s, cfg, inst := loopServer(t, arrSrv.URL, q.URL)
			if resp := runLoopJob(t, s, cfg, inst, "preview", true); resp.ReconcileWaiting[0].Loop {
				t.Fatalf("matched by name alone: %+v", resp.ReconcileWaiting[0])
			}
		})
	}
}

// A client whose list cannot be read only means no hint: the release is
// still told about as never sent, and the client is not marked as down.
func TestWaitingLoop_ListErrorKeepsNeverSent(t *testing.T) {
	arrSrv := noGrabSonarr(t, 20991652659)
	// A second waiting release, so the failed list must be tried only once.
	second := map[string]any{}
	for k, v := range arrSrv.queue[0] {
		second[k] = v
	}
	second["id"], second["title"] = 990, "Another.Show.S02.1080p.WEB-DL.H.264-GRP"
	arrSrv.queue = append(arrSrv.queue, second)
	lists := 0
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("hashes") != "" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		lists++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(broken.Close)
	s, cfg, inst := loopServer(t, arrSrv.URL, broken.URL)
	resp := runLoopJob(t, s, cfg, inst, "preview", true)
	if w := resp.ReconcileWaiting[0]; w.Loop {
		t.Fatalf("row: %+v", w)
	}
	if lists != 1 {
		t.Fatalf("the failed list was read %d times, want 1", lists)
	}
	if len(s.ahQbits.rows) != 0 {
		t.Fatalf("a failed list marked the client as down: %+v", s.ahQbits.rows)
	}
}

func TestWaitingLoop_ByNameNeedsTheSameSize(t *testing.T) {
	arrSrv := noGrabSonarr(t, 20991652659)
	q := qbitListing(t, []map[string]any{
		{"hash": "bbb", "name": loopPack, "total_size": int64(9000000000)},
	})
	s, cfg, inst := loopServer(t, arrSrv.URL, q.URL)
	resp := runLoopJob(t, s, cfg, inst, "apply", true)
	if resp.Totals.ReconcileWaitingLoops != 0 || len(arrSrv.deleted) != 0 {
		t.Fatalf("a torrent of another size is not the same release: %+v", resp.ReconcileWaiting)
	}
}

func TestSameSize(t *testing.T) {
	for _, c := range []struct {
		release float64
		torrent int64
		want    bool
	}{
		{20991652659, 20990534734, true},
		{100, 100, true},
		{100, 98, false},
		{0, 5, false},
		{5, 0, false},
	} {
		if got := sameSize(c.release, c.torrent); got != c.want {
			t.Errorf("sameSize(%v, %v) = %v", c.release, c.torrent, got)
		}
	}
}
