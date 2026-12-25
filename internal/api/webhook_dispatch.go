package api

// webhook_dispatch.go — rule dispatch path for the M-Webhook subsystem.
//
// Called from handleWebhookReceive after the token resolves to an
// instance + the body is decoded. Walks Config.WebhookRules filtered
// by (InstanceID match, Enabled, FiresOn(event-type)), runs each
// matched rule's enabled functions in canonical order, and appends a
// WebhookRuleRun summary to the rule's History.
//
// All 10 webhook adapters are wired through real engine paths
// (Tag Audio / Video / DV Details / File Delete / Tag-RG / Recover /
// Discover / Sync / Grab Rename / qBit S/E). The dispatcher's
// `default:` fallback "would fire" stub is now dead-for-valid-Functions
// — kept as defence against tampered configs with unknown function
// names making it past the validator.
//
// Architecture rule: adapters NEVER decide tags themselves. Every tag/RG
// match goes through the engine helpers (engine.MatchReleaseGroup,
// engine.DecideTag, engine.ExtraTagsForFile, engine.FindImportedGrabGroup).
// The bash tagarr_import.sh v1.6.0/v1.6.1 SiC-in-Jurassic regression is
// the cautionary tale — the bash handler reimplemented its own substring
// grep instead of routing through matches_release_group, lost the word-
// boundary anchor, and started matching SIC inside "jurassic". Don't
// repeat the mistake.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

// canonicalFunctionOrder pins the execution order when a rule has
// multiple functions ticked. Mirrors the scheduler's combined-mode
// chain semantics: discovery → recovery → tag → audio → video → DV
// → file-delete → grab-rename → qBit-S/E. Order matters because some
// functions read state others write (Recover backfills releaseGroup
// before TagReleaseGroups runs the matcher).
var canonicalFunctionOrder = []core.WebhookFunction{
	// Recover BEFORE Discover — bash tagarr_import.sh runs recovery
	// (line 951) before the discovery check (line 1086). Discovery
	// uses the (potentially recovered) releaseGroup field. With
	// shared chain-state across adapters, Discover would see Recover's
	// patched value; today each adapter re-decodes the static event
	// payload independently, so Discover sees the ORIGINAL rg until
	// chain-state is wired (TODO). The declared order matches bash
	// regardless so the future fix lands without re-shuffling.
	//
	// Hardlink check goes first: Recover can rename the imported file,
	// and the check stats the path on the event. A rename keeps the
	// inode, but the old path is gone by then.
	core.WebhookFnHardlinkCheck,
	core.WebhookFnRecover,
	core.WebhookFnDiscover,
	core.WebhookFnTagReleaseGroups,
	core.WebhookFnTagAudio,
	core.WebhookFnTagVideo,
	core.WebhookFnTagDvDetail,
	core.WebhookFnSyncToSecondary,
	// Plex label sync runs AFTER every Tag* function has written its
	// changes to Arr — the adapter fetches the item's current tag
	// state with arr.Client.GetItem so it needs the prior functions
	// to have committed first. SyncToSecondary writes to the OTHER
	// Arr, so its placement doesn't matter relative to Plex sync (we
	// always source tags from rule.InstanceID).
	core.WebhookFnPlexLabelSync,
	// WebhookFnFileDeleteClean retired in C7/C8 — per-bucket
	// StripOnFileDelete flags + dispatchFileDeleteCleanup-via-
	// FiresPerBucketStripOnDelete-gate replace it. Adapter still
	// callable for legacy-shaped rules slipping through validation,
	// but the canonical iteration no longer touches it.
	core.WebhookFnGrabRename,
	core.WebhookFnQbitSeTag,
	// QbitCategoryFix runs LAST in the chain because it's defensive
	// only — checking + reconciling the qBit-side category after
	// Sonarr/Radarr's own Import handling. The Arr-side dispatchers
	// (Recover / Tag-RG / Tag-Audio etc.) don't depend on the qBit
	// category being right, and qBit Category Fix doesn't read or
	// write Arr state, so order between siblings doesn't matter —
	// putting it at the tail keeps the chain easy to reason about
	// ("everything else happens first; then we reconcile qBit").
	core.WebhookFnQbitCategoryFix,
	// Stuck downloads last: it reads the queue the import just changed.
	core.WebhookFnStuckReconcile,
}

