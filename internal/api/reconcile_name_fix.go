package api

// reconcile_name_fix.go: Stuck downloads that Radarr or Sonarr will not
// import because the torrent name uses a title the Arr does not know for
// the item ("matched ... by ID"). The scan lists them with a suggested
// name; Fix name renames the torrent in qBittorrent so the Arr imports it
// at its next queue check.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/qbit"
)

// reconcileIsUnknownRow reports whether the Arr lists a queue row
// without a movie or series (only returned with includeUnknown*Items).
func reconcileIsUnknownRow(q arr.QueueItem, appType string) bool {
	if appType == "sonarr" {
		return q.SeriesID == 0
	}
	return q.MovieID == 0
}

type historyByDownload interface {
	ListHistoryByDownloadID(ctx context.Context, downloadID string) ([]arr.HistoryRecord, error)
}

// reconcileExpandUnknown ties stuck rows the Arr lists as unknown, but
// refuses because they were matched by ID, back to the item they were
// grabbed for, from the grab history. A Sonarr row gets one copy per
// grabbed episode, like the Arr's own rows for a known pack. Every
// other unknown stuck row is dropped, as the plain queue never listed
// it.
func reconcileExpandUnknown(ctx context.Context, client historyByDownload, appType string, queue []arr.QueueItem) []arr.QueueItem {
	out := make([]arr.QueueItem, 0, len(queue))
	for _, q := range queue {
		// Parked releases are listed on their own and keep their rows.
		if !reconcileIsUnknownRow(q, appType) || q.IsWaitingInQueue() {
			out = append(out, q)
			continue
		}
		if !reconcileIsStuckRow(q) || !q.MatchedByID() || strings.TrimSpace(q.DownloadID) == "" {
			continue
		}
		hist, err := client.ListHistoryByDownloadID(ctx, strings.TrimSpace(q.DownloadID))
		if err != nil {
			continue
		}
		seen := map[[2]int]bool{}
		for _, h := range hist {
			if !strings.EqualFold(h.EventType, "grabbed") {
				continue
			}
			c := q
			if appType == "sonarr" {
				if h.SeriesID == 0 {
					continue
				}
				c.SeriesID, c.EpisodeID = h.SeriesID, h.EpisodeID
			} else {
				if h.MovieID == 0 {
					continue
				}
				c.MovieID = h.MovieID
			}
			key := [2]int{c.SeriesID + c.MovieID, c.EpisodeID}
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, c)
			if appType != "sonarr" {
				break
			}
		}
	}
	return out
}

// reconcileItemID is the movie or series a queue row belongs to.
func reconcileItemID(q arr.QueueItem, appType string) int {
	if appType == "sonarr" {
		return q.SeriesID
	}
	return q.MovieID
}

type fixStuckNamesRequest struct {
	DownloadIDs []string `json:"downloadIds"`
}

type fixStuckNameResult struct {
	DownloadID string `json:"downloadId"`
	From       string `json:"from,omitempty"`
	To         string `json:"to,omitempty"`
	Renamed    bool   `json:"renamed"`
	QbitName   string `json:"qbitName,omitempty"` // download client
	Error      string `json:"error,omitempty"`
}

