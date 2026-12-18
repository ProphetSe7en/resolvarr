package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

// A season pack Sonarr keeps trying to send to qBittorrent, which has it
// already. The first grab is in the history, the later attempts are not.
const loopPack = "Example.Show.S01.2160p.WEB-DL.H.265-GRP"

type loopSonarr struct {
	*httptest.Server
	queue   []map[string]any
	indexer string // of the grab in the history
	deleted []string
}

func newLoopSonarr(t *testing.T) *loopSonarr {
	t.Helper()
	l := &loopSonarr{indexer: "Tracker (Prowlarr)"}
	added := time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)
	for ep := 1; ep <= 3; ep++ {
		l.queue = append(l.queue, map[string]any{
			"id": 900 + ep, "title": loopPack, "status": "downloadClientUnavailable", "protocol": "torrent",
			"seriesId": 7, "episodeId": 100 + ep, "added": added, "indexer": "Tracker (Prowlarr)",
		})
	}
	l.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodDelete:
			l.deleted = append(l.deleted, r.URL.String())
			l.queue = nil // one row takes the whole pack out
		case r.URL.Path == "/api/v3/queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"records": l.queue})
		case r.URL.Path == "/api/v3/history/series":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"eventType": "grabbed", "date": "2026-11-29T19:24:00Z", "sourceTitle": loopPack,
				"downloadId": strings.ToUpper(hashSingle), "seriesId": 7, "episodeId": 101, "data": map[string]any{"indexer": l.indexer},
			}})
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(l.Close)
	return l
}

func loopServer(t *testing.T, sonarr string, qbits ...string) (*Server, core.Config, *core.Instance) {
	t.Helper()
	s := blocklistServer(t, sonarr, "")
	if err := s.App.Config.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "s1", Name: "Sonarr 4K", Type: "sonarr", URL: sonarr, APIKey: "k"}}
		for n, u := range qbits {
			c.QbitInstances = append(c.QbitInstances, core.QbitInstance{ID: fmt.Sprintf("q%d", n), Name: fmt.Sprintf("qBit %d", n), URL: u})
		}
	}); err != nil {
		t.Fatal(err)
	}
	cfg := s.App.Config.Get()
	return s, cfg, &cfg.Instances[0]
}

func runLoopJob(t *testing.T, s *Server, cfg core.Config, inst *core.Instance, mode string, blocklist bool) *scanResponse {
	t.Helper()
	job := core.ScheduledJob{InstanceID: "s1", Reconcile: &core.ReconcileConfig{BlocklistRegrabs: blocklist}}
	resp, _, aerr := s.runReconcileForJob(context.Background(), cfg, inst, "sonarr", job, mode)
	if aerr != nil {
		t.Fatal(aerr.Message)
	}
	return resp
}

func TestWaitingLoop_FoundInQbit(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	other := newFakeQbitWithCategories(t, map[string]string{})
	q := newFakeQbitWithCategories(t, map[string]string{hashSingle: "tv-uhd"})
	s, cfg, inst := loopServer(t, arrSrv.URL, other.srv.URL, q.srv.URL)

	resp := runLoopJob(t, s, cfg, inst, "preview", true)
	if len(resp.ReconcileWaiting) != 3 || resp.Totals.ReconcileWaitingLoops != 1 {
		t.Fatalf("want 3 rows and 1 loop, got %d and %d", len(resp.ReconcileWaiting), resp.Totals.ReconcileWaitingLoops)
	}
	if w := resp.ReconcileWaiting[2]; !w.Loop || w.LoopClient != "qBit 1" || w.LoopCategory != "tv-uhd" || w.Blocklisted {
		t.Fatalf("row: %+v", w)
	}
	if len(arrSrv.deleted) != 0 {
		t.Fatalf("blocklisted without being asked: %v", arrSrv.deleted)
	}
}

