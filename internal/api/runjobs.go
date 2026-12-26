package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"resolvarr/internal/core"
)

// runjobs.go: one way to start, follow and cancel every run.
//
//	POST /api/runs               start an action in the background
//	GET  /api/runs               list running and recent runs
//	GET  /api/runs/{id}          one run, with its result once finished
//	POST /api/runs/{id}/cancel   stop a run
//
// A run started here executes the same handler as the blocking
// endpoint (POST /api/scan/run for scan actions, the action's own
// one-off path otherwise), with a context that belongs to the run
// instead of the browser request, and keeps the response in memory. The
// result is therefore exactly what the blocking call returns, and
// closing the browser no longer stops the run. Scheduled runs register
// here too (source "schedule"), so they can be followed and cancelled.
//
// Progress: code inside a run reports through the run's context
// (reportRunTotal / reportRunItem / reportRunPhase). Code outside a run
// gets a no-op, so the same functions serve blocking calls unchanged.
//
// Nothing here changes what may run at the same time: the DV single
// scan slot and the per-instance schedule lock stay as they are.

const (
	runJobKeepFinished = 50
	runJobKeepFor      = time.Hour
	runJobMaxBody      = 1 << 20
	// Results are large (a full scan response), so only the newest
	// finished runs keep theirs; older ones keep state and error only.
	runJobKeepResults = 5
	// Manual runs at once; more is refused with 429. Scheduled runs
	// are not counted (the scheduler serializes them per instance).
	runJobMaxManual = 4
)

// runJobState values.
const (
	runStateRunning   = "running"
	runStateDone      = "done"
	runStateFailed    = "failed"
	runStateCancelled = "cancelled"
)

// runProgress is what a run has reported about itself so far. Zero
// values mean "not reported": a UI shows an indeterminate bar then.
type runProgress struct {
	Phase      string `json:"phase,omitempty"`      // current step of a multi-step run
	PhaseIndex int    `json:"phaseIndex,omitempty"` // 1-based
	PhaseCount int    `json:"phaseCount,omitempty"`
	Processed  int    `json:"processed"`
	Total      int    `json:"total"`
	Current    string `json:"current,omitempty"` // item being worked on
	// Counts are action-specific tallies shown beside the bar, in
	// order (DV: cached / extracted / failed).
	Counts []runCount `json:"counts,omitempty"`
}

type runCount struct {
	Label string `json:"label"`
	N     int    `json:"n"`
}

type runJob struct {
	id         string
	action     string
	instanceID string
	source     string // "manual" | "schedule"
	scheduleID string
	startedAt  time.Time

	mu         sync.Mutex
	state      string
	finishedAt time.Time
	status     int // HTTP status of the captured response (manual runs)
	errMsg     string
	result     []byte
	resultGone bool // dropped to save memory (runJobKeepResults)
	progress   runProgress
	cancelled  bool
	settled    bool // outcome decided; a cancel is refused from here on

	cancel context.CancelFunc
	done   chan struct{}
}

// runJobView is the JSON shape of a run.
type runJobView struct {
	ID         string          `json:"id"`
	Action     string          `json:"action"`
	InstanceID string          `json:"instanceId,omitempty"`
	Source     string          `json:"source"`
	ScheduleID string          `json:"scheduleId,omitempty"`
	State      string          `json:"state"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	Progress   runProgress     `json:"progress"`
	Status     int             `json:"status,omitempty"`
	Error      string          `json:"error,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
	// ResultExpired is true when the result was dropped because newer
	// runs finished since.
	ResultExpired bool `json:"resultExpired,omitempty"`
}

func (j *runJob) view(withResult bool) runJobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := runJobView{
		ID: j.id, Action: j.action, InstanceID: j.instanceID, Source: j.source,
		ScheduleID: j.scheduleID, State: j.state, StartedAt: j.startedAt,
		Progress: j.progress, Status: j.status, Error: j.errMsg,
	}
	v.Progress.Counts = append([]runCount(nil), j.progress.Counts...)
	if !j.finishedAt.IsZero() {
		t := j.finishedAt
		v.FinishedAt = &t
	}
	if withResult && j.state != runStateRunning && len(j.result) > 0 {
		v.Result = json.RawMessage(j.result)
	}
	v.ResultExpired = j.resultGone
	return v
}

// finish records the outcome. A run whose cancel was requested counts
// as cancelled whatever its handler returned.
func (j *runJob) finish(status int, body []byte, err error) {
	j.mu.Lock()
	j.finishedAt = time.Now()
	j.status = status
	if json.Valid(body) {
		j.result = body
	}
	switch {
	case j.cancelled:
		j.state = runStateCancelled
	case err != nil:
		j.state = runStateFailed
		j.errMsg = err.Error()
	case status >= 400:
		j.state = runStateFailed
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			j.errMsg = e.Error
		} else {
			j.errMsg = http.StatusText(status)
		}
	default:
		j.state = runStateDone
	}
	j.mu.Unlock()
	close(j.done)
}

