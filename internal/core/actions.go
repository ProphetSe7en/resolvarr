package core

// actions.go: the action registry. One entry per feature, declaring
// which Arr types it applies to and which surfaces run it:
//
//   - Scan:     a one-off run from the Library scan page, either through
//               the shared /api/scan/run dispatcher (ScanAction) or a
//               feature-specific endpoint (OneOffPath).
//   - Schedule: a saved rule run by cron or "Run now" (JobMode), either
//               on its own or as a phase of a combined rule
//               (CombinedPhase).
//   - Webhook:  a function on a webhook rule, fired per Radarr/Sonarr
//               Connect event (WebhookFn).
//
// The dispatchers (scan, scheduler, webhook) read applicability from
// here instead of keeping their own lists, and the api package binds
// a runner to every surface declared here. A test in the api package
// fails when a declared surface has no runner, or a runner exists for
// a surface the registry does not declare, so a feature cannot quietly
// be missing from one surface.

// ActionDef describes one feature.
type ActionDef struct {
	// ID is the stable identifier. It equals ScanAction and JobMode
	// where those exist, so existing saved rules and history keep
	// working.
	ID    string `json:"id"`
	Label string `json:"label"`

	// AppliesTo lists the Arr types the feature works on ("radarr",
	// "sonarr"). Applies to every surface the feature is on.
	AppliesTo []string `json:"appliesTo"`

	// ScanAction is the action name on /api/scan/run, "" when the
	// feature is not run through that dispatcher.
	ScanAction string `json:"scanAction,omitempty"`
	// OneOffPath is the feature's own one-off endpoint when it does
	// not go through /api/scan/run.
	OneOffPath string `json:"oneOffPath,omitempty"`

	// JobMode is the schedule mode, "" when the feature cannot be
	// scheduled.
	JobMode JobMode `json:"jobMode,omitempty"`
	// CombinedPhase is true when the feature can be a phase of a
	// combined schedule (and the Quick fix-all chain).
	CombinedPhase bool `json:"combinedPhase,omitempty"`

	// WebhookFn is the webhook rule function, "" when the feature has
	// none.
	WebhookFn WebhookFunction `json:"webhookFn,omitempty"`
}

// Applies reports whether the feature works on the given Arr type.
func (a ActionDef) Applies(appType string) bool {
	for _, t := range a.AppliesTo {
		if t == appType {
			return true
		}
	}
	return false
}

var (
	appsRadarr = []string{"radarr"}
	appsSonarr = []string{"sonarr"}
	appsBoth   = []string{"radarr", "sonarr"}
)

// actionRegistry is the single list. Order is the order the UI and the
// coverage matrix show.
var actionRegistry = []ActionDef{
	{ID: "releasegroups", Label: "Scan and tag release groups", AppliesTo: appsRadarr,
		OneOffPath: "/api/scan/release-groups"},
	{ID: "tag", Label: "Tag quality releases", AppliesTo: appsRadarr,
		ScanAction: "tag", JobMode: JobModeTag, CombinedPhase: true, WebhookFn: WebhookFnTagReleaseGroups},
	{ID: "discover", Label: "Discover new release groups", AppliesTo: appsRadarr,
		ScanAction: "discover", JobMode: JobModeDiscover, CombinedPhase: true, WebhookFn: WebhookFnDiscover},
	{ID: "cleanup", Label: "Clean up unused tags", AppliesTo: appsRadarr,
		ScanAction: "cleanup"},
	{ID: "recover", Label: "Recover missing release groups", AppliesTo: appsBoth,
		ScanAction: "recover", JobMode: JobModeRecover, CombinedPhase: true, WebhookFn: WebhookFnRecover},
	{ID: "audiotags", Label: "Tag audio", AppliesTo: appsBoth,
		ScanAction: "audiotags", JobMode: JobModeAudioTags, CombinedPhase: true, WebhookFn: WebhookFnTagAudio},
	{ID: "videotags", Label: "Tag video", AppliesTo: appsBoth,
		ScanAction: "videotags", JobMode: JobModeVideoTags, CombinedPhase: true, WebhookFn: WebhookFnTagVideo},
	{ID: "dvdetail", Label: "Tag Dolby Vision", AppliesTo: appsRadarr,
		ScanAction: "dvdetail", JobMode: JobModeDvDetail, CombinedPhase: true, WebhookFn: WebhookFnTagDvDetail},
	{ID: "syncToSecondary", Label: "Sync to secondary instance", AppliesTo: appsRadarr,
		WebhookFn: WebhookFnSyncToSecondary},
	{ID: "reconcile", Label: "Stuck downloads", AppliesTo: appsBoth,
		ScanAction: "reconcile", JobMode: JobModeReconcile, CombinedPhase: true, WebhookFn: WebhookFnStuckReconcile},
	{ID: "missingepisodes", Label: "Find missing episodes", AppliesTo: appsSonarr,
		OneOffPath: "/api/scan/missing-episodes/preview", JobMode: JobModeMissingEpisodes, CombinedPhase: true},
	{ID: "plexsync", Label: "Sync Plex labels", AppliesTo: appsBoth,
		OneOffPath: "/api/plex-sync/run", JobMode: JobModePlexSync, CombinedPhase: true, WebhookFn: WebhookFnPlexLabelSync},
	{ID: "tbarefresh", Label: "Fix TBA titles", AppliesTo: appsSonarr,
		OneOffPath: "/api/scan/tba-refresh/preview", JobMode: JobModeTbaRefresh, CombinedPhase: true},
	{ID: "qbitsetag", Label: "qBit Season/Episode tags", AppliesTo: appsSonarr,
		OneOffPath: "/api/qbit-se/run/preview", JobMode: JobModeQbitSeTag, CombinedPhase: true, WebhookFn: WebhookFnQbitSeTag},
	{ID: "release-type-overview", Label: "Release type overview", AppliesTo: appsSonarr,
		ScanAction: "release-type-overview"},
	{ID: "release-type-recover", Label: "Recover release types", AppliesTo: appsSonarr,
		ScanAction: "release-type-recover"},
	{ID: "profile-by-tag", Label: "Profile switcher", AppliesTo: appsBoth,
		OneOffPath: "/api/profile-by-tag/run"},
	{ID: "grabRename", Label: "Grab rename", AppliesTo: appsBoth,
		WebhookFn: WebhookFnGrabRename},
	{ID: "qbitCategoryFix", Label: "qBit category fix", AppliesTo: appsBoth,
		WebhookFn: WebhookFnQbitCategoryFix},
	{ID: "hardlinkCheck", Label: "Hardlink check", AppliesTo: appsBoth,
		WebhookFn: WebhookFnHardlinkCheck},
	{ID: "dvlist", Label: "FEL/MEL list", AppliesTo: appsRadarr,
		OneOffPath: "/api/dv-list/run"},
}

