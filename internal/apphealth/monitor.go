package apphealth

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"resolvarr/internal/utils"
)

// Interval is how often the apps are read.
const Interval = 15 * time.Minute

// ErrOff is returned when App health is turned off.
var ErrOff = errors.New("App health is turned off")

// ErrNotFound is returned for a problem that is no longer remembered.
var ErrNotFound = errors.New("this problem is no longer on the list")

// Source says whether App health is on, and which apps there are.
type Source func() (on bool, apps []App)

// Monitor reads the apps in the background and remembers what they say.
type Monitor struct {
	path   string
	source Source
	now    func() time.Time
	wake   chan struct{}

	// More finds problems the app does not report itself. It is asked after
	// the app could be read, with what the app reported. Set before Run; can
	// be nil.
	More func(ctx context.Context, a App, found []Issue) []Issue

	mu        sync.Mutex
	base      context.Context
	hist      *history
	lastStart time.Time
	running   chan struct{} // closed when the reading under way is done
}

// New returns a monitor that keeps its history in path. Nothing is read and
// no file is written before App health is on.
func New(path string, source Source) *Monitor {
	h, err := loadHistory(path)
	if err != nil {
		log.Printf("app-health: history could not be read, starting with an empty one: %v", err)
	}
	return &Monitor{
		path: path, source: source, now: time.Now, hist: h,
		wake: make(chan struct{}, 1), base: context.Background(),
	}
}

