package api

// app_health_queue.go: what App health finds in the queues of Radarr and
// Sonarr. They do not report it as a problem themselves: a finished
// download that is not imported, and a release they try to grab over and
// over. Only reads; what to do about it is on the Stuck downloads page.

import (
	"context"
	"fmt"
	"log"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
	"resolvarr/internal/qbit"
)

const (
	ahQueueTimeout = 60 * time.Second
	// Importing a large season pack can take a while.
	ahStuckAfter = time.Hour
	// A download client that is down shows on its own row first.
	ahWaitingAfter = 24 * time.Hour
	// The history of more downloads than this is not read each time.
	ahMaxHistory = 20
)

// The keys of these problems begin with one of these.
const (
	ahKeyStuck   = "stuck:"
	ahKeyLoop    = "loop:"
	ahKeyWaiting = "waiting:"
)

// appHealthQueue finds the problems in the queue of one Radarr or Sonarr.
// found is what the app reports itself.
func (s *Server) appHealthQueue(ctx context.Context, a apphealth.App, found []apphealth.Issue) (out []apphealth.Issue) {
	if a.Kind != apphealth.KindRadarr && a.Kind != apphealth.KindSonarr {
		return nil
	}
	unknown := apphealth.NotLooked(ahKeyStuck, ahKeyLoop, ahKeyWaiting)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("app-health: reading the queue failed: %v\n%s", r, debug.Stack())
			out = []apphealth.Issue{unknown}
		}
	}()
	cfg := s.App.Config.Get()
	inst := findInstanceByID(cfg, strings.TrimPrefix(a.ID, a.Kind+":"))
	if inst == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, ahQueueTimeout)
	defer cancel()
	client := s.arrClientFor(inst)
	queue, err := client.ListQueueWithUnknown(ctx)
	if err != nil {
		return []apphealth.Issue{unknown}
	}
	r := queueReading{
		app: a.Name, kind: a.Kind, now: time.Now(), tips: ahRuleTips(cfg, inst.ID),
		loops: newWaitingLoops(client, a.Kind, s.ahQbitFinder(), queue),
	}
	out = r.issues(ctx, queue)
	if len(queue) >= arr.QueuePageSize {
		out = append(out, unknown) // there may be more
	}
	// Without its download client, the app leaves the downloads there out of
	// the queue. They are not solved.
	if slices.ContainsFunc(found, func(i apphealth.Issue) bool {
		return strings.HasPrefix(i.Key, "health:DownloadClientCheck") || strings.HasPrefix(i.Key, "health:DownloadClientStatusCheck")
	}) {
		out = append(out, apphealth.NotLooked(ahKeyStuck))
	}
	return out
}

// queueReading turns the queue of one app into problems.
type queueReading struct {
	app   string
	kind  string
	now   time.Time
	tips  ruleTips
	loops *waitingLoops
}

func (r queueReading) issues(ctx context.Context, queue []arr.QueueItem) (out []apphealth.Issue) {
	seen := map[string]bool{}
	histories := 0
	for _, q := range queue {
		if q.IsWaitingInQueue() {
			if key := waitingKey(q.Title, q.Added, q.Indexer); !seen[key] {
				seen[key] = true
				out = append(out, r.waiting(ctx, q)...)
			}
			continue
		}
		id := strings.ToLower(strings.TrimSpace(q.DownloadID))
		// A row without a movie or series is a download the app knows
		// nothing about, unless it was grabbed and only the name is wrong.
		if id == "" || seen[id] || !reconcileIsStuckRow(q) || (reconcileIsUnknownRow(q, r.kind) && !q.MatchedByID()) {
			continue
		}
		seen[id] = true
		i := r.stuck(q)
		i.Key = ahKeyStuck + id
		if histories < ahMaxHistory && !reconcileIsUnknownRow(q, r.kind) {
			histories++
			if hist, err := r.loops.itemHistory(ctx, q); err == nil {
				if loop := engine.DetectGrabLoop(loopEvents(hist, q.EpisodeID), id); loop.IsLoop() {
					i.Title, i.Kind = "Possible grab loop: "+q.Title, apphealth.KindLoops
					i.Message = strings.TrimSpace(fmt.Sprintf("Grabbed %d times, never imported. %s", loop.Grabs, i.Message))
					if !q.MatchedByID() {
						i.Help = "Open Stuck downloads and use Blocklist on it, so " + r.app + " stops grabbing it."
					}
				}
			}
		}
		out = append(out, i.Lasting(ahStuckAfter))
	}
	return out
}

