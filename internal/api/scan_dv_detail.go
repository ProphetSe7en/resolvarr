package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/dvdetect"
	"resolvarr/internal/core/engine"
)

// scan_dv_detail.go — dvdetail-mode handler (M4b). Walks the library,
// for every Radarr-says-DV file checks the dv-cache.json, runs ffmpeg
// + dovi_tool on cache miss, parses the RPU summary into engine.DvDetail,
// and emits the configured DV-detail tag set (mel/fel/dvprofile8/cm2/cm4)
// via engine.EmitDvDetailTags.
//
// Distinct from scan_extra_tags.go because:
//
//   - extra-tags reads pre-computed mediaInfo (microseconds per movie).
//     dv-detail shells out to ffmpeg + dovi_tool. Per-file cost is
//     fast on remux sources (tens of ms once the RPU SEI is found in
//     the first GOP), but the fork+exec + I/O overhead adds up across
//     hundreds of files. The cache + opt-in tools-install pattern
//     only matters here.
//   - The base "dv" / "no-dv" / "hdr10" / etc. labels belong to the
//     HDR bucket of extra-tags. dv-detail layers ONLY the additional
//     profile/layer/cm tags on top — never re-emits the base.
//   - DV detail can fail in ways extra-tags can't (ffmpeg error, RPU-
//     less file, missing tools). Per-row Status surfaces each outcome
//     so the UI badge can render "cached" / "extracted" / "no-rpu" /
//     "failed" / "skipped" / "tools-missing" without re-deriving from
//     counters.
//
// Strict contract: the engine owns every emit decision. The handler
// builds inputs (file path → RPU summary → engine.DvDetail) and routes
// outputs (desired vs current → add/remove/keep). No regex, no
// mediaInfo parsing live in this file.
//
// SAFETY invariant (mirrors scan_extra_tags.go): cleanup is bounded by
// engine.AllPossibleDvDetailTags(cfg) — labels outside that set are by
// definition not ours and stay untouched. Manual user tags, release-
// group tags, quality-profile tags are all invisible to this handler.

