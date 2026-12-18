package apphealth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// uniqueKeys numbers repeated keys, so two problems never share one.
type uniqueKeys map[string]int

func (u uniqueKeys) key(k string) string {
	u[k]++
	if n := u[k]; n > 1 {
		return k + "#" + strconv.Itoa(n)
	}
	return k
}

// ---- Radarr, Sonarr, Prowlarr ----

type arrHealth struct {
	Source  string `json:"source"`
	Type    string `json:"type"`
	Message string `json:"message"`
	WikiURL string `json:"wikiUrl"`
}

func (h arrHealth) issue(keys uniqueKeys) (Issue, bool) {
	sev := ""
	switch strings.ToLower(h.Type) {
	case "error":
		sev = SevError
	case "warning":
		sev = SevWarning
	default: // "ok" and "notice" need nothing done
		return Issue{}, false
	}
	title, msg := headline(h.Message)
	return Issue{
		Key:      keys.key("health:" + h.Source),
		Severity: sev,
		Title:    title,
		Message:  msg,
		Help:     arrHelp(h.Source, h.WikiURL),
		Link:     h.WikiURL,
	}, true
}

// headline makes the first sentence of a long message the title, and
// returns the whole message to show below it. A short one is only a title.
func headline(msg string) (title, whole string) {
	const long = 100
	if len(msg) <= long {
		return msg, ""
	}
	if i := strings.Index(msg, ". "); i >= 20 {
		return msg[:i], msg
	}
	return msg, ""
}

func readArr(ctx context.Context, c *client, path string) ([]Issue, error) {
	var rows []arrHealth
	if err := c.json(ctx, path, &rows); err != nil {
		return nil, err
	}
	var out []Issue
	keys := uniqueKeys{}
	for _, h := range rows {
		if i, ok := h.issue(keys); ok {
			i.Indexers = indexerNames(h.Source, h.Message)
			out = append(out, i)
		}
	}
	return out, nil
}

// readProwlarr shows one row per paused indexer. Prowlarr's own health page
// also lists them in one message; that row is left out when every name in
// it has a row already.
func readProwlarr(ctx context.Context, c *client) ([]Issue, error) {
	var rows []arrHealth
	if err := c.json(ctx, "/api/v1/health", &rows); err != nil {
		return nil, err
	}
	var indexers []prowlarrIndexer
	if err := c.json(ctx, "/api/v1/indexer", &indexers); err != nil {
		return nil, err
	}
	var status []struct {
		IndexerID    int        `json:"indexerId"`
		DisabledTill *time.Time `json:"disabledTill"`
		Failed       *time.Time `json:"mostRecentFailure"`
	}
	if err := c.json(ctx, "/api/v1/indexerstatus", &status); err != nil {
		return nil, err
	}
	paused, failed := map[int]*time.Time{}, map[int]*time.Time{}
	now := time.Now()
	for _, s := range status {
		failed[s.IndexerID] = s.Failed
		if s.DisabledTill != nil && s.DisabledTill.After(now) {
			paused[s.IndexerID] = s.DisabledTill
		}
	}
	// Prowlarr's message can lag behind: an indexer it still names counts
	// as failing also when its pause has just ended.
	var names []string
	for _, ix := range indexers {
		if ix.Enable {
			names = append(names, ix.Name)
		}
	}
	listed := map[string]bool{}
	var rest []arrHealth
	for _, h := range rows {
		if h.Source == "IndexerStatusCheck" || h.Source == "IndexerLongTermStatusCheck" {
			if in := listedNames(h.Message, names); in != nil {
				for _, n := range in {
					listed[n] = true
				}
				continue
			}
		}
		rest = append(rest, h)
	}
	var out []Issue
	var logs []prowlarrLog
	asked := false
	for _, ix := range indexers {
		until := paused[ix.ID]
		if !ix.Enable || (until == nil && !listed[ix.Name]) {
			continue
		}
		i := Issue{
			Key:          "indexer:" + strconv.Itoa(ix.ID),
			Severity:     SevWarning,
			Title:        "Indexer " + ix.Name + " is paused after failures",
			Help:         helpIndexerPaused,
			Indexers:     []string{Clean(ix.Name)},
			vague:        true,
			Until:        until,
			ComesAndGoes: true,
		}
		if !asked {
			logs, asked = prowlarrLogs(ctx, c), true
		}
		at := failed[ix.ID]
		if at == nil { // the pause just ended, and Prowlarr has not tried again
			at = lastLogged(ix, indexers, logs, now)
		}
		i.failedAt = at
		if at != nil {
			if why, ok := whyPaused(ix, indexers, *at, logs); ok {
				i.Severity, i.Title = why.severity, "Indexer "+ix.Name+" is paused, "+why.title
				i.Message, i.Help = why.message, why.help
				i.vague = false
				// Does not pass by itself: when it is gone, it was fixed.
				i.ComesAndGoes = why.severity != SevError
			}
		}
		out = append(out, i)
	}
	keys := uniqueKeys{}
	for _, h := range rest {
		if i, ok := h.issue(keys); ok {
			out = append(out, i)
		}
	}
	return out, nil
}

