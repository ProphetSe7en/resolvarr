package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// scan_reconcile.go — reconcile-stuck-downloads action.
//
// "Fix stuck qBit category after import" (webhook) only ever fires on an
// import event, so it can't help a download that NEVER imported (e.g. a
// lower-tier release that lost the race to a better one grabbed seconds
// later — Your Friends & Neighbors S02E08: BLOOM 1675 stuck behind the
// imported Kitsune 1775). Those sit in the download client forever with
// the pre-import category.
//
// This sweep reads the Arr queue (the authoritative list of grabbed-but-
// not-imported downloads, with the stuck release's CF score + the target
// id + the download hash in one call), decides per item whether it's
// redundant (the target already has a file scoring >= the stuck release)
// or needs attention, and — on apply, for the rows the user selected —
// changes the qBit category of the redundant ones so the user's cleanup
// on that category can remove them. Never deletes the torrent.
//
// Engine decision: engine.ClassifyStuckDownload. Identification + qBit
// action live here.

func (s *Server) handleScanReconcile(w http.ResponseWriter, r *http.Request, cfg core.Config, inst *core.Instance, appType string, req scanRunRequest) {
	ctx, cancel := context.WithTimeout(r.Context(), scanTimeout)
	defer cancel()
	resp, apiErr := s.runReconcile(ctx, cfg, inst, appType, req)
	if apiErr != nil {
		s.auditScan(req.auditSource(), "reconcile", inst, req, nil, apiErr.Message)
		writeAPIError(w, apiErr)
		return
	}
	s.auditScan(req.auditSource(), "reconcile", inst, req, resp, "")
	s.dumpScanJSON("reconcile", resp)
	writeJSON(w, resp)
}

// handleReconcileQbitCategories returns the Arr's qBittorrent download-
// client pre/post-import categories so the reconcile config modal can
// pre-fill the target (post-import) category before a scan runs.
func (s *Server) handleReconcileQbitCategories(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	pre, post, err := s.arrClientFor(inst).QbitImportCategories(ctx)
	if err != nil {
		writeError(w, 502, err.Error())
		return
	}
	writeJSON(w, map[string]string{"preImport": pre, "postImport": post})
}