func TestWaitingLoop_NotALoop(t *testing.T) {
	cases := map[string]func(*loopSonarr) map[string]string{
		"the torrent is gone from qBittorrent": func(*loopSonarr) map[string]string { return map[string]string{} },
		"the grab was from another indexer": func(l *loopSonarr) map[string]string {
			l.indexer = "Other (Prowlarr)"
			return map[string]string{hashSingle: "tv"}
		},
		"held by a delay profile": func(l *loopSonarr) map[string]string {
			for _, r := range l.queue {
				r["status"] = "delay"
			}
			return map[string]string{hashSingle: "tv"}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			arrSrv := newLoopSonarr(t)
			q := newFakeQbitWithCategories(t, change(arrSrv))
			s, cfg, inst := loopServer(t, arrSrv.URL, q.srv.URL)
			resp := runLoopJob(t, s, cfg, inst, "apply", true)
			if resp.ReconcileWaiting[0].Loop || resp.Totals.ReconcileWaitingLoops != 0 || len(arrSrv.deleted) != 0 {
				t.Fatalf("called a loop: %+v, deleted %v", resp.ReconcileWaiting[0], arrSrv.deleted)
			}
		})
	}
}

func TestWaitingLoop_RuleBlocklists(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	q := newFakeQbitWithCategories(t, map[string]string{hashSingle: "tv-uhd"})
	s, cfg, inst := loopServer(t, arrSrv.URL, q.srv.URL)

	if runLoopJob(t, s, cfg, inst, "preview", true); len(arrSrv.deleted) != 0 {
		t.Fatalf("a preview blocklisted: %v", arrSrv.deleted)
	}
	resp := runLoopJob(t, s, cfg, inst, "apply", true)
	if len(arrSrv.deleted) != 1 || resp.Totals.ReconcileBlocklisted != 1 || !resp.ReconcileWaiting[2].Blocklisted {
		t.Fatalf("deleted %v, totals %+v", arrSrv.deleted, resp.Totals)
	}
	for _, want := range []string{"blocklist=true", "removeFromClient=false", "skipRedownload=true"} {
		if !strings.Contains(arrSrv.deleted[0], want) {
			t.Errorf("%s lacks %s", arrSrv.deleted[0], want)
		}
	}
}

func TestWaitingLoop_RuleLeavesNewOnes(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	for _, r := range arrSrv.queue {
		r["added"] = time.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
	}
	q := newFakeQbitWithCategories(t, map[string]string{hashSingle: "tv-uhd"})
	s, cfg, inst := loopServer(t, arrSrv.URL, q.srv.URL)
	if runLoopJob(t, s, cfg, inst, "apply", true); len(arrSrv.deleted) != 0 {
		t.Fatalf("blocklisted after 10 minutes: %v", arrSrv.deleted)
	}
}