// runDvDetail is the headless dvdetail pipeline. Called by the HTTP
// wrapper (handleScanDvDetail), the M3d scheduler runner (single
// dvdetail and combined chains), and any future caller.
//
// Owns the global single-in-flight gate (dvScanMu + DvScanState) so
// every caller serializes the same way: cron-fired and adhoc-fired
// scans can never run concurrently against the same Radarr (would
// duplicate dovi_tool subprocess load + race tag writes). Returns
// 429 apiError when the slot is held; HTTP wrapper translates to a
// real 429, scheduler treats it as a phaseErr.
//
// Owns the per-scan context too — DvDetailScanTimeout wraps parentCtx
// so a stuck scan can't outlive its budget, and cancel() is registered
// on the slot so POST /api/scan/dvdetail/cancel propagates through to
// the runner's exec.CommandContext (kills ffmpeg/dovi_tool inside a
// second). All counter writes use the captured `st` local + dvScanMu
// — the bare s.DvScanState pointer is no longer read after the slot
// is acquired (avoids race-detector violations on the wrapper's clear).
func (s *Server) runDvDetail(parentCtx context.Context, cfg core.Config, inst *core.Instance, appType string, req scanRunRequest) (*scanResponse, *apiError) {
	engineCfg := core.DvDetailToEngine(cfg.DvDetail)
	if !engineCfg.Enabled {
		return nil, newAPIError(400, "Dolby Vision tagging is not enabled; turn it on on the Dolby Vision page")
	}

	// Tools-availability gate. Surface the install banner's actionable
	// guidance directly in the error so the UI can route the user to
	// the right place. dvToolsMu deliberately NOT taken — a Status
	// read is just a Stat + version invocation; we don't need to block
	// concurrent install/uninstall here. If tools disappear during the
	// scan, individual files surface as "tools-missing" rows.
	if s.DvTools.Dir == "" {
		return nil, newAPIError(400, "DV detail tools not configured; re-deploy with /config writeable")
	}
	toolsCtx, toolsCancel := context.WithTimeout(parentCtx, 5*time.Second)
	state := s.DvTools.Status(toolsCtx)
	toolsCancel()
	if !state.Installed {
		return nil, newAPIError(400, "DV detail tools not reachable on PATH. ffmpeg + dovi_tool ship baked into the image, so this means the image build is broken. Check docker logs and report the issue with the image SHA.")
	}

	// Reserve the global single-in-flight slot. Wrap parentCtx with the
	// scan-wide timeout so cancel() propagates everywhere (Detect,
	// arr API calls, batch apply). cancel is registered on the slot
	// so handleDvScanCancel can flip the context from any goroutine.
	ctx, cancel := context.WithTimeout(parentCtx, DvDetailScanTimeout)
	st := &DvScanState{StartedAt: time.Now(), cancel: cancel}
	s.dvScanMu.Lock()
	if s.DvScanState != nil {
		s.dvScanMu.Unlock()
		cancel()
		return nil, newAPIError(429, "another DV detail scan is already running; cancel it first or wait for it to finish")
	}
	s.DvScanState = st
	s.dvScanMu.Unlock()
	defer func() {
		// Clear slot first, then cancel — order matters so a poll
		// landing right after clear sees no scan instead of a
		// zombie cancel.
		s.dvScanMu.Lock()
		s.DvScanState = nil
		s.dvScanMu.Unlock()
		cancel()
	}()

	// Safety bound: AllPossible (broad) when the user has opted into
	// orphan removal; Emittable (narrow) by default. Same pattern as
	// scan_extra_tags.go. Disabling the feature shouldn't strip tags
	// users already have unless they explicitly opt in.
	var managedTags map[string]string
	if cfg.DvDetail.RemoveOrphanedTags {
		managedTags = engine.AllPossibleDvDetailTags(engineCfg)
	} else {
		managedTags = engine.EmittableDvDetailTags(engineCfg)
	}

	client := s.arrClientFor(inst)
	items, err := client.ListItems(ctx, appType)
	if err != nil {
		return nil, newAPIError(502, "arr list items: "+err.Error())
	}
	tagDetails, err := client.ListTagDetails(ctx)
	if err != nil {
		return nil, newAPIError(502, "arr list tags: "+err.Error())
	}
	labelToID := make(map[string]int, len(tagDetails))
	idToLabel := make(map[int]string, len(tagDetails))
	for _, t := range tagDetails {
		labelToID[t.Label] = t.ID
		idToLabel[t.ID] = t.Label
	}

	resp := scanResponse{
		Mode:   req.Mode,
		Action: "dvdetail",
		Instance: scanInstanceInfo{
			ID:   inst.ID,
			Name: inst.Name,
			Type: inst.Type,
		},
		Totals: scanTotals{Items: len(items)},
	}

	// Diff accumulators per label. Same pattern as scan_extra_tags.go —
	// dedupe by item ID, batch-apply at end.
	addByTag := make(map[string]map[int]struct{})
	removeByTag := make(map[string]map[int]struct{})
	ensureSet := func(m map[string]map[int]struct{}, k string) map[int]struct{} {
		if m[k] == nil {
			m[k] = make(map[int]struct{})
		}
		return m[k]
	}

	// Per-(action, tag) rollup count for the response summary.
	rollupCount := make(map[string]int)
	bumpRollup := func(action, tag string) { rollupCount[action+"|"+tag]++ }

	// diffDv turns one movie's desired DV labels into add / keep /
	// remove decisions against the labels it carries now, and queues
	// them for apply. Used for extracted files and for files Radarr
	// does not report as DV alike, so both follow the same rules.
	diffDv := func(itemID int, itemTags []int, desired []string, status string) []scanDvDetailDecision {
		desiredSet := make(map[string]struct{}, len(desired))
		for _, tag := range desired {
			desiredSet[tag] = struct{}{}
		}

		// Current managed-DV-detail labels currently on the movie:
		// labels in our managedTags map AND on itemTags.
		currentManaged := make(map[string]struct{})
		for _, tid := range itemTags {
			label, ok := idToLabel[tid]
			if !ok {
				continue
			}
			if _, isManaged := managedTags[label]; !isManaged {
				continue
			}
			currentManaged[label] = struct{}{}
		}

		var rowDecisions []scanDvDetailDecision
		// ADD / KEEP: walk desired in engine emit order for stable display.
		for _, tag := range desired {
			if _, alreadyOn := currentManaged[tag]; alreadyOn {
				rowDecisions = append(rowDecisions, scanDvDetailDecision{
					Tag: tag, Action: "keep", Status: status,
				})
				resp.Totals.ToKeep++
				bumpRollup("keep", tag)
				continue
			}
			ensureSet(addByTag, tag)[itemID] = struct{}{}
			rowDecisions = append(rowDecisions, scanDvDetailDecision{
				Tag: tag, Action: "add", Status: status,
			})
			resp.Totals.ToAdd++
			bumpRollup("add", tag)
		}
		// REMOVE: sort the leftover currentManaged so consecutive runs
		// produce identical orderings (helps schedule history diffs).
		removeList := make([]string, 0, len(currentManaged))
		for label := range currentManaged {
			if _, stillDesired := desiredSet[label]; stillDesired {
				continue
			}
			removeList = append(removeList, label)
		}
		sort.Strings(removeList)
		for _, label := range removeList {
			ensureSet(removeByTag, label)[itemID] = struct{}{}
			rowDecisions = append(rowDecisions, scanDvDetailDecision{
				Tag: label, Action: "remove", Status: status,
			})
			resp.Totals.ToRemove++
			bumpRollup("remove", label)
		}
		return rowDecisions
	}

	// Build the runner once — Resolve* picks the runtime location
	// (legacy /config/tools/ → $PATH). Empty string when neither
	// resolves; the runner itself surfaces "tools missing" per row
	// in that case.
	runner := dvdetect.Runner{
		DvBin: s.DvTools.ResolveDvBin(),
		FfBin: s.DvTools.ResolveFfBin(),
	}

	// Pre-pass: count DV candidates so the progress endpoint can report
	// a meaningful Total before any heavy work starts. The actual loop
	// re-walks; this is two passes over a 200-movie list, microseconds.
	readAll := cfg.DvDetail.ReadAllFiles
	total := 0
	for _, item := range items {
		if isDvCandidate(item, readAll) {
			total++
		}
	}
	s.dvScanMu.Lock()
	st.Total = total
	s.dvScanMu.Unlock()
	reportRunTotal(ctx, total)

	// resolve finds the DV detail of one candidate file: from the cache
	// when the file is unchanged, otherwise by reading it. Safe to call
	// from several goroutines (the cache and st are locked).
	resolve := func(item arr.Item) dvOutcome {
		s.dvScanMu.Lock()
		st.CurrentTitle = item.Title
		processed := st.Processed
		s.dvScanMu.Unlock()
		reportRunItem(ctx, processed, item.Title)

		var out dvOutcome
		movieFileID := item.MovieFile.ID
		size := item.MovieFile.Size
		// req.BypassDvCache skips the cache lookup, so every file is read
		// again; what it finds still refreshes the cache for later runs. The cache key (file id + size + mtime) already
		// catches a replaced file, and the stored tool version catches
		// a dovi_tool upgrade.
		containerPath := inst.TranslatePath(item.MovieFile.Path)
		if containerPath == "" {
			out = dvOutcome{status: "failed", reason: "Radarr returned no path for this movie file", pathIssue: true}
		} else if statInfo, statErr := os.Stat(containerPath); statErr != nil {
			out = dvOutcome{status: "failed", reason: "media file unreachable: " + containerPath + " (check path mappings)", pathIssue: true, unreachable: true}
		} else {
			mtime := statInfo.ModTime().Unix()
			var hit bool
			var entry dvdetect.Entry
			if !req.BypassDvCache {
				entry, hit = s.DvCache.Get(movieFileID, size, mtime, state.DvVersion)
			}
			if hit {
				out = dvOutcome{detail: entry.Detail, found: entry.Found, status: "cached"}
			} else {
				d, found, runErr := runner.Detect(ctx, containerPath)
				switch {
				case errors.Is(runErr, dvdetect.ErrToolsMissing):
					out = dvOutcome{status: "tools-missing", reason: runErr.Error()}
				case runErr != nil:
					// Real extraction errors are not cached, so a
					// passing problem heals on the next scan.
					out = dvOutcome{status: "failed", reason: runErr.Error()}
				case !found:
					// Read fine, no RPU: cache the negative result too.
					out = dvOutcome{detail: d, status: "no-rpu"}
					s.DvCache.Put(movieFileID, size, mtime, state.DvVersion, d, false)
				default:
					out = dvOutcome{detail: d, found: true, status: "extracted"}
					s.DvCache.Put(movieFileID, size, mtime, state.DvVersion, d, true)
				}
			}
		}

		s.dvScanMu.Lock()
		st.Processed++
		switch out.status {
		case "cached":
			st.CacheHits++
		case "extracted", "no-rpu":
			st.Extracted++
		case "failed", "tools-missing":
			st.Failed++
		}
		counts := []runCount{{"cached", st.CacheHits}, {"extracted", st.Extracted}, {"failed", st.Failed}}
		s.dvScanMu.Unlock()
		reportRunCounts(ctx, counts...)
		return out
	}

	// Read the candidate files dvScanWorkers at a time. Most of the time
	// goes to waiting on the disk, so a few files at once finish far
	// sooner than one after another. Results are kept per item and used
	// in library order below, so the result list and tags come out the
	// same as a one-at-a-time run.
	outcomes := make(map[int]dvOutcome, total)
	{
		var mu sync.Mutex
		jobs := make(chan int)
		var wg sync.WaitGroup
		for w := 0; w < dvScanWorkers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for idx := range jobs {
					out := resolve(items[idx])
					// A read cut short by a cancel says nothing about the
					// file; leave it out instead of tagging it no-dv.
					if out.status == "failed" && !out.pathIssue && ctx.Err() != nil {
						continue
					}
					mu.Lock()
					outcomes[idx] = out
					mu.Unlock()
				}
			}()
		}
	feed:
		for idx, item := range items {
			if !isDvCandidate(item, readAll) {
				continue
			}
			select {
			case <-ctx.Done():
				break feed
			case jobs <- idx:
			}
		}
		close(jobs)
		wg.Wait()
	}

	for idx, item := range items {
		// A cancel or the time limit ends the run at the first candidate
		// that was not read (see the outcomes check below), so the
		// response keeps the items before it, as a one-at-a-time run did.
		baseRow := scanItem{
			ID:          item.ID,
			TmdbID:      item.TmdbID,
			Title:       item.Title,
			Year:        item.Year,
			CurrentTags: item.Tags,
		}

		if item.MovieFile == nil {
			resp.Totals.NoFile++
			baseRow.DvStatus = "skipped"
			resp.Items = append(resp.Items, baseRow)
			continue
		}
		baseRow.ReleaseGroup = item.MovieFile.ReleaseGroup
		baseRow.SceneName = item.MovieFile.SceneName
		baseRow.RelativePath = item.MovieFile.RelativePath

		// No mediaInfo: Radarr has not analysed the file, so whether it
		// is DV is unknown. Leave its tags alone, as the webhook does.
		if item.MovieFile.MediaInfo == nil {
			resp.Totals.MissingMediaInfo++
			baseRow.DvStatus = "no-mediainfo"
			resp.Items = append(resp.Items, baseRow)
			continue
		}
		// Not a DV file per Radarr: no extraction. It gets the no-dv tag
		// (when that value is selected) and loses DV detail tags left
		// from an earlier file, the same as the webhook does on import.
		if !isDvCandidate(item, readAll) {
			resp.Totals.DvNonCandidates++
			baseRow.DvStatus = "skipped"
			baseRow.DvDecisions = diffDv(item.ID, item.Tags, engine.EmitNoDvTag(engineCfg), "skipped")
			resp.Items = append(resp.Items, baseRow)
			// Log only rows that change, so a library of non-DV films
			// does not add one runs.log line per film on every scan.
			adds := dvTagListByAction(baseRow.DvDecisions, "add")
			rems := dvTagListByAction(baseRow.DvDecisions, "remove")
			if (len(adds) > 0 || len(rems) > 0) && s.App != nil && s.App.RunLog != nil {
				s.App.RunLog.Audit("scan-dvdetail-row", "",
					"id="+itoa(item.ID),
					"title="+kvEscape(item.Title),
					"file="+kvEscape(baseRow.RelativePath),
					"status=skipped",
					"add="+kvEscape(strings.Join(adds, ",")),
					"remove="+kvEscape(strings.Join(rems, ",")),
				)
			}
			continue
		}
		resp.Totals.DvCandidates++

		out, ok := outcomes[idx]
		if !ok {
			// Not read because the run was cancelled.
			break
		}
		detail, foundRPU, status, reason, pathIssue := out.detail, out.found, out.status, out.reason, out.pathIssue
		switch status {
		case "cached":
			resp.Totals.DvCacheHits++
		case "tools-missing":
			resp.Totals.DvToolsMissing++
		case "no-rpu":
			resp.Totals.DvExtracted++
			resp.Totals.DvExtractedNoRpu++
		case "extracted":
			resp.Totals.DvExtracted++
		case "failed":
			if out.unreachable {
				resp.Totals.DvFileUnreachable++
			} else {
				resp.Totals.DvExtractFailed++
			}
		}

		s.dvScanMu.Lock()
		counts := []runCount{{"cached", st.CacheHits}, {"extracted", st.Extracted}, {"failed", st.Failed}}
		s.dvScanMu.Unlock()
		reportRunCounts(ctx, counts...)

		baseRow.DvStatus = status

		// Skip diff phase for non-emit statuses. The row still goes into
		// the response so the UI can render it; just no add/remove/keep.
		// One synthetic decision carries the failure reason for the
		// drill-down — empty Tag/Action signal "this is a status-only
		// row" to the renderer. DvDetail stays nil on failure paths so
		// the UI doesn't render an all-zero "facts" block; only set it
		// for cached / extracted / no-rpu where the parsed RPU result
		// (even zero-valued) is meaningful.
		//
		// "tools-missing" rows surface as status-only (we have no
		// opinion when tools aren't there). Path issues (no-path or
		// unreachable) also surface as status-only — they're
		// operational, not extraction outcomes. Both paths use the
		// shared early-continue below.
		//
		// Real extraction errors ("failed" with a runner error from
		// ffmpeg/dovi_tool on a reachable file) DO get the no-dv
		// tag — TRaSH parity. The cache doesn't store these, so a
		// transient error self-heals on the next scan.
		if status == "tools-missing" || pathIssue {
			baseRow.DvDecisions = []scanDvDetailDecision{{
				Status: status,
				Reason: reason,
			}}
			resp.Items = append(resp.Items, baseRow)
			continue
		}
		baseRow.DvDetail = &scanDvDetailFacts{
			Profile:    detail.Profile,
			Layer:      detail.Layer,
			CMVersion:  detail.CMVersion,
			SubProfile: detail.SubProfile(),
		}

		// Build the desired set based on extraction outcome:
		//   - foundRPU=true → profile/layer/cm tags (real DV detected)
		//   - foundRPU=false (status no-rpu, or cached negative) → no-dv
		//   - failed (real extraction error) → no-dv (TRaSH parity)
		// Each branch consults engine config; "no-dv" can be filtered
		// out via AllowedValues if the user wants only positive tags.
		var desired []string
		if foundRPU {
			desired = engine.EmitDvDetailTags(detail, engineCfg)
		} else {
			desired = engine.EmitNoDvTag(engineCfg)
		}
		baseRow.DvDecisions = diffDv(item.ID, item.Tags, desired, status)
		resp.Items = append(resp.Items, baseRow)

		// Per-row audit line so a tail of runs.log shows each candidate
		// the engine processed, with the same fields users grep for in
		// the bash dv_hdr_manual_tagging.sh log (status, profile, layer,
		// CM, tag decisions). Lets the cross-comparison test pin
		// individual differences without having to open the JSON dump.
		if s.App != nil && s.App.RunLog != nil {
			adds := dvTagListByAction(baseRow.DvDecisions, "add")
			rems := dvTagListByAction(baseRow.DvDecisions, "remove")
			keeps := dvTagListByAction(baseRow.DvDecisions, "keep")
			fields := []string{
				"id=" + itoa(item.ID),
				"title=" + kvEscape(item.Title),
				"file=" + kvEscape(baseRow.RelativePath),
				"status=" + status,
			}
			if baseRow.DvDetail != nil {
				if baseRow.DvDetail.Profile != 0 {
					fields = append(fields, "profile="+itoa(baseRow.DvDetail.Profile))
				}
				if baseRow.DvDetail.Layer != "" {
					fields = append(fields, "layer="+baseRow.DvDetail.Layer)
				}
				if baseRow.DvDetail.CMVersion != 0 {
					fields = append(fields, "cm="+itoa(baseRow.DvDetail.CMVersion))
				}
			}
			fields = append(fields,
				"add="+kvEscape(strings.Join(adds, ",")),
				"remove="+kvEscape(strings.Join(rems, ",")),
				"keep="+kvEscape(strings.Join(keeps, ",")),
			)
			s.App.RunLog.Audit("scan-dvdetail-row", "", fields...)
		}
	}

	// Flatten rollup counts. Sort key is (action ASC, tag ASC) so the
	// "add" rows appear before "keep" / "remove" — matches the
	// scan_extra_tags.go convention so the UI table is consistent.
	resp.Totals.DvDetailRollups = flattenDvDetailRollup(rollupCount)

	// Persist cache best-effort. Failure to write the cache shouldn't
	// abort the scan — extraction work is already done in memory; the
	// next run pays the re-extraction cost. Same logging-only fallback
	// as the migration save.
	if s.DvCache != nil {
		if err := s.DvCache.Save(); err != nil {
			fmt.Fprintf(os.Stderr, "tagarr: dv cache save failed: %v\n", err)
		}
	}

	if req.Mode == "preview" {
		return &resp, nil
	}

	// Apply phase. Same partial-failure semantics as scan_extra_tags.go:
	// first error stops the apply and returns 502. Re-run reconciles
	// since both legs are idempotent per (movie, tag).
	applied := scanApplied{}
	for label := range addByTag {
		if _, ok := labelToID[label]; ok {
			continue
		}
		created, err := client.CreateTag(ctx, label)
		if err != nil {
			return nil, newAPIError(502, fmt.Sprintf("create tag %q: %v", label, err))
		}
		labelToID[label] = created.ID
		applied.TagsCreated = append(applied.TagsCreated, label)
	}
	for label, ids := range addByTag {
		if len(ids) == 0 {
			continue
		}
		idList := setToSlice(ids)
		if err := client.EditorApplyTags(ctx, appType, idList, []int{labelToID[label]}, "add"); err != nil {
			return nil, newAPIError(502, fmt.Sprintf("apply add %q: %v", label, err))
		}
		applied.ItemsAdded += len(idList)
	}
	for label, ids := range removeByTag {
		tid, ok := labelToID[label]
		if !ok || len(ids) == 0 {
			continue
		}
		idList := setToSlice(ids)
		if err := client.EditorApplyTags(ctx, appType, idList, []int{tid}, "remove"); err != nil {
			return nil, newAPIError(502, fmt.Sprintf("apply remove %q: %v", label, err))
		}
		applied.ItemsRemoved += len(idList)
	}
	resp.Applied = &applied
	return &resp, nil
}