func (s *Server) runReconcile(ctx context.Context, cfg core.Config, inst *core.Instance, appType string, req scanRunRequest) (*scanResponse, *apiError) {
	client := s.arrClientFor(inst)

	// With the unknown rows: a download whose name uses a title the Arr
	// does not know is one of them in Sonarr. They are tied back to their
	// item from the grab history, or dropped.
	queue, err := client.ListQueueWithUnknown(ctx)
	if err != nil {
		return nil, newAPIError(502, "arr list queue: "+err.Error())
	}
	qbits := newQbitFinder(s)
	loops := newWaitingLoops(client, appType, qbits, queue) // before rows are dropped
	queueMayBeTruncated := len(queue) >= arr.QueuePageSize
	queue = reconcileExpandUnknown(ctx, client, appType, queue)
	nameFix := map[string]titleFixResult{} // downloadId -> name check

	resp := &scanResponse{
		Mode:   req.Mode,
		Action: "reconcile",
		Instance: scanInstanceInfo{
			ID:   inst.ID,
			Name: inst.Name,
			Type: inst.Type,
		},
	}

	// Category hints from the Arr's qBittorrent download client, so the UI
	// pre-fills the target (post-import) category. Best-effort — failure
	// just leaves the field for the user to type.
	if pre, post, cerr := client.QbitImportCategories(ctx); cerr == nil {
		resp.ReconcilePreCategory = pre
		resp.ReconcilePostCategory = post
	}

	isApply := req.Mode == "apply"
	applySel := make(map[string]bool, len(req.ReconcileApplyItems))
	for _, id := range req.ReconcileApplyItems {
		if t := strings.TrimSpace(id); t != "" {
			applySel[t] = true
		}
	}

	// The download clients to act on, with a target category each.
	var qclients *reconcileClients
	if isApply {
		targets := reconcileTargetsFromRequest(req)
		if len(targets) == 0 {
			return nil, newAPIError(400, "reconcileTargets (or reconcileQbitInstanceId + reconcilePostCategory) is required to apply")
		}
		rcs, rerr := newReconcileClients(cfg, targets)
		if rerr != nil {
			return nil, rerr
		}
		qclients = rcs
	}

	// Per-target caches (a queue can hold many items for the same
	// series/movie — fetch each target's data + history once).
	var radarrItems map[int]arr.Item           // bulk library map — un-narrowed runs only
	radarrOne := map[int]arr.Item{}            // per-id cache — narrowed runs
	seriesEpFileID := map[int]map[int]int{}    // seriesId -> episodeId -> episodeFileId
	seriesEpFileScore := map[int]map[int]int{} // seriesId -> episodeFileId -> cfScore
	seriesHistory := map[int][]arr.HistoryRecord{}
	movieHistory := map[int][]arr.HistoryRecord{}
	manualImport := map[string][]arr.ManualImportItem{} // downloadId -> per-file import evaluation
	// Pass 1 classifies every row, pass 2 applies: verdicts are per
	// episode but a move is per torrent, so all rows of a pack must be
	// known before moving it.
	var rows []scanReconcileItem
	var verdicts []engine.StuckVerdict
	// existingScoreUnknown[i]: the on-disk file's score couldn't be read
	// and counted as 0.
	var existingScoreUnknown []bool

	guard := newBlocklistGuard(client, inst, qbits)

	queueClient := map[string]string{} // downloadId -> the app's name for the client
	for _, q := range queue {
		queueClient[strings.TrimSpace(q.DownloadID)] = q.DownloadClient
	}

	narrowed := req.ReconcileOnlyMovieID > 0 || req.ReconcileOnlySeriesID > 0
	for _, q := range queue {
		// Releases the Arr parked instead of downloading are listed
		// separately (full runs only) so they can be removed by hand.
		if q.IsWaitingInQueue() {
			if !narrowed {
				row := scanReconcileWaiting{
					QueueID:  q.ID,
					Title:    q.Title,
					Status:   q.Status,
					Indexer:  q.Indexer,
					Protocol: q.Protocol,
					Added:    q.Added,
				}
				// When it cannot be checked, it is listed as before.
				if !req.reconcileSkipLoopCheck {
					if held, _ := loops.check(ctx, q); held != nil {
						row.Loop, row.LoopClient, row.LoopCategory, row.LoopByName = true, held.client, held.category, held.byName
					}
					row.AlsoFinished = loops.alsoFinished(q)
				}
				resp.ReconcileWaiting = append(resp.ReconcileWaiting, row)
			}
			continue
		}
		if !reconcileIsStuckRow(q) {
			continue
		}
		// The webhook narrows the sweep to the imported movie/series.
		if req.ReconcileOnlyMovieID > 0 && q.MovieID != req.ReconcileOnlyMovieID {
			continue
		}
		if req.ReconcileOnlySeriesID > 0 && q.SeriesID != req.ReconcileOnlySeriesID {
			continue
		}
		resp.Totals.ReconcileStuck++

		row := scanReconcileItem{
			QueueID:      q.ID,
			DownloadID:   strings.TrimSpace(q.DownloadID),
			Title:        q.Title,
			AppType:      appType,
			TrackedState: q.TrackedDownloadState,
			StuckScore:   q.CustomFormatScore,
		}
		if len(q.StatusMessages) > 0 {
			row.StatusMessage = q.StatusMessages[0].Title
		}
		// Refused because the name's title is not one the Arr knows:
		// look for a name it confirms (one check per download).
		if q.MatchedByID() {
			row.NameMismatch = true
			fix, done := nameFix[row.DownloadID]
			if !done {
				fix = suggestMatchingName(ctx, client, appType, reconcileItemID(q, appType), q.Title)
				nameFix[row.DownloadID] = fix
			}
			row.NameCheck, row.NameReadAs = fix.Outcome, fix.ParsedTitle
			if fix.Outcome == titleFixFound {
				row.SuggestedName = fix.Suggested
			}
			resp.Totals.ReconcileNameMismatch++
		}

		var targets []engine.StuckTarget

		scoreUnknown := false
		switch appType {
		case "radarr":
			row.MovieID = q.MovieID
			// Narrowed runs fetch only that movie (adapter rule 2); full
			// runs read the library once.
			var (
				it    arr.Item
				found bool
			)
			if req.ReconcileOnlyMovieID > 0 {
				if cached, hit := radarrOne[q.MovieID]; hit {
					it, found = cached, true
				} else if fetched, ferr := client.GetItem(ctx, "radarr", q.MovieID); ferr == nil {
					radarrOne[q.MovieID] = fetched
					it, found = fetched, true
				} else if !errors.Is(ferr, arr.ErrItemNotFound) {
					return nil, newAPIError(502, "arr get movie: "+ferr.Error())
				}
				// A movie deleted meanwhile has no file to compare
				// against, so its row needs attention.
			} else {
				if radarrItems == nil {
					items, lerr := client.ListItems(ctx, "radarr")
					if lerr != nil {
						return nil, newAPIError(502, "arr list movies: "+lerr.Error())
					}
					radarrItems = make(map[int]arr.Item, len(items))
					for _, x := range items {
						radarrItems[x.ID] = x
					}
				}
				it, found = radarrItems[q.MovieID]
			}
			if found {
				row.TargetLabel = it.Title
				if it.MovieFile != nil {
					row.HasFile = true
					// Radarr's /movie list embeds movieFile but omits its
					// customFormatScore — fetch the moviefile record for the
					// real score (Sonarr's /episodefile list carries it, so
					// the Sonarr path reads it inline).
					if mfs, mferr := client.MovieFilesForMovie(ctx, q.MovieID); mferr == nil && len(mfs) > 0 {
						row.ImportedScore = mfs[0].CustomFormatScore
					} else {
						scoreUnknown = true
					}
				}
				targets = append(targets, engine.StuckTarget{HasFile: row.HasFile, ImportedScore: row.ImportedScore})
			}
			if q.MovieID > 0 {
				if _, done := movieHistory[q.MovieID]; !done {
					h, _ := client.ListHistoryForMovie(ctx, q.MovieID)
					movieHistory[q.MovieID] = h
				}
			}
			row.StuckGrabDate, row.ImportedGrabDate = reconcileGrabDates(movieHistory[q.MovieID], row.DownloadID, 0)
			reconcileMarkLoop(&row, movieHistory[q.MovieID], 0)

		case "sonarr":
			row.SeriesID = q.SeriesID
			row.EpisodeID = q.EpisodeID
			if _, done := seriesEpFileID[q.SeriesID]; !done {
				epm := map[int]int{}
				if eps, eerr := client.ListEpisodes(ctx, q.SeriesID); eerr == nil {
					for _, e := range eps {
						epm[e.ID] = e.EpisodeFileID
					}
				}
				seriesEpFileID[q.SeriesID] = epm
				scm := map[int]int{}
				if efs, ferr := client.ListEpisodefiles(ctx, q.SeriesID); ferr == nil {
					for _, ef := range efs {
						scm[ef.ID] = ef.CustomFormatScore
					}
				}
				seriesEpFileScore[q.SeriesID] = scm
			}
			if fileID := seriesEpFileID[q.SeriesID][q.EpisodeID]; fileID > 0 {
				row.HasFile = true
				score, known := seriesEpFileScore[q.SeriesID][fileID]
				row.ImportedScore = score
				scoreUnknown = !known
			}
			targets = append(targets, engine.StuckTarget{HasFile: row.HasFile, ImportedScore: row.ImportedScore})
			if _, done := seriesHistory[q.SeriesID]; !done {
				h, _ := client.ListHistoryForSeries(ctx, q.SeriesID)
				seriesHistory[q.SeriesID] = h
			}
			row.StuckGrabDate, row.ImportedGrabDate = reconcileGrabDates(seriesHistory[q.SeriesID], row.DownloadID, q.EpisodeID)
			reconcileMarkLoop(&row, seriesHistory[q.SeriesID], q.EpisodeID)
		}

		// Import evaluation (best-effort): the per-file CF score the queued
		// release gets at import + the rejection reason. One manualimport
		// call per downloadId (a pack shares one). For Sonarr, match the
		// item to this row's episode; for Radarr there's a single item.
		if row.DownloadID != "" {
			if _, done := manualImport[row.DownloadID]; !done {
				items, _ := client.ManualImportForDownload(ctx, row.DownloadID)
				manualImport[row.DownloadID] = items
			}
			var chosen *arr.ManualImportItem
			items := manualImport[row.DownloadID]
			if appType == "sonarr" {
				for i := range items {
					for _, e := range items[i].Episodes {
						if e.ID == row.EpisodeID {
							chosen = &items[i]
							break
						}
					}
					if chosen != nil {
						break
					}
				}
			} else if len(items) > 0 {
				chosen = &items[0]
			}
			if chosen != nil {
				row.ImportScore = chosen.CustomFormatScore
				row.ImportScoreKnown = true
				if len(chosen.Rejections) > 0 {
					row.Rejection = chosen.Rejections[0].Reason
				}
			}
		}

		// Classify on the IMPORT score when we have it — that's the score
		// the Arr actually compares against the existing file (the grab/
		// release-title score is often inflated vs what the file scores on
		// disk: The Menu grabbed at 4601 but imports at 2231 < existing
		// 3850, so it's redundant even though its grab score looks higher).
		// Fall back to the grab score when the import evaluation wasn't
		// available.
		effectiveScore := row.StuckScore
		if row.ImportScoreKnown {
			effectiveScore = row.ImportScore
		}
		if row.LoopGrabs >= engine.GrabLoopMinGrabs {
			resp.Totals.ReconcileLoops++
		}
		verdict := engine.ClassifyStuckDownload(effectiveScore, targets)
		row.Status = string(verdict)
		row.RegrabLikely = verdict == engine.StuckRedundant && !row.NameMismatch && !scoreUnknown &&
			row.StuckScore > row.ImportedScore
		if verdict == engine.StuckRedundant {
			resp.Totals.ReconcileRedundant++
		} else {
			resp.Totals.ReconcileNeedsAttention++
		}

		rows = append(rows, row)
		verdicts = append(verdicts, verdict)
		existingScoreUnknown = append(existingScoreUnknown, scoreUnknown)
	}

	waiting := map[string]bool{}
	for _, w := range resp.ReconcileWaiting {
		if key := waitingKey(w.Title, w.Added, w.Indexer); w.Loop && !waiting[key] {
			waiting[key] = true
			resp.Totals.ReconcileWaitingLoops++
		}
	}

	// Downloads the automatic paths (no selection: "Run + move
	// redundant", webhook, schedules) must not move. A torrent is moved
	// as a whole, so one row is enough to block it:
	//   - a row that isn't redundant: a pack can still be the only copy
	//     of an episode;
	//   - a row judged on an unknown score (no import evaluation, or the
	//     on-disk file's score unread), which can make a better release
	//     look redundant.
	// A full queue page may be cut off mid-pack, so it blocks everything.
	// An explicit selection is the user's call and always applies.
	// The reason is sent on every row (AutoMoveHold) so the page pre-ticks
	// exactly what the automatic paths would move, from this one rule.
	noAutoMove := map[string]string{} // downloadId -> first reason found
	// Downloads the Arr would grab again, or already does.
	comesBack := map[string]bool{}
	for i := range rows {
		reason := ""
		switch {
		// Stuck on its name: fixing the name is the way out, and a pack
		// tied back from history may not list every episode.
		case rows[i].NameMismatch:
			reason = "its name does not match; fix the name instead"
		case verdicts[i] != engine.StuckRedundant:
			reason = "another episode in this download is still needed"
		case !rows[i].ImportScoreKnown:
			reason = "no import score from Sonarr/Radarr"
		case existingScoreUnknown[i]:
			reason = "the score of the file on disk couldn't be read"
		}
		if !rows[i].NameMismatch && (rows[i].RegrabLikely || rows[i].LoopGrabs >= engine.GrabLoopMinGrabs) {
			comesBack[rows[i].DownloadID] = true
		}
		if reason != "" && noAutoMove[rows[i].DownloadID] == "" {
			noAutoMove[rows[i].DownloadID] = reason
		}
	}
	for i := range rows {
		switch {
		case queueMayBeTruncated:
			rows[i].AutoMoveHold = "the queue is too long to read in full"
		default:
			rows[i].AutoMoveHold = noAutoMove[rows[i].DownloadID]
		}
	}

	// One category change per download; later rows of the same pack copy
	// its outcome.
	categoryDone := map[string]categoryOutcome{}

	for i := range rows {
		row := &rows[i]
		shouldAct := row.AutoMoveHold == ""
		if len(applySel) > 0 {
			shouldAct = applySel[row.DownloadID]
		}
		if !isApply || !shouldAct {
			continue
		}
		out, done := categoryDone[row.DownloadID]
		if !done {
			wantBlock := req.ReconcileBlocklistRegrabs && comesBack[row.DownloadID]
			// Looked up before the move: while qBittorrent moves the files, it
			// does not say whether the torrent was stopped.
			var berr error
			if wantBlock {
				berr = guard.check(ctx, queueClient[row.DownloadID], row.DownloadID)
			}
			out = applyStuckCategory(ctx, qclients, row.DownloadID, &resp.Totals)
			// Moved first, like Blocklist on the page: a torrent must not be
			// left in its old category without the Arr following it.
			if wantBlock && out.status == "recategorised" {
				if berr == nil {
					berr = client.BlocklistQueueItem(ctx, row.QueueID, false)
				}
				if berr != nil {
					out.blocklistErr = berr.Error()
					resp.Totals.ReconcileBlocklistFailed++
				} else {
					out.blocklisted = true
					resp.Totals.ReconcileBlocklisted++
				}
			}
			categoryDone[row.DownloadID] = out
		}
		row.Status = out.status
		row.QbitInstanceName = out.name
		row.QbitCategory = out.category
		row.Error = out.err
		row.AlreadyInCategory = out.already
		row.Blocklisted, row.BlocklistError = out.blocklisted, out.blocklistErr
	}

	resp.Reconcile = rows
	return resp, nil
}

