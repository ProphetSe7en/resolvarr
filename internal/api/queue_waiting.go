package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"resolvarr/internal/arr"
)

// maxWaitingRemove caps one remove request.
const maxWaitingRemove = 200

type removeWaitingRequest struct {
	QueueIDs []int `json:"queueIds"`
}

type removeWaitingResult struct {
	QueueID int    `json:"queueId"`
	Title   string `json:"title,omitempty"`
	Removed bool   `json:"removed"`
	Error   string `json:"error,omitempty"`
}

// handleRemoveWaitingQueueItems removes releases the Arr is holding back
// in its queue (POST /api/instances/{id}/queue/remove-waiting). It
// re-reads the queue and only removes rows that are still waiting, so a
// stale id can never remove a real download. Nothing reaches a download
// client and nothing is blocklisted.
func (s *Server) handleRemoveWaitingQueueItems(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var req removeWaitingRequest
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

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	client := s.arrClientFor(inst)
	// With the unknown rows, as the Stuck downloads scan lists them.
	queue, err := client.ListQueueWithUnknown(ctx)
	if err != nil {
		writeError(w, 502, "arr list queue: "+err.Error())
		return
	}
	waiting := map[int]string{}
	for _, q := range queue {
		if q.IsWaitingInQueue() {
			waiting[q.ID] = q.Title
		}
	}

	seen := map[int]bool{}
	results := make([]removeWaitingResult, 0, len(req.QueueIDs))
	for _, id := range req.QueueIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		title, ok := waiting[id]
		if !ok {
			results = append(results, removeWaitingResult{QueueID: id, Error: "no longer waiting in the queue"})
			continue
		}
		if rerr := client.RemoveQueueItem(ctx, id); rerr != nil {
			results = append(results, removeWaitingResult{QueueID: id, Title: title, Error: rerr.Error()})
			continue
		}
		results = append(results, removeWaitingResult{QueueID: id, Title: title, Removed: true})
	}
	// A season pack waits as one row per episode, and removing one row
	// can take the whole pack out, so the next ids fail. A row that is
	// gone from the queue after the run counts as removed.
	failed := map[int]bool{}
	for _, r := range results {
		if !r.Removed && r.Title != "" {
			failed[r.QueueID] = true
		}
	}
	if gone := queueRowsGone(ctx, client, failed); len(gone) > 0 {
		for i := range results {
			if gone[results[i].QueueID] {
				results[i].Removed, results[i].Error = true, ""
			}
		}
	}
	writeJSON(w, map[string]any{"results": results})
}

// queueLister is the part of the Arr client queueRowsGone needs.
type queueLister interface {
	ListQueueWithUnknown(ctx context.Context) ([]arr.QueueItem, error)
}

// queueRowsGone re-reads the queue and returns which of ids are no longer
// waiting in it. Empty when ids is empty or the queue cannot be read.
func queueRowsGone(ctx context.Context, client queueLister, ids map[int]bool) map[int]bool {
	if len(ids) == 0 {
		return nil
	}
	queue, err := client.ListQueueWithUnknown(ctx)
	if err != nil {
		return nil
	}
	still := map[int]bool{}
	for _, q := range queue {
		if q.IsWaitingInQueue() {
			still[q.ID] = true
		}
	}
	gone := map[int]bool{}
	for id := range ids {
		if !still[id] {
			gone[id] = true
		}
	}
	return gone
}
