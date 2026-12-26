package apphealth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

func at(d time.Duration) time.Time { return t0.Add(d) }

func newHistory() *history { return &history{Apps: map[string]*appState{}} }

func TestHistorySolvedAndBack(t *testing.T) {
	h := newHistory()
	i := []Issue{{Key: "k", Severity: SevError, Title: "T"}}
	h.good("a", i, at(0))
	h.good("a", i, at(15*time.Minute))
	r := h.find("a", "k")
	if !r.FirstSeen.Equal(at(0)) || len(r.Returns) != 0 || len(h.Records) != 1 {
		t.Fatalf("still there: %+v", r)
	}
	h.good("a", nil, at(30*time.Minute))
	if r.SolvedAt == nil || !r.SolvedAt.Equal(at(30*time.Minute)) {
		t.Fatalf("not solved: %+v", r)
	}
	h.good("a", i, at(time.Hour))
	if r.SolvedAt != nil || len(r.Returns) != 1 || !r.FirstSeen.Equal(at(0)) {
		t.Fatalf("back again: %+v", r)
	}
	h.good("a", nil, at(2*time.Hour))
	h.good("a", i, at(10*24*time.Hour))
	if !r.FirstSeen.Equal(at(10*24*time.Hour)) || len(r.Returns) != 0 {
		t.Fatalf("back after a long time is a new problem: %+v", r)
	}
}

func TestHistoryComesAndGoes(t *testing.T) {
	h := newHistory()
	i := []Issue{{Key: "k", Severity: SevWarning, ComesAndGoes: true}}
	h.good("a", i, at(0))
	h.good("a", nil, at(15*time.Minute))
	r := h.find("a", "k")
	if r.SolvedAt != nil || !r.Gone {
		t.Fatalf("must stay open: %+v", r)
	}
	h.good("a", nil, at(30*time.Minute))
	h.good("a", i, at(45*time.Minute))
	if len(r.Returns) != 1 || r.Gone {
		t.Fatalf("one return expected: %+v", r)
	}
	h.good("a", nil, at(24*time.Hour+30*time.Minute))
	if r.SolvedAt != nil {
		t.Fatal("solved too early")
	}
	h.good("a", nil, at(25*time.Hour))
	if r.SolvedAt == nil {
		t.Fatal("must be solved a day after it was last seen")
	}
}

func TestHistoryFailedReading(t *testing.T) {
	h := newHistory()
	h.good("a", []Issue{{Key: "k", Severity: SevWarning}}, at(0))
	down := &readError{text: "no answer within 10 seconds"}
	h.bad("a", KindBazarr, down, at(15*time.Minute))
	if h.find("a", keyUnreachable) != nil {
		t.Fatal("one failed reading is not a problem yet")
	}
	h.bad("a", KindBazarr, down, at(16*time.Minute))
	if h.find("a", keyUnreachable) != nil {
		t.Fatal("two tries within a minute can be a restart")
	}
	h.bad("a", KindBazarr, down, at(30*time.Minute))
	r := h.find("a", keyUnreachable)
	if r == nil || !r.FirstSeen.Equal(at(15*time.Minute)) || r.Title != "Bazarr does not answer" {
		t.Fatalf("unreachable: %+v", r)
	}
	if k := h.find("a", "k"); k.SolvedAt != nil || k.Gone {
		t.Fatal("a failed reading must not change the other problems")
	}
	h.bad("a", KindBazarr, &readError{refused: true, text: "refused"}, at(45*time.Minute))
	if r.SolvedAt == nil || h.find("a", keyRefused) == nil {
		t.Fatal("a refused key replaces not answering")
	}
	h.good("a", nil, at(time.Hour))
	if h.find("a", keyRefused).SolvedAt == nil || h.Apps["a"].Fails != 0 {
		t.Fatal("a good reading solves both")
	}
}