// Blocklist on the page: all rows of the pack count as done after one call.
func TestBlocklistWaiting_FromThePage(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	s, _, _ := loopServer(t, arrSrv.URL)
	body, _ := json.Marshal(blocklistStuckRequest{QueueIDs: []int{901, 902, 903, 5}})
	req := httptest.NewRequest("POST", "/api/instances/s1/queue/blocklist", strings.NewReader(string(body)))
	req.SetPathValue("id", "s1")
	rec := httptest.NewRecorder()
	s.handleBlocklistStuckQueueItems(rec, req)
	var got struct {
		Results []blocklistStuckResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	if len(got.Results) != 4 || !got.Results[0].Blocklisted || !got.Results[2].Blocklisted || got.Results[3].Error == "" {
		t.Fatalf("results: %+v", got.Results)
	}
	if len(arrSrv.deleted) != 1 || strings.Contains(arrSrv.deleted[0], "skipRedownload") {
		t.Fatalf("calls: %v", arrSrv.deleted)
	}
}

func healthTitles(issues []apphealth.Issue) string {
	var out []string
	for _, i := range issues {
		if i.Key != "" {
			out = append(out, i.Key+" | "+i.Title)
		}
	}
	return strings.Join(out, "\n")
}

func TestAppHealthQueue_Loop(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	q := newFakeQbitWithCategories(t, map[string]string{hashSingle: "tv-uhd"})
	s, _, _ := loopServer(t, arrSrv.URL, q.srv.URL)
	got := s.appHealthQueue(context.Background(), apphealth.App{ID: "sonarr:s1", Kind: "sonarr", Name: "Sonarr 4K"}, nil)
	if healthTitles(got) != "loop:"+hashSingle+" | Possible grab loop: "+loopPack {
		t.Fatalf("got %q", healthTitles(got))
	}
	if !strings.Contains(got[0].Help, "already in qBit 0, in the category tv-uhd") || len(arrSrv.deleted) != 0 {
		t.Fatalf("help %q, deleted %v", got[0].Help, arrSrv.deleted)
	}
}

// When qBittorrent cannot be asked, nobody knows: nothing new is told, and
// what was told before is not called solved.
func TestAppHealthQueue_QbitDown(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	s, _, _ := loopServer(t, arrSrv.URL, down.URL)
	got := s.appHealthQueue(context.Background(), apphealth.App{ID: "sonarr:s1", Kind: "sonarr", Name: "Sonarr 4K"}, nil)
	if len(got) != 1 || got[0].Key != "" {
		t.Fatalf("got %+v", got)
	}
}

// A refused login is tried once, not at every reading: qBittorrent bans an
// address after five.
func TestAppHealthQueue_RefusedLoginIsNotRepeated(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	logins := 0
	q := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logins++
		_, _ = w.Write([]byte("Fails."))
	}))
	t.Cleanup(q.Close)
	s, _, _ := loopServer(t, arrSrv.URL, q.URL)
	login := func(pass string) {
		if err := s.App.Config.Update(func(c *core.Config) {
			c.QbitInstances = []core.QbitInstance{{ID: "q0", Name: "qBit 0", URL: q.URL, Username: "u", Password: pass}}
		}); err != nil {
			t.Fatal(err)
		}
	}
	login("wrong")
	for range 4 {
		s.appHealthQueue(context.Background(), apphealth.App{ID: "sonarr:s1", Kind: "sonarr", Name: "Sonarr 4K"}, nil)
	}
	if logins != 1 {
		t.Fatalf("%d logins, want 1", logins)
	}
	login("changed")
	if s.appHealthQueue(context.Background(), apphealth.App{ID: "sonarr:s1", Kind: "sonarr"}, nil); logins != 2 {
		t.Fatalf("%d logins after the change, want 2", logins)
	}
}

func stuckItem(id, msg string) arr.QueueItem {
	q := arr.QueueItem{ID: 1, DownloadID: id, Title: "Example.Show.S01E01-GRP", Status: "completed", TrackedDownloadState: "importBlocked", SeriesID: 7, EpisodeID: 101}
	_ = json.Unmarshal([]byte(`[{"title":"Example.Show.S01E01-GRP","messages":[`+fmt.Sprintf("%q", msg)+`]}]`), &q.StatusMessages)
	return q
}

type noHistory struct{ err error }

func (h noHistory) ListHistoryForMovie(context.Context, int) ([]arr.HistoryRecord, error) {
	return nil, h.err
}
func (h noHistory) ListHistoryForSeries(context.Context, int) ([]arr.HistoryRecord, error) {
	return nil, h.err
}

func TestAppHealthQueue_Stuck(t *testing.T) {
	const byID = "Found matching series via grab history, but release was matched to series by ID."
	name := stuckItem("AA", byID)
	pack2 := name
	pack2.ID, pack2.EpisodeID = 2, 102
	unknownByID := stuckItem("CC", byID)
	unknownByID.SeriesID = 0
	unknown := stuckItem("DD", "No matching series")
	unknown.SeriesID = 0
	busy := stuckItem("EE", "")
	busy.Status = "downloading"
	usenet := stuckItem("FF", "x")
	usenet.Protocol = "usenet"
	queue := []arr.QueueItem{name, pack2, stuckItem("BB", "Not a Custom Format upgrade for existing episode file(s)"), unknownByID, unknown, busy, usenet}

	r := queueReading{app: "Sonarr", kind: "sonarr", now: time.Now(), loops: newWaitingLoops(noHistory{errors.New("no")}, "sonarr", nil, nil)}
	got := r.issues(context.Background(), queue)
	const title = " | Not imported: Example.Show.S01E01-GRP"
	if want := "stuck:aa" + title + "\nstuck:bb" + title + "\nstuck:cc" + title; healthTitles(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", healthTitles(got), want)
	}
	if got[0].Message != byID || !strings.Contains(got[0].Help, "Fix name") || !strings.Contains(got[0].Help, "Grab rename") {
		t.Errorf("name: %+v", got[0])
	}
	if !strings.Contains(got[1].Help, "as good or better") || !strings.Contains(got[1].Help, "A rule with") {
		t.Errorf("upgrade: %+v", got[1])
	}
	r.tips = ruleTips{fixesTitles: true, clearsStuck: true}
	if got = r.issues(context.Background(), queue); strings.Contains(got[0].Help+got[1].Help, "rule") {
		t.Errorf("told to make a rule that is there: %q %q", got[0].Help, got[1].Help)
	}
	if apphealth.Certain(got) != 0 {
		t.Error("a stuck download must last before it is shown")
	}
}