// listedNames returns the names listed after the first ": " in msg, or nil
// when there is no list or it holds anything else than names.
func listedNames(msg string, names []string) []string {
	_, list, ok := strings.Cut(msg, ": ")
	if !ok || strings.TrimSpace(list) == "" {
		return nil
	}
	var found []string
	left := append([]string(nil), names...)
	// The longest first, so "Foo" does not eat the start of "Foo Bar".
	sort.Slice(left, func(i, j int) bool { return len(left[i]) > len(left[j]) })
	list += ", "
	for list != "" {
		hit := false
		for _, n := range left {
			if n != "" && strings.HasPrefix(list, n+", ") {
				list, hit = list[len(n)+2:], true
				found = append(found, n)
				break
			}
		}
		if !hit {
			return nil
		}
	}
	return found
}

// ---- Bazarr ----

func readBazarr(ctx context.Context, c *client) ([]Issue, error) {
	var prov struct {
		Data []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Retry  string `json:"retry"`
		} `json:"data"`
	}
	if err := c.json(ctx, "/api/providers", &prov); err != nil {
		return nil, err
	}
	var health struct {
		Data []struct {
			Object string `json:"object"`
			Issue  string `json:"issue"`
		} `json:"data"`
	}
	if err := c.json(ctx, "/api/system/health", &health); err != nil {
		return nil, err
	}
	if prov.Data == nil || health.Data == nil {
		return nil, errOddAnswer()
	}
	var out []Issue
	for _, p := range prov.Data {
		if p.Status == "" || p.Status == "Good" {
			continue
		}
		t := bazarrText(p.Status)
		msg := p.Status
		if p.Retry != "" && p.Retry != "-" {
			msg += ", tries again " + p.Retry
		}
		out = append(out, Issue{
			Key:          "provider:" + p.Name,
			Severity:     t.severity,
			Title:        "Subtitle provider " + p.Name + " " + t.title,
			Message:      msg,
			Help:         t.help,
			ComesAndGoes: true,
		})
	}
	keys := uniqueKeys{}
	for _, h := range health.Data {
		title := h.Object
		if title == "" {
			title = "Health issue"
		}
		out = append(out, Issue{
			Key:      keys.key("health:" + h.Object),
			Severity: SevWarning,
			Title:    title,
			Message:  h.Issue,
		})
	}
	return out, nil
}

// ---- autobrr ----

func readAutobrr(ctx context.Context, c *client) ([]Issue, error) {
	return readParts(KindAutobrr, []part{
		{"IRC", "irc:", func() ([]Issue, error) { return autobrrIRC(ctx, c) }},
		{"Matrix", "matrix:", func() ([]Issue, error) { return autobrrMatrix(ctx, c) }},
		{"Feeds", "feed:", func() ([]Issue, error) { return autobrrFeeds(ctx, c) }},
		{"Lists", "list:", func() ([]Issue, error) { return autobrrLists(ctx, c) }},
		{"Indexers", "retired:", func() ([]Issue, error) { return autobrrIndexers(ctx, c) }},
	})
}