// A feed is failing when its last run stands still while it is watched.
func TestHistoryStuck(t *testing.T) {
	h := newHistory()
	read := func(mark string, when time.Time) *record {
		h.good("a", []Issue{{Key: "feed:1", Severity: SevError, Settles: true, mark: mark, stuckFor: time.Hour}}, when)
		return h.find("a", "feed:1")
	}
	for n := 0; n < 4; n++ {
		if r := read("1", at(time.Duration(n)*15*time.Minute)); r != nil {
			t.Fatalf("too early after %d readings", n+1)
		}
	}
	// Everything was down for hours: the old time says nothing.
	if r := read("1", at(8*time.Hour)); r != nil {
		t.Fatal("time when it was not watched must not count")
	}
	for n := 1; n <= 4; n++ {
		read("1", at(8*time.Hour+time.Duration(n)*15*time.Minute))
	}
	r := h.find("a", "feed:1")
	if r == nil || !r.Since.Equal(at(8*time.Hour)) || !r.counts() {
		t.Fatalf("stood still for an hour: %+v", r)
	}
	if read("1", at(20*time.Hour)); r.SolvedAt != nil {
		t.Fatal("a break does not solve it")
	}
	if read("2", at(21*time.Hour)); r.SolvedAt == nil {
		t.Fatal("it ran again")
	}
}

// An app that is starting can look broken in one reading.
func TestHistorySettles(t *testing.T) {
	h := newHistory()
	i := []Issue{{Key: "irc:1", Severity: SevError, Settles: true}}
	h.good("a", i, at(0))
	early := h.find("a", "irc:1").counts()
	h.good("a", i, at(15*time.Minute))
	if early || !h.find("a", "irc:1").counts() {
		t.Fatal("an error that can be a restart counts from the second reading")
	}
}

// What a reading did not look at is not solved, but not kept forever when
// the key has lost access.
func TestHistoryNotLooked(t *testing.T) {
	h := newHistory()
	h.good("a", []Issue{{Key: "feed:1"}, {Key: "feed:12"}, {Key: "irc:1:channel:2"}, {Key: "list:1"}}, at(0))
	open := func() string {
		var out []string
		for _, r := range h.Records {
			if r.SolvedAt == nil {
				out = append(out, r.Key)
			}
		}
		return strings.Join(out, " ")
	}
	skip := []Issue{notLooked(failGap, "feed:1"), notLooked(0, "irc:1:channel:"), notLooked(stayOpen, "list:")}
	h.good("a", skip, at(15*time.Minute))
	if got := open(); got != "feed:1 irc:1:channel:2 list:1" {
		t.Errorf("soon after: %s", got)
	}
	h.good("a", skip, at(time.Hour))
	if got := open(); got != "irc:1:channel:2 list:1" {
		t.Errorf("after an hour: %s", got)
	}
	h.good("a", skip, at(48*time.Hour))
	if got := open(); got != "irc:1:channel:2" {
		t.Errorf("after two days: %s", got)
	}
	if h.find("a", "") != nil {
		t.Error("it must not be shown")
	}
}

// An error that keeps coming back counts, however short it is each time.
func TestHistoryErrorComesBack(t *testing.T) {
	h := newHistory()
	i := []Issue{{Key: "irc:1", Severity: SevError, Settles: true}}
	for n := 0; n <= warnTimes; n++ {
		h.good("a", i, at(time.Duration(n)*30*time.Minute))
		if got, want := h.find("a", "irc:1").counts(), n == warnTimes; got != want {
			t.Fatalf("after %d returns: %v", n, got)
		}
		if n < warnTimes {
			h.good("a", nil, at(time.Duration(n)*30*time.Minute+15*time.Minute))
		}
	}
}

// A long break must not call a failing feed solved.
func TestHistoryStuckLongBreak(t *testing.T) {
	h := newHistory()
	i := []Issue{{Key: "feed:1", Severity: SevError, mark: "1", stuckFor: time.Hour}}
	for n := 0; n <= 4; n++ {
		h.good("a", i, at(time.Duration(n)*15*time.Minute))
	}
	h.good("b", nil, at(20*24*time.Hour))
	h.good("a", i, at(20*24*time.Hour))
	if r := h.find("a", "feed:1"); r == nil || r.SolvedAt != nil {
		t.Fatalf("still failing: %+v", r)
	}
	h.prune(map[string]bool{"b": true}, at(20*24*time.Hour))
	if len(h.Watches) != 0 {
		t.Error("a removed app leaves nothing behind")
	}
}