// The rule step: a moved download that would be grabbed again is
// blocklisted too, only when the rule asks for it.
func TestRunReconcileApply_BlocklistsWhatWouldComeBack(t *testing.T) {
	for _, c := range []struct {
		on            bool
		before, after string
		blocked       int
	}{
		{on: false},
		{on: true, blocked: 1},
		{on: true, before: "stoppedUP"},
		// Moving the files hides that it was stopped.
		{on: true, before: "stoppedUP", after: "moving"},
		{on: true, before: "stalledUP", after: "moving", blocked: 1},
	} {
		on, want := c.on, c.blocked
		var deleted []string
		sonarr := fakeSonarrForReconcile(t, true)
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				deleted = append(deleted, r.URL.Path)
				return
			}
			if r.URL.Path == "/api/v3/command" {
				_, _ = w.Write([]byte(`{"id":1,"status":"completed"}`))
				return
			}
			if r.URL.Path == "/api/v3/queue" {
				row := func(id int, hash string, ep, score int) map[string]any {
					return map[string]any{"id": id, "downloadId": hash, "title": "Show " + hash[:1], "status": "completed",
						"trackedDownloadState": "importBlocked", "customFormatScore": score, "seriesId": 7, "episodeId": ep, "downloadClient": "qBit 0"}
				}
				// The file scores 100 on disk. The name of one download scores more.
				_ = json.NewEncoder(w).Encode(map[string]any{"records": []any{row(1, hashSingle, 103, 5000), row(2, hashAlready, 104, 50)}})
				return
			}
			resp, err := http.Get(sonarr.URL + r.URL.String())
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}))
		t.Cleanup(proxy.Close)
		q := newFakeQbitWithCategories(t, map[string]string{hashSingle: "tv", hashAlready: "tv"})
		q.before, q.after = c.before, c.after
		s, cfg, inst := loopServer(t, proxy.URL, q.srv.URL)
		resp, aerr := s.runReconcile(context.Background(), cfg, inst, "sonarr", scanRunRequest{
			InstanceID: "s1", Mode: "apply", ReconcileBlocklistRegrabs: on,
			ReconcileTargets: []scanReconcileTarget{{QbitInstanceID: "q0", PostCategory: "cleanup"}},
		})
		if aerr != nil {
			t.Fatal(aerr.Message)
		}
		if resp.Totals.ReconcileRecategorised != 2 || !resp.Reconcile[0].RegrabLikely || resp.Reconcile[1].RegrabLikely {
			t.Fatalf("totals %+v, rows %+v", resp.Totals, resp.Reconcile)
		}
		if len(deleted) != want || resp.Totals.ReconcileBlocklisted != want || resp.Reconcile[0].Blocklisted != (want == 1) ||
			(resp.Reconcile[0].BlocklistError != "") != (on && want == 0) {
			t.Fatalf("%+v: deleted %v, totals %+v", c, deleted, resp.Totals)
		}
		if want == 1 && deleted[0] != "/api/v3/queue/1" {
			t.Fatalf("wrong one: %v", deleted)
		}
	}
}

