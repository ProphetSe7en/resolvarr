package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/core"
)

func libraryScenario(t *testing.T) chainScenario {
	t.Helper()
	for _, c := range chainScenarios() {
		if c.Name == "r1/discover+tag/preview" {
			return c
		}
	}
	t.Fatal("library scenario not found")
	return chainScenario{}
}

func postRun(t *testing.T, s *Server, action string, req any) (int, runJobView) {
	t.Helper()
	rb, _ := json.Marshal(req)
	body, _ := json.Marshal(map[string]json.RawMessage{"action": json.RawMessage(`"` + action + `"`), "request": rb})
	rr := httptest.NewRecorder()
	s.handleStartRun(rr, httptest.NewRequest("POST", "/api/runs", bytes.NewReader(body)))
	var v runJobView
	_ = json.Unmarshal(rr.Body.Bytes(), &v)
	return rr.Code, v
}

func getRun(t *testing.T, s *Server, id string) runJobView {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/runs/"+id, nil)
	req.SetPathValue("id", id)
	rr := httptest.NewRecorder()
	s.handleGetRun(rr, req)
	var v runJobView
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatalf("get run: %v (%s)", err, rr.Body.String())
	}
	return v
}

func waitRun(t *testing.T, s *Server, id string) runJobView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if v := getRun(t, s, id); v.State != runStateRunning {
			return v
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("run %s still running", id)
	return runJobView{}
}

// blocking runs handler h the old way and returns status and body.
func blocking(h http.HandlerFunc, path string, req any) (int, []byte) {
	b, _ := json.Marshal(req)
	rr := httptest.NewRecorder()
	h(rr, httptest.NewRequest("POST", path, bytes.NewReader(b)))
	return rr.Code, rr.Body.Bytes()
}

// A background run returns exactly what the blocking endpoint returns.
func TestRunJobs_ResultMatchesBlocking(t *testing.T) {
	cr := newChainServer(t, libraryScenario(t))
	s := cr.s
	cases := []struct {
		action string
		req    map[string]any
		h      http.HandlerFunc
		path   string
	}{
		{"tag", map[string]any{"instanceId": "r1", "mode": "preview"}, s.handleScanRun, "/api/scan/run"},
		{"discover", map[string]any{"instanceId": "r1", "mode": "preview"}, s.handleScanRun, "/api/scan/run"},
		{"audiotags", map[string]any{"instanceId": "r1", "mode": "preview"}, s.handleScanRun, "/api/scan/run"},
		{"videotags", map[string]any{"instanceId": "r1", "mode": "preview"}, s.handleScanRun, "/api/scan/run"},
		{"recover", map[string]any{"instanceId": "s1", "mode": "preview"}, s.handleScanRun, "/api/scan/run"},
		{"missingepisodes", map[string]any{"instanceId": "s1", "threshold": 0.5, "includeContinuing": true, "includeEnded": true},
			s.handleMissingEpisodesPreview, "/api/scan/missing-episodes/preview"},
		{"tbarefresh", map[string]any{"instanceId": "s1", "includeContinuing": true, "includeEnded": true},
			s.handleTbaRefreshPreview, "/api/scan/tba-refresh/preview"},
	}
	for _, c := range cases {
		t.Run(c.action, func(t *testing.T) {
			blockReq := map[string]any{}
			for k, v := range c.req {
				blockReq[k] = v
			}
			if c.path == "/api/scan/run" {
				blockReq["action"] = c.action
			}
			wantCode, wantBody := blocking(c.h, c.path, blockReq)
			t.Logf("blocking HTTP %d, %d bytes", wantCode, len(wantBody))

			code, v := postRun(t, s, c.action, c.req)
			if code != http.StatusAccepted || v.ID == "" || v.State != runStateRunning && v.State != runStateDone {
				t.Fatalf("start: HTTP %d %+v", code, v)
			}
			got := waitRun(t, s, v.ID)
			if got.Status != wantCode {
				t.Fatalf("status %d, blocking gave %d (%s)", got.Status, wantCode, wantBody)
			}
			if wantCode >= 400 {
				if got.State != runStateFailed {
					t.Fatalf("state %s for HTTP %d", got.State, wantCode)
				}
				return
			}
			if got.State != runStateDone {
				t.Fatalf("state %s (%s)", got.State, got.Error)
			}
			if norm(t, got.Result) != norm(t, wantBody) {
				t.Fatalf("result differs from blocking\n got: %s\nwant: %s", got.Result, wantBody)
			}
		})
	}
}

