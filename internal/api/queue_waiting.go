package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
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
	writeJSON(w, map[string]any{"results": results})
}