// Only wrong by name: the finished download is in the queue, and the app
// tries to grab it again. A new name solves it, a blocklist would not.
func TestWaitingLoop_AlsoFinishedInQueue(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	arrSrv.queue = append(arrSrv.queue, map[string]any{
		"id": 950, "title": loopPack, "status": "completed", "trackedDownloadState": "importBlocked", "protocol": "torrent",
		"downloadId": strings.ToUpper(hashSingle),
	})
	q := newFakeQbitWithCategories(t, map[string]string{hashSingle: "tv"})
	s, cfg, inst := loopServer(t, arrSrv.URL, q.srv.URL)
	resp := runLoopJob(t, s, cfg, inst, "apply", true)
	if w := resp.ReconcileWaiting[0]; w.Loop || !w.AlsoFinished || len(arrSrv.deleted) != 0 {
		t.Fatalf("row %+v, deleted %v", w, arrSrv.deleted)
	}
}

func TestWaitingLoop_EveryClientMustAnswer(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	q := newFakeQbitWithCategories(t, map[string]string{hashSingle: "tv"})
	s, cfg, inst := loopServer(t, arrSrv.URL, down.URL, q.srv.URL)
	resp := runLoopJob(t, s, cfg, inst, "apply", true)
	if resp.ReconcileWaiting[0].Loop || len(arrSrv.deleted) != 0 {
		t.Fatalf("a client is down: %+v, deleted %v", resp.ReconcileWaiting[0], arrSrv.deleted)
	}
}

// A rule without the choice runs as it did before the choice was there.
func TestWaitingLoop_NotCheckedWhenOff(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	var asked atomic.Int32
	q := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer q.Close()
	s, cfg, inst := loopServer(t, arrSrv.URL, q.URL)
	resp := runLoopJob(t, s, cfg, inst, "apply", false)
	if asked.Load() != 0 || reconcileFound(resp) || len(resp.ReconcileWaiting) != 3 {
		t.Fatalf("asked %d times, found %v", asked.Load(), reconcileFound(resp))
	}
}

// qBittorrent bans an address after some wrong logins.
func TestQbitFinder_OneLogin(t *testing.T) {
	var logins atomic.Int32
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/auth/login") {
			logins.Add(1)
			w.WriteHeader(status)
			_, _ = w.Write([]byte("Fails."))
		}
	}))
	defer srv.Close()
	s, _, _ := loopServer(t, "http://127.0.0.1:1", srv.URL)
	if err := s.App.Config.Update(func(c *core.Config) { c.QbitInstances[0].Username, c.QbitInstances[0].Password = "u", "wrong" }); err != nil {
		t.Fatal(err)
	}
	ask := func(f *qbitFinder) {
		for range 5 {
			if _, _, err := f.holders(context.Background(), hashSingle); err == nil {
				t.Error("no error")
			}
		}
	}
	ask(newQbitFinder(s))
	if logins.Load() != 1 {
		t.Errorf("one run: %d logins", logins.Load())
	}
	logins.Store(0)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); ask(s.ahQbitFinder()) }()
	}
	wg.Wait()
	if logins.Load() != 1 {
		t.Errorf("four apps at the same time: %d logins", logins.Load())
	}
	// A ban passes, a wrong password does not.
	status = http.StatusForbidden
	s.ahQbits.rows = nil
	ask(s.ahQbitFinder())
	for id, d := range s.ahQbits.rows {
		c := reconcileClient{id: id, login: d.login}
		if s.ahQbits.down(c, time.Now()) == nil || s.ahQbits.down(c, time.Now().Add(2*time.Hour)) != nil {
			t.Errorf("a ban must pass after a while: %+v", d.until)
		}
		c.login = "changed"
		if s.ahQbits.down(c, time.Now()) != nil {
			t.Error("a changed login must be tried")
		}
	}
}

func TestAppHealthQueue_ClientDown(t *testing.T) {
	arrSrv := newLoopSonarr(t)
	arrSrv.queue = nil
	s, _, _ := loopServer(t, arrSrv.URL)
	a := apphealth.App{ID: "sonarr:s1", Kind: "sonarr", Name: "Sonarr"}
	if out := s.appHealthQueue(context.Background(), a, nil); len(out) != 0 {
		t.Errorf("empty queue: %+v", out)
	}
	if out := s.appHealthQueue(context.Background(), a, []apphealth.Issue{{Key: "health:DownloadClientStatusCheck"}}); len(out) != 1 {
		t.Errorf("what was stuck must be left alone: %+v", out)
	}
}