// functionResult is one (rule × function) outcome. Aggregated into the
// rule's WebhookRuleRun summary.
//
// OK means "the function ran without erroring" — it is true for both
// successful changes AND successful no-ops. The History modal renders
// based on OK; notifications do NOT (see Changed).
//
// Changed means "the function actually altered state" — a tag was
// added/removed, a torrent was renamed, a category was swapped.
// Notifications consume Changed: bash tagarr_import.sh's "Nothing to
// report — skipping Discord notification" pattern (line 1457) is
// implemented as "skip the function from the embed when Changed is
// false". This is the rule "notifications contain only
// actual changes" — no "ran and did nothing" lines pollute the embed.
// History-side tracking still uses OK so the user can debug why a
// rule fired but produced no change.
//
// Summary is the free-form one-liner the History modal renders verbatim
// (e.g. "tagAudio: 2 added; 0 removed"). It is intentionally
// human-readable, not machine-parseable.
//
// Detail is the typed payload consumed by the M-Webhook notification
// embed builders (task #5). Each adapter populates Detail with the
// per-function struct that matches its Function (TagDetail for
// WebhookFnTagReleaseGroups, AudioDetail for WebhookFnTagAudio, etc.).
// The embed builder type-asserts on Function to extract the right
// struct and render plain-language sections like "Sound: TrueHD Atmos
// 7.1" — never re-running engine helpers (project's
// "handler-never-decides-tags" architecture rule). Nil Detail is
// allowed for legacy / unwired call paths; notification builders
// degrade to "no section" rather than crash on a missing payload.
type functionResult struct {
	Function core.WebhookFunction
	OK       bool
	// ItemErrors: the function ran (OK) but some items failed. The run
	// is then "partial", as WebhookRuleRun documents.
	ItemErrors bool
	Changed    bool
	// Warning: nothing changed, but the user should hear about it (an
	// import that was copied instead of hardlinked). Notified like a
	// change; shown as a warning, not as a change, in History.
	Warning bool
	Summary string
	Err     error
	Detail  any
}

// pendingRuleRun pairs a fired rule with its run summary for the batched
// post-dispatch persistence. Collected during the iteration in
// dispatchWebhookRules and written in ONE ConfigStore.Update call
// after all rules for the event have fired — see #3 in the foundation
// review: 5 rules firing on one Download event would otherwise produce
// 5 sequential MarshalIndent + atomic-rename writes. Batching collapses
// it to one disk sync.
type pendingRuleRun struct {
	ruleID string
	run    core.WebhookRuleRun
}