// categoryOutcome is the result of one download's category change.
type categoryOutcome struct {
	status   string // "recategorised" or "failed"
	name     string // download client
	category string
	err      string
	already  bool // was already in the target category; nothing changed

	blocklisted  bool // a rule also blocklisted the release
	blocklistErr string
}

// applyStuckCategory moves one download to its client's target category
// and counts the result in totals.
func applyStuckCategory(ctx context.Context, clients *reconcileClients, hash string, totals *scanTotals) categoryOutcome {
	target, currentCat, found, err := clients.clientFor(ctx, hash)
	switch {
	case err != nil:
		totals.ReconcileFailed++
		return categoryOutcome{status: "failed", err: err.Error()}
	case !found:
		// Usually removed by hand, or in a client this run doesn't list.
		totals.ReconcileFailed++
		return categoryOutcome{status: "failed", err: "not found in any selected download client (" + strings.Join(clients.names(), ", ") + ")"}
	case currentCat == target.category:
		// Moved by an earlier run, not cleaned up yet: not a new move.
		return categoryOutcome{status: "recategorised", name: target.name, category: target.category, already: true}
	}
	if err := target.client.SetTorrentCategory(ctx, hash, target.category); err != nil {
		totals.ReconcileFailed++
		return categoryOutcome{status: "failed", name: target.name, err: err.Error()}
	}
	totals.ReconcileRecategorised++
	return categoryOutcome{status: "recategorised", name: target.name, category: target.category}
}