func TestHistoryIgnore(t *testing.T) {
	h := newHistory()
	warn, bad := []Issue{{Key: "k", Severity: SevWarning}}, []Issue{{Key: "k", Severity: SevError}}
	h.good("a", warn, at(0))
	r := h.find("a", "k")
	h.good("a", warn, at(30*time.Minute))
	early := r.counts()
	h.good("a", warn, at(time.Hour))
	if early || !r.counts() {
		t.Fatal("a warning counts after an hour")
	}
	r.Ignored, r.IgnoredAs = IgnoreAlways, SevWarning
	if r.counts() {
		t.Fatal("ignored must not count")
	}
	h.good("a", nil, at(3*time.Hour))
	h.good("a", warn, at(4*time.Hour))
	if r.Ignored != IgnoreAlways {
		t.Fatal("ignored for good must last")
	}
	h.good("a", bad, at(5*time.Hour))
	if r.Ignored != "" {
		t.Fatal("worse than when it was ignored: must show again")
	}
	r.Ignored, r.IgnoredAs = IgnoreUntilSolved, SevError
	h.good("a", nil, at(6*time.Hour))
	h.good("a", bad, at(7*time.Hour))
	if r.Ignored != "" {
		t.Fatal("ignored until solved ends when it is solved")
	}
}

// A short warning that fixed itself must not stay in the menu number.
func TestHistoryShortWarning(t *testing.T) {
	h := newHistory()
	i := []Issue{{Key: "k", Severity: SevWarning, ComesAndGoes: true}}
	h.good("a", i, at(0))
	r := h.find("a", "k")
	h.good("a", nil, at(15*time.Minute))
	h.good("a", nil, at(5*time.Hour))
	h.good("a", i, at(6*time.Hour))
	if r.SolvedAt != nil || r.counts() {
		t.Fatalf("seen twice, minutes each time: %+v", r)
	}
	for n := 7; n < 9; n++ {
		h.good("a", nil, at(time.Duration(n)*time.Hour))
		h.good("a", i, at(time.Duration(n)*time.Hour+30*time.Minute))
	}
	if !r.counts() {
		t.Fatalf("keeps coming back: %+v", r)
	}
}

func TestHistoryFailuresFarApart(t *testing.T) {
	h := newHistory()
	down := &readError{text: "x"}
	h.bad("a", KindQui, down, at(0))
	h.bad("a", KindQui, down, at(30*24*time.Hour))
	if h.find("a", keyUnreachable) != nil {
		t.Fatal("two failures a month apart are not in a row")
	}
	h.bad("a", KindQui, &readError{odd: true, text: "HTTP 404"}, at(30*24*time.Hour+15*time.Minute))
	if r := h.find("a", keyUnreachable); r == nil || !r.FirstSeen.Equal(at(30*24*time.Hour)) || r.Title != "qui answers, but cannot be read" {
		t.Fatalf("got %+v", r)
	}
}

func TestHistoryPruneAndReload(t *testing.T) {
	h := newHistory()
	h.good("a", []Issue{{Key: "old"}, {Key: "forever"}}, at(0))
	h.good("gone", []Issue{{Key: "x"}}, at(0))
	h.find("a", "forever").Ignored = IgnoreAlways
	h.good("a", nil, at(time.Hour))
	h.prune(map[string]bool{"a": true}, at(40*24*time.Hour))
	if len(h.Records) != 1 || h.Records[0].Key != "forever" || h.Apps["gone"] != nil {
		t.Fatalf("after prune: %+v", h.Records)
	}
	path := filepath.Join(t.TempDir(), "h.json")
	if err := h.save(path); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	again, err := loadHistory(path)
	if err != nil || len(again.Records) != 1 || again.Apps["a"] == nil {
		t.Fatalf("reload: %v %+v", err, again)
	}
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if empty, err := loadHistory(path); err == nil || empty == nil || empty.Apps == nil {
		t.Fatal("a broken file must give an error and an empty history")
	}
}