// dispatchWebhookRules walks every rule for the given instance and fires
// the enabled functions whose Connect-event mapping matches the incoming
// event. Returns the number of rules that fired (for the receiver's ack
// payload — useful for debugging from the wizard's "Test event" flow).
//
// Errors inside an adapter do not abort the rest of the rule's chain
// or sibling rules — they're collected per-function in the run summary.
// A rule firing with one function failing produces status="partial";
// every function failing produces "error"; clean run produces "ok".
func (s *Server) dispatchWebhookRules(
	ctx context.Context,
	inst *core.Instance,
	env *connectEventEnvelope,
	body []byte,
	eventID string,
) int {
	if env == nil || env.EventType == "" {
		return 0
	}
	event := core.WebhookConnectEvent(env.EventType)
	// Single config snapshot for the whole receive — every adapter on
	// every fired rule for this event reads the same view. Without
	// this, each adapter would call ConfigStore.Get() independently
	// and a UI mid-fire write could give the dispatcher's iteration
	// loop one shape and the adapter's resolve a different one
	// (instance vanished, bucket disabled, etc.). Pinning here keeps
	// "what the dispatcher saw" and "what the adapter ran on" identical.
	cfg := s.App.Config.Get()

	// Tag-details fetched lazily — once per receive when ANY rule
	// needs it, then shared across all adapters firing on this event.
	// Skips the network round-trip when no rule's enabled functions
	// need the label↔ID map (qBit-only rules don't read tags).
	var (
		tagDetailsByInst = map[string][]arr.TagDetail{}
		tagDetailsErrs   = map[string]error{}
	)

	var pending []pendingRuleRun
	for i := range cfg.WebhookRules {
		rule := cfg.WebhookRules[i]
		if rule.InstanceID != inst.ID || !rule.Enabled {
			continue
		}
		// Skip rules that opted into a per-rule webhook URL (M-per-
		// rule-webhook). Those fire exclusively from their dedicated
		// endpoint at /api/webhooks/rule/{token}. If we still fired
		// them here too, both URLs would trigger the same rule and
		// every event would produce duplicate history entries +
		// duplicate tag-applications. The per-rule receiver is the
		// authoritative path for these rules.
		if rule.HasOwnWebhookURL() {
			continue
		}
		started := time.Now().UTC()
		results, qualified := s.executeWebhookRule(ctx, &rule, cfg, inst, event, env, body, tagDetailsByInst, tagDetailsErrs)
		if !qualified || len(results) == 0 {
			continue
		}
		run := buildWebhookRuleRun(env, body, started, results)
		pending = append(pending, pendingRuleRun{
			ruleID: rule.ID,
			run:    run,
		})
		// Fire M-Webhook notifications after the run is built but
		// before the batched history-persist; the hook reads from
		// a fresh ConfigStore.Get snapshot so it's independent of
		// the in-flight pending slice. Skipped silently when the
		// rule has NotifyOnFire=false (master toggle) — keeping
		// the per-rule loop tight.
		s.fireWebhookNotifications(&rule, inst, env, body, results, run)
	}
	if len(pending) > 0 {
		s.appendWebhookRuleRunsBatch(pending)
		// Attach denormalised outcomes to the logged event so Recent
		// Activity can render the Outcome column without joining
		// per-rule history. Skipped when logging is off or the event
		// never landed in the ring (eventID == "").
		if eventID != "" && s.WebhookLog != nil {
			outcomes := buildEventOutcomes(cfg, pending)
			if len(outcomes) > 0 {
				s.WebhookLog.attachOutcomes(inst.ID, eventID, outcomes)
			}
		}
	}
	return len(pending)
}

// buildEventOutcomes converts the just-built pending RuleRuns into
// WebhookEventOutcome entries for storage on the event itself.
// Rule name lookup uses the config snapshot pinned at dispatch start
// so a mid-event UI rename doesn't show stale names.
func buildEventOutcomes(cfg core.Config, pending []pendingRuleRun) []WebhookEventOutcome {
	if len(pending) == 0 {
		return nil
	}
	nameByID := make(map[string]string, len(cfg.WebhookRules))
	for _, r := range cfg.WebhookRules {
		nameByID[r.ID] = r.Name
	}
	out := make([]WebhookEventOutcome, 0, len(pending))
	for _, p := range pending {
		out = append(out, WebhookEventOutcome{
			RuleID:    p.ruleID,
			RuleName:  nameByID[p.ruleID],
			Status:    p.run.Status,
			Changed:   p.run.Changed,
			Warning:   p.run.Warning,
			Summary:   p.run.Summary,
			StartedAt: p.run.StartedAt,
		})
	}
	return out
}

