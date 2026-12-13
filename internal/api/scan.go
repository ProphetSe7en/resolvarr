package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// scan.go — dispatcher for /api/scan/run. Owns request decoding +
// validation + instance/filter resolution, then routes to the per-action
// handler in scan_tag.go / scan_discover.go / scan_cleanup.go /
// scan_recover.go. Type definitions live in scan_types.go; small shared
// helpers in scan_helpers.go.
//
// Strict contract on this whole package: orchestration only — every
// per-movie, per-group tag decision is delegated to engine.DecideTag().
// The handlers never implement match/filter/should-have logic. If a
// future contributor finds themselves writing a word-boundary regex or a
// quality predicate inside scan_*.go, they're writing it in the wrong
// place — extend internal/core/engine and add a test there instead.

func (s *Server) handleScanRun(w http.ResponseWriter, r *http.Request) {
	var req scanRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "invalid body")
		return
	}
	if req.InstanceID == "" {
		writeError(w, 400, "instanceId is required")
		return
	}

	// Action defaults to "tag" for back-compat with v1 callers.
	if req.Action == "" {
		req.Action = "tag"
	}

	switch req.Action {
	case "tag":
		// Tag mode validates Mode strictly (preview / apply have side-effect difference).
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
		// TagSource gates which engine path runs. Empty / "active" /
		// "discover" all go through runTag (per-group decisions); the
		// "discover" prelude is wired via the chain runner upstream so
		// from the tag handler's POV they're identical. "filter-only"
		// dispatches to runTagFilterOnly. Validate FilterOnlyTag's
		// shape here (Radarr's strict tag-label regex) so a malformed
		// payload fails fast instead of producing a 502 from Arr.
		switch req.TagSource {
		case "", "active", "discover":
			// OK — runTag path
		case "filter-only":
			if req.FilterOnlyTag == "" {
				writeError(w, 400, "filterOnlyTag is required when tagSource is filter-only")
				return
			}
			if !reTagName.MatchString(req.FilterOnlyTag) {
				writeError(w, 400, "filterOnlyTag must be lowercase letters, digits, underscores, or dashes")
				return
			}
		default:
			writeError(w, 400, `tagSource must be "" / "active" / "discover" / "filter-only"`)
			return
		}
		if req.AlsoFilterTag && req.TagSource != "filter-only" && !reTagName.MatchString(req.FilterOnlyTag) {
			writeError(w, 400, "filterOnlyTag must be lowercase letters, digits, underscores, or dashes")
			return
		}
	case "discover":
		// Discover is preview-only — there's no "apply" semantic until the
		// user POSTs selected candidates to /api/groups themselves. Force
		// Mode to preview internally for the response shape.
		req.Mode = "preview"
	case "cleanup":
		// Cleanup has both modes: preview lists managed tags with 0 movies;
		// apply deletes them. Apply with CleanupLabels narrows to that subset.
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
	case "recover":
		// Recover has both modes: preview lists per-movie verdicts (would-fix /
		// flagged / no-history / no-rls-group / failed-verify); apply patches
		// movieFile.releaseGroup and (if RecoverRename) triggers RenameFiles.
		// RecoverItems narrows the scope to specific movie IDs (--movie parity).
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
	case "audiotags":
		// Audio tags (M4): emits informative auto-tags from the
		// audio stream of mediaInfo. Config lives in cfg.AudioTags.
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
	case "videotags":
		// Video tags (M4): resolution + codec + HDR from the video
		// stream of mediaInfo. Config lives in cfg.VideoTags.
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
	case "dvdetail":
		// Dolby Vision detail (M4b): preview shows the desired DV-detail
		// labels (mel/fel/dvprofile8/cm2/cm4) vs the movie's current
		// managed set; apply commits the diff. Distinct from extratags
		// because the underlying flow is slow (ffmpeg+dovi_tool RPU
		// extraction, cached to disk) and gated on opt-in tools install.
		// Configuration lives in cfg.DvDetail (not the request body).
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
	case "reconcile":
		// Reconcile stuck downloads: preview lists stuck queue items +
		// verdict (redundant / needs-attention); apply changes the qBit
		// category of selected redundant downloads. Apply requires a qBit
		// instance + target category (validated in the handler).
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
	case "release-type-overview":
		// Release Type Overview is read-only (reports Sonarr's stored
		// releaseType per series/season). There is nothing to apply, so
		// only preview is valid; accept empty and normalise to preview.
		if req.Mode != "preview" && req.Mode != "" {
			writeError(w, 400, "release-type-overview is read-only (preview only)")
			return
		}
		req.Mode = "preview"
	case "release-type-recover":
		// Recover release type: preview lists candidates; apply re-imports
		// the selected files via ManualImport (the only way to set the field).
		// Accept empty and normalise to preview.
		if req.Mode == "" {
			req.Mode = "preview"
		}
		if req.Mode != "preview" && req.Mode != "apply" {
			writeError(w, 400, "mode must be preview or apply")
			return
		}
	case "combined":
		writeError(w, 501, fmt.Sprintf("action %q is not implemented yet", req.Action))
		return
	default:
		writeError(w, 400, "action must be tag, discover, cleanup, recover, reconcile, release-type-overview, release-type-recover, audiotags, videotags, or dvdetail")
		return
	}

	cfg := s.App.Config.Get()

	// Resolve instance.
	var inst *core.Instance
	for i := range cfg.Instances {
		if cfg.Instances[i].ID == req.InstanceID {
			inst = &cfg.Instances[i]
			break
		}
	}
	if inst == nil {
		writeError(w, 404, "instance not found")
		return
	}

	// Per-request overlay (quickfix wizard support). Identical
	// semantics to applyScheduleOverlay — when the caller posts
	// rule-style snapshots, this run uses them instead of globals.
	// nil fields fall through to globals so existing callers (Library
	// scan single-action runs, scheduler) keep working unchanged.
	//
	// Auto-tags overlays must pass the same prefix + vocab validation
	// that the global PUT handlers apply — without this a quickfix
	// payload with bad prefix would slip past and surface as a
	// confusing 502 from Radarr's tag-label validator.
	if req.OverlayAudioTags != nil {
		if err := validateAudioTagsConfig(*req.OverlayAudioTags); err != nil {
			writeError(w, 400, "overlayAudioTags: "+err.Error())
			return
		}
	}
	if req.OverlayVideoTags != nil {
		if err := validateVideoTagsConfig(*req.OverlayVideoTags); err != nil {
			writeError(w, 400, "overlayVideoTags: "+err.Error())
			return
		}
	}
	if req.OverlayDvDetail != nil {
		if err := validateDvDetailConfig(*req.OverlayDvDetail); err != nil {
			writeError(w, 400, "overlayDvDetail: "+err.Error())
			return
		}
	}
	cfg = applyRuleOverlay(cfg, req.OverlayFilters, req.OverlayAudioTags, req.OverlayVideoTags, req.OverlayDvDetail, req.OverlayReleaseGroupIDs, inst.Type, req.OverlayInjectGroups)

	// Record whether THIS action ran against a per-request wizard
	// snapshot ("overlay") or fell back to globals ("global"). Surfaced
	// on dev builds via scanResponse.Debug so a preview-vs-apply
	// mismatch (e.g. QFA apply-now silently using globals) is visible
	// rather than hunted. Per-action: each auto-tag family has its own
	// overlay field.
	overlaySource := func(present bool) string {
		if present {
			return "overlay"
		}
		return "global"
	}
	switch req.Action {
	case "audiotags":
		req.debugConfigSource = overlaySource(req.OverlayAudioTags != nil)
	case "videotags":
		req.debugConfigSource = overlaySource(req.OverlayVideoTags != nil)
	case "dvdetail":
		req.debugConfigSource = overlaySource(req.OverlayDvDetail != nil)
	case "tag":
		// Tag emission is driven by filters + the release-group subset,
		// so either overlay marks a rule-scoped run.
		req.debugConfigSource = overlaySource(req.OverlayFilters != nil || len(req.OverlayReleaseGroupIDs) > 0)
	}

	// Applicability comes from the action registry (core/actions.go):
	// an action the registry does not declare for this Arr type is
	// refused here, so the handlers need no per-type gate of their own.
	appType := inst.Type
	if appType != "radarr" && appType != "sonarr" {
		writeError(w, 400, "unknown instance type: "+appType)
		return
	}
	def, known := core.ActionByScanAction(req.Action)
	run, bound := scanRunners[req.Action]
	if !known || !bound {
		writeError(w, 400, fmt.Sprintf("action %q is not a scan action", req.Action))
		return
	}
	if !def.Applies(appType) {
		writeError(w, 501, fmt.Sprintf("%s is not available for %s. %s supports: %s.",
			def.Label, arrDisplayName(appType), arrDisplayName(appType), strings.Join(core.ScanActionsFor(appType), ", ")))
		return
	}

	// Pick per-Arr-type FilterConfig.
	var filterCfg engine.FilterConfig
	switch appType {
	case "radarr":
		filterCfg = cfg.Filters.Radarr
	case "sonarr":
		filterCfg = cfg.Filters.Sonarr
	}

	// Per-action dispatch. Each handler owns its own pipeline beyond this
	// point; the dispatcher's job ends here.
	run(s, w, r, scanEnv{cfg: cfg, inst: inst, appType: appType, filterCfg: filterCfg, req: req})
}