func TestMonitor(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`[{"source":"S","type":"error","message":"M"}]`))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "app-health.json")
	var on atomic.Bool
	apps := []App{
		{ID: "radarr:1", Kind: KindRadarr, Name: "R", URL: srv.URL},
		{ID: "radarr:2", Kind: KindRadarr, Name: "Hidden", URL: srv.URL, Off: true},
	}
	m := New(path, func() (bool, []App) { return on.Load(), append([]App(nil), apps...) })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()

	// Off: no calls, no file, an empty answer.
	if err := m.Check(ctx); !errors.Is(err, ErrOff) {
		t.Fatalf("check while off: %v", err)
	}
	m.Refresh()
	time.Sleep(50 * time.Millisecond)
	if v := m.View(); hits.Load() != 0 || v.Enabled || len(v.Apps) != 0 {
		t.Fatalf("off: %d calls, %+v", hits.Load(), v)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("off must not write a file")
	}

	// On: read at once, without a restart.
	on.Store(true)
	m.Refresh()
	for i := 0; i < 200 && m.View().LastCheck == nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	v := m.View()
	if v.Count != 1 || len(v.Issues) != 1 || len(v.Apps) != 2 || v.Apps[1].Status != "off" || v.Apps[0].Status != "issues" || hits.Load() != 1 {
		t.Fatalf("on: %d calls, %+v", hits.Load(), v)
	}
	if err := m.Ignore("radarr:1", "health:S", IgnoreAlways); err != nil {
		t.Fatal(err)
	}
	if v := m.View(); v.Count != 0 || v.Apps[0].Status != "ok" || v.Issues[0].Ignored != IgnoreAlways {
		t.Fatalf("ignored: %+v", v)
	}
	if err := m.Ignore("radarr:1", "nothing", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown problem: %v", err)
	}

	// Solved while the page was open: ignoring until solved must not stick.
	m.mu.Lock()
	gone := m.now()
	m.hist.find("radarr:1", "health:S").SolvedAt = &gone
	m.mu.Unlock()
	if err := m.Ignore("radarr:1", "health:S", IgnoreUntilSolved); !errors.Is(err, ErrNotFound) {
		t.Fatalf("already solved: %v", err)
	}

	// Off again: hidden, but remembered.
	on.Store(false)
	m.Refresh()
	if v := m.View(); len(v.Issues) != 0 || v.Count != 0 {
		t.Fatalf("off again: %+v", v)
	}
	if h, err := loadHistory(path); err != nil || len(h.Records) != 1 {
		t.Fatalf("history must be kept: %v", err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestOpenURL(t *testing.T) {
	for in, want := range map[string]string{
		"http://10.0.0.5:7878": "http://10.0.0.5:7878", "https://radarr.example.org": "https://radarr.example.org",
		"http://radarr:7878": "", "http://u:p@10.0.0.5": "", "ftp://a.b": "", "http://host.docker.internal:1": "",
		"http://10.0.0.5:7476/proxy/0123456789abcdef0123456789abcdef": "",
	} {
		if got := openURL(in); got != want {
			t.Errorf("openURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// A watched value that a reading looked at and did not report has changed,
// so standing still is counted again from the next time it is reported.
// One the reading did not look at keeps its time.
func TestHistoryStuckResetsWhenGone(t *testing.T) {
	h := newHistory()
	fw := []Issue{Issue{Key: "connection:firewalled", Severity: SevWarning}.Lasting(30 * time.Minute)}
	h.good("q", fw, at(0))
	h.good("q", nil, at(15*time.Minute)) // connected
	h.good("q", fw, at(30*time.Minute))
	h.good("q", fw, at(45*time.Minute))
	if r := h.find("q", "connection:firewalled"); r != nil {
		t.Fatalf("only 15 minutes since it came back: %+v", r)
	}
	h.good("q", fw, at(60*time.Minute))
	if r := h.find("q", "connection:firewalled"); r == nil || !r.Since.Equal(at(30*time.Minute)) {
		t.Fatalf("lasted 30 minutes from 00:30: %+v", r)
	}

	h2 := newHistory()
	h2.good("q", fw, at(0))
	h2.good("q", []Issue{NotLooked("connection:")}, at(15*time.Minute)) // not read
	h2.good("q", fw, at(30*time.Minute))
	if r := h2.find("q", "connection:firewalled"); r == nil || !r.Since.Equal(at(0)) {
		t.Fatalf("a reading that did not look keeps the time: %+v", r)
	}
}