// executeWebhookRule runs the canonical function-order pipeline against
// a single rule for one Connect event. Returns:
//
//   - results: per-function functionResult entries (canonical order +
//     auto-strip-on-delete + per-bucket-strip-on-delete contributions)
//   - qualified: true when at least one of the rule's gates matched the
//     event (FiresOn / FiresAutoStripOnDelete / FiresPerBucketStripOnDelete).
//     Callers use this to decide whether to append a history entry —
//     qualified=false means "rule didn't apply to this event", skip.
//
// Extracted from dispatchWebhookRules so the per-rule webhook receiver
// (M-per-rule-webhook Slice 2) can reuse the exact same execution
// pipeline for its single-rule path without duplicating the canonical-
// order loop, auto-strip-on-delete invariant, and per-bucket-strip
// logic. Pinning cfg + tagDetails caches at the call site keeps both
// dispatchers reading consistent state across all functions on one event.
func (s *Server) executeWebhookRule(
	ctx context.Context,
	rule *core.WebhookRule,
	cfg core.Config,
	inst *core.Instance,
	event core.WebhookConnectEvent,
	env *connectEventEnvelope,
	body []byte,
	tagDetailsByInst map[string][]arr.TagDetail,
	tagDetailsErrs map[string]error,
) (results []functionResult, qualified bool) {
	// FiresOn covers user-toggleable functions; FiresAutoStripOnDelete
	// covers the automatic Tag-RG strip-on-delete invariant (no user
	// function needed beyond Tag-RG itself); FiresPerBucketStripOnDelete
	// covers the post-C5 per-bucket opt-in model (Audio / Video /
	// DV-detail snapshots with StripOnFileDelete=true) without
	// requiring the legacy WebhookFnFileDeleteClean function. OR-
	// combine so a rule firing for any reason enters the per-rule
	// block.
	firesByFn := rule.FiresOn(event)
	firesAutoStrip := rule.FiresAutoStripOnDelete(event)
	firesPerBucketStrip := rule.FiresPerBucketStripOnDelete(event)
	if !firesByFn && !firesAutoStrip && !firesPerBucketStrip {
		return nil, false
	}
	qualified = true
	// Canonical execution order — iterate canonicalFunctionOrder
	// and execute only the entries the rule actually has, gated
	// on event-applicability per function.
	for _, fn := range canonicalFunctionOrder {
		if !rule.HasFunction(fn) {
			continue
		}
		matches := false
		for _, e := range core.EventsForFunction(fn, rule.AppType) {
			if e == event {
				matches = true
				break
			}
		}
		if !matches {
			continue
		}
		// qBit Category Fix is deferred to a background goroutine so its
		// history-retry + grace-poll (up to ~20s) never block the Connect
		// webhook response. Sonarr/Radarr wait on that response, which
		// serialised per-file imports on a season pack. Schedule it + add
		// a placeholder result so History shows it was queued.
		if fn == core.WebhookFnQbitCategoryFix {
			s.scheduleDeferredCategoryFix(rule, inst, env, body)
			secs := int(s.categoryFixDeferDelay(rule) / time.Second)
			results = append(results, functionResult{
				Function: core.WebhookFnQbitCategoryFix,
				OK:       true,
				Summary:  fmt.Sprintf("scheduled, runs in the background ~%ds after import so it does not delay Sonarr/Radarr", secs),
			})
			continue
		}
		// Deferred too: the losing download must first settle into its
		// stuck state.
		if fn == core.WebhookFnStuckReconcile {
			queued := s.scheduleDeferredStuckReconcile(rule, inst, env, body)
			summary := "already scheduled for this item by an earlier event in the same batch; one sweep covers them all"
			if queued {
				secs := int(stuckReconcileDeferDelay(rule) / time.Second)
				summary = fmt.Sprintf("scheduled, sweeps this item's stuck downloads in the background ~%ds after import so it does not delay Sonarr/Radarr", secs)
			}
			results = append(results, functionResult{
				Function: core.WebhookFnStuckReconcile,
				OK:       true,
				Summary:  summary,
			})
			continue
		}
		// Fetch tag-details on first auto-tag function we see.
		// Cached per-instance keyed by inst.ID — different webhook
		// rules on the same Arr share one lookup. Errors are stored
		// too so a failing fetch doesn't retry per rule.
		tagDetails, tagErr := s.tagDetailsFor(ctx, inst, tagDetailsByInst, tagDetailsErrs)
		res := s.dispatchWebhookFunction(ctx, rule, cfg, tagDetails, tagErr, fn, env, body)
		results = append(results, res)
	}
	// Per-bucket strip-on-delete: triggers dispatchFileDeleteCleanup
	// for rules opting in via Audio/Video/DV snapshot StripOnFileDelete
	// flags rather than the legacy WebhookFnFileDeleteClean function
	// (C6 of the M-webhook delete-semantics refactor). Skipped when
	// the rule still carries the legacy function — the function-loop
	// above already routed through the same dispatcher on that path,
	// and the legacy bridge in buildFileDeleteManagedSet covers
	// non-flagged buckets. Without this skip, post-C5-migration would
	// be fine but legacy-shape rules (pre-migration or hand-rolled)
	// would double-fire the strip.
	if firesPerBucketStrip && !rule.HasFunction(core.WebhookFnFileDeleteClean) {
		tagDetails, tagErr := s.tagDetailsFor(ctx, inst, tagDetailsByInst, tagDetailsErrs)
		var res functionResult
		if tagErr != nil {
			res = functionResult{
				Function: core.WebhookFnFileDeleteClean,
				OK:       false,
				Summary:  "list tags",
				Err:      tagErr,
			}
		} else {
			res = s.dispatchFileDeleteCleanup(ctx, rule, cfg, tagDetails, env, body)
		}
		results = append(results, res)
	}
	// Auto-strip-on-delete: enforces the Tag-RG invariant on file-
	// delete events. Runs AFTER the user-function loop so any user-
	// ticked FileDeleteClean cleanup of Audio/Video/DV tags fires
	// first; auto-strip then handles the RG/filter-only strip in the
	// same dispatch. Mirror to secondary is built into the dispatcher
	// (gated on rule.HasFunction(SyncToSecondary)).
	if firesAutoStrip {
		tagDetails, tagErr := s.tagDetailsFor(ctx, inst, tagDetailsByInst, tagDetailsErrs)
		var res functionResult
		if tagErr != nil {
			res = functionResult{
				Function: webhookFnAutoStripTagRgOnDelete,
				OK:       false,
				Summary:  "list tags",
				Err:      tagErr,
			}
		} else {
			res = s.dispatchAutoStripTagRgOnDelete(ctx, rule, cfg, tagDetails, env, body)
		}
		results = append(results, res)
	}
	return results, qualified
}