// part is one thing an app can report problems about, named as in the
// app's own list of what an API key may do. keys is how the keys of its
// issues begin.
type part struct {
	name string
	keys string
	read func() ([]Issue, error)
}

// readParts reads an app whose API key can be limited to some parts. What
// it cannot read is said on the page, or a problem there would look like
// no problem. The first part must work; an older app can lack the others,
// and one that fails does not hide what the rest says.
func readParts(kind string, parts []part) ([]Issue, error) {
	var out []Issue
	var closed, failed []string
	var closedKeys, failedKeys []unread
	why := ""
	for n, p := range parts {
		got, err := p.read()
		var re *readError
		isRead := errors.As(err, &re)
		switch {
		case err == nil:
			for _, i := range got {
				i.Settles = true
				out = append(out, i)
			}
		case isRead && re.status == http.StatusNotFound && n > 0:
		case isRead && re.status == http.StatusForbidden:
			closed, closedKeys = append(closed, p.name), append(closedKeys, unread{p.keys, stayOpen})
			if len(closed) == len(parts) {
				return nil, err
			}
		case n == 0:
			return nil, err
		default:
			failed, failedKeys = append(failed, p.name), append(failedKeys, unread{p.keys, 0})
			if why == "" {
				why = p.name + ": " + err.Error()
			}
		}
	}
	if len(closed) > 0 {
		help := "In " + AppLabel(kind) + ", open Settings, API keys, find the key you made for resolvarr and give it read access to: " +
			strings.Join(closed, ", ") + ". Until then, problems there are not shown."
		if kind == KindQui {
			help += " A key limited to some instances cannot get all of it."
		}
		out = append(out, Issue{
			// The names are in the key, so an ignored row does not hide
			// that the key has lost more.
			Key:      "access:" + strings.Join(closed, ","),
			Severity: SevWarning,
			Title:    "The API key resolvarr uses for " + AppLabel(kind) + " cannot read everything",
			Help:     help,
			unread:   closedKeys,
		})
	}
	if len(failed) > 0 {
		out = append(out, Issue{
			Key:      "unread",
			Severity: SevWarning,
			Title:    "Could not read everything in " + AppLabel(kind),
			Message:  why,
			Help:     "Problems with these are not shown right now: " + strings.Join(failed, ", ") + ".",
			unread:   failedKeys,
		})
	}
	return out, nil
}

// The answers also hold nicks, accounts, addresses with passkeys and
// cookies. Only the fields named here are read.

func autobrrIRC(ctx context.Context, c *client) ([]Issue, error) {
	var nets []struct {
		ID        int64    `json:"id"`
		Name      string   `json:"name"`
		Enabled   bool     `json:"enabled"`
		Connected bool     `json:"connected"`
		Errors    []string `json:"connection_errors"`
		Channels  []struct {
			ID         int64    `json:"id"`
			Name       string   `json:"name"`
			Enabled    bool     `json:"enabled"`
			Monitoring bool     `json:"monitoring"`
			Errors     []string `json:"connection_errors"`
		} `json:"channels"`
	}
	if err := c.json(ctx, "/api/irc", &nets); err != nil {
		return nil, err
	}
	var out []Issue
	for _, n := range nets {
		if !n.Enabled {
			continue
		}
		if !n.Connected {
			msg := last(n.Errors)
			help := helpIRCDown
			if loginRefused(msg) {
				help = helpIRCLogin
			}
			out = append(out, Issue{
				Key:      fmt.Sprintf("irc:%d", n.ID),
				Severity: SevError,
				Title:    "IRC network " + n.Name + " is not connected",
				Message:  msg,
				Help:     help,
			}, notLooked(0, fmt.Sprintf("irc:%d:channel:", n.ID)))
			continue // its channels are down for the same reason
		}
		for _, ch := range n.Channels {
			if !ch.Enabled || ch.Monitoring {
				continue
			}
			out = append(out, Issue{
				Key:      fmt.Sprintf("irc:%d:channel:%d", n.ID, ch.ID),
				Severity: SevError,
				Title:    "autobrr is not in " + ch.Name + " on " + n.Name,
				Message:  last(ch.Errors),
				Help:     helpIRCChannel,
			})
		}
	}
	return out, nil
}