// Actions returns a copy of the registry.
func Actions() []ActionDef {
	out := make([]ActionDef, len(actionRegistry))
	for i, a := range actionRegistry {
		a.AppliesTo = append([]string(nil), a.AppliesTo...)
		out[i] = a
	}
	return out
}

// ActionByScanAction looks up the feature behind a /api/scan/run action.
func ActionByScanAction(name string) (ActionDef, bool) {
	for _, a := range actionRegistry {
		if a.ScanAction != "" && a.ScanAction == name {
			return a, true
		}
	}
	return ActionDef{}, false
}

// ActionByJobMode looks up the feature behind a schedule mode. Combined
// is a container for phases, not a feature, so it is not found here.
func ActionByJobMode(m JobMode) (ActionDef, bool) {
	for _, a := range actionRegistry {
		if a.JobMode != "" && a.JobMode == m {
			return a, true
		}
	}
	return ActionDef{}, false
}

// ActionByWebhookFn looks up the feature behind a webhook function.
func ActionByWebhookFn(fn WebhookFunction) (ActionDef, bool) {
	for _, a := range actionRegistry {
		if a.WebhookFn != "" && a.WebhookFn == fn {
			return a, true
		}
	}
	return ActionDef{}, false
}

// ScanActionsFor lists the /api/scan/run actions that work on appType,
// in registry order. Used for error messages.
func ScanActionsFor(appType string) []string {
	var out []string
	for _, a := range actionRegistry {
		if a.ScanAction != "" && a.Applies(appType) {
			out = append(out, a.ScanAction)
		}
	}
	return out
}

// JobModesFor lists the schedule modes that work on appType, in
// registry order (combined not included).
func JobModesFor(appType string) []JobMode {
	var out []JobMode
	for _, a := range actionRegistry {
		if a.JobMode != "" && a.Applies(appType) {
			out = append(out, a.JobMode)
		}
	}
	return out
}

// AgentFunctionRunSummary is the notification choice for a scheduled
// rule's run summary, the one message with every step's totals.
const AgentFunctionRunSummary = "runSummary"

// AgentFunctionForJobMode names the notification choice a schedule
// step's message belongs to: the action's webhook function, so one
// choice covers the action on both rule kinds, or the action's own id
// when it only runs on a schedule. "" for an unknown mode.
func AgentFunctionForJobMode(m JobMode) string {
	a, ok := ActionByJobMode(m)
	if !ok {
		return ""
	}
	if a.WebhookFn != "" {
		return string(a.WebhookFn)
	}
	return a.ID
}

// ValidAgentFunction reports whether v is a notification choice an
// agent can list in Functions: a webhook function, a schedule-only
// action, tag removal on file delete, or the run summary.
func ValidAgentFunction(v string) bool {
	// Tag removal on file delete reports under its own function, which
	// a rule can no longer pick but whose messages are still sent.
	if v == AgentFunctionRunSummary || v == string(WebhookFnFileDeleteClean) || ValidWebhookFunction(WebhookFunction(v)) {
		return true
	}
	for _, a := range actionRegistry {
		if a.JobMode != "" && a.WebhookFn == "" && a.ID == v {
			return true
		}
	}
	return false
}