// handleFixStuckNames renames stuck downloads the Arr matched by ID
// (POST /api/instances/{id}/queue/fix-name). It re-reads the queue, works
// out the name again and checks it with the Arr's parser, so a stale page
// can never rename anything the Arr would not import. The torrent is
// renamed in whichever qBittorrent holds it; nothing else changes.
func (s *Server) handleFixStuckNames(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	appType := strings.ToLower(inst.Type)
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var req fixStuckNamesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "invalid request body")
		return
	}
	if len(req.DownloadIDs) == 0 {
		writeError(w, 400, "downloadIds is required")
		return
	}
	if len(req.DownloadIDs) > maxWaitingRemove {
		writeError(w, 400, "too many downloadIds in one request")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	client := s.arrClientFor(inst)
	queue, err := client.ListQueueWithUnknown(ctx)
	if err != nil {
		writeError(w, 502, "arr list queue: "+err.Error())
		return
	}
	queue = reconcileExpandUnknown(ctx, client, appType, queue)
	rowByID := map[string]arr.QueueItem{}
	for _, q := range queue {
		key := strings.ToLower(strings.TrimSpace(q.DownloadID))
		if key == "" || !reconcileIsStuckRow(q) || !q.MatchedByID() {
			continue
		}
		if _, dup := rowByID[key]; !dup {
			rowByID[key] = q
		}
	}

	qbits := newQbitFinder(s)
	results := make([]fixStuckNameResult, 0, len(req.DownloadIDs))
	seen := map[string]bool{}
	for _, raw := range req.DownloadIDs {
		id := strings.TrimSpace(raw)
		key := strings.ToLower(id)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		res := fixStuckNameResult{DownloadID: id}
		q, ok := rowByID[key]
		if !ok {
			res.Error = "no longer stuck on its name in the queue"
			results = append(results, res)
			continue
		}
		qc, torrent, ferr := qbits.find(ctx, id)
		if ferr != nil {
			res.Error = ferr.Error()
			results = append(results, res)
			continue
		}
		res.From, res.QbitName = torrent.Name, qc.name
		fix := suggestMatchingName(ctx, client, appType, reconcileItemID(q, appType), torrent.Name)
		switch fix.Outcome {
		case titleFixFound:
		case titleFixMatches:
			res.Error = "the name already matches; " + arrDisplayName(appType) + " imports it at its next check"
			results = append(results, res)
			continue
		case titleFixArrError:
			res.Error = "could not check the name with " + arrDisplayName(appType) + ": " + fix.Err
			results = append(results, res)
			continue
		default:
			res.Error = "no name found that " + arrDisplayName(appType) + " ties to the same " + arrItemNoun(appType)
			results = append(results, res)
			continue
		}
		if rerr := qc.client.RenameTorrent(ctx, id, fix.Suggested); rerr != nil {
			res.Error = "rename failed: " + rerr.Error()
			results = append(results, res)
			continue
		}
		res.To, res.Renamed = fix.Suggested, true
		results = append(results, res)
	}
	writeJSON(w, map[string]any{"results": results})
}

func arrItemNoun(appType string) string {
	if appType == "sonarr" {
		return "show"
	}
	return "movie"
}

// qbitFinder finds the qBittorrent instance holding a torrent, across
// every configured instance.
type qbitFinder struct {
	s       *Server
	clients []reconcileClient
	inited  bool
	initErr []string
	// down holds the clients that did not answer. They are not asked again,
	// so a wrong login is tried once and a dead client waited for once.
	down map[string]error
	// shared is what App health knows about the clients from other readings.
	// Can be nil.
	shared *qbitMemory
	// lists holds each client's torrents once read by byName; listFailed
	// the clients whose list could not be read, so that is tried once.
	lists      map[string][]qbit.Torrent
	listFailed map[string]bool
}

func newQbitFinder(s *Server) *qbitFinder { return &qbitFinder{s: s} }

// setup connects to every configured instance once.
func (f *qbitFinder) setup() {
	if f.inited {
		return
	}
	f.inited = true
	for _, qi := range f.s.App.Config.Get().QbitInstances {
		c, err := qbit.New(qbit.Config{URL: qi.URL, Username: qi.Username, Password: qi.Password, TrustedCerts: qi.TrustedCerts})
		if err != nil {
			f.initErr = append(f.initErr, qi.Name)
			continue
		}
		f.clients = append(f.clients, reconcileClient{id: qi.ID, name: qi.Name, url: qi.URL, login: qi.URL + "\n" + qi.Username + "\n" + qi.Password, client: c})
	}
}

// holders asks every client for the torrent. err is the first client that
// could not be asked; what the others answered still counts.
func (f *qbitFinder) holders(ctx context.Context, hash string) (found []reconcileClient, torrent qbit.Torrent, err error) {
	f.setup()
	if len(f.initErr) > 0 {
		err = fmt.Errorf("could not connect to download client %s", strings.Join(f.initErr, ", "))
	}
	if f.shared != nil {
		// One at a time, so several apps do not try the same login at once.
		f.shared.mu.Lock()
		defer f.shared.mu.Unlock()
	}
	for _, c := range f.clients {
		var t qbit.Torrent
		ok, gerr := false, f.down[c.id]
		if gerr == nil && f.shared != nil {
			gerr = f.shared.down(c, time.Now())
		}
		if gerr == nil {
			if t, ok, gerr = c.client.GetTorrent(ctx, hash); gerr != nil && ctx.Err() == nil {
				if f.down == nil {
					f.down = map[string]error{}
				}
				f.down[c.id] = gerr
				if f.shared != nil {
					f.shared.failed(c, gerr, time.Now())
				}
			}
		}
		if gerr != nil {
			if err == nil {
				err = fmt.Errorf("could not check download client %s: %w", c.name, gerr)
			}
			continue
		}
		if ok {
			if len(found) == 0 {
				torrent = t
			}
			c.seeding = t.IsSeeding()
			found = append(found, c)
		}
	}
	return found, torrent, err
}