// Run reads the apps every Interval while App health is on, until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	m.mu.Lock()
	m.base = ctx
	m.mu.Unlock()
	for ctx.Err() == nil {
		var tick <-chan time.Time
		var timer *time.Timer
		if on, _ := m.source(); on {
			m.mu.Lock()
			wait := Interval - m.now().Sub(m.lastStart)
			m.mu.Unlock()
			if wait <= 0 {
				_ = m.Check(ctx)
				continue
			}
			timer = time.NewTimer(wait)
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-m.wake:
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// Refresh reads the apps again soon. Called when App health is turned on or
// off, and when an app is added, changed or deleted.
func (m *Monitor) Refresh() {
	m.mu.Lock()
	m.lastStart = time.Time{}
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Check reads every app now and waits for the result. When a reading is
// already under way it waits for that one. Ending ctx only stops the
// waiting, never the reading.
func (m *Monitor) Check(ctx context.Context) error {
	on, apps := m.source()
	if !on {
		return ErrOff
	}
	m.mu.Lock()
	if m.running == nil {
		done := make(chan struct{})
		m.running = done
		m.lastStart = m.now()
		base := m.base
		utils.SafeGo("app-health", func() {
			defer func() {
				m.mu.Lock()
				m.running = nil
				m.mu.Unlock()
				close(done)
			}()
			m.round(base, apps)
		})
	}
	done := m.running
	m.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Wait waits for the reading under way, if there is one.
func (m *Monitor) Wait() {
	m.mu.Lock()
	done := m.running
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

type result struct {
	issues []Issue
	err    error
}

// round reads all the apps at the same time and notes the answers.
func (m *Monitor) round(ctx context.Context, apps []App) {
	results := make([]result, len(apps))
	var wg sync.WaitGroup
	for i, a := range apps {
		if a.Off {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i].issues, results[i].err = Read(ctx, a)
			if results[i].err == nil && m.More != nil {
				results[i].issues = append(results[i].issues, m.More(ctx, a, results[i].issues)...)
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return // resolvarr is stopping; the failures are ours
	}

	// Settings may have changed while the apps were read. An app that was
	// deleted, changed or turned off since then keeps what it had.
	on, current := m.source()
	if !on {
		return
	}
	same, known := map[string]App{}, map[string]bool{}
	for _, a := range current {
		same[a.ID], known[a.ID] = a, true
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	for i, a := range apps {
		if a.Off || !known[a.ID] || !same[a.ID].readLike(a) {
			continue
		}
		if results[i].err != nil {
			m.hist.bad(a.ID, a.Kind, results[i].err, now)
		} else {
			m.hist.good(a.ID, results[i].issues, now)
		}
	}
	m.hist.LastCheck = &now
	m.hist.prune(known, now)
	m.saveLocked()
}

func (m *Monitor) saveLocked() {
	if err := m.hist.save(m.path); err != nil {
		log.Printf("app-health: history could not be saved: %v", err)
	}
}

// Read reads one app once and returns what it reports.
func Read(ctx context.Context, a App) (issues []Issue, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("app-health: reading %s failed: %v\n%s", a.Kind, r, debug.Stack())
			issues, err = nil, &readError{text: "the answer could not be read"}
		}
	}()
	read := readers[a.Kind]
	if read == nil {
		return nil, &readError{text: fmt.Sprintf("unknown kind of app %q", a.Kind)}
	}
	c, err := newClient(a)
	if err != nil {
		return nil, err
	}
	defer c.http.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 2*readTimeout)
	defer cancel()
	return read(ctx, c)
}

// Certain counts the problems one reading is enough to be sure of.
func Certain(issues []Issue) int {
	n := 0
	for _, i := range issues {
		if i.mark == "" && i.Key != "" {
			n++
		}
	}
	return n
}

// Ignore hides a problem: until it is solved, for good, or (with an empty
// mode) not any longer.
func (m *Monitor) Ignore(app, key, mode string) error {
	switch mode {
	case "", IgnoreUntilSolved, IgnoreAlways:
	default:
		return fmt.Errorf("unknown choice %q", mode)
	}
	_, apps := m.source()
	want := choicesOf(apps)
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.hist.find(app, key)
	if r == nil || (mode == IgnoreUntilSolved && r.SolvedAt != nil) {
		return ErrNotFound
	}
	for _, r := range append(m.hist.repeats(r, want), r) {
		r.Ignored, r.IgnoredAs = mode, r.Severity
		if mode == "" {
			r.IgnoredAs = ""
		}
	}
	return m.hist.save(m.path)
}

// AppView is one app on the page.
type AppView struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Name     string     `json:"name"`
	Status   string     `json:"status"` // ok, issues, unread, waiting, off
	Issues   int        `json:"issues"`
	Worst    string     `json:"worst,omitempty"` // the severity of the worst one
	LastRead *time.Time `json:"lastRead,omitempty"`
	Error    string     `json:"error,omitempty"`
	OpenURL  string     `json:"openUrl,omitempty"`

	Kinds []WarningKind `json:"kinds"`           // what it can warn about
	Muted []string      `json:"muted,omitempty"` // those turned off
}

// IssueView is one problem on the page.
type IssueView struct {
	App       string     `json:"app"`
	Key       string     `json:"key"`
	Kind      string     `json:"kind,omitempty"` // empty when it cannot be turned off
	Severity  string     `json:"severity"`
	Title     string     `json:"title"`
	Message   string     `json:"message,omitempty"`
	Help      string     `json:"help,omitempty"`
	Link      string     `json:"link,omitempty"`
	Until     *time.Time `json:"until,omitempty"`
	FirstSeen time.Time  `json:"firstSeen"`
	Since     time.Time  `json:"since"` // there without a break since
	LastSeen  time.Time  `json:"lastSeen"`
	Times     int        `json:"times"` // how often it was there the last 7 days
	Gone      bool       `json:"gone"`  // open, but not in the last reading
	SolvedAt  *time.Time `json:"solvedAt,omitempty"`
	// Watching is set for a problem that is not there now but may come
	// back: it is shown as solved, and comes back on the same row.
	Watching *time.Time `json:"watching,omitempty"` // until when
	Ignored  string     `json:"ignored,omitempty"`
	Also     []string   `json:"also,omitempty"` // other apps with the same problem
	newest   time.Time  // when the last of them got it
}

func (i IssueView) last() time.Time {
	if i.newest.After(i.Since) {
		return i.newest
	}
	return i.Since
}

// View is everything the page shows.
type View struct {
	Enabled   bool        `json:"enabled"`
	Reading   bool        `json:"reading"`
	LastCheck *time.Time  `json:"lastCheck,omitempty"`
	Count     int         `json:"count"` // the number in the menu
	Apps      []AppView   `json:"apps"`
	Issues    []IssueView `json:"issues"`
}

// View returns the last reading. It never contacts an app.
func (m *Monitor) View() View {
	on, apps := m.source()
	v := View{Enabled: on, Apps: []AppView{}, Issues: []IssueView{}}
	if !on {
		return v
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v.Reading = m.running != nil
	v.LastCheck = m.hist.LastCheck
	open, want := map[string]int{}, choicesOf(apps)
	same := m.hist.sameProblem(want)
	names := map[string]string{}
	for _, a := range apps {
		names[a.ID] = cmp.Or(a.Name, AppLabel(a.Kind))
	}
	prowlarrClear := m.prowlarrClear(apps)
	also, newest := map[*record][]string{}, map[*record]time.Time{}
	counts, worst := map[*record]bool{}, map[string]string{}
	openIn := func(r *record) {
		open[r.App]++
		if worst[r.App] != SevError {
			worst[r.App] = r.Severity
		}
	}
	// calm rows need nothing done; watched rows are not there now and are
	// shown as solved. Neither is open in any app it is in.
	calm := func(r *record) bool { return r.SolvedAt == nil && !r.Gone && prowlarrClear(r) }
	open1 := func(r *record) bool { return r.SolvedAt == nil && !r.watched() && r.Ignored == "" && !calm(r) }
	for _, r := range m.hist.Records {
		for _, p := range same[r] {
			if want.off(p) {
				continue
			}
			if r.SolvedAt != nil && p.SolvedAt == nil {
				continue // it works again in this app
			}
			if r.App == p.App || slices.Contains(also[p], r.App) {
				continue
			}
			also[p] = append(also[p], r.App)
			// One more app got it: that is news too. Not so when the app
			// only repeats what Prowlarr said.
			if len(p.Indexers) == 0 && r.Since.After(newest[p]) {
				newest[p] = r.Since
			}
			if open1(p) {
				openIn(r)
				counts[p] = counts[p] || r.counts()
			}
		}
	}
	for _, r := range m.hist.Records {
		if !want.takesPart(r) || want.off(r) || same[r] != nil {
			continue
		}
		iv := IssueView{
			App: r.App, Key: r.Key, Kind: r.kind(), Severity: r.Severity, Title: r.Title, Message: r.Message,
			Help: r.Help, Link: r.Link, Until: r.Until, FirstSeen: r.FirstSeen, Since: r.Since, LastSeen: r.LastSeen,
			Times: len(r.Returns) + 1, Gone: r.Gone, SolvedAt: r.SolvedAt, Ignored: r.Ignored, Also: also[r], newest: newest[r],
		}
		calm := calm(r)
		if calm {
			iv.Severity, iv.Help, iv.Link = SevInfo, fmt.Sprintf(prowlarrClearHelp, names[r.App]), ""
		}
		if r.watched() {
			at := r.LastSeen
			if r.GoneAt != nil {
				at = *r.GoneAt
			}
			until := r.LastSeen.Add(stayOpen)
			iv.SolvedAt, iv.Watching = &at, &until
		}
		if open1(r) {
			openIn(r)
		}
		if (r.counts() || counts[r]) && !calm {
			v.Count++
		}
		v.Issues = append(v.Issues, iv)
	}
	// Errors first, then warnings, then the newest, so a new problem is
	// easy to see.
	rank := map[string]int{SevError: 0, SevWarning: 1, SevInfo: 2}
	sort.SliceStable(v.Issues, func(i, j int) bool {
		a, b := v.Issues[i], v.Issues[j]
		if a.Severity != b.Severity {
			return rank[a.Severity] < rank[b.Severity]
		}
		return a.last().After(b.last())
	})
	for _, a := range apps {
		if a.Off {
			v.Apps = append(v.Apps, AppView{ID: a.ID, Kind: a.Kind, Name: a.Name, Status: "off", Kinds: WarningKinds(a.Kind)})
			continue
		}
		av := AppView{ID: a.ID, Kind: a.Kind, Name: a.Name, Issues: open[a.ID], Worst: worst[a.ID], OpenURL: openURL(a.URL), Kinds: WarningKinds(a.Kind), Muted: a.Muted}
		st := m.hist.Apps[a.ID]
		switch {
		case st == nil:
			av.Status = "waiting"
		case st.Fails > 0:
			av.Status = "unread"
		case av.Issues > 0:
			av.Status = "issues"
		default:
			av.Status = "ok"
		}
		if st != nil {
			av.LastRead, av.Error = st.LastRead, st.Error
		}
		v.Apps = append(v.Apps, av)
	}
	return v
}

// openURL returns the address when a browser can probably open it. A name
// without a dot is a container name, which only works between containers.
// A qui proxy address holds the login itself, so it is never given out.
func openURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.Contains(strings.ToLower(u.Path), "/proxy/") {
		return ""
	}
	h := u.Hostname()
	if h == "host.docker.internal" || h == "127.0.0.1" || (!strings.Contains(h, ".") && !strings.Contains(h, ":")) {
		return ""
	}
	return u.String()
}

// AppLabel is the app's own spelling of its name.
func AppLabel(kind string) string {
	switch kind {
	case KindQbit:
		return "qBittorrent"
	case KindAutobrr, KindQui:
		return kind
	}
	if kind == "" {
		return "The app"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

// prowlarrClearHelp is the help for an indexer that Radarr or Sonarr still
// waits on while Prowlarr has no problem with it. %s is the app.
const prowlarrClearHelp = "Prowlarr has no problem with it now. %s paused it after an earlier error, often because the site had too many searches, and tries again by itself."

// calmFor is how long a warning about indexers can be left calm. Radarr
// and Sonarr pause an indexer longer after each failure, and after some
// hours of failures it is no longer a short pause: then something is wrong,
// such as the app not reaching Prowlarr at all, which Prowlarr cannot see.
const calmFor = 6 * time.Hour

// prowlarrClear returns a check for a warning in Radarr or Sonarr about
// indexers from Prowlarr that are paused for a short time: it is true when
// Prowlarr was read at about the same time and has none of them paused or
// failing. Then the app only waits out its own pause. It is false when no
// Prowlarr is read, for an indexer the app has of its own, and for one that
// has failed for long. The caller holds m.mu.
func (m *Monitor) prowlarrClear(apps []App) func(*record) bool {
	var read *time.Time
	for _, a := range apps {
		if a.Kind != KindProwlarr || a.Off {
			continue
		}
		st := m.hist.Apps[a.ID]
		if st == nil || st.Fails > 0 || st.LastRead == nil || read != nil {
			return func(*record) bool { return false }
		}
		read = st.LastRead
	}
	if read == nil {
		return func(*record) bool { return false }
	}
	failing := map[string]bool{}
	for _, p := range m.hist.Records {
		if isProwlarr(p) && p.SolvedAt == nil && !p.Gone {
			for _, n := range p.Indexers {
				failing[n] = true
			}
		}
	}
	return func(r *record) bool {
		if r.Key != "health:IndexerStatusCheck" || isProwlarr(r) || len(r.Indexers) == 0 {
			return false
		}
		if r.LastSeen.Sub(r.Since) >= calmFor || read.Before(r.LastSeen.Add(-30*time.Minute)) {
			return false
		}
		for _, n := range r.Indexers {
			if strings.HasPrefix(n, ownIndexer) || failing[n] {
				return false
			}
		}
		return true
	}
}