// norm re-encodes JSON and drops fields that carry the time of the
// call, so two calls of the same scan compare equal.
func norm(t *testing.T, b []byte) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("not JSON: %s", b)
	}
	var strip func(any) any
	strip = func(x any) any {
		switch m := x.(type) {
		case map[string]any:
			for _, k := range []string{"generatedAt", "startedAt", "finishedAt", "durationMs", "elapsedMs", "logPath"} {
				delete(m, k)
			}
			for k, e := range m {
				m[k] = strip(e)
			}
		case []any:
			for i := range m {
				m[i] = strip(m[i])
			}
		}
		return x
	}
	out, _ := json.Marshal(strip(v))
	return string(out)
}

func TestRunJobs_Cancel(t *testing.T) {
	sc := libraryScenario(t)
	sc.Hold = "/api/v3/movie"
	s := newChainServer(t, sc).s
	_, v := postRun(t, s, "tag", map[string]any{"instanceId": "r1", "mode": "preview"})
	if getRun(t, s, v.ID).State != runStateRunning {
		t.Fatal("run should be waiting on the held Radarr call")
	}
	req := httptest.NewRequest("POST", "/api/runs/"+v.ID+"/cancel", nil)
	req.SetPathValue("id", v.ID)
	rr := httptest.NewRecorder()
	s.handleCancelRun(rr, req)
	if rr.Code != 200 {
		t.Fatalf("cancel: HTTP %d", rr.Code)
	}
	if got := waitRun(t, s, v.ID); got.State != runStateCancelled {
		t.Fatalf("state = %s (%s)", got.State, got.Error)
	}
	// Cancelling a finished run changes nothing.
	s.handleCancelRun(httptest.NewRecorder(), req)
	if got := getRun(t, s, v.ID); got.State != runStateCancelled {
		t.Fatalf("state after second cancel = %s", got.State)
	}
}

func TestRunJobs_StartErrors(t *testing.T) {
	s := newChainServer(t, libraryScenario(t)).s
	for _, c := range []struct{ action, want string }{
		{"bogus", "unknown action"},
		{"grabRename", "cannot be started as a run"}, // webhook only
	} {
		code, _ := postRun(t, s, c.action, map[string]any{})
		if code != 400 {
			t.Errorf("%s: HTTP %d, want 400", c.action, code)
		}
	}
	rr := httptest.NewRecorder()
	s.handleStartRun(rr, httptest.NewRequest("POST", "/api/runs", strings.NewReader(`{"action":"tag","request":null}`)))
	if rr.Code != 400 {
		t.Errorf("null request: HTTP %d, want 400", rr.Code)
	}
	// A handler refusal is a failed run with the handler's message.
	_, v := postRun(t, s, "tag", map[string]any{"instanceId": "nope", "mode": "preview"})
	got := waitRun(t, s, v.ID)
	if got.State != runStateFailed || got.Error == "" || got.Status < 400 {
		t.Fatalf("got %+v", got)
	}
	if getRun(t, s, "missing").ID != "" {
		t.Error("unknown run id should 404")
	}
}

// Every registry action with a one-off path can be started as a run,
// and the run table names no path the registry doesn't.
func TestRunJobs_OneOffPathsBound(t *testing.T) {
	s := &Server{}
	bound := s.oneOffRunHandlers()
	declared := map[string]bool{}
	for _, d := range core.Actions() {
		if d.OneOffPath == "" {
			continue
		}
		declared[d.OneOffPath] = true
		if _, ok := bound[d.OneOffPath]; !ok && d.ScanAction == "" {
			t.Errorf("%s: one-off path %s has no run handler", d.ID, d.OneOffPath)
		}
	}
	for p := range bound {
		if !declared[p] {
			t.Errorf("run handler for %s, which no action declares", p)
		}
	}
}

