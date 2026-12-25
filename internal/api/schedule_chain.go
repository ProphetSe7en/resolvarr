package api

import (
	"context"
	"fmt"
	"strings"

	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// schedule_chain.go: the phases of a combined schedule (also what the
// Quick fix-all chain runs server-side), as one ordered list.
//
// runCombinedSchedule walks chainPhases in order and runs every phase
// whose mode is listed in Options.CombinedModes and whose gate passes.
// The order here is the run order, whatever order the rule lists its
// modes in. The first phase that returns an error stops the phases
// after it; what ran before is kept and reported.
//
// Each mode the action registry marks CombinedPhase must have at least
// one entry here, and every entry's mode must be such a registry mode
// (TestChainPhases_MatchRegistry).

// chainState carries one combined run through its phases.
type chainState struct {
	r         *schedulerRunner
	ctx       context.Context
	cfg       core.Config // phases may extend it for later phases (Discover adds groups for Tag)
	inst      *core.Instance
	appType   string
	filterCfg engine.FilterConfig
	job       core.ScheduledJob

	lines  []string // summary lines, joined with "; "
	result combinedScheduleResult
	phase  core.JobMode // the step running now, for its notification
}

func (st *chainState) runMode() string { return defaultMode(st.job.Options.RunMode, "apply") }

// chainPhase is one step of the chain.
type chainPhase struct {
	mode core.JobMode
	// gate decides whether a listed mode takes part in this run (Arr
	// type, snapshot config present). nil = always. A rule whose listed
	// modes all fail their gate is refused.
	gate func(job core.ScheduledJob, appType string) bool
	// when narrows a step further without counting against the "at
	// least one" rule (the primary / secondary target of the auto-tag
	// phases). nil = always.
	when func(job core.ScheduledJob) bool
	run  func(st *chainState) error
}

func sonarrOnly(_ core.ScheduledJob, appType string) bool { return appType == "sonarr" }

// chainPhases is the run order.
//
// Auto-tag phases (audiotags / videotags / dvdetail) follow the
// "A-chain then B-chain" model: every one whose target includes the
// primary instance runs first, in fixed order (audio, video, DV); then
// every one whose target includes the secondary, in the same order.
// Token allow-lists are universal: the rule's AudioTags / VideoTags /
// DvDetail snapshot applies to whichever instance the phase runs on.
//
// Recover runs before Tag so files get their release group back before
// the Tag pass reads it. Video runs before DV detail so the HDR bucket's
// "dv" tag exists before DV detail layers profile / CM tags on top.
//
// Plex sync runs after every Arr-tag-writing phase so the labels it
// mirrors reflect the final tag state of this run (same placement as
// the webhook function order).
var chainPhases = []chainPhase{
	{mode: core.JobModeDiscover, run: chainDiscover},
	{mode: core.JobModeRecover, run: chainRecover},
	{mode: core.JobModeTag, run: chainTag},
	{mode: core.JobModeAudioTags, when: targetPrimary(audioTarget), run: chainAutoTagPrimary("audiotags")},
	{mode: core.JobModeVideoTags, when: targetPrimary(videoTarget), run: chainAutoTagPrimary("videotags")},
	{mode: core.JobModeDvDetail, when: targetPrimary(dvTarget), run: chainAutoTagPrimary("dvdetail")},
	{mode: core.JobModeAudioTags, when: targetSecondary(audioTarget), run: chainAutoTagSecondary("audiotags")},
	{mode: core.JobModeVideoTags, when: targetSecondary(videoTarget), run: chainAutoTagSecondary("videotags")},
	{mode: core.JobModeDvDetail, when: targetSecondary(dvTarget), run: chainAutoTagSecondary("dvdetail")},
	// Sonarr only. Snapshot config on job.MissingEpisodes.
	{mode: core.JobModeMissingEpisodes, gate: sonarrOnly, run: chainMissingEpisodes},
	// Snapshot config on job.PlexSync; required.
	{mode: core.JobModePlexSync, gate: func(job core.ScheduledJob, _ string) bool { return job.PlexSync != nil }, run: chainPlexSync},
	// Sonarr-only file rename, independent of the tag phases.
	{mode: core.JobModeTbaRefresh, gate: sonarrOnly, run: chainTbaRefresh},
	// Sonarr-only qBit-side phase: tags torrents in qBit, not Arr items.
	{mode: core.JobModeQbitSeTag, gate: func(job core.ScheduledJob, appType string) bool {
		return appType == "sonarr" && job.QbitSe != nil
	}, run: chainQbitSe},
	// Stuck downloads last: it reads the queue, not the library, and
	// nothing earlier in the run changes what it finds. Snapshot config
	// on job.Reconcile; required.
	{mode: core.JobModeReconcile, gate: func(job core.ScheduledJob, _ string) bool { return job.Reconcile != nil }, run: chainReconcile},
}

// chainReconcile: Stuck downloads (move in apply mode, report loops)
// plus the rule's automatic removal of overdue parked releases.
func chainReconcile(st *chainState) error {
	resp, req, apiErr := st.r.server.runReconcileForJob(st.ctx, st.cfg, st.inst, st.appType, st.job, st.runMode())
	st.r.server.auditScan(st.auditSource(), "reconcile", st.inst, req, resp, errMsgOf(apiErr))
	if apiErr != nil {
		return apiErr
	}
	st.lines = append(st.lines, "reconcile: "+summarizeReconcileResponse(resp).Summary)
	st.result.Reconcile = resp
	st.note(reconcileFound(resp), reconcileModeField(core.RunSummary{Result: resp}))
	return nil
}

func audioTarget(job core.ScheduledJob) core.JobTarget {
	return core.ValidJobTarget(job.Options.AudioTagsTarget)
}
func videoTarget(job core.ScheduledJob) core.JobTarget {
	return core.ValidJobTarget(job.Options.VideoTagsTarget)
}
func dvTarget(job core.ScheduledJob) core.JobTarget {
	return core.ValidJobTarget(job.Options.DvDetailTarget)
}
func targetPrimary(t func(core.ScheduledJob) core.JobTarget) func(core.ScheduledJob) bool {
	return func(job core.ScheduledJob) bool { return t(job).IncludesPrimary() }
}
func targetSecondary(t func(core.ScheduledJob) core.JobTarget) func(core.ScheduledJob) bool {
	return func(job core.ScheduledJob) bool { return t(job).IncludesSecondary() }
}

func chainDiscover(st *chainState) error {
	discoverReq := scanRunRequest{
		InstanceID:   st.job.InstanceID,
		Mode:         "preview",
		Action:       "discover",
		IncludeKnown: st.job.Options.DiscoverIncludeKnown,
	}
	resp, apiErr := st.r.server.runDiscover(st.ctx, st.cfg, st.inst, st.appType, st.filterCfg, discoverReq)
	st.r.server.auditScan(st.auditSource(), "discover", st.inst, discoverReq, resp, errMsgOf(apiErr))
	if apiErr != nil {
		return apiErr
	}
	st.lines = append(st.lines, "discover: "+discoverSummaryText(resp))
	st.result.Discover = resp
	st.note(resp.Totals.Discovered > 0, discoverModeField(core.RunSummary{Result: resp}))
	// Discover write-back: when the rule asked for auto-add, persist
	// the new groups AND inject them into the local cfg.ReleaseGroups
	// used by later phases. Without the local injection, the Tag phase
	// would skip the just-added groups because applyScheduleOverlay
	// already filtered cfg.ReleaseGroups to the rule's pre-run group
	// snapshot. Running Discover before Tag in a chain exists to tag
	// with the just-found groups in the same run. Same preview-mode
	// gate as runDiscoverSchedule: preview chains stay read-only even
	// when the rule has write-back on.
	chainMode := st.runMode()
	if st.job.Options.DiscoverWriteBack && chainMode == "apply" && len(resp.Discovered) > 0 {
		added, persistErr := st.r.persistDiscoveredGroups(resp.Discovered, st.inst.Type, st.job.Options.AutoActivateDiscovered)
		if persistErr != nil {
			st.lines = append(st.lines, "discover write-back failed: "+persistErr.Error())
			st.result.discoverWriteErr = persistErr.Error()
		} else if len(added) > 0 {
			verb := "added (disabled)"
			if st.job.Options.AutoActivateDiscovered {
				verb = "added + enabled"
			}
			st.lines = append(st.lines, fmt.Sprintf("%d %s", len(added), verb))
			if st.job.Options.AutoActivateDiscovered {
				if _, tickErr := st.r.tickAddedGroupsInRule(st.job.ID, added); tickErr != nil {
					st.lines = append(st.lines, "could not tick new groups in this rule: "+tickErr.Error())
				}
			}
			// The rule could not pre-select these groups (they did
			// not exist when it was saved), but the auto-add intent
			// selects them for THIS run.
			st.cfg.ReleaseGroups = append(st.cfg.ReleaseGroups, added...)
			if st.r.server.Scheduler != nil {
				st.r.server.Scheduler.Reload()
			}
		}
	}
	// Preview-mode ephemeral injection, mirroring the frontend Quick
	// fix-all chain: with write-back gated off in preview, later
	// phases still evaluate against discover's findings ("show me what
	// would happen if these groups were added"). Ephemeral entries for
	// THIS run only: nothing persisted, scheduler not reloaded.
	if chainMode == "preview" && !st.job.Options.DiscoverPreviewOff && len(resp.Discovered) > 0 {
		seen := make(map[string]bool, len(st.cfg.ReleaseGroups))
		for _, g := range st.cfg.ReleaseGroups {
			seen[strings.ToLower(g.Tag)] = true
		}
		for i, d := range resp.Discovered {
			tag := discoveredGroupTag(d.Search)
			// A flagged name would not be added in apply mode, so the
			// preview leaves it out too. A known group (listed by "Also
			// list groups you already have") is never added either.
			if tag == "" || seen[tag] || d.LooksLikeMessage || d.Known {
				continue
			}
			seen[tag] = true
			st.cfg.ReleaseGroups = append(st.cfg.ReleaseGroups, core.ReleaseGroup{
				ID:      fmt.Sprintf("ephemeral-%d", i),
				Search:  d.Search,
				Tag:     tag,
				Display: d.Search,
				Mode:    "filtered",
				Type:    st.inst.Type,
				Enabled: true,
			})
		}
	}
	return nil
}

// auditSource is the caller in the run log: the rule, or a direct run for a
// one-off run without a saved rule.
func (st *chainState) auditSource() string {
	if st.job.ID == "" {
		return "adhoc"
	}
	return "schedule:" + st.job.ID
}

func chainRecover(st *chainState) error {
	recoverReq := scanRunRequest{
		InstanceID:    st.job.InstanceID,
		Mode:          st.runMode(),
		Action:        "recover",
		RecoverRename: true, // Match bash RENAME=true default.
	}
	resp, apiErr := st.r.server.runRecover(st.ctx, st.inst, st.appType, recoverReq)
	st.r.server.auditScan(st.auditSource(), "recover", st.inst, recoverReq, resp, errMsgOf(apiErr))
	if apiErr != nil {
		return apiErr
	}
	st.lines = append(st.lines, summarizeRecoverResponse(resp).Summary)
	st.result.Recover = resp
	st.note(recoverFound(resp), recoverModeField(core.RunSummary{Result: resp}))
	return nil
}

func chainTag(st *chainState) error {
	opts := st.job.Options
	tagReq := scanRunRequest{
		InstanceID:        st.job.InstanceID,
		Mode:              st.runMode(),
		Action:            "tag",
		RunGroups:         opts.RunForGroups,
		CleanupUnusedTags: opts.CleanupUnusedTags,
		TagSource:         opts.TagSource,
		FilterOnlyTag:     opts.FilterOnlyTag,
		AlsoFilterTag:     opts.AlsoFilterTag,
	}
	if opts.SyncToSecondary {
		tagReq.SyncToInstanceID = resolveSyncTarget(st.cfg, st.inst, st.appType, opts.SyncToInstanceID)
	}
	// Same filter-only branch as runTagSchedule.
	var (
		resp   *scanResponse
		apiErr *apiError
	)
	if tagReq.TagSource == "filter-only" {
		resp, apiErr = st.r.server.runTagFilterOnly(st.ctx, st.cfg, st.inst, st.appType, st.filterCfg, tagReq)
	} else {
		resp, apiErr = st.r.server.runTag(st.ctx, st.cfg, st.inst, st.appType, st.filterCfg, tagReq)
	}
	st.r.server.auditScan(st.auditSource(), "tag", st.inst, tagReq, resp, errMsgOf(apiErr))
	if apiErr != nil {
		return apiErr
	}
	st.lines = append(st.lines, summarizeTagResponse(resp).Summary)
	st.result.Tag = resp
	st.note(scanChanged(resp), tagModeFields(st.inst, core.RunSummary{Result: resp})...)
	return nil
}

// chainAutoTagPrimary runs an auto-tag phase on the rule's own
// instance.
func chainAutoTagPrimary(action string) func(st *chainState) error {
	return func(st *chainState) error {
		req := scanRunRequest{
			InstanceID: st.job.InstanceID,
			Mode:       st.runMode(),
			Action:     action,
		}
		var (
			resp   *scanResponse
			apiErr *apiError
		)
		switch action {
		case "audiotags":
			resp, apiErr = st.r.server.runAudioTags(st.ctx, st.cfg, st.inst, st.appType, req)
		case "videotags":
			resp, apiErr = st.r.server.runVideoTags(st.ctx, st.cfg, st.inst, st.appType, req)
		case "dvdetail":
			req.BypassDvCache = st.job.Options.BypassDvCache
			resp, apiErr = st.r.server.runDvDetail(st.ctx, st.cfg, st.inst, st.appType, req)
		default:
			return fmt.Errorf("chain: unknown auto-tag phase %q", action)
		}
		st.r.server.auditScan(st.auditSource(), action, st.inst, req, resp, errMsgOf(apiErr))
		if apiErr != nil {
			return apiErr
		}
		switch action {
		case "audiotags":
			st.lines = append(st.lines, summarizeAutoTagsResponse(resp, "audio tags").Summary)
			st.result.AudioTags = resp
			st.note(scanChanged(resp), autoTagsModeFields(st.inst, core.RunSummary{Result: resp}, "Audio tags")...)
		case "videotags":
			st.lines = append(st.lines, summarizeAutoTagsResponse(resp, "video tags").Summary)
			st.result.VideoTags = resp
			st.note(scanChanged(resp), autoTagsModeFields(st.inst, core.RunSummary{Result: resp}, "Video tags")...)
		case "dvdetail":
			st.lines = append(st.lines, summarizeDvDetailResponse(resp).Summary)
			st.result.DvDetail = resp
			st.note(dvFound(resp), dvDetailModeFields(st.inst, core.RunSummary{Result: resp})...)
		}
		return nil
	}
}

// chainAutoTagSecondary runs an auto-tag phase on the secondary
// instance (SyncToInstanceID, or the first other instance of the same
// type). Skipped silently when no secondary is reachable; its errors
// never stop the chain.
func chainAutoTagSecondary(action string) func(st *chainState) error {
	return func(st *chainState) error {
		resp2, secInst := st.r.runAutoTagOnSecondary(st.ctx, st.cfg, st.inst, st.appType, st.job, action)
		if resp2 == nil {
			return nil
		}
		switch action {
		case "audiotags":
			st.lines = append(st.lines, "audiotags ("+secInst.Name+"): "+summarizeAutoTagsResponse(resp2, "audio tags").Summary)
			st.result.AudioTagsSecondary = resp2
			st.noteSecondary(secInst, scanChanged(resp2), autoTagsModeFields(secInst, core.RunSummary{Result: resp2}, "Audio tags")...)
		case "videotags":
			st.lines = append(st.lines, "videotags ("+secInst.Name+"): "+summarizeAutoTagsResponse(resp2, "video tags").Summary)
			st.result.VideoTagsSecondary = resp2
			st.noteSecondary(secInst, scanChanged(resp2), autoTagsModeFields(secInst, core.RunSummary{Result: resp2}, "Video tags")...)
		case "dvdetail":
			st.lines = append(st.lines, "dvdetail ("+secInst.Name+"): "+summarizeDvDetailResponse(resp2).Summary)
			st.result.DvDetailSecondary = resp2
			st.noteSecondary(secInst, dvFound(resp2), dvDetailModeFields(secInst, core.RunSummary{Result: resp2})...)
		}
		return nil
	}
}

// chainMissingEpisodes: always preview, then tag and/or search per the
// snapshot's ActionTag / ActionSearch flags. A preview chain keeps both
// writes off.
func chainMissingEpisodes(st *chainState) error {
	meCfg := st.job.MissingEpisodes
	if meCfg == nil {
		// Defensive: phase enabled but no snapshot. Treat as preview-
		// only with sensible defaults.
		meCfg = &core.MissingEpisodesConfig{
			ThresholdPercent:  70,
			BufferHours:       24,
			IncludeContinuing: true,
			IncludeEnded:      true,
		}
	}
	threshold := float64(meCfg.ThresholdPercent) / 100.0
	if threshold == 0 {
		threshold = 0.7
	}
	previewResp, apiErr := st.r.server.runMissingEpisodesPreview(
		st.ctx, st.inst,
		threshold, meCfg.BufferHours,
		meCfg.IncludeContinuing, meCfg.IncludeEnded, meCfg.IncludeSpecials,
	)
	st.r.server.auditScan(st.auditSource(), "missingepisodes", st.inst, scanRunRequest{InstanceID: st.job.InstanceID, Action: "missingepisodes"}, nil, errMsgOf(apiErr))
	if apiErr != nil {
		return apiErr
	}
	st.lines = append(st.lines, fmt.Sprintf("missingepisodes: scanned %d / %d with gaps / %d episodes",
		previewResp.SeriesScanned, previewResp.SeriesWithGaps, previewResp.TotalMissingEpisodes))
	st.result.MissingEpisodes = previewResp
	// actions collects what the run did about the gaps, and acted
	// whether any of it changed something or failed; both feed the
	// notification, noted once the phase is done.
	var actions []string
	acted := false
	defer func() {
		found := missingEpisodesFound(previewResp.SeriesWithGaps, st.runMode() == "apply", meCfg.ActionTag || meCfg.ActionSearch, acted || len(previewResp.Errors) > 0)
		st.note(found, missingEpisodesField(previewResp, actions))
	}()
	if st.runMode() != "apply" {
		return nil
	}
	// The tag step also runs with no gaps left, so the tag comes off the
	// series whose last gap just closed.
	if meCfg.ActionTag {
		seriesIDs := make([]int, 0, len(previewResp.Series))
		for _, s := range previewResp.Series {
			seriesIDs = append(seriesIDs, s.SeriesID)
		}
		// Remove the tag from other series only when every series was
		// read: a series that failed to load is missing from the list
		// and would otherwise lose its tag.
		tagResp, tagErr := st.r.server.runMissingEpisodesTag(st.ctx, st.inst, meCfg.TagName, seriesIDs, len(previewResp.Errors) == 0)
		if tagErr != nil {
			st.lines = append(st.lines, "missingepisodes tag failed: "+tagErr.Message)
			actions = append(actions, "Tagging failed: "+tagErr.Message)
			acted = true
		} else {
			st.lines = append(st.lines, fmt.Sprintf("missingepisodes tag: applied %d / removed %d", tagResp.Applied, tagResp.Removed))
			actions = append(actions, fmt.Sprintf("Tagged: %d, untagged: %d", tagResp.Applied, tagResp.Removed))
			acted = acted || tagResp.Applied+tagResp.Removed > 0
		}
	}
	if meCfg.ActionSearch && previewResp.SeriesWithGaps > 0 {
		episodeIDs := make([]int, 0)
		for _, s := range previewResp.Series {
			for _, season := range s.Seasons {
				for _, ep := range season.MissingEpisodes {
					episodeIDs = append(episodeIDs, ep.EpisodeID)
				}
			}
		}
		// Sonarr SearchEpisodes is capped at 500 IDs per call. Chunk so
		// a big backlog scan doesn't error out.
		const searchChunkSize = 500
		triggered := 0
		var searchErrors int
		for i := 0; i < len(episodeIDs); i += searchChunkSize {
			end := i + searchChunkSize
			if end > len(episodeIDs) {
				end = len(episodeIDs)
			}
			_, searchErr := st.r.server.runMissingEpisodesSearch(st.ctx, st.inst, episodeIDs[i:end])
			if searchErr != nil {
				searchErrors++
			} else {
				triggered += end - i
			}
		}
		if searchErrors > 0 {
			st.lines = append(st.lines, fmt.Sprintf("missingepisodes search: triggered %d (errors on %d chunks)", triggered, searchErrors))
			actions = append(actions, fmt.Sprintf("Searched: %d episodes (%d search requests failed)", triggered, searchErrors))
			acted = true
		} else if triggered > 0 {
			st.lines = append(st.lines, fmt.Sprintf("missingepisodes search: triggered %d", triggered))
			actions = append(actions, fmt.Sprintf("Searched: %d episodes", triggered))
			acted = true
		}
	}
	return nil
}

func chainPlexSync(st *chainState) error {
	run, syncErr := st.r.server.runPlexSyncFromConfig(st.ctx, st.cfg, st.job.PlexSync, st.job.InstanceID, "scheduled", st.runMode())
	errMsg := ""
	if syncErr != nil {
		errMsg = syncErr.Error()
	}
	st.r.server.auditScan(st.auditSource(), "plexsync", st.inst, scanRunRequest{InstanceID: st.job.InstanceID, Action: "plexsync"}, nil, errMsg)
	if syncErr != nil {
		return syncErr
	}
	st.lines = append(st.lines, "plexsync: "+run.Summary)
	st.result.PlexSync = &run
	st.note(plexSyncFound(&run), plexSyncModeField(core.RunSummary{Result: &run})...)
	// Engine-level failure (Plex write 4xx, per-item errors) comes back
	// with run.Status == "error" and a nil syncErr. Report it as the
	// chain's error rather than a misleading "ok", matching
	// runPlexSyncSchedule, which maps run.Status onto the standalone
	// RunSummary.
	if run.Status == "error" {
		return fmt.Errorf("plexsync: %s", run.Summary)
	}
	return nil
}

// chainTbaRefresh: apply mode renames every TBA file found.
func chainTbaRefresh(st *chainState) error {
	tbaCfg := st.job.TbaRefresh
	if tbaCfg == nil {
		tbaCfg = &core.TbaRefreshConfig{IncludeContinuing: true, IncludeEnded: true}
	}
	preview, apiErr := st.r.server.runTbaRefreshPreview(st.ctx, st.inst, tbaCfg.IncludeContinuing, tbaCfg.IncludeEnded, tbaCfg.IncludeSpecials)
	st.r.server.auditScan(st.auditSource(), "tbarefresh", st.inst, scanRunRequest{InstanceID: st.job.InstanceID, Action: "tbarefresh"}, nil, errMsgOf(apiErr))
	if apiErr != nil {
		return apiErr
	}
	line := fmt.Sprintf("tbarefresh: %d TBA files across %d series", preview.TotalFiles, preview.SeriesWithTba)
	note := tbaRefreshScheduleResult{Found: preview.TotalFiles, Series: preview.SeriesWithTba}
	if st.runMode() == "apply" && preview.TotalFiles > 0 {
		note.Applied = true
		groups := make([]tbaRefreshApplyGroup, 0, len(preview.Series))
		for _, ser := range preview.Series {
			ids := make([]int, 0, len(ser.Files))
			for _, f := range ser.Files {
				ids = append(ids, f.EpisodeFileID)
			}
			groups = append(groups, tbaRefreshApplyGroup{SeriesID: ser.SeriesID, FileIDs: ids})
		}
		if applyResp, applyErr := st.r.server.runTbaRefreshApply(st.ctx, st.inst, groups); applyErr != nil {
			line += ", rename failed: " + applyErr.Message
			note.RenameError = applyErr.Message
		} else {
			line += fmt.Sprintf(", queued %d renames", applyResp.Queued)
			note.Queued = applyResp.Queued
			note.Failed = len(applyResp.Errors)
		}
	}
	st.lines = append(st.lines, line)
	st.result.TbaRefresh = preview
	st.note(note.Found > 0 || note.RenameError != "", tbaRefreshModeField(core.RunSummary{Result: note}))
	return nil
}

func chainQbitSe(st *chainState) error {
	apply := st.runMode() == "apply"
	res, apiErr := st.r.server.runQbitSeScanWithRules(st.ctx, st.cfg, st.job.QbitSe, "", nil, apply)
	st.r.server.auditScan(st.auditSource(), "qbitsetag", st.inst, scanRunRequest{InstanceID: st.job.InstanceID, Action: "qbitsetag"}, nil, errMsgOf(apiErr))
	if apiErr != nil {
		return apiErr
	}
	switch v := res.(type) {
	case qbitSeBacklogApplyResponse:
		line := fmt.Sprintf("qbitsetag: tagged %d torrent(s)", v.Applied)
		if v.Failed > 0 {
			line += fmt.Sprintf(", %d failed", v.Failed)
		}
		st.lines = append(st.lines, line)
		st.result.QbitSe = v
	case qbitSeBacklogPreviewResponse:
		st.lines = append(st.lines, fmt.Sprintf("qbitsetag: %d taggable, %d already tagged (preview)", v.TotalTaggable, v.TotalAlreadyOK))
		st.result.QbitSe = v
	}
	if f, found := qbitSeField(res); f.Name != "" {
		st.note(found, f)
	}
	return nil
}