// dispatchSingleWebhookRule fires one specific rule for one Connect
// event — the per-rule receive path. Same execution pipeline as the
// instance dispatcher (canonical function order + auto-strip + per-
// bucket strip) but constrained to a single rule. Used by the per-
// rule webhook endpoint at /api/webhooks/rule/{ruleToken}.
//
// Returns 0 (rule didn't qualify on this event-type) or 1 (rule
// fired + history entry appended). Mirrors dispatchWebhookRules's
// return convention so callers handle both paths the same way.
func (s *Server) dispatchSingleWebhookRule(
	ctx context.Context,
	inst *core.Instance,
	rule *core.WebhookRule,
	env *connectEventEnvelope,
	body []byte,
	eventID string,
) int {
	if env == nil || env.EventType == "" || rule == nil || !rule.Enabled {
		return 0
	}
	event := core.WebhookConnectEvent(env.EventType)
	cfg := s.App.Config.Get()
	// Single-rule path doesn't need a per-instance tag-details cache
	// — there's only one rule firing — but we use the same map shape
	// so executeWebhookRule's signature stays identical across paths.
	tagDetailsByInst := map[string][]arr.TagDetail{}
	tagDetailsErrs := map[string]error{}

	started := time.Now().UTC()
	results, qualified := s.executeWebhookRule(ctx, rule, cfg, inst, event, env, body, tagDetailsByInst, tagDetailsErrs)
	if !qualified || len(results) == 0 {
		return 0
	}
	run := buildWebhookRuleRun(env, body, started, results)
	// Fire notifications BEFORE the history-persist write so async-
	// capable providers (Discord/Gotify/NTFY) aren't gated by the
	// disk I/O of appendWebhookRuleRunsBatch's atomic Config.Update.
	// Mirrors the ordering in dispatchWebhookRules.
	s.fireWebhookNotifications(rule, inst, env, body, results, run)
	pending := []pendingRuleRun{{
		ruleID: rule.ID,
		run:    run,
	}}
	s.appendWebhookRuleRunsBatch(pending)
	// Attach outcome to the logged event (same pattern as
	// dispatchWebhookRules — Recent Activity table reads from
	// event.Outcomes without joining per-rule history).
	if eventID != "" && s.WebhookLog != nil {
		outcomes := buildEventOutcomes(cfg, pending)
		if len(outcomes) > 0 {
			s.WebhookLog.attachOutcomes(inst.ID, eventID, outcomes)
		}
	}
	return 1
}