// handleScanDvDetail is the HTTP wrapper around runDvDetail.
// Slot reservation + cancel-registration + per-scan timeout all
// live inside runDvDetail itself so adhoc, cron-fired, and
// chain-fired DV scans share the same single-in-flight gate. A
// 429 from runDvDetail surfaces here as a 429 + Retry-After.
func (s *Server) handleScanDvDetail(w http.ResponseWriter, r *http.Request, cfg core.Config, inst *core.Instance, appType string, req scanRunRequest) {
	resp, apiErr := s.runDvDetail(r.Context(), cfg, inst, appType, req)
	if apiErr != nil {
		if apiErr.Status == 429 {
			w.Header().Set("Retry-After", "60")
		}
		s.auditScan(req.auditSource(), "dvdetail", inst, req, nil, apiErr.Message)
		writeAPIError(w, apiErr)
		return
	}
	if s.isDev() && resp != nil {
		resp.Debug = dvScanDebug(cfg, req)
	}
	// Persist the full scanResponse for adhoc inspection. See
	// scan_audit.go for the generic dumpScanJSON helper used by
	// every scan handler.
	if path := s.dumpScanJSON("dvdetail", resp); path != "" {
		if s.App != nil && s.App.RunLog != nil {
			s.App.RunLog.Audit("dvtools", "scan dump", "file="+path, "items="+itoa(len(resp.Items)))
		}
	}
	s.auditScan(req.auditSource(), "dvdetail", inst, req, resp, "")
	writeJSON(w, resp)
}