// stuck describes a finished download that is not imported.
func (r queueReading) stuck(q arr.QueueItem) apphealth.Issue {
	i := apphealth.Issue{
		Severity: apphealth.SevWarning,
		Title:    "Not imported: " + q.Title,
		Message:  queueReason(q),
	}
	low := strings.ToLower(i.Message)
	switch {
	case q.MatchedByID():
		i.Help = r.app + " does not know the title in the name. Open Stuck downloads and use Fix name."
		if !r.tips.fixesTitles {
			i.Help += " A rule can do it for you when a download starts: add the Grab rename step and tick Uses a title " + apphealth.AppLabel(r.kind) + " does not know."
		}
	case strings.Contains(low, "upgrade"):
		i.Help = "The file you have is as good or better, so this download is not needed. Open Stuck downloads to move it out of the way."
		if !r.tips.clearsStuck {
			i.Help += " A rule with the Stuck downloads step does it for you after each import."
		}
	default:
		i.Help = "Open Stuck downloads to see the choices, or use Manual Import in " + r.app + "."
	}
	return i
}

// waiting describes a release the app has not been able to send to the
// download client.
func (r queueReading) waiting(ctx context.Context, q arr.QueueItem) []apphealth.Issue {
	age := waitedFor(q.Added, r.now)
	if !strings.EqualFold(q.Status, "downloadClientUnavailable") || age < waitingLoopMinAge {
		return nil
	}
	held, err := r.loops.check(ctx, q)
	if r.loops.alsoFinished(q) {
		return nil // the finished download has a row of its own
	}
	if held != nil {
		where := held.client
		if held.category != "" {
			where += ", in the category " + held.category
		}
		help := "The torrent is already in " + where + ", so qBittorrent says no each time, and " + r.app +
			" tries again at every RSS check. Open Stuck downloads and use Blocklist on it."
		if held.byName {
			help = "A torrent with the same name and size is already in " + where + ", for example added by cross-seed. If it is the same torrent, qBittorrent says no each time, and " + r.app +
				" tries again at every RSS check. qBittorrent's log then says it detected an attempt to add a duplicate torrent. Open Stuck downloads and use Blocklist on it."
		} else if !r.tips.stopsLoops {
			help += " A scheduled rule with the Stuck downloads step can do it for you: tick Blocklist releases that would be grabbed again."
		}
		return []apphealth.Issue{{
			Key:      ahKeyLoop + held.hash,
			Severity: apphealth.SevWarning,
			Title:    "Possible grab loop: " + q.Title,
			Help:     help,
		}}
	}
	// The key is the name: a pack can move to a new row in the queue.
	key := ahKeyWaiting + strings.ToLower(q.Title)
	if err != nil {
		// Nobody knows which it is: leave what was found before.
		return []apphealth.Issue{apphealth.NotLooked(ahKeyLoop, key)}
	}
	var out []apphealth.Issue
	if r.loops.nameUnread(q) {
		// A loop found by name before stays as it was, but the release is
		// still told about below.
		out = append(out, apphealth.NotLooked(ahKeyLoop))
	}
	if age < ahWaitingAfter {
		return out
	}
	return append(out, apphealth.Issue{
		Key:      key,
		Severity: apphealth.SevWarning,
		Title:    "Never sent to the download client: " + q.Title,
		Help: r.app + " has tried for more than a day. Check the download client under Settings, Download Clients in " + r.app +
			", and whether it already has this download. You can take it out of the queue under Stuck downloads.",
	})
}