// Scheduled runs show up as runs and can be cancelled.
func TestRunJobs_Schedules(t *testing.T) {
	cr := newChainServer(t, chainScenario{Inst: "r1", Mode: core.JobModeCombined, Run: "preview",
		Modes: []core.JobMode{core.JobModeAudioTags}})
	sum, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.job)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	runs := cr.s.runs().list()
	if len(runs) != 1 {
		t.Fatalf("runs = %d", len(runs))
	}
	v := runs[0].view(true)
	if v.Source != "schedule" || v.ScheduleID != "job" || v.Action != "combined" || v.State != runStateDone || v.Result != nil {
		t.Fatalf("view = %+v (summary %q)", v, sum.Summary)
	}

	sc := libraryScenario(t)
	sc.Hold = "/api/v3/movie"
	cr = newChainServer(t, sc)
	cr.job.Options.CombinedModes = []core.JobMode{core.JobModeTag}
	done := make(chan error, 1)
	go func() {
		_, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.job)
		done <- err
	}()
	var j *runJob
	for i := 0; i < 1000 && j == nil; i++ {
		if l := cr.s.runs().list(); len(l) == 1 {
			j = l[0]
		} else {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if j == nil {
		t.Fatal("scheduled run not listed")
	}
	j.requestCancel()
	select {
	case err := <-done:
		if !errors.Is(err, core.ErrRunCancelled) {
			t.Fatalf("cancelled schedule returned %v, want ErrRunCancelled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not stop the schedule")
	}
	if got := j.view(false); got.State != runStateCancelled {
		t.Fatalf("state = %s", got.State)
	}
}

func TestRunJobs_Progress(t *testing.T) {
	// Outside a run every report is a no-op.
	reportRunTotal(context.Background(), 5)
	reportRunItem(context.Background(), 1, "x")
	reportRunPhase(context.Background(), "tag", 1, 2)

	j, ctx := (&runJobs{jobs: map[string]*runJob{}}).start(context.Background(), "tag", "r1", "manual", "")
	reportRunPhase(ctx, "Tag", 2, 3)
	reportRunTotal(ctx, 10)
	reportRunItem(ctx, 4, "Some Movie")
	reportRunCounts(ctx, runCount{"cached", 3}, runCount{"failed", 1})
	p := j.view(false).Progress
	want := runProgress{Phase: "Tag", PhaseIndex: 2, PhaseCount: 3, Processed: 4, Total: 10, Current: "Some Movie",
		Counts: []runCount{{"cached", 3}, {"failed", 1}}}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("progress = %+v", p)
	}
	// The view is a copy: later reports must not change it.
	reportRunCounts(ctx, runCount{"cached", 9}, runCount{"failed", 1})
	if p.Counts[0].N != 3 {
		t.Fatalf("view shares counts with the run: %+v", p.Counts)
	}
	reportRunPhase(ctx, "Audio", 3, 3)
	if p := j.view(false).Progress; p.Total != 0 || p.Processed != 0 || p.Phase != "Audio" || len(p.Counts) != 0 {
		t.Fatalf("new phase should reset counters: %+v", p)
	}
}

func TestRunJobs_Prune(t *testing.T) {
	tbl := &runJobs{jobs: map[string]*runJob{}}
	old, _ := tbl.start(context.Background(), "tag", "", "manual", "")
	old.finish(200, nil, nil)
	old.mu.Lock()
	old.finishedAt = time.Now().Add(-2 * runJobKeepFor)
	old.mu.Unlock()
	running, _ := tbl.start(context.Background(), "tag", "", "manual", "")
	for i := 0; i < runJobKeepFinished+5; i++ {
		j, _ := tbl.start(context.Background(), "tag", "", "manual", "")
		j.finish(200, nil, nil)
	}
	l := tbl.list()
	if tbl.get(old.id) != nil {
		t.Error("old finished run kept")
	}
	if tbl.get(running.id) == nil {
		t.Error("running run pruned")
	}
	if len(l) != runJobKeepFinished+1 {
		t.Errorf("kept %d runs, want %d", len(l), runJobKeepFinished+1)
	}
}

// Progress reported from inside real runs reaches the run.
func TestRunJobs_ProgressFromRuns(t *testing.T) {
	sc := libraryScenario(t)
	sc.Get = map[string]string{"/api/v3/series": `[{"id":7,"title":"Show A","status":"continuing","monitored":true},{"id":8,"title":"Show B","status":"ended","monitored":true}]`}
	s := newChainServer(t, sc).s

	_, v := postRun(t, s, "missingepisodes", map[string]any{"instanceId": "s1", "threshold": 0.5, "includeContinuing": true, "includeEnded": true})
	got := waitRun(t, s, v.ID)
	if got.State != runStateDone || got.Progress.Total != 2 || got.Progress.Processed != 2 {
		t.Fatalf("missing episodes progress = %+v (%s)", got.Progress, got.State)
	}

	_, v = postRun(t, s, "audiotags", map[string]any{"instanceId": "s1", "mode": "preview"})
	if got := waitRun(t, s, v.ID); got.Progress.Total != 2 || got.Progress.Processed != 2 {
		t.Fatalf("sonarr audio tags progress = %+v", got.Progress)
	}

	// DV detail reports its cached / extracted / failed tallies.
	env := newAutoEnv(t)
	rs := env.server(t, env.library(t, nil, false), func(c *core.Config) { c.DvDetail = core.DvDetailConfig{Enabled: true, Prefix: "dv-"} })
	_, v = postRun(t, rs, "dvdetail", map[string]any{"instanceId": "radarr-1", "mode": "preview", "bypassDvCache": true})
	if got := waitRun(t, rs, v.ID); got.Progress.Total == 0 || len(got.Progress.Counts) != 3 ||
		got.Progress.Counts[1].Label != "extracted" || got.Progress.Counts[1].N == 0 {
		t.Fatalf("dv detail progress = %+v (%s %s)", got.Progress, got.State, got.Error)
	}

	cr := newChainServer(t, chainScenario{Inst: "r1", Mode: core.JobModeCombined, Run: "preview",
		Modes: []core.JobMode{core.JobModeAudioTags, core.JobModeVideoTags}})
	if _, err := newSchedulerRunner(cr.s).RunSchedule(context.Background(), cr.job); err != nil {
		t.Fatal(err)
	}
	p := cr.s.runs().list()[0].view(false).Progress
	if p.PhaseIndex != 2 || p.PhaseCount != 2 || p.Phase == "" {
		t.Fatalf("chain progress = %+v", p)
	}
}

func TestRunJobs_Limits(t *testing.T) {
	// Only the newest finished runs keep their result.
	tbl := &runJobs{jobs: map[string]*runJob{}}
	var ids []string
	for i := 0; i < runJobKeepResults+2; i++ {
		j, _ := tbl.start(context.Background(), "tag", "", "manual", "")
		j.finish(200, []byte(`{"n":1}`), nil)
		j.mu.Lock()
		j.finishedAt = time.Now().Add(time.Duration(i) * time.Second)
		j.mu.Unlock()
		ids = append(ids, j.id)
	}
	tbl.list()
	if v := tbl.get(ids[0]).view(true); v.Result != nil || !v.ResultExpired {
		t.Errorf("oldest run kept its result: %+v", v)
	}
	if v := tbl.get(ids[len(ids)-1]).view(true); v.Result == nil || v.ResultExpired {
		t.Errorf("newest run lost its result: %+v", v)
	}

	// No more than runJobMaxManual manual runs at once.
	sc := libraryScenario(t)
	sc.Hold = "/api/v3/movie"
	s := newChainServer(t, sc).s
	for i := 0; i < runJobMaxManual; i++ {
		if code, _ := postRun(t, s, "tag", map[string]any{"instanceId": "r1", "mode": "preview"}); code != 202 {
			t.Fatalf("run %d: HTTP %d", i, code)
		}
	}
	if code, _ := postRun(t, s, "tag", map[string]any{"instanceId": "r1", "mode": "preview"}); code != 429 {
		t.Fatalf("run over the limit: HTTP %d, want 429", code)
	}
	for _, j := range s.runs().list() {
		j.requestCancel()
		<-j.done
	}
	// Plex sync names its Arr instance as arrInstanceId.
	_, v := postRun(t, s, "plexsync", map[string]any{"arrInstanceId": "r1"})
	if v.InstanceID != "r1" {
		t.Errorf("plexsync run instance = %q", v.InstanceID)
	}
	waitRun(t, s, v.ID)
}

// Once a run has settled its outcome, a late cancel is refused, so the
// history and the run state agree.
func TestRunJobs_LateCancelRefused(t *testing.T) {
	j, _ := (&runJobs{jobs: map[string]*runJob{}}).start(context.Background(), "combined", "r1", "schedule", "s")
	if j.settle() {
		t.Fatal("settled as cancelled without a cancel")
	}
	j.requestCancel()
	j.finish(0, nil, nil)
	if v := j.view(false); v.State != runStateDone {
		t.Fatalf("late cancel changed the state to %s", v.State)
	}

	j2, _ := (&runJobs{jobs: map[string]*runJob{}}).start(context.Background(), "combined", "r1", "schedule", "s")
	j2.requestCancel()
	if !j2.settle() {
		t.Fatal("cancel before settle not reported")
	}
}
