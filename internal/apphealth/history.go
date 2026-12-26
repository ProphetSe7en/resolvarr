package apphealth

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"resolvarr/internal/utils"
)

const (
	stayOpen   = 24 * time.Hour      // a problem that comes and goes stays open this long after it was last seen
	sameAgain  = 7 * 24 * time.Hour  // back within this time is the same problem, not a new one
	keepSolved = 30 * 24 * time.Hour // solved problems are forgotten after this
	failFor    = 10 * time.Minute    // an app must be gone this long, so a restart is not a problem
	failGap    = 40 * time.Minute    // failed readings further apart than this are not "in a row"
	warnAfter  = time.Hour           // a warning must last this long to count in the menu
	warnTimes  = 3                   // or come back this often within a week
)

// How long an ignored problem stays ignored.
const (
	IgnoreUntilSolved = "solved"
	IgnoreAlways      = "always"
)

// Problems with reading the app itself.
const (
	keyUnreachable = "app:unreachable"
	keyRefused     = "app:key"
)

// record is one problem as remembered between readings and restarts.
type record struct {
	App          string      `json:"app"`
	Key          string      `json:"key"`
	Kind         string      `json:"kind,omitempty"`
	Severity     string      `json:"severity"`
	Title        string      `json:"title"`
	Message      string      `json:"message,omitempty"`
	Help         string      `json:"help,omitempty"`
	Link         string      `json:"link,omitempty"`
	Until        *time.Time  `json:"until,omitempty"`
	ComesAndGoes bool        `json:"comesAndGoes,omitempty"`
	FirstSeen    time.Time   `json:"firstSeen"`
	LastSeen     time.Time   `json:"lastSeen"`
	Settles      bool        `json:"settles,omitempty"`
	Indexers     []string    `json:"indexers,omitempty"`
	ReasonAt     *time.Time  `json:"reasonAt,omitempty"` // the failure that Title tells the reason for
	Since        time.Time   `json:"since"`              // there without a break since
	Gone         bool        `json:"gone,omitempty"`     // not in the last good reading
	GoneAt       *time.Time  `json:"goneAt,omitempty"`   // the first good reading without it
	Returns      []time.Time `json:"returns,omitempty"`
	SolvedAt     *time.Time  `json:"solvedAt,omitempty"`
	Ignored      string      `json:"ignored,omitempty"`
	IgnoredAs    string      `json:"ignoredAs,omitempty"` // the severity it had when it was ignored
}