// byName finds a torrent with the release's exact name and a size within
// sameSizeShare of the release's. A torrent another tool added
// (cross-seed, by hand) is not in the Arr's history, so its hash is not
// known. A name match is weaker than a hash: a copy from another tracker
// has its own hash, and qBittorrent would take that one. Callers show it
// as a likely loop, never act on it by themselves.
//
// It reads each client's list at most once per qbitDownWait (kept in the
// shared memory when there is one). A client that cannot be listed is
// skipped: this only adds a hint, so it never marks a client as down,
// except for a refused login or a ban, which must not be tried again.
//
// unread is true when a client was skipped, so no match says less.
func (f *qbitFinder) byName(ctx context.Context, name string, size float64) (found reconcileClient, torrent qbit.Torrent, ok, unread bool) {
	name = strings.TrimSpace(name)
	if name == "" || size <= 0 {
		return found, torrent, false, false
	}
	f.setup()
	if f.shared != nil {
		f.shared.mu.Lock()
		defer f.shared.mu.Unlock()
	}
	now := time.Now()
	for _, c := range f.clients {
		if f.down[c.id] != nil || f.listFailed[c.id] {
			unread = true
			continue
		}
		list, listed := f.lists[c.id]
		if !listed && f.shared != nil {
			if f.shared.down(c, now) != nil {
				unread = true
				continue
			}
			list, listed = f.shared.list(c, now)
		}
		if !listed {
			var err error
			if list, err = c.client.ListTorrents(ctx, ""); err != nil {
				if f.shared != nil && (qbit.IsLoginRefused(err) || qbit.IsBanned(err)) {
					f.shared.failed(c, err, now)
				}
				if f.listFailed == nil {
					f.listFailed = map[string]bool{}
				}
				f.listFailed[c.id] = true
				unread = true
				continue
			}
			if f.lists == nil {
				f.lists = map[string][]qbit.Torrent{}
			}
			f.lists[c.id] = list
			if f.shared != nil {
				f.shared.keepList(c, list, now)
			}
		}
		for _, t := range list {
			if strings.EqualFold(strings.TrimSpace(t.Name), name) && sameSize(size, t.TotalSize) {
				c.seeding = t.IsSeeding()
				return c, t, true, false
			}
		}
	}
	return found, torrent, false, unread
}

// sameSizeShare is how far a torrent's size may be from the size the
// indexer gave for the release: indexers round, and a cross-seeded copy
// can differ by a small file such as an .nfo.
const sameSizeShare = 0.01

// sameSize needs both sizes: a torrent without its metadata yet reports 0.
func sameSize(release float64, torrent int64) bool {
	if release <= 0 || torrent <= 0 {
		return false
	}
	d := release - float64(torrent)
	if d < 0 {
		d = -d
	}
	return d <= release*sameSizeShare
}

func (f *qbitFinder) find(ctx context.Context, hash string) (reconcileClient, qbit.Torrent, error) {
	f.setup()
	// A client that could not be set up might hold the torrent too, so
	// never rename on a partial view.
	if len(f.initErr) > 0 {
		return reconcileClient{}, qbit.Torrent{}, fmt.Errorf("could not connect to download client %s", strings.Join(f.initErr, ", "))
	}
	found, torrent, probeErr := f.holders(ctx, hash)
	switch {
	case len(found) > 1:
		names := make([]string, 0, len(found))
		for _, c := range found {
			names = append(names, c.name)
		}
		return reconcileClient{}, qbit.Torrent{}, fmt.Errorf("the same torrent is in several download clients (%s); rename it by hand", strings.Join(names, ", "))
	case len(found) == 1 && probeErr == nil:
		return found[0], torrent, nil
	case probeErr != nil:
		return reconcileClient{}, qbit.Torrent{}, probeErr
	case len(f.clients) == 0:
		return reconcileClient{}, qbit.Torrent{}, fmt.Errorf("no qBittorrent client is set up")
	default:
		return reconcileClient{}, qbit.Torrent{}, fmt.Errorf("not found in any qBittorrent client")
	}
}