// handleDvScanProgress returns the in-flight scan state, or {running:false}
// when no scan is active. Polled by the UI ~every second to drive the
// progress bar + current-file label.
func (s *Server) handleDvScanProgress(w http.ResponseWriter, r *http.Request) {
	s.dvScanMu.Lock()
	st := s.DvScanState
	s.dvScanMu.Unlock()
	if st == nil {
		writeJSON(w, map[string]any{"running": false})
		return
	}
	// Snapshot fields under-lock just before we read — fields are
	// updated by the loop under dvScanMu so reading without the lock
	// would race. We took the lock above; release after copying.
	s.dvScanMu.Lock()
	out := map[string]any{
		"running":      true,
		"startedAt":    st.StartedAt,
		"total":        st.Total,
		"processed":    st.Processed,
		"extracted":    st.Extracted,
		"cacheHits":    st.CacheHits,
		"failed":       st.Failed,
		"currentTitle": st.CurrentTitle,
	}
	s.dvScanMu.Unlock()
	writeJSON(w, out)
}

// handleDvScanCancel flips the active scan's context cancel — the
// loop checks ctx.Err() each iteration and exits cleanly with the
// items processed so far. No-op (200) when nothing is running so the
// UI can fire the cancel without first checking state.
func (s *Server) handleDvScanCancel(w http.ResponseWriter, r *http.Request) {
	s.dvScanMu.Lock()
	st := s.DvScanState
	s.dvScanMu.Unlock()
	if st != nil && st.cancel != nil {
		st.cancel()
		if s.App != nil && s.App.RunLog != nil {
			s.App.RunLog.Audit("dvtools", "scan cancel", "processed="+itoa(st.Processed), "total="+itoa(st.Total))
		}
	}
	w.WriteHeader(http.StatusOK)
}

