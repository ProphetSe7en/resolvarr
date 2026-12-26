package api

// waiting_loop.go: the other kind of grab loop. The Arr finds a release
// and sends it to qBittorrent, which refuses it because it already has the
// torrent. The Arr takes any refusal for a download client that is
// offline, keeps the release waiting in its queue, and tries again at
// every RSS check. Only the first grab is in the history, so counting
// grabs does not show it; the torrent in qBittorrent does.

import (
	"context"
	"strings"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core/engine"
)

// waitingLoopMinAge is how long a release must have waited before a rule
// blocklists it, and before App health tells about it.
const waitingLoopMinAge = time.Hour

type itemHistory interface {
	ListHistoryForMovie(ctx context.Context, movieID int) ([]arr.HistoryRecord, error)
	ListHistoryForSeries(ctx context.Context, seriesID int) ([]arr.HistoryRecord, error)
}

// heldTorrent is where a torrent the Arr tries to add already is.
type heldTorrent struct {
	hash     string
	client   string
	category string
	// byName: found by name and size, not by the hash of the Arr's own
	// grab. Likely the same release, but not certain, so nothing acts on
	// it by itself.
	byName bool
}

type waitingAnswer struct {
	held     *heldTorrent
	finished bool // the same download is in the queue already
	err      error
	// nameUnread: a client's list could not be read for the name match.
	nameUnread bool
}

// waitingLoops checks the waiting releases of one queue. The history of an
// item and the answer for a release are kept, since a season pack has a
// row per episode.
type waitingLoops struct {
	client  itemHistory
	appType string
	qbits   *qbitFinder
	history map[int][]arr.HistoryRecord
	answers map[string]waitingAnswer
	// inQueue holds the downloads the app still follows. What is wrong with
	// one of those, such as its name, is solved there, not by a blocklist.
	inQueue map[string]bool
}

func newWaitingLoops(client itemHistory, appType string, qbits *qbitFinder, queue []arr.QueueItem) *waitingLoops {
	l := &waitingLoops{
		client: client, appType: appType, qbits: qbits,
		history: map[int][]arr.HistoryRecord{}, answers: map[string]waitingAnswer{}, inQueue: map[string]bool{},
	}
	for _, q := range queue {
		if id := strings.ToLower(strings.TrimSpace(q.DownloadID)); id != "" && !q.IsWaitingInQueue() {
			l.inQueue[id] = true
		}
	}
	return l
}

// nameUnread says whether the name match of a checked release could not
// look in every client.
func (l *waitingLoops) nameUnread(q arr.QueueItem) bool {
	return l.answers[waitingKey(q.Title, q.Added, q.Indexer)].nameUnread
}

// alsoFinished says whether the download of a waiting release that was
// checked is in the queue already.
func (l *waitingLoops) alsoFinished(q arr.QueueItem) bool {
	return l.answers[waitingKey(q.Title, q.Added, q.Indexer)].finished
}

func (l *waitingLoops) itemHistory(ctx context.Context, q arr.QueueItem) ([]arr.HistoryRecord, error) {
	id := reconcileItemID(q, l.appType)
	if h, ok := l.history[id]; ok || id == 0 {
		return h, nil
	}
	read := l.client.ListHistoryForMovie
	if l.appType == "sonarr" {
		read = l.client.ListHistoryForSeries
	}
	h, err := read(ctx, id)
	if err == nil {
		l.history[id] = h
	}
	return h, err
}