// dispatchWebhookFunction is the per-function adapter dispatcher. Each
// case routes to a real engine + arr.Client path via the per-function
// helpers in webhook_adapters.go. Functions not yet wired fall through
// to the would-fire stub — the dispatcher loop can still exercise
// canonical-order + history persistence against partial coverage.
//
// cfg + tagDetails are pinned at the receive boundary (see
// dispatchWebhookRules) and shared across every adapter on every fired
// rule for this one event. tagDetailsErr is non-nil when the upstream
// fetch failed — auto-tag adapters surface this via OK=false instead
// of attempting to operate on an empty label↔ID map.
//
// All canonical webhook functions are wired (see canonicalFunctionOrder
// for execution-order; switch arms map function constant → adapter).
// dispatchFileDeleteCleanup is reachable from the per-bucket strip-
// on-delete after-loop block in dispatchWebhookRules (C6), not from
// this switch — the legacy WebhookFnFileDeleteClean function is no
// longer in canonicalFunctionOrder (C7/C8) so the switch arm was
// removed as unreachable. The C5 migration converts any rule still
// listing the legacy function on first Load.
func (s *Server) dispatchWebhookFunction(
	ctx context.Context,
	rule *core.WebhookRule,
	cfg core.Config,
	tagDetails []arr.TagDetail,
	tagDetailsErr error,
	fn core.WebhookFunction,
	env *connectEventEnvelope,
	body []byte,
) functionResult {
	if bound, ok := webhookRunners[fn]; ok {
		if bound.needsTagDetails {
			if r, blocked := requireTagDetails(fn, tagDetailsErr); blocked {
				return r
			}
		}
		return bound.run(s, ctx, rule, cfg, tagDetails, env, body)
	}
	return functionResult{
		Function: fn,
		OK:       true,
		Summary:  fmt.Sprintf("would fire %s on %s/%s (adapter not yet wired)", fn, rule.AppType, env.EventType),
	}
}

// webhookRunner is one webhook function's adapter. needsTagDetails
// marks adapters that read or write tags on the rule's own instance:
// they are skipped with an error when the tag list could not be read.
type webhookRunner struct {
	needsTagDetails bool
	run             func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, tagDetails []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult
}

// webhookRunners binds every registry WebhookFn to its adapter.
// TestActionRegistry_Bindings checks that the keys match the registry.
var webhookRunners = map[core.WebhookFunction]webhookRunner{
	core.WebhookFnTagAudio: {needsTagDetails: true, run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, td []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchTagAudio(ctx, rule, cfg, td, env, body)
	}},
	core.WebhookFnTagVideo: {needsTagDetails: true, run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, td []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchTagVideo(ctx, rule, cfg, td, env, body)
	}},
	core.WebhookFnTagDvDetail: {needsTagDetails: true, run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, td []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchTagDvDetail(ctx, rule, cfg, td, env, body)
	}},
	core.WebhookFnTagReleaseGroups: {needsTagDetails: true, run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, td []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchTagReleaseGroups(ctx, rule, cfg, td, env, body)
	}},
	// Recover patches the file's releaseGroup and may trigger a rename;
	// it does not touch tags.
	core.WebhookFnRecover: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchRecover(ctx, rule, cfg, env, body)
	}},
	// Discover writes release groups to config, not Arr tags.
	core.WebhookFnDiscover: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchDiscover(ctx, rule, cfg, env, body)
	}},
	// Sync writes to the SECONDARY instance's tags, so the primary's
	// tag list is the wrong one; the adapter reads the secondary's.
	core.WebhookFnSyncToSecondary: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchSyncToSecondary(ctx, rule, cfg, env, body)
	}},
	// Grab Rename, qBit S/E and qBit category fix work on qBit.
	core.WebhookFnGrabRename: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchGrabRename(ctx, rule, cfg, env, body)
	}},
	core.WebhookFnQbitSeTag: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchQbitSeTag(ctx, rule, cfg, env, body)
	}},
	core.WebhookFnQbitCategoryFix: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchQbitCategoryFix(ctx, rule, cfg, env, body)
	}},
	// Hardlink check reads the imported file and the download; no tags.
	core.WebhookFnHardlinkCheck: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchHardlinkCheck(ctx, rule, cfg, env, body)
	}},
	// Normally deferred by executeWebhookRule.
	core.WebhookFnStuckReconcile: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchStuckReconcile(ctx, rule, cfg, env, body)
	}},
	// Plex label sync reads the item's tags after the other functions
	// in this chain ran; the adapter re-reads the item itself.
	core.WebhookFnPlexLabelSync: {run: func(s *Server, ctx context.Context, rule *core.WebhookRule, cfg core.Config, _ []arr.TagDetail, env *connectEventEnvelope, body []byte) functionResult {
		return s.dispatchPlexLabelSync(ctx, rule, cfg, env, body)
	}},
}