// dvTagListByAction collects tag names from the per-row decision list
// that match the given action. Used by the per-row audit-log line so
// the runs.log entry mirrors the comma-separated "add=mel,cm4" shape
// users would otherwise have to derive by parsing the response JSON.
func dvTagListByAction(decisions []scanDvDetailDecision, action string) []string {
	var out []string
	for _, d := range decisions {
		if d.Action == action {
			out = append(out, d.Tag)
		}
	}
	return out
}

// flattenDvDetailRollup turns the action|tag → count map into a
// sorted slice. Sort key is (action ASC, tag ASC) so "add" rows
// come before "keep" / "remove" — matches scan_extra_tags.go's
// flattenBucketCount convention so the UI doesn't branch.
func flattenDvDetailRollup(m map[string]int) []scanDvDetailRollup {
	out := make([]scanDvDetailRollup, 0, len(m))
	for k, v := range m {
		// Tag values never contain | per engine vocab (^[a-z0-9-]+$
		// enforced) so SplitN(_, 2) is safe — first | always splits
		// action from tag.
		parts := strings.SplitN(k, "|", 2)
		if len(parts) != 2 {
			continue
		}
		out = append(out, scanDvDetailRollup{Action: parts[0], Tag: parts[1], Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Action != out[j].Action {
			return out[i].Action < out[j].Action
		}
		return out[i].Tag < out[j].Tag
	})
	return out
}

// DvDetailScanTimeout is wider than scanTimeout because dvdetail can
// be genuinely slow on a fresh cache. Reference math:
//
//   - 1000-movie library, 30% DV candidates, 2s per extraction
//     = 600s = 10 min.
//   - 2000-movie library, 50% DV, 3s per extraction
//     = 3000s = 50 min — exceeds this 30-min ceiling.
//
// Subsequent runs hit the cache and complete in seconds. The first
// run on a large all-DV library WILL hit the timeout and need to
// be re-kicked (cache picks up where it left off, since each Put
// persists when Save() runs at end). Worker-pool parallelism can
// follow if the serial ceiling turns out to bite users.
//
// Exported because the scheduler invokes runDvDetail directly and
// reuses this constant rather than picking its own divergent
// timeout.
const DvDetailScanTimeout = 30 * time.Minute

// dvScanWorkers is how many files a DV scan reads at the same time.
const dvScanWorkers = 4

// dvOutcome is what resolving one candidate file found.
type dvOutcome struct {
	detail      engine.DvDetail
	found       bool
	status      string
	reason      string
	pathIssue   bool
	unreachable bool
}

// isDvCandidate reports whether a DV scan reads this item's file: when
// Radarr says the file has Dolby Vision, or, with "read every file" on,
// any file Radarr has analysed whose video can carry Dolby Vision.
func isDvCandidate(item arr.Item, readAll bool) bool {
	if item.MovieFile == nil || item.MovieFile.MediaInfo == nil {
		return false
	}
	mi := item.MovieFile.MediaInfo
	if engine.HdrTypeIndicatesDv(mi.VideoDynamicRangeType) {
		return true
	}
	return readAll && engine.CodecMayCarryDv(mi.VideoCodec)
}