// check returns where the torrent of a waiting release already is, or nil
// when it is not a loop. An error means nobody knows.
func (l *waitingLoops) check(ctx context.Context, q arr.QueueItem) (*heldTorrent, error) {
	if !strings.EqualFold(q.Status, "downloadClientUnavailable") || strings.EqualFold(q.Protocol, "usenet") {
		return nil, nil
	}
	key := waitingKey(q.Title, q.Added, q.Indexer)
	if a, ok := l.answers[key]; ok {
		return a.held, a.err
	}
	var a waitingAnswer
	var hist []arr.HistoryRecord
	if hist, a.err = l.itemHistory(ctx, q); a.err == nil {
		for _, hash := range engine.EarlierGrabs(loopEvents(hist, 0), q.Title, q.Indexer) {
			if l.inQueue[strings.ToLower(hash)] {
				a = waitingAnswer{finished: true}
				break
			}
			found, torrent, err := l.qbits.holders(ctx, hash)
			// Another client can have the same torrent while the one the app
			// uses is down, so every client must answer.
			if err != nil {
				a = waitingAnswer{err: err}
				continue
			}
			if len(found) > 0 && a.err == nil {
				a.held = &heldTorrent{hash: hash, client: found[0].name, category: torrent.Category}
				break
			}
		}
	}
	// Not one of the app's own grabs: another tool (cross-seed, or by
	// hand) may have added the same release. Then the name and size tell.
	if a.held == nil && !a.finished && a.err == nil {
		c, t, ok, unread := l.qbits.byName(ctx, q.Title, q.Size)
		a.nameUnread = unread
		if ok {
			if l.inQueue[strings.ToLower(t.Hash)] {
				a = waitingAnswer{finished: true}
			} else {
				a.held = &heldTorrent{hash: t.Hash, client: c.name, category: t.Category, byName: true}
			}
		}
	}
	l.answers[key] = a
	return a.held, a.err
}

// waitingKey is the same for all the rows of one waiting release.
func waitingKey(title, added, indexer string) string {
	return title + "|" + added + "|" + indexer
}

// waitedFor is how long a release has waited, or 0 when the Arr does not say.
func waitedFor(added string, now time.Time) time.Duration {
	t, err := time.Parse(time.RFC3339, added)
	if err != nil {
		return 0
	}
	return now.Sub(t)
}

type waitingBlocklister interface {
	BlocklistQueueItem(ctx context.Context, id int, search bool) error
	queueLister
}

// blocklistWaitingLoops blocklists the waiting releases qBittorrent
// already has, for a rule that asks for it. The torrent is left as it is.
func blocklistWaitingLoops(ctx context.Context, client waitingBlocklister, resp *scanResponse, now time.Time) {
	if resp == nil {
		return
	}
	groups := map[string][]int{}
	var order []string
	for i, w := range resp.ReconcileWaiting {
		// A loop found only by name is shown, not blocklisted by a rule.
		if !w.Loop || w.LoopByName || waitedFor(w.Added, now) < waitingLoopMinAge {
			continue
		}
		key := waitingKey(w.Title, w.Added, w.Indexer)
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], i)
	}
	for _, key := range order {
		rows := groups[key]
		ids := make([]int, len(rows))
		for n, i := range rows {
			ids[n] = resp.ReconcileWaiting[i].QueueID
		}
		err := blocklistWaiting(ctx, client, ids, false)
		for _, i := range rows {
			if err != nil {
				resp.ReconcileWaiting[i].Error = err.Error()
			} else {
				resp.ReconcileWaiting[i].Blocklisted = true
			}
		}
		if err != nil {
			resp.Totals.ReconcileBlocklistFailed++
		} else {
			resp.Totals.ReconcileBlocklisted++
		}
	}
}

// blocklistWaiting blocklists one waiting release. ids are its rows, one
// for each episode of a season pack. The first one takes the whole release
// out; a row that is still there after that gets the same.
func blocklistWaiting(ctx context.Context, client waitingBlocklister, ids []int, search bool) error {
	if err := client.BlocklistQueueItem(ctx, ids[0], search); err != nil {
		return err
	}
	if len(ids) == 1 {
		return nil
	}
	rest := map[int]bool{}
	for _, id := range ids[1:] {
		rest[id] = true
	}
	gone := queueRowsGone(ctx, client, rest)
	for _, id := range ids[1:] {
		if !gone[id] {
			// Best effort: the release is blocklisted already.
			_ = client.BlocklistQueueItem(ctx, id, search)
		}
	}
	return nil
}