// scanEnv is what the dispatcher has resolved before handing a run to
// an action's handler.
type scanEnv struct {
	cfg       core.Config
	inst      *core.Instance
	appType   string
	filterCfg engine.FilterConfig
	req       scanRunRequest
}

type scanRunner func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv)

// scanRunners binds every registry ScanAction to its handler.
// TestActionRegistry_Bindings checks that the keys match the registry.
var scanRunners = map[string]scanRunner{
	"tag": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanTag(w, r, e.cfg, e.inst, e.appType, e.filterCfg, e.req)
	},
	"discover": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanDiscover(w, r, e.cfg, e.inst, e.appType, e.filterCfg, e.req)
	},
	"cleanup": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanCleanup(w, r, e.cfg, e.inst, e.appType, e.req)
	},
	"recover": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanRecover(w, r, e.inst, e.appType, e.req)
	},
	"audiotags": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanAudioTags(w, r, e.cfg, e.inst, e.appType, e.req)
	},
	"videotags": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanVideoTags(w, r, e.cfg, e.inst, e.appType, e.req)
	},
	"dvdetail": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanDvDetail(w, r, e.cfg, e.inst, e.appType, e.req)
	},
	"reconcile": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanReconcile(w, r, e.cfg, e.inst, e.appType, e.req)
	},
	"release-type-overview": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanReleaseTypeOverview(w, r, e.inst, e.appType, e.req)
	},
	"release-type-recover": func(s *Server, w http.ResponseWriter, r *http.Request, e scanEnv) {
		s.handleScanReleaseTypeRecover(w, r, e.cfg, e.inst, e.appType, e.req)
	},
}

func arrDisplayName(appType string) string {
	switch appType {
	case "radarr":
		return "Radarr"
	case "sonarr":
		return "Sonarr"
	}
	return appType
}

// handleListActions returns the action registry.
func (s *Server) handleListActions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, core.Actions())
}