// reconcileGrabDates returns (stuckGrabDate, importedGrabDate) as RFC3339
// strings from a target's history. stuck = the newest grab carrying the
// stuck download's hash. imported = the grab behind the file on disk:
// the newest import event (filtered to episodeID when > 0) gives the
// download that produced the current file, then the newest grab with
// that download's hash. Either may be empty when history doesn't carry
// the event (pruned / migrated).
func reconcileGrabDates(history []arr.HistoryRecord, stuckDownloadID string, episodeID int) (stuck string, imported string) {
	if len(history) == 0 || stuckDownloadID == "" {
		return "", ""
	}
	var newestImport *arr.HistoryRecord
	for i := range history {
		h := &history[i]
		if !reconcileIsImport(h.EventType) {
			continue
		}
		if episodeID > 0 && h.EpisodeID != episodeID {
			continue
		}
		if newestImport == nil || h.Date.After(newestImport.Date) {
			newestImport = h
		}
	}
	importDL := ""
	if newestImport != nil {
		importDL = strings.TrimSpace(newestImport.DownloadID)
	}

	var stuckGrab, impGrab *arr.HistoryRecord
	for i := range history {
		h := &history[i]
		if h.EventType != "grabbed" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(h.DownloadID), stuckDownloadID) {
			if stuckGrab == nil || h.Date.After(stuckGrab.Date) {
				stuckGrab = h
			}
		}
		if importDL != "" && strings.EqualFold(strings.TrimSpace(h.DownloadID), importDL) {
			if impGrab == nil || h.Date.After(impGrab.Date) {
				impGrab = h
			}
		}
	}
	if stuckGrab != nil && !stuckGrab.Date.IsZero() {
		stuck = stuckGrab.Date.UTC().Format(time.RFC3339)
	}
	if impGrab != nil && !impGrab.Date.IsZero() {
		imported = impGrab.Date.UTC().Format(time.RFC3339)
	}
	return stuck, imported
}