func autobrrMatrix(ctx context.Context, c *client) ([]Issue, error) {
	var nets []struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
		Health  *struct {
			Connected     bool   `json:"connected"`
			Error         string `json:"error"`
			LoginRequired bool   `json:"login_required"`
		} `json:"health"`
		Rooms []struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Enabled bool   `json:"enabled"`
			Health  *struct {
				Joined bool   `json:"joined"`
				Error  string `json:"error"`
			} `json:"health"`
		} `json:"rooms"`
	}
	if err := c.json(ctx, "/api/matrix", &nets); err != nil {
		return nil, err
	}
	var out []Issue
	for _, n := range nets {
		if !n.Enabled {
			continue
		}
		key := fmt.Sprintf("matrix:%d", n.ID)
		if n.Health == nil { // just started
			out = append(out, notLooked(failGap, key, key+":"))
			continue
		}
		switch {
		case n.Health.LoginRequired:
			out = append(out, Issue{Key: key + ":login", Severity: SevError, Title: "Matrix network " + n.Name + " needs a new login", Message: n.Health.Error, Help: helpMatrixLogin}, notLooked(0, key+":room:"))
			continue
		case !n.Health.Connected:
			out = append(out, Issue{Key: key, Severity: SevError, Title: "Matrix network " + n.Name + " is not connected", Message: n.Health.Error, Help: helpMatrixDown}, notLooked(0, key+":room:"))
			continue
		}
		for _, r := range n.Rooms {
			if !r.Enabled || (r.Health != nil && r.Health.Joined && r.Health.Error == "") {
				continue
			}
			i := Issue{Key: fmt.Sprintf("%s:room:%d", key, r.ID), Severity: SevError, Title: "autobrr does not follow the Matrix room " + r.Name + " on " + n.Name, Help: helpMatrixRoom}
			if r.Health != nil && r.Health.Error != "" {
				i.Message = r.Health.Error
				if strings.Contains(i.Message, "indexer") {
					i.Help = helpMatrixIndexer
				}
			}
			out = append(out, i)
		}
	}
	return out, nil
}

// autobrrFeeds finds feeds that keep failing. autobrr does not give the
// error, but it only notes a run that worked, so the time of the last one
// stands still while a feed fails. That time is never compared with the
// clock: it is old for every feed right after autobrr has been down, and
// can be in another timezone.
func autobrrFeeds(ctx context.Context, c *client) ([]Issue, error) {
	var feeds []struct {
		ID       int64     `json:"id"`
		Name     string    `json:"name"`
		Enabled  bool      `json:"enabled"`
		Interval int       `json:"interval"` // minutes
		LastRun  string    `json:"last_run"`
		NextRun  time.Time `json:"next_run"`
	}
	if err := c.json(ctx, "/api/feeds", &feeds); err != nil {
		return nil, err
	}
	var out []Issue
	for _, f := range feeds {
		if !f.Enabled {
			continue
		}
		key := fmt.Sprintf("feed:%d", f.ID)
		if f.NextRun.IsZero() { // its indexer is off, or autobrr just started
			out = append(out, notLooked(failGap, key))
			continue
		}
		out = append(out, Issue{
			Key:      key,
			Severity: SevError,
			Title:    "The feed " + f.Name + " keeps failing",
			Message:  fmt.Sprintf("It should run every %d minutes, but has missed several runs.", f.Interval),
			Help:     helpFeed,
			mark:     fmt.Sprintf("last run %s, every %d minutes", f.LastRun, f.Interval),
			stuckFor: max(3*time.Duration(f.Interval)*time.Minute, time.Hour),
		})
	}
	return out, nil
}