// appState is how reading one app has gone.
type appState struct {
	LastRead  *time.Time `json:"lastRead,omitempty"` // last time it could be read
	FailSince *time.Time `json:"failSince,omitempty"`
	LastFail  *time.Time `json:"lastFail,omitempty"`
	Fails     int        `json:"fails,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type history struct {
	LastCheck *time.Time           `json:"lastCheck,omitempty"`
	Apps      map[string]*appState `json:"apps"`
	Records   []*record            `json:"issues"`
	Watches   map[string]*watch    `json:"watches,omitempty"`
}

func loadHistory(path string) (*history, error) {
	h := &history{Apps: map[string]*appState{}}
	data, err := os.ReadFile(path) // #nosec G304 -- a fixed file name in the config folder
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	}
	if err != nil {
		return h, err
	}
	read := &history{}
	if err := json.Unmarshal(data, read); err != nil {
		return h, fmt.Errorf("read %s: %w", path, err)
	}
	if read.Apps == nil {
		read.Apps = map[string]*appState{}
	}
	for id, a := range read.Apps {
		if a == nil {
			delete(read.Apps, id)
		}
	}
	for k, w := range read.Watches {
		if w == nil {
			delete(read.Watches, k)
		}
	}
	kept := read.Records[:0]
	for _, r := range read.Records {
		if r != nil {
			kept = append(kept, r)
		}
	}
	read.Records = kept
	return read, nil
}

func (h *history) save(path string) error {
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	return utils.AtomicWriteFile(path, data, 0o600)
}

func (h *history) find(app, key string) *record {
	for _, r := range h.Records {
		if r.App == app && r.Key == key {
			return r
		}
	}
	return nil
}

func (h *history) state(app string) *appState {
	if h.Apps[app] == nil {
		h.Apps[app] = &appState{}
	}
	return h.Apps[app]
}

// good notes a reading that worked: what it holds is open, and what it no
// longer holds is solved.
func (h *history) good(app string, issues []Issue, now time.Time) {
	st := h.state(app)
	*st = appState{LastRead: &now}
	seen, marked := map[string]bool{}, map[string]bool{}
	var skipped []unread
	for _, i := range issues {
		skipped = append(skipped, i.unread...)
		if i.Key == "" {
			continue
		}
		first := now
		if i.mark != "" {
			marked[i.Key] = true
			since, stuck := h.stuck(app, i, now)
			if !stuck {
				continue
			}
			first = since
		}
		seen[i.Key] = true
		h.open(app, i, first, now)
	}
	open := map[string]bool{}
	for _, r := range h.Records {
		left := slices.ContainsFunc(skipped, func(u unread) bool { return u.covers(r, now) })
		if r.App == app && !seen[r.Key] && !left {
			r.missing(now)
		}
		open[r.App+"|"+r.Key] = r.SolvedAt == nil
	}
	for k, w := range h.Watches {
		if now.Sub(w.Seen) > sameAgain && !open[k] {
			delete(h.Watches, k)
		}
	}
	// A watched value this reading looked at and did not report has
	// changed: the next time it stands still is counted from then.
	prefix := app + "|"
	for k := range h.Watches {
		key, ok := strings.CutPrefix(k, prefix)
		if !ok || marked[key] {
			continue
		}
		if slices.ContainsFunc(skipped, func(u unread) bool { return u.coversKey(key) }) {
			continue
		}
		delete(h.Watches, k)
	}
}

// watch is a value that should change, and since when it has not.
type watch struct {
	Mark  string    `json:"mark"`
	Since time.Time `json:"since"`
	Seen  time.Time `json:"seen"`
}

// stuck says whether a value has stood still for too long, and since when.
// Time when the app was not read does not count.
func (h *history) stuck(app string, i Issue, now time.Time) (time.Time, bool) {
	if h.Watches == nil {
		h.Watches = map[string]*watch{}
	}
	k := app + "|" + i.Key
	w := h.Watches[k]
	if w == nil || w.Mark != i.mark || now.Sub(w.Seen) > failGap {
		w = &watch{Mark: i.mark, Since: now}
		// Found failing before the break: still so until it has worked.
		if r := h.find(app, i.Key); r != nil && r.SolvedAt == nil && h.Watches[k] != nil && h.Watches[k].Mark == i.mark {
			w.Since = h.Watches[k].Since
		}
		h.Watches[k] = w
	}
	w.Seen = now
	return w.Since, now.Sub(w.Since) >= i.stuckFor
}

// bad notes that the app could not be read. Its other problems are left as
// they were: a failed reading says nothing about them.
func (h *history) bad(app, kind string, err error, now time.Time) {
	st := h.state(app)
	// App health may have been off, or resolvarr stopped, since last time.
	if st.LastFail != nil && now.Sub(*st.LastFail) > failGap {
		st.Fails, st.FailSince = 0, nil
	}
	st.Fails++
	st.LastFail = &now
	st.Error = Clean(err.Error())
	if st.FailSince == nil {
		st.FailSince = &now
	}
	if st.Fails < 2 || now.Sub(*st.FailSince) < failFor {
		return
	}
	i, other := Issue{
		Key: keyUnreachable, Severity: SevError,
		Title: AppLabel(kind) + " does not answer", Message: st.Error, Help: helpUnreachable,
	}, keyRefused
	var re *readError
	isRead := errors.As(err, &re)
	if isRead && re.odd {
		i.Title, i.Help = AppLabel(kind)+" answers, but cannot be read", helpOdd
	}
	if isRead && re.refused {
		i, other = Issue{
			Key: keyRefused, Severity: SevError,
			Title: AppLabel(kind) + " refuses the API key", Help: helpKeyRefused,
		}, keyUnreachable
		if re.status == http.StatusForbidden && (kind == KindAutobrr || kind == KindQui) {
			i.Title, i.Help = "The API key has no access in "+AppLabel(kind), helpNoAccess
		}
	}
	h.open(app, i, *st.FailSince, now)
	if r := h.find(app, other); r != nil {
		r.missing(now)
	}
}

// open notes that a problem is there now. first is when a new one began.
func (h *history) open(app string, i Issue, first, now time.Time) {
	r := h.find(app, i.Key)
	if r == nil {
		r = &record{App: app, Key: i.Key, FirstSeen: first, Since: first}
		h.Records = append(h.Records, r)
	} else if r.SolvedAt != nil && now.Sub(*r.SolvedAt) > sameAgain {
		r.FirstSeen, r.Since, r.Returns = first, first, nil
	} else if r.Gone {
		r.Since, r.Returns = first, append(r.Returns, now)
	}
	if r.newIndexer(i) && r.Ignored != "" {
		r.Ignored, r.IgnoredAs = "", ""
		r.FirstSeen, r.Since, r.Returns = first, first, nil
	}
	if i.vague && r.SolvedAt == nil && r.ReasonAt != nil && (i.failedAt == nil || i.failedAt.Sub(*r.ReasonAt).Abs() < time.Minute) {
		i.Severity, i.Title, i.Message, i.Help, i.ComesAndGoes = r.Severity, r.Title, r.Message, r.Help, r.ComesAndGoes
	} else if r.ReasonAt = i.failedAt; i.vague {
		r.ReasonAt = nil
	}
	r.SolvedAt, r.Gone, r.GoneAt, r.LastSeen = nil, false, nil, now
	r.Severity, r.ComesAndGoes, r.Settles, r.Until = i.Severity, i.ComesAndGoes, i.Settles, i.Until
	r.Kind = i.Kind
	r.Title, r.Message = Clean(i.Title), Clean(i.Message)
	r.Help, r.Link, r.Indexers = i.Help, cleanLink(i.Link), i.Indexers
	r.trim(now)
	if r.Ignored != "" && r.Severity == SevError && r.IgnoredAs != SevError {
		r.Ignored, r.IgnoredAs = "", ""
	}
}

// missing notes a good reading without the problem.
func (r *record) missing(now time.Time) {
	r.trim(now)
	if r.SolvedAt != nil {
		return
	}
	if !r.Gone {
		r.GoneAt = &now
	}
	r.Gone = true
	if r.ComesAndGoes && now.Sub(r.LastSeen) < stayOpen {
		return
	}
	// Solved when it was first missing, as the page showed while it waited.
	r.SolvedAt = &now
	if r.GoneAt != nil {
		r.SolvedAt = r.GoneAt
	}
	if r.Ignored == IgnoreUntilSolved {
		r.Ignored, r.IgnoredAs = "", ""
	}
}

func (r *record) trim(now time.Time) {
	kept := r.Returns[:0]
	for _, t := range r.Returns {
		if now.Sub(t) <= sameAgain {
			kept = append(kept, t)
		}
	}
	r.Returns = kept
}

// prune forgets apps that were deleted, and problems solved long ago. One
// that is ignored for good is kept, or it would come back as new.
func (h *history) prune(known map[string]bool, now time.Time) {
	kept := h.Records[:0]
	for _, r := range h.Records {
		old := r.SolvedAt != nil && now.Sub(*r.SolvedAt) > keepSolved && r.Ignored != IgnoreAlways
		if known[r.App] && !old {
			kept = append(kept, r)
		}
	}
	h.Records = kept
	for id := range h.Apps {
		if !known[id] {
			delete(h.Apps, id)
		}
	}
	for k := range h.Watches {
		if app, _, _ := strings.Cut(k, "|"); !known[app] {
			delete(h.Watches, k)
		}
	}
}

// watched says the problem is not there now but may come back within a
// day: the page shows it as solved. One that came back often stays open,
// as it is likely to come back again.
func (r *record) watched() bool {
	return r.Gone && r.SolvedAt == nil && len(r.Returns) < warnTimes
}

// counts says whether the problem counts in the menu. A watched one does
// not.
func (r *record) counts() bool {
	if r.SolvedAt != nil || r.watched() || r.Ignored != "" {
		return false
	}
	if r.Severity == SevError {
		return !r.Settles || len(r.Returns) >= warnTimes || r.LastSeen.Sub(r.Since) >= failFor
	}
	return len(r.Returns) >= warnTimes || (!r.Gone && r.LastSeen.Sub(r.Since) >= warnAfter)
}