// requireTagDetails is the per-adapter short-circuit when the upstream
// tag-details fetch failed for this rule's instance. Adapters that
// need the label↔ID map call this first; non-tag adapters (Grab
// Rename / qBit S/E / Recover-only-history-walk) skip it. Returns
// blocked=true with a populated functionResult when the caller
// should return immediately.
func requireTagDetails(fn core.WebhookFunction, tagDetailsErr error) (functionResult, bool) {
	if tagDetailsErr == nil {
		return functionResult{}, false
	}
	return functionResult{Function: fn, OK: false, Summary: "list tags", Err: tagDetailsErr}, true
}

// tagDetailsFor lazily fetches the Arr tag-details list for an instance
// + caches per-receive. Adapters that need the label↔ID map all read
// the SAME slice (and the same error if the fetch failed) so a multi-
// function rule on a Download event makes one network call total
// regardless of how many auto-tag functions it has enabled.
//
// The cache is per-receive (lives in two maps owned by the caller's
// dispatch frame). Across receives the maps are fresh — rolling tag
// changes between fires are picked up next time.
func (s *Server) tagDetailsFor(
	ctx context.Context,
	inst *core.Instance,
	cache map[string][]arr.TagDetail,
	errCache map[string]error,
) ([]arr.TagDetail, error) {
	if cached, ok := cache[inst.ID]; ok {
		return cached, errCache[inst.ID]
	}
	if cachedErr, ok := errCache[inst.ID]; ok {
		return nil, cachedErr
	}
	client := s.arrClientFor(inst)
	td, err := client.ListTagDetails(ctx)
	if err != nil {
		errCache[inst.ID] = err
		return nil, err
	}
	cache[inst.ID] = td
	return td, nil
}

// buildWebhookRuleRun aggregates the per-function results into the
// rolling-history entry. Status semantics:
//   - "ok"      every function succeeded
//   - "partial" at least one function succeeded AND at least one failed
//   - "error"   every function failed
func buildWebhookRuleRun(env *connectEventEnvelope, body []byte, started time.Time, results []functionResult) core.WebhookRuleRun {
	var okCount, errCount int
	changed, warning, itemErrors := false, false, false
	parts := make([]string, 0, len(results))
	for _, r := range results {
		if r.OK {
			okCount++
			itemErrors = itemErrors || r.ItemErrors
		} else {
			errCount++
		}
		// Changed=true means an adapter actually modified state — at
		// least one tag added/removed, one rename applied, one S/E tag
		// pushed to qBit, etc. Aggregates to the rule-level flag so the
		// Recent Activity / Rule History "Made changes" filter can
		// hide rule fires that produced no diff. Skipped functions and
		// no-op success (e.g. "tag already correct") keep Changed=false.
		if r.Changed {
			changed = true
		}
		if r.Warning {
			warning = true
		}
		// Prefix non-OK summaries with "error: " so the frontend's
		// per-function status classifier (parseRuleRunSummary +
		// webhookFnResultStatus in app.js) can colour error rows red
		// regardless of which operation phrase the adapter emitted
		// ("instance vanished", "qbit GetTorrent", "DV tools not
		// configured", etc. don't share a "failed/error" keyword on
		// their own). Single source of truth for the assembly format.
		switch {
		case r.Err != nil:
			parts = append(parts, fmt.Sprintf("%s: error: %v", r.Function, r.Err))
		case !r.OK:
			parts = append(parts, fmt.Sprintf("%s: error: %s", r.Function, r.Summary))
		default:
			parts = append(parts, fmt.Sprintf("%s: %s", r.Function, r.Summary))
		}
	}
	status := "ok"
	switch {
	case okCount == 0 && errCount > 0:
		status = "error"
	case errCount > 0, itemErrors:
		status = "partial"
	}
	title, ctxStr := summariseEvent(env)
	releaseTitle, filePath := extractReleaseAndFilePath(body)
	return core.WebhookRuleRun{
		StartedAt:    started,
		DurationMs:   time.Since(started).Milliseconds(),
		Status:       status,
		EventType:    env.EventType,
		ItemTitle:    title,
		ItemContext:  ctxStr,
		ReleaseTitle: releaseTitle,
		FilePath:     filePath,
		Summary:      strings.Join(parts, "; "),
		Changed:      changed,
		Warning:      warning,
	}
}

