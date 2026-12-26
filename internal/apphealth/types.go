// Package apphealth reads the errors and warnings the connected apps
// report about themselves and remembers how long each one has lasted.
//
// Everything here only reads: every call to an app is a GET. The package
// knows nothing about the config file; the caller passes in the apps to
// read, and can look for more than the app itself reports (see Monitor).
package apphealth

import (
	"context"
	"strings"
	"time"
)

// The kinds of app that can be read.
const (
	KindRadarr   = "radarr"
	KindSonarr   = "sonarr"
	KindProwlarr = "prowlarr"
	KindBazarr   = "bazarr"
	KindAutobrr  = "autobrr"
	KindQui      = "qui"
	KindClonarr  = "clonarr"
	KindQbit     = "qbittorrent"
	KindPlex     = "plex"
)

// Severities, as the page shows them.
const (
	SevError   = "error"
	SevWarning = "warning"
	// SevInfo is for what needs nothing done, such as an indexer that
	// Radarr or Sonarr still waits on while Prowlarr has no problem
	// with it. It is not counted and not in the summary.
	SevInfo = "info"
)

// App is one connected app to read.
type App struct {
	ID           string // stable across renames, for example "radarr:4f1c..."
	Kind         string
	Name         string
	URL          string
	Key          string
	TrustedCerts bool
	// Off means the user does not want this app on the page. It is not
	// read, but what is remembered about it is kept.
	Off bool
	// Muted holds the kinds of warnings turned off for it, see WarningKinds.
	Muted []string
}

// readLike says whether a reading of b is also one of a. What the user wants
// to see of it does not matter.
func (a App) readLike(b App) bool {
	return a.ID == b.ID && a.Kind == b.Kind && a.Name == b.Name && a.URL == b.URL && a.Key == b.Key &&
		a.TrustedCerts == b.TrustedCerts && a.Off == b.Off
}

// Issue is one thing an app says is wrong right now.
type Issue struct {
	// Key is the same for the same problem in every reading. It never holds
	// text that changes between readings, such as a time or a count.
	Key      string
	Severity string
	Title    string     // what is wrong, in plain words
	Message  string     // the app's own words, when the title is ours
	Help     string     // what to do, empty when we do not know
	Link     string     // the app's own help page
	Until    *time.Time // when the app tries again, when it says so
	// ComesAndGoes marks problems an app forgets between attempts. They
	// stay on the page for a day after they were last seen.
	ComesAndGoes bool
	// Settles marks problems that can also be a restart under way. They do
	// not count in the menu until they have lasted as long as one takes.
	Settles bool

	// Kind is the kind of warning when the key does not tell. See kindOf.
	Kind string

	// Indexers are the indexers it is about, named as in Prowlarr. See
	// history.sameProblem.
	Indexers []string

	// vague means the app did not tell why this time. The reason from last
	// time is kept, unless it has failed again since, at failedAt.
	vague    bool
	failedAt *time.Time

	// unread is what could not be looked at. What was open there is left
	// alone. An Issue with only this, and no Key, is not shown.
	unread []unread
	// mark and stuckFor: only a problem when mark stays the same for that
	// long while the app is watched. See history.stuck.
	mark     string
	stuckFor time.Duration
}

// unread names problems a reading says nothing about. keys is one key, or
// how the keys begin when it ends with a colon. They are left alone for max
// after they were last seen, or as long as it takes when max is zero.
type unread struct {
	keys string
	max  time.Duration
}

func (u unread) covers(r *record, now time.Time) bool {
	return u.coversKey(r.Key) && (u.max == 0 || now.Sub(r.LastSeen) < u.max)
}

// coversKey says whether key is one of the keys u names.
func (u unread) coversKey(key string) bool {
	return key == u.keys || (strings.HasSuffix(u.keys, ":") && strings.HasPrefix(key, u.keys))
}

// notLooked says that a reading tells nothing about these problems.
func notLooked(max time.Duration, keys ...string) Issue {
	var i Issue
	for _, k := range keys {
		i.unread = append(i.unread, unread{k, max})
	}
	return i
}

// NotLooked says that a reading tells nothing about the problems whose keys
// are, or begin with, one of keys.
func NotLooked(keys ...string) Issue { return notLooked(0, keys...) }

// Lasting makes i a problem only when it has been there for that long.
func (i Issue) Lasting(d time.Duration) Issue {
	i.mark, i.stuckFor = "there", d
	return i
}

// reader returns what one app reports right now. An error means the app
// could not be read, which says nothing about what is wrong inside it.
type reader func(ctx context.Context, c *client) ([]Issue, error)

var readers = map[string]reader{
	KindRadarr:   func(ctx context.Context, c *client) ([]Issue, error) { return readArr(ctx, c, "/api/v3/health") },
	KindSonarr:   func(ctx context.Context, c *client) ([]Issue, error) { return readArr(ctx, c, "/api/v3/health") },
	KindProwlarr: readProwlarr,
	KindBazarr:   readBazarr,
	KindAutobrr:  readAutobrr,
	KindQui:      readQui,
	KindClonarr:  readClonarr,
	KindQbit:     readQbit,
	KindPlex:     readPlex,
}

// keyHeader is where each app wants its API key. Keys never go in the
// address, where they could end up in a log.
var keyHeader = map[string]string{
	KindRadarr:   "X-Api-Key",
	KindSonarr:   "X-Api-Key",
	KindProwlarr: "X-Api-Key",
	KindBazarr:   "X-API-KEY",
	KindAutobrr:  "X-API-Token",
	KindQui:      "X-API-Key",
	KindClonarr:  "X-Api-Key",
}