func autobrrLists(ctx context.Context, c *client) ([]Issue, error) {
	var lists []struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Enabled bool   `json:"enabled"`
		Status  string `json:"last_refresh_status"`
		Error   string `json:"last_refresh_error"`
	}
	if err := c.json(ctx, "/api/lists", &lists); err != nil {
		return nil, err
	}
	var out []Issue
	for _, l := range lists {
		if l.Enabled && l.Status == "ERROR" {
			out = append(out, Issue{Key: fmt.Sprintf("list:%d", l.ID), Severity: SevError, Title: "The list " + l.Name + " could not be updated", Message: l.Error, Help: helpList})
		}
	}
	return out, nil
}

// autobrrIndexers finds indexers autobrr has retired that filters still
// use. It says nothing else about indexers: those that fail show up as an
// IRC network, a Matrix room or a feed.
func autobrrIndexers(ctx context.Context, c *client) ([]Issue, error) {
	var gone []struct {
		Identifier string `json:"identifier"`
		Name       string `json:"name"`
		Reason     string `json:"reason"`
		Filters    int    `json:"filter_count"`
	}
	err := c.json(ctx, "/api/indexer/deprecations", &gone)
	var re *readError
	if errors.As(err, &re) && re.status == http.StatusInternalServerError {
		// How an autobrr older than this list answers. A newer one does it
		// only when something is wrong.
		return []Issue{notLooked(0, "retired:")}, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Issue
	for _, g := range gone {
		if g.Filters == 0 {
			continue
		}
		name := g.Name
		if name == "" {
			name = g.Identifier
		}
		out = append(out, Issue{Key: "retired:" + g.Identifier, Severity: SevWarning, Title: "autobrr no longer supports " + name + ", but filters still use it", Message: g.Reason, Help: helpRetired})
	}
	return out, nil
}

func last(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[len(s)-1]
}

func loginRefused(msg string) bool {
	m := strings.ToLower(msg)
	for _, w := range []string{"sasl", "password", "authenticat", "nickserv", "login"} {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}

// ---- qui ----

type quiInstance struct {
	ID                 int    `json:"id"`
	Name               string `json:"name"`
	Connected          bool   `json:"connected"`
	HasDecryptionError bool   `json:"hasDecryptionError"`
	ConnectionError    string `json:"connectionError"`
	ConnectionStatus   string `json:"connectionStatus"`
	IsActive           *bool  `json:"isActive"`
	LocalFiles         bool   `json:"hasLocalFilesystemAccess"`
	FilesystemMode     string `json:"filesystemMode"` // none, local or remote
	RecentErrors       []struct {
		Message    string    `json:"errorMessage"`
		OccurredAt time.Time `json:"occurredAt"`
	} `json:"recentErrors"`
}

// readQui needs the list of instances for everything else.
func readQui(ctx context.Context, c *client) ([]Issue, error) {
	var all, insts []quiInstance
	if err := c.json(ctx, "/api/instances", &all); err != nil {
		return nil, err
	}
	for _, in := range all {
		if in.ConnectionStatus != "disabled" && (in.IsActive == nil || *in.IsActive) {
			insts = append(insts, in)
		}
	}
	return readParts(KindQui, []part{
		{"Instances", "instance:", func() ([]Issue, error) { return quiInstances(insts), nil }},
		{"System", "notice:", func() ([]Issue, error) { return quiNotices(ctx, c) }},
		{"Backups", "backup:", func() ([]Issue, error) { return quiBackups(ctx, c, insts) }},
		{"Cross-seed", "cross-seed", func() ([]Issue, error) { return quiCrossSeed(ctx, c) }},
		{"Orphan scan", "orphan-scan:", func() ([]Issue, error) { return quiOrphanScan(ctx, c, insts) }},
		{"Dir Scan", "dir-scan:", func() ([]Issue, error) { return quiDirScan(ctx, c) }},
		{"RSS", "rss:", func() ([]Issue, error) { return quiRSS(ctx, c, insts) }},
		{"Indexers", "indexer:", func() ([]Issue, error) { return quiIndexers(ctx, c) }},
	})
}

func quiInstances(insts []quiInstance) []Issue {
	var out []Issue
	for _, in := range insts {
		key := fmt.Sprintf("instance:%d", in.ID)
		switch {
		case in.HasDecryptionError:
			out = append(out, Issue{Key: key + ":password", Severity: SevError, Title: "qui cannot read the saved password for " + in.Name, Help: helpQuiPassword})
		case !in.Connected:
			msg := in.ConnectionError
			var newest time.Time
			for _, e := range in.RecentErrors {
				if msg == "" || e.OccurredAt.After(newest) && in.ConnectionError == "" {
					msg, newest = e.Message, e.OccurredAt
				}
			}
			out = append(out, Issue{Key: key, Severity: SevError, Title: "qui is not connected to " + in.Name, Message: msg, Help: helpQuiDown})
		case in.ConnectionStatus == "disconnected":
			out = append(out, Issue{Key: key + ":network", Severity: SevError, Title: in.Name + " has no network connection", Help: helpQbitOffline})
		case in.ConnectionStatus == "firewalled":
			out = append(out, Issue{Key: key + ":firewalled", Severity: SevWarning, Title: in.Name + " cannot be reached by other peers", Help: helpQbitFirewalled})
		}
	}
	return out
}

// quiNotices reads what qui itself warns about.
func quiNotices(ctx context.Context, c *client) ([]Issue, error) {
	var notices []struct {
		Kind     string `json:"kind"`
		Severity string `json:"severity"`
		Cause    string `json:"cause"`
	}
	if err := c.json(ctx, "/api/system-notices", &notices); err != nil {
		return nil, err
	}
	var out []Issue
	for _, n := range notices {
		i := Issue{Key: "notice:" + n.Kind, Severity: SevWarning, Title: "qui: " + strings.ReplaceAll(n.Kind, "_", " "), Message: n.Cause}
		if n.Severity == "error" {
			i.Severity = SevError
		}
		if t, ok := quiTexts[n.Kind]; ok {
			i.Title, i.Help = t.title, t.help
		}
		out = append(out, i)
	}
	return out, nil
}

// quiRun is one run of a job in qui, newest first in every list.
type quiRun struct {
	Status string `json:"status"`
	Error  string `json:"errorMessage"`
}

// lastFailed returns the newest run that ended, if it failed. One that is
// under way, or was stopped by the user or a restart, says nothing.
func lastFailed(runs []quiRun) (quiRun, bool) {
	for _, r := range runs {
		switch r.Status {
		case "failed":
			if strings.Contains(strings.ToLower(r.Error), "interrupted") {
				continue
			}
			return r, true
		case "success", "completed", "partial", "preview_ready":
			return quiRun{}, false
		}
	}
	return quiRun{}, false
}

// enabled says whether a job is turned on. The last run of one that was
// turned off does not matter.
func enabled(ctx context.Context, c *client, path string) (bool, error) {
	var s struct {
		Enabled bool `json:"enabled"`
	}
	err := c.json(ctx, path, &s)
	return s.Enabled, err
}

func quiBackups(ctx context.Context, c *client, insts []quiInstance) ([]Issue, error) {
	var out []Issue
	for _, in := range insts {
		base := fmt.Sprintf("/api/instances/%d/backups", in.ID)
		if on, err := enabled(ctx, c, base+"/settings"); err != nil {
			return nil, err
		} else if !on {
			continue
		}
		var list struct {
			Runs []quiRun `json:"runs"`
		}
		if err := c.json(ctx, base+"/runs?limit=10", &list); err != nil {
			return nil, err
		}
		if r, failed := lastFailed(list.Runs); failed {
			out = append(out, Issue{Key: fmt.Sprintf("backup:%d", in.ID), Severity: SevError, Title: "The last backup of " + in.Name + " failed", Message: r.Error, Help: helpQuiBackup})
		}
	}
	return out, nil
}

func quiCrossSeed(ctx context.Context, c *client) ([]Issue, error) {
	if on, err := enabled(ctx, c, "/api/cross-seed/settings"); err != nil || !on {
		return nil, err
	}
	var runs []quiRun
	if err := c.json(ctx, "/api/cross-seed/runs?limit=10", &runs); err != nil {
		return nil, err
	}
	if r, failed := lastFailed(runs); failed {
		return []Issue{{Key: "cross-seed", Severity: SevWarning, Title: "The last cross-seed run failed", Message: r.Error, Help: helpQuiCrossSeed}}, nil
	}
	return nil, nil
}

func quiOrphanScan(ctx context.Context, c *client, insts []quiInstance) ([]Issue, error) {
	var out []Issue
	for _, in := range insts {
		// qui refuses to answer for an instance whose files it cannot see.
		if !in.LocalFiles && in.FilesystemMode != "remote" {
			continue
		}
		base := fmt.Sprintf("/api/instances/%d/orphan-scan", in.ID)
		if on, err := enabled(ctx, c, base+"/settings"); err != nil {
			return nil, err
		} else if !on {
			continue
		}
		var runs []quiRun
		if err := c.json(ctx, base+"/runs?limit=10", &runs); err != nil {
			return nil, err
		}
		if r, failed := lastFailed(runs); failed {
			out = append(out, Issue{Key: fmt.Sprintf("orphan-scan:%d", in.ID), Severity: SevWarning, Title: "The last orphan scan of " + in.Name + " failed", Message: r.Error, Help: helpQuiScan})
		}
	}
	return out, nil
}

func quiDirScan(ctx context.Context, c *client) ([]Issue, error) {
	if on, err := enabled(ctx, c, "/api/dir-scan/settings"); err != nil || !on {
		return nil, err
	}
	var dirs []struct {
		ID      int    `json:"id"`
		Path    string `json:"path"`
		Enabled bool   `json:"enabled"`
	}
	if err := c.json(ctx, "/api/dir-scan/directories", &dirs); err != nil {
		return nil, err
	}
	var out []Issue
	for _, d := range dirs {
		if !d.Enabled {
			continue
		}
		var runs []quiRun
		if err := c.json(ctx, fmt.Sprintf("/api/dir-scan/directories/%d/runs?limit=10", d.ID), &runs); err != nil {
			return nil, err
		}
		if r, failed := lastFailed(runs); failed {
			out = append(out, Issue{Key: fmt.Sprintf("dir-scan:%d", d.ID), Severity: SevWarning, Title: "The last Dir Scan of " + d.Path + " failed", Message: r.Error, Help: helpQuiScan})
		}
	}
	return out, nil
}

// quiRSS finds the feeds in qBittorrent that it could not update.
func quiRSS(ctx context.Context, c *client, insts []quiInstance) ([]Issue, error) {
	var out []Issue
	for _, in := range insts {
		if !in.Connected {
			// Said already, and qui has no list to give.
			out = append(out, notLooked(0, fmt.Sprintf("rss:%d:", in.ID)))
			continue
		}
		var failing []rssFeed
		err := c.stream(ctx, fmt.Sprintf("/api/instances/%d/rss/items?withData=true", in.ID), func(d *json.Decoder) (err error) {
			failing, err = failingFeeds(d)
			return err
		})
		if err != nil {
			return nil, err
		}
		for _, f := range failing {
			out = append(out, Issue{Key: fmt.Sprintf("rss:%d:%s", in.ID, f.UID), Severity: SevWarning, Title: "The RSS feed " + f.Title + " in " + in.Name + " could not be updated", Help: helpQuiRSS})
		}
	}
	return out, nil
}

type rssFeed struct{ UID, Title string }

// failingFeeds walks the folders. The answer also holds every article of
// every feed, and can be large, so only what is needed is kept. The address
// of a feed often holds a passkey, so it is never used as a name.
func failingFeeds(d *json.Decoder) ([]rssFeed, error) {
	var out []rssFeed
	var folder func(name string) error
	folder = func(name string) error { // after its {
		var uid, title string
		var isFeed, failed bool
		for d.More() {
			t, err := d.Token()
			if err != nil {
				return err
			}
			key, _ := t.(string)
			if t, err = d.Token(); err != nil {
				return err
			}
			switch v := t.(type) {
			case json.Delim:
				if v == '{' {
					err = folder(key)
				} else {
					err = skipList(d)
				}
				if err != nil {
					return err
				}
			case string:
				switch key {
				case "url":
					isFeed = v != ""
				case "uid":
					uid = v
				case "title":
					title = v
				}
			case bool:
				failed = failed || (key == "hasError" && v)
			}
		}
		if isFeed && failed && uid != "" {
			if title == "" {
				title = name
			}
			out = append(out, rssFeed{uid, title})
		}
		_, err := d.Token() // its }
		return err
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, nil
	}
	if t != json.Delim('{') {
		return nil, errOddAnswer()
	}
	err = folder("")
	return out, err
}

// skipList reads past the rest of a list.
func skipList(d *json.Decoder) error {
	for depth := 1; depth > 0; {
		t, err := d.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('['), json.Delim('{'):
			depth++
		case json.Delim(']'), json.Delim('}'):
			depth--
		}
	}
	return nil
}

// quiIndexers finds indexers that fail most of the searches from qui. The
// errors qui keeps are not used: they are only limits and pauses, and are
// never marked as over.
func quiIndexers(ctx context.Context, c *client) ([]Issue, error) {
	var rows []struct {
		ID       int      `json:"indexer_id"`
		Name     string   `json:"indexer_name"`
		Enabled  bool     `json:"enabled"`
		Requests *int     `json:"requests_last_7d"`
		Success  *float64 `json:"success_rate_pct"`
	}
	if err := c.json(ctx, "/api/torznab/indexers/health", &rows); err != nil {
		return nil, err
	}
	const few = 10 // too few searches to say anything
	var out []Issue
	for _, r := range rows {
		if !r.Enabled || r.Requests == nil || r.Success == nil || *r.Requests < few || *r.Success >= 50 {
			continue
		}
		out = append(out, Issue{
			Key:      fmt.Sprintf("indexer:%d", r.ID),
			Severity: SevWarning,
			Title:    "Most searches in " + r.Name + " from qui fail",
			Message:  fmt.Sprintf("%.0f%% of %d searches worked in the last 7 days.", *r.Success, *r.Requests),
			Help:     helpQuiIndexer,
		})
	}
	return out, nil
}

var (
	qbitVersion  = regexp.MustCompile(`^\s*v?\d+(\.\d+)+\S*\s*$`)
	plexIdentity = regexp.MustCompile(`machineIdentifier`)
)

// readQbit checks that qBittorrent is there. Without a login it refuses to
// tell its version, which is an answer too. An address through qui's proxy
// holds the login, so there a refusal means it does not work.
func readQbit(ctx context.Context, c *client) ([]Issue, error) {
	refusals := []int{401, 403}
	if strings.Contains(strings.ToLower(c.base), "/proxy/") {
		refusals = nil
	}
	return nil, c.answers(ctx, "/api/v2/app/version", qbitVersion, refusals...)
}

func readPlex(ctx context.Context, c *client) ([]Issue, error) {
	return nil, c.answers(ctx, "/identity", plexIdentity)
}