// settle decides once whether the run counts as cancelled, and refuses
// any cancel after that, so the history, the notification and the run
// state can't disagree when a cancel lands as the run ends. Nil-safe.
func (j *runJob) settle() (cancelled bool) {
	if j == nil {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.settled = true
	return j.cancelled
}

func (j *runJob) requestCancel() {
	j.mu.Lock()
	running := j.state == runStateRunning && !j.settled
	if running {
		j.cancelled = true
	}
	j.mu.Unlock()
	if running {
		j.cancel()
	}
}

// runJobs is the server's table of runs.
type runJobs struct {
	mu   sync.Mutex
	jobs map[string]*runJob
}

func (s *Server) runs() *runJobs {
	s.runJobsMu.Lock()
	defer s.runJobsMu.Unlock()
	if s.runJobs == nil {
		s.runJobs = &runJobs{jobs: map[string]*runJob{}}
	}
	return s.runJobs
}

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// start registers a run and returns it with a context that carries it.
func (t *runJobs) start(parent context.Context, action, instanceID, source, scheduleID string) (*runJob, context.Context) {
	j, ctx, _ := t.startLimited(parent, action, instanceID, source, scheduleID, 0)
	return j, ctx
}

// startLimited is start that refuses (ok=false) when maxRunning runs of
// the same source are already running; 0 means no limit. Counting and
// registering happen under one lock, so concurrent starts can't pass
// the limit together.
func (t *runJobs) startLimited(parent context.Context, action, instanceID, source, scheduleID string, maxRunning int) (*runJob, context.Context, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if maxRunning > 0 {
		n := 0
		for _, o := range t.jobs {
			o.mu.Lock()
			if o.source == source && o.state == runStateRunning {
				n++
			}
			o.mu.Unlock()
		}
		if n >= maxRunning {
			return nil, nil, false
		}
	}
	ctx, cancel := context.WithCancel(parent)
	j := &runJob{
		id: newRunID(), action: action, instanceID: instanceID, source: source,
		scheduleID: scheduleID, startedAt: time.Now(), state: runStateRunning,
		cancel: cancel, done: make(chan struct{}),
	}
	t.prune()
	t.jobs[j.id] = j
	return j, context.WithValue(ctx, runJobKey{}, j), true
}

// prune drops finished runs older than runJobKeepFor and keeps at most
// runJobKeepFinished finished runs. Caller holds t.mu.
func (t *runJobs) prune() {
	var finished []*runJob
	for id, j := range t.jobs {
		j.mu.Lock()
		state, fin := j.state, j.finishedAt
		j.mu.Unlock()
		if state == runStateRunning {
			continue
		}
		if time.Since(fin) > runJobKeepFor {
			delete(t.jobs, id)
			continue
		}
		finished = append(finished, j)
	}
	sort.Slice(finished, func(a, b int) bool { return finished[a].finishedAt.After(finished[b].finishedAt) })
	for i, j := range finished {
		if i >= runJobKeepFinished {
			delete(t.jobs, j.id)
			continue
		}
		if i >= runJobKeepResults {
			j.mu.Lock()
			if j.result != nil {
				j.result, j.resultGone = nil, true
			}
			j.mu.Unlock()
		}
	}
}

func (t *runJobs) get(id string) *runJob {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	return t.jobs[id]
}

func (t *runJobs) list() []*runJob {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.prune()
	out := make([]*runJob, 0, len(t.jobs))
	for _, j := range t.jobs {
		out = append(out, j)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].startedAt.After(out[b].startedAt) })
	return out
}

// ---- progress, reported from inside a run ----

type runJobKey struct{}

func runJobFrom(ctx context.Context) *runJob {
	if ctx == nil {
		return nil
	}
	j, _ := ctx.Value(runJobKey{}).(*runJob)
	return j
}

// reportRunTotal sets how many items the current step will process and
// resets the counter.
func reportRunTotal(ctx context.Context, total int) {
	if j := runJobFrom(ctx); j != nil {
		j.mu.Lock()
		j.progress.Total, j.progress.Processed, j.progress.Current = total, 0, ""
		j.mu.Unlock()
	}
}

// reportRunItem records progress within the current step: processed
// items so far and the one being worked on.
func reportRunItem(ctx context.Context, processed int, current string) {
	if j := runJobFrom(ctx); j != nil {
		j.mu.Lock()
		j.progress.Processed, j.progress.Current = processed, current
		j.mu.Unlock()
	}
}

// reportRunStep counts one more item done, for loops that run items
// concurrently (fetch fan-outs) where a running index is not at hand.
func reportRunStep(ctx context.Context, current string) {
	if j := runJobFrom(ctx); j != nil {
		j.mu.Lock()
		j.progress.Processed++
		j.progress.Current = current
		j.mu.Unlock()
	}
}

// reportRunCounts replaces the current step's tallies.
func reportRunCounts(ctx context.Context, counts ...runCount) {
	if j := runJobFrom(ctx); j != nil {
		j.mu.Lock()
		j.progress.Counts = append(j.progress.Counts[:0:0], counts...)
		j.mu.Unlock()
	}
}