// queueReason is why the app does not import the download, in its own
// words. A pack can have one message for each file; the first is shown.
func queueReason(q arr.QueueItem) string {
	for _, m := range q.StatusMessages {
		for _, t := range m.Messages {
			if t = strings.TrimSpace(t); t != "" {
				return t
			}
		}
	}
	for _, m := range q.StatusMessages {
		if t := strings.TrimSpace(m.Title); t != "" && t != q.Title {
			return t
		}
	}
	return ""
}

// ruleTips is what the rules of an instance already do, so App health does
// not tell the user to make a rule that is there.
type ruleTips struct {
	fixesTitles bool
	clearsStuck bool
	stopsLoops  bool
}

func ahRuleTips(cfg core.Config, instanceID string) (t ruleTips) {
	for _, r := range cfg.WebhookRules {
		if !r.Enabled || r.InstanceID != instanceID {
			continue
		}
		t.fixesTitles = t.fixesTitles || (slices.Contains(r.Functions, core.WebhookFnGrabRename) && r.GrabRename != nil && r.GrabRename.TriggerOnTitleMismatch)
		t.clearsStuck = t.clearsStuck || slices.Contains(r.Functions, core.WebhookFnStuckReconcile)
	}
	for _, j := range cfg.Schedules {
		runs := j.Mode == core.JobModeReconcile || (j.Mode == core.JobModeCombined && slices.Contains(j.Options.CombinedModes, core.JobModeReconcile))
		if !j.Enabled || j.InstanceID != instanceID || !runs || j.Reconcile == nil || j.Options.RunMode == "preview" {
			continue
		}
		t.clearsStuck = t.clearsStuck || len(j.Reconcile.Targets) > 0
		t.stopsLoops = t.stopsLoops || j.Reconcile.BlocklistRegrabs
	}
	return t
}

// ahQbitFinder looks in qBittorrent for App health. It remembers between
// readings which clients did not answer.
func (s *Server) ahQbitFinder() *qbitFinder {
	f := newQbitFinder(s)
	f.shared = &s.ahQbits
	return f
}

// qbitMemory holds the qBittorrent clients App health leaves alone for a
// while. qBittorrent bans an address after some wrong logins, so a login it
// refused is not tried again before it is changed.
type qbitMemory struct {
	mu   sync.Mutex
	rows map[string]qbitDown
	// lists holds each client's torrent list for a short while, so the
	// Arrs read in one round share it (see qbitFinder.byName).
	lists map[string]qbitList
}

type qbitList struct {
	login    string
	at       time.Time
	torrents []qbit.Torrent
}

// list and keepList need mu.
func (m *qbitMemory) list(c reconcileClient, now time.Time) ([]qbit.Torrent, bool) {
	l, ok := m.lists[c.id]
	if !ok || l.login != c.login || now.Sub(l.at) > qbitDownWait {
		return nil, false
	}
	return l.torrents, true
}

func (m *qbitMemory) keepList(c reconcileClient, torrents []qbit.Torrent, now time.Time) {
	if m.lists == nil {
		m.lists = map[string]qbitList{}
	}
	m.lists[c.id] = qbitList{login: c.login, at: now, torrents: torrents}
}

type qbitDown struct {
	login string
	until time.Time // zero: until the login is changed
	err   error
}

const (
	qbitBanWait  = time.Hour       // as long as qBittorrent bans by default
	qbitDownWait = 2 * time.Minute // all the apps in one reading
)

// down and failed need mu.
func (m *qbitMemory) down(c reconcileClient, now time.Time) error {
	d, ok := m.rows[c.id]
	if !ok || d.login != c.login || (!d.until.IsZero() && now.After(d.until)) {
		return nil
	}
	return d.err
}

func (m *qbitMemory) failed(c reconcileClient, err error, now time.Time) {
	d := qbitDown{login: c.login, err: err}
	switch {
	case qbit.IsBanned(err):
		d.until = now.Add(qbitBanWait)
	case !qbit.IsLoginRefused(err):
		d.until = now.Add(qbitDownWait)
	}
	if m.rows == nil {
		m.rows = map[string]qbitDown{}
	}
	m.rows[c.id] = d
}