// extractReleaseAndFilePath pulls the indexer release-title +
// post-import file path from the raw Connect-event body. Defensive:
// every field absence is fine — empty strings render as "—" in the
// History modal. Used by buildWebhookRuleRun so the user can see
// grab-name vs import-name without cross-referencing Recent activity.
//
// Field-source map (matches Sonarr + Radarr Connect schemas):
//   Grab event:           release.releaseTitle  → ReleaseTitle (no FilePath yet)
//   Download event:       movieFile.sceneName / episodeFile.sceneName  → ReleaseTitle (when present)
//                         movieFile.relativePath / episodeFile.relativePath → FilePath
//   MovieFileDelete /
//   EpisodeFileDelete:    movieFile.relativePath / episodeFile.relativePath → FilePath
//                         (no ReleaseTitle on delete events — the indexer
//                         release-title isn't carried in deletion payloads)
func extractReleaseAndFilePath(body []byte) (releaseTitle, filePath string) {
	if len(body) == 0 {
		return "", ""
	}
	var probe struct {
		Release *struct {
			ReleaseTitle string `json:"releaseTitle"`
		} `json:"release,omitempty"`
		MovieFile *struct {
			RelativePath string `json:"relativePath"`
			SceneName    string `json:"sceneName"`
		} `json:"movieFile,omitempty"`
		EpisodeFile *struct {
			RelativePath string `json:"relativePath"`
			SceneName    string `json:"sceneName"`
		} `json:"episodeFile,omitempty"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return "", ""
	}
	if probe.Release != nil {
		releaseTitle = strings.TrimSpace(probe.Release.ReleaseTitle)
	}
	if probe.MovieFile != nil {
		filePath = strings.TrimSpace(probe.MovieFile.RelativePath)
		if releaseTitle == "" {
			releaseTitle = strings.TrimSpace(probe.MovieFile.SceneName)
		}
	}
	if probe.EpisodeFile != nil {
		if filePath == "" {
			filePath = strings.TrimSpace(probe.EpisodeFile.RelativePath)
		}
		if releaseTitle == "" {
			releaseTitle = strings.TrimSpace(probe.EpisodeFile.SceneName)
		}
	}
	return releaseTitle, filePath
}

// appendWebhookRuleRunsBatch pushes the collected runs onto each rule's
// rolling history in ONE ConfigStore.Update — important because chatty
// Connect feeds (whole-season Sonarr packs trigger 24-episode events)
// can fire many rules per receive, and per-rule Update calls would mean
// per-rule disk syncs.
//
// Trimming follows the scheduler's append-then-drop-oldest pattern
// (scheduler.go:317-320) — newer runs go to the tail, oldest pruned
// from the head. We do NOT sort: time.Now().UTC() inside one receiver
// goroutine is monotonic, so insertion order IS chronological. A
// previous version sorted-then-truncated which silently drops the
// just-appended run when StartedAt ties an existing entry.
//
// Save failures are logged to stderr (matching the same fallback
// pattern Config.Load uses) and the receive ack still returns 200 —
// Connect retries would just push the same event again, no point.
func (s *Server) appendWebhookRuleRunsBatch(pending []pendingRuleRun) {
	if len(pending) == 0 {
		return
	}
	// Group runs by ruleID so one rule firing twice in the same batch
	// (only possible via future fan-out — not today, but defensive)
	// gets both runs appended in chronological order.
	byRule := make(map[string][]core.WebhookRuleRun, len(pending))
	order := make([]string, 0, len(pending))
	for _, p := range pending {
		if _, exists := byRule[p.ruleID]; !exists {
			order = append(order, p.ruleID)
		}
		byRule[p.ruleID] = append(byRule[p.ruleID], p.run)
	}
	err := s.App.Config.Update(func(c *core.Config) {
		for _, ruleID := range order {
			for i := range c.WebhookRules {
				if c.WebhookRules[i].ID != ruleID {
					continue
				}
				c.WebhookRules[i].History = append(c.WebhookRules[i].History, byRule[ruleID]...)
				if len(c.WebhookRules[i].History) > core.MaxInMemoryHistory {
					excess := len(c.WebhookRules[i].History) - core.MaxInMemoryHistory
					c.WebhookRules[i].History = c.WebhookRules[i].History[excess:]
				}
				break
			}
		}
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolvarr: webhook rule history persist failed: %v\n", err)
	}
}