// reportRunPhase starts step index (1-based) of count, named name, and
// clears the item counters of the step before.
func reportRunPhase(ctx context.Context, name string, index, count int) {
	if j := runJobFrom(ctx); j != nil {
		j.mu.Lock()
		j.progress = runProgress{Phase: name, PhaseIndex: index, PhaseCount: count}
		j.mu.Unlock()
	}
}

// ---- HTTP ----

type startRunRequest struct {
	Action  string          `json:"action"`
	Request json.RawMessage `json:"request"`
}

// runHandlerFor returns the handler a background run of action calls,
// and the body it sends. Scan actions go through POST /api/scan/run
// with "action" set; other actions through their own one-off path.
func (s *Server) runHandlerFor(def core.ActionDef, body json.RawMessage) (http.HandlerFunc, []byte, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		body = json.RawMessage("{}")
	}
	if def.ScanAction != "" {
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil || m == nil {
			return nil, nil, fmt.Errorf("request must be a JSON object")
		}
		m["action"] = def.ScanAction
		b, _ := json.Marshal(m)
		return s.handleScanRun, b, nil
	}
	if h, ok := s.oneOffRunHandlers()[def.OneOffPath]; ok && def.OneOffPath != "" {
		return h, body, nil
	}
	return nil, nil, fmt.Errorf("%s cannot be started as a run", def.ID)
}

// oneOffRunHandlers binds every registry OneOffPath to its handler.
// TestRunJobs_OneOffPathsBound checks that the keys match the registry.
func (s *Server) oneOffRunHandlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"/api/scan/release-groups":           s.handleScanGroupsRun,
		"/api/scan/missing-episodes/preview": s.handleMissingEpisodesPreview,
		"/api/plex-sync/run":                 s.handleRunPlexSync,
		"/api/scan/tba-refresh/preview":      s.handleTbaRefreshPreview,
		"/api/qbit-se/run/preview":           s.handleQbitSeRunPreview,
		"/api/profile-by-tag/run":            s.handleRunProfileByTag,
		"/api/dv-list/run":                   s.handleDvListRun,
	}
}

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request) {
	var req startRunRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, runJobMaxBody)).Decode(&req); err != nil {
		writeError(w, 400, "invalid body")
		return
	}
	var def core.ActionDef
	found := false
	for _, d := range core.Actions() {
		if d.ID == req.Action {
			def, found = d, true
			break
		}
	}
	if !found {
		writeError(w, 400, fmt.Sprintf("unknown action %q", req.Action))
		return
	}
	h, body, err := s.runHandlerFor(def, req.Request)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	var ident struct {
		InstanceID    string `json:"instanceId"`
		ArrInstanceID string `json:"arrInstanceId"` // Plex sync, profile switcher
	}
	_ = json.Unmarshal(body, &ident)
	if ident.InstanceID == "" {
		ident.InstanceID = ident.ArrInstanceID
	}
	j, ctx, ok := s.runs().startLimited(context.Background(), def.ID, ident.InstanceID, "manual", "", runJobMaxManual)
	if !ok {
		w.Header().Set("Retry-After", "30")
		writeError(w, 429, fmt.Sprintf("%d runs are already running; wait for one to finish or cancel one", runJobMaxManual))
		return
	}
	inner, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL.Path, bytes.NewReader(body)) // #nosec G704 -- handed straight to the handler below in this process, never sent over the network
	if err != nil {
		j.finish(500, nil, err)
		writeError(w, 500, err.Error())
		return
	}
	inner.Header.Set("Content-Type", "application/json")
	go func() {
		rec := &runRecorder{header: http.Header{}}
		defer func() {
			if p := recover(); p != nil {
				log.Printf("run %s (%s): recovered panic: %v\n%s", j.id, j.action, p, debug.Stack())
				j.finish(500, nil, fmt.Errorf("run crashed: %v", p))
			}
			j.cancel()
		}()
		h(rec, inner)
		j.finish(rec.code(), rec.buf.Bytes(), nil)
	}()
	w.Header().Set("Location", "/api/runs/"+j.id)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(j.view(false))
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	jobs := s.runs().list()
	out := make([]runJobView, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.view(false))
	}
	writeJSON(w, out)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	j := s.runs().get(r.PathValue("id"))
	if j == nil {
		writeError(w, 404, "run not found")
		return
	}
	writeJSON(w, j.view(true))
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	j := s.runs().get(r.PathValue("id"))
	if j == nil {
		writeError(w, 404, "run not found")
		return
	}
	j.requestCancel()
	writeJSON(w, j.view(false))
}

// runRecorder captures a handler's response in memory.
type runRecorder struct {
	header http.Header
	status int
	buf    bytes.Buffer
}

func (rr *runRecorder) Header() http.Header { return rr.header }
func (rr *runRecorder) WriteHeader(code int) {
	if rr.status == 0 {
		rr.status = code
	}
}
func (rr *runRecorder) Write(b []byte) (int, error) {
	if rr.status == 0 {
		rr.status = http.StatusOK
	}
	return rr.buf.Write(b)
}
func (rr *runRecorder) code() int {
	if rr.status == 0 {
		return http.StatusOK
	}
	return rr.status
}

var _ io.Writer = (*runRecorder)(nil)
