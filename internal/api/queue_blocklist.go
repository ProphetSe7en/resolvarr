package api

// queue_blocklist.go: Loop Guard's Blocklist action on Stuck downloads.
// A stuck download the Arr keeps grabbing without importing is removed
// from the queue and added to the Arr's blocklist, so the Arr stops
// grabbing it. Optionally the torrent is first moved to a qBittorrent
// category the user picked, so their own cleanup picks it up. Nothing is
// deleted in the download client.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type blocklistStuckRequest struct {
	QueueIDs []int `json:"queueIds"`
	// Targets: where to move each torrent before blocklisting, one
	// (qBit client, category) pair per client. Empty = don't move.
	Targets []scanReconcileTarget `json:"targets,omitempty"`
}

type blocklistStuckResult struct {
	QueueID     int    `json:"queueId"`
	Title       string `json:"title,omitempty"`
	Blocklisted bool   `json:"blocklisted"`
	// Moved / MovedTo: the torrent's category change, when one was asked.
	Moved     bool   `json:"moved,omitempty"`
	MovedTo   string `json:"movedTo,omitempty"`
	MovedWith string `json:"movedWith,omitempty"` // download client name
	// SameDownload: another queue id of the same download (a season
	// pack) was blocklisted in this request, which removed this row too.
	SameDownload bool   `json:"sameDownload,omitempty"`
	Error        string `json:"error,omitempty"`
}

// handleBlocklistStuckQueueItems blocklists stuck downloads
// (POST /api/instances/{id}/queue/blocklist). It re-reads the queue and
// only acts on rows that are still stuck, or still waiting for a download
// client that did not take them, so a stale id can never touch a download
// in progress. When a move was asked and fails, the row is
// not blocklisted, so the torrent is never left in its old category
// without the Arr tracking it.
func (s *Server) handleBlocklistStuckQueueItems(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var req blocklistStuckRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "invalid request body")
		return
	}
	if len(req.QueueIDs) == 0 {
		writeError(w, 400, "queueIds is required")
		return
	}
	if len(req.QueueIDs) > maxWaitingRemove {
		writeError(w, 400, "too many queueIds in one request")
		return
	}

	var clients *reconcileClients
	if len(req.Targets) > 0 {
		var aerr *apiError
		clients, aerr = newReconcileClients(s.App.Config.Get(), req.Targets)
		if aerr != nil {
			writeError(w, aerr.Status, aerr.Message)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	client := s.arrClientFor(inst)
	// With the unknown rows, so a download stuck on its name (listed by
	// Stuck downloads) can be blocklisted too.
	queue, err := client.ListQueueWithUnknown(ctx)
	if err != nil {
		writeError(w, 502, "arr list queue: "+err.Error())
		return
	}
	type stuckRow struct{ title, downloadID, client string }
	stuck := map[int]stuckRow{}
	// Releases that wait because qBittorrent already has them. They have no
	// download of their own, so there is nothing to move.
	waiting := map[int]string{}
	waitingIDs := map[string][]int{}
	for _, q := range queue {
		if strings.EqualFold(q.Status, "downloadClientUnavailable") {
			key := waitingKey(q.Title, q.Added, q.Indexer)
			waiting[q.ID] = key
			waitingIDs[key] = append(waitingIDs[key], q.ID)
			continue
		}
		if reconcileIsStuckRow(q) {
			stuck[q.ID] = stuckRow{title: q.Title, downloadID: strings.TrimSpace(q.DownloadID), client: q.DownloadClient}
		}
	}

	guard := newBlocklistGuard(client, inst, newQbitFinder(s))
	var totals scanTotals
	seen := map[int]bool{}
	doneDownload := map[string]bool{}
	waitingDone := map[string]error{}
	results := make([]blocklistStuckResult, 0, len(req.QueueIDs))
	for _, id := range req.QueueIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if key, ok := waiting[id]; ok {
			res := blocklistStuckResult{QueueID: id}
			res.Title, _, _ = strings.Cut(key, "|")
			werr, done := waitingDone[key]
			if !done {
				werr = blocklistWaiting(ctx, client, waitingIDs[key], true)
				waitingDone[key] = werr
			}
			if werr != nil {
				res.Error = werr.Error()
			} else {
				res.Blocklisted, res.SameDownload = true, done
			}
			results = append(results, res)
			continue
		}
		row, ok := stuck[id]
		if !ok {
			results = append(results, blocklistStuckResult{QueueID: id, Error: "no longer stuck in the queue"})
			continue
		}
		res := blocklistStuckResult{QueueID: id, Title: row.title}
		key := strings.ToLower(row.downloadID)
		if key != "" && doneDownload[key] {
			res.Blocklisted, res.SameDownload = true, true
			results = append(results, res)
			continue
		}
		if gerr := guard.check(ctx, row.client, row.downloadID); gerr != nil {
			res.Error = gerr.Error()
			results = append(results, res)
			continue
		}
		if clients != nil {
			if row.downloadID == "" {
				res.Error = "no download id, so the torrent can't be found to move"
				results = append(results, res)
				continue
			}
			out := applyStuckCategory(ctx, clients, row.downloadID, &totals)
			if out.status != "recategorised" {
				res.Error = "not blocklisted, the move failed: " + out.err
				results = append(results, res)
				continue
			}
			res.Moved, res.MovedTo, res.MovedWith = true, out.category, out.name
		}
		if berr := client.BlocklistQueueItem(ctx, id, true); berr != nil {
			res.Error = berr.Error()
			results = append(results, res)
			continue
		}
		res.Blocklisted = true
		if key != "" {
			doneDownload[key] = true
		}
		results = append(results, res)
	}
	writeJSON(w, map[string]any{"results": results})
}