// reconcileIsStuckRow reports whether a queue row is a stuck download:
// finished, not imported, and a torrent (only torrents can be moved; a
// Usenet download in the same queue would fail as "not found").
func reconcileIsStuckRow(q arr.QueueItem) bool {
	if !strings.EqualFold(q.Status, "completed") {
		return false
	}
	if q.TrackedDownloadState != "importPending" && q.TrackedDownloadState != "importBlocked" {
		return false
	}
	return q.Protocol == "" || q.Protocol == "torrent"
}

// reconcileMarkLoop fills the row's Loop Guard fields from the item's
// history (episodeID > 0 keeps only that episode's events).
func reconcileMarkLoop(row *scanReconcileItem, history []arr.HistoryRecord, episodeID int) {
	loop := engine.DetectGrabLoop(loopEvents(history, episodeID), row.DownloadID)
	row.LoopGrabs = loop.Grabs
	if !loop.FirstGrab.IsZero() {
		row.LoopSince = loop.FirstGrab.UTC().Format(time.RFC3339)
	}
}

// loopEvents is the history as the engine reads it, of one episode when
// episodeID > 0.
func loopEvents(history []arr.HistoryRecord, episodeID int) []engine.LoopEvent {
	events := make([]engine.LoopEvent, 0, len(history))
	for _, h := range history {
		if episodeID > 0 && h.EpisodeID != episodeID {
			continue
		}
		events = append(events, engine.LoopEvent{
			Type: h.EventType, Date: h.Date, SourceTitle: h.SourceTitle, DownloadID: h.DownloadID, Indexer: h.Data.Indexer,
		})
	}
	return events
}

// reconcileIsImport reports whether an event type is an import event.
func reconcileIsImport(t string) bool { return engine.IsImportEvent(t) }
