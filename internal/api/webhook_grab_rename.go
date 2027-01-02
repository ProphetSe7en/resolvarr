package api

// webhook_grab_rename.go — Grab Rename adapter for the M-Webhook
// dispatcher. Fires on Connect Grab events and renames the qBit
// torrent display name to a parser-friendly form so Radarr/Sonarr's
// import-time scoring sees the full indexer release-title (with all
// CF-relevant tokens) rather than the tracker-stripped torrent name.
//
// Architectural rule 1 (engine-only decisions): every token-match
// goes through engine.* helpers (DiffMissingMovieVersions /
// DiffMissingSources / DiffMissingAudio / MatchCustomTokens /
// IsSceneNamingPattern / IsKnownSceneGroup / ParseReleaseGroupFromFilename
// / ParseReleaseGroupTolerant / NormalizeRgSegment). NO inline
// substring/regex matching in this file.
//
// Architectural rule 2 (single-item scope): one Grab event = one
// torrent. GetTorrent + RenameTorrent are O(1) round-trips against
// qBit. NEVER walk all torrents, NEVER fan out across the qBit
// library.
//
// Rename target: the torrent name (default), the episode files inside
// a Sonarr season pack ("file"), or both ("both", Sonarr only).

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
	"resolvarr/internal/qbit"
)

// grabEventPayload — Connect Grab event shape. Sonarr/Radarr both POST
// a `release` block; Sonarr also includes `episodes[]` and `series`
// where Radarr has `movie`. The adapter reads release.releaseTitle +
// release.releaseGroup + downloadId; movie/series IDs are unused
// (rename is qBit-side only — Arr-side IDs aren't needed).
type grabEventPayload struct {
	Release struct {
		ReleaseTitle string `json:"releaseTitle"`
		ReleaseGroup string `json:"releaseGroup"`
		Indexer      string `json:"indexer,omitempty"`
		Size         int64  `json:"size,omitempty"`
	} `json:"release"`
	DownloadID     string `json:"downloadId,omitempty"`
	DownloadClient string `json:"downloadClient,omitempty"`
	// DownloadClientType is the Arr's implementation name for the
	// client ("qBittorrent", "SABnzbd", ...). See nonQbitClientSkip.
	DownloadClientType string `json:"downloadClientType,omitempty"`

	// Movie carried for log-context (Radarr Grab).
	Movie *struct {
		ID    int    `json:"id"`
		Title string `json:"title"`
		Year  int    `json:"year,omitempty"`
	} `json:"movie,omitempty"`

	// Series + Episodes (Sonarr Grab). Episodes is the per-grab
	// episode list — single-element for one episode, multi-element
	// for multi-ep releases (S01E05E06) or season packs (Sonarr emits
	// each episode's id/numbers). The qBit S/E tag adapter consumes
	// Episodes; Grab Rename ignores them.
	Series *struct {
		ID    int    `json:"id"`
		Title string `json:"title"`
	} `json:"series,omitempty"`
	Episodes []struct {
		ID            int `json:"id"`
		EpisodeNumber int `json:"episodeNumber"`
		SeasonNumber  int `json:"seasonNumber"`
	} `json:"episodes,omitempty"`
}

// nonQbitClientSkip reports whether an event came from a download
// client other than qBittorrent, returning a skip summary when it did.
// qBit functions look the release's hash up in qBit and retry for
// several seconds before giving up; Connect waits for our response, so
// on a Usenet grab that retry loop stalled Sonarr/Radarr for nothing.
// An empty type (older Arr versions don't send it) is not a skip, so
// those setups keep the previous behaviour.
func nonQbitClientSkip(clientType string) (string, bool) {
	t := strings.TrimSpace(clientType)
	if t == "" || strings.Contains(strings.ToLower(t), "qbittorrent") {
		return "", false
	}
	return fmt.Sprintf("skipped (downloaded with %s, not qBittorrent)", t), true
}

// dispatchGrabRename runs the single-torrent rename flow on Connect
// Grab events. Idempotent (qBit returns 200 on no-op rename; we
// pre-check by computing target via NormalizeRgSegment + skipping
// when current == target).
//
// Trigger model: at least one enabled trigger must yield a diff
// between current torrent name and grab title (or TriggerAlways=true)
// for rename to fire. Triggers are OR'd; a single matching trigger
// is enough.
//
// Returns OK=true with descriptive summary on every clean path
// (skip-due-to-* / rename-applied). OK=false only on actual failures
// (qBit unreachable, malformed payload, missing qBit-instance config).
func (s *Server) dispatchGrabRename(
	ctx context.Context,
	rule *core.WebhookRule,
	cfg core.Config,
	env *connectEventEnvelope,
	body []byte,
) functionResult {
	if env.EventType != string(core.WebhookEventGrab) {
		return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: "skipped (not a Grab event)"}
	}
	if rule.GrabRename == nil {
		return functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "rule has GrabRename function but no criteria struct"}
	}
	criteria := rule.GrabRename

	// RenameTarget gate: the save-time validator refuses targets a rule
	// cannot use, this guards older configs on disk. Empty means
	// "torrent". Anything else stops BEFORE any qBit call.
	renameTarget := strings.TrimSpace(criteria.RenameTarget)
	if renameTarget == "" {
		renameTarget = core.GrabRenameTargetTorrent
	}
	// "file" renames each episode file inside the torrent, "both" renames
	// the torrent and, for a season pack, the episode files inside too.
	// Both are wired for Sonarr only: Sonarr scores a pack by each file's
	// own name. Radarr has the torrent name only.
	isSonarr := strings.EqualFold(rule.AppType, "sonarr")
	filesMode := renameTarget == core.GrabRenameTargetFile && isSonarr
	bothMode := renameTarget == core.GrabRenameTargetBoth && isSonarr
	if renameTarget != core.GrabRenameTargetTorrent && !filesMode && !bothMode {
		return functionResult{
			Function: core.WebhookFnGrabRename, OK: false,
			Summary: fmt.Sprintf("rename target %q not supported (use 'torrent', or 'file' or 'both' on a Sonarr rule)", renameTarget),
		}
	}

	var payload grabEventPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "decode payload failed", Err: err}
	}

	grabTitle := strings.TrimSpace(payload.Release.ReleaseTitle)
	if grabTitle == "" {
		return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: "skipped (no release.releaseTitle on event)"}
	}
	if msg, skip := nonQbitClientSkip(payload.DownloadClientType); skip {
		return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: msg}
	}
	hash := strings.TrimSpace(payload.DownloadID)
	if hash == "" {
		return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: "skipped (no downloadId on event; manual grab?)"}
	}

	// Resolve releaseGroup. ResolveReleaseGroup trusts Arr's pre-parsed
	// release.releaseGroup by default, but overrides it with the name's
	// trailing "-RG" when Arr's value is an obvious mis-parse: empty
	// (Rango/Matilda — parser bombed on " - <RG>"), or the leading
	// non-Latin bracket Radarr took as the group ("<non-Latin>"), or non-ASCII
	// garbage. A normal ASCII group that matches the name is kept.
	rg := engine.ResolveReleaseGroup(payload.Release.ReleaseGroup, grabTitle)

	// Group blocklist — never rename for these RG names. Case-insensitive.
	if rg != "" {
		rgLower := strings.ToLower(rg)
		for _, blocked := range criteria.GroupBlocklist {
			if strings.ToLower(strings.TrimSpace(blocked)) == rgLower {
				return functionResult{
					Function: core.WebhookFnGrabRename, OK: true,
					Summary: fmt.Sprintf("skipped (release group %q is on the blocklist)", rg),
				}
			}
		}
	}

	// Resolve qBit instance.
	qbitInst := findQbitInstanceByID(cfg, criteria.QbitInstanceID)
	if qbitInst == nil {
		return functionResult{
			Function: core.WebhookFnGrabRename, OK: false,
			Summary: fmt.Sprintf("qbit instance %q not found in config", criteria.QbitInstanceID),
		}
	}
	client, err := qbit.New(qbit.Config{
		URL:          qbitInst.URL,
		Username:     qbitInst.Username,
		Password:     qbitInst.Password,
		TrustedCerts: qbitInst.TrustedCerts,
	})
	if err != nil {
		return functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "qbit client init", Err: err}
	}

	// Fetch current torrent. qBit may not have indexed yet (race with
	// /torrents/add). Mirror bash's retry-with-backoff (line 217-225).
	current, found, err := waitForTorrent(ctx, client, hash)
	if err != nil {
		return functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "qbit GetTorrent", Err: err}
	}
	if !found {
		return functionResult{
			Function: core.WebhookFnGrabRename, OK: true,
			Summary: fmt.Sprintf("skipped (torrent hash %s not in qbit after retries; already removed?)", hash),
		}
	}
	// Season-pack files mode (Sonarr): rename each episode file inside
	// the torrent. The torrent must exist (waitForTorrent above confirmed
	// it); the per-file work runs off ListTorrentFiles, not the name.
	if filesMode {
		return s.dispatchGrabRenameFiles(ctx, client, hash, grabTitle, rg, criteria, qbitInst.Name)
	}

	tr := s.grabRenameTorrentName(ctx, cfg, rule, &payload, client, hash, current.Name, grabTitle, rg, criteria, qbitInst.Name)
	if !bothMode || !tr.OK {
		return tr
	}
	// "both": the torrent name is done; a season pack also gets its
	// episode files renamed. A single episode keeps its file name, the
	// torrent name is enough for Sonarr there.
	files, err := client.ListTorrentFiles(ctx, hash)
	if err != nil {
		return combineGrabRename(tr, functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "qbit list files", Err: err}, 0, 0)
	}
	if countEpisodeFiles(files) < 2 {
		return tr
	}
	fr, n, failed := s.renameEpisodeFiles(ctx, client, hash, files, grabTitle, rg, criteria, qbitInst.Name)
	return combineGrabRename(tr, fr, n, failed)
}

// grabRenameTorrentName runs the triggers on the torrent name and
// renames the torrent in qBit when one of them fires.
func (s *Server) grabRenameTorrentName(ctx context.Context, cfg core.Config, rule *core.WebhookRule, payload *grabEventPayload, client *qbit.Client, hash, currentName, grabTitle, rg string, criteria *core.GrabRenameCriteria, qbitInstName string) functionResult {

	// Trigger evaluation — collect reasons; rename fires when ≥1 trigger
	// has a diff (or TriggerAlways=true). No early "already equals grab"
	// skip: the final target-vs-current check below covers the no-op case,
	// and a malformed name equal to a malformed grab still needs cleanup.
	reasons := evaluateGrabRenameTriggers(currentName, grabTitle, rg, criteria)
	if criteria.TriggerAlways && len(reasons) == 0 {
		reasons = append(reasons, "always-rename")
	}
	if len(reasons) == 0 && !criteria.TriggerOnTitleMismatch {
		return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: "skipped (no enabled trigger detected a diff)"}
	}

	// Base selection. A token-preservation trigger or Always-rename means
	// "use the indexer release name" (the display lost tokens, or the user
	// always wants the release name) → base = grab. Otherwise only the
	// Bad-naming trigger fired (the display has garbage but its tokens are
	// intact) → clean the display in place.
	base := currentName
	if reasonsNeedGrabBase(reasons) {
		base = grabTitle
	}
	target := currentName
	if len(reasons) > 0 {
		// Target = the chosen base, rg-segment normalised then cleaned. The
		// cleanups (strip leading non-Latin bracket, collapse dup-year) run on
		// EVERY path and are no-ops on clean names, so no trigger or
		// Always-rename combination can leave or reintroduce garbage, and a
		// correctly-named release is never altered. The file-extension strip is
		// deliberately NOT in this always-on set: it runs only when the user
		// enabled the file-extension trigger, so other triggers can't silently
		// drop a trailing ".mkv".
		targetRG := engine.ResolveReleaseGroup(payload.Release.ReleaseGroup, base)
		target = engine.CleanReleaseName(engine.NormalizeRgSegment(base, targetRG))
		if criteria.TriggerOnFileExtension {
			target = engine.StripFileExtension(target)
		}
	}
	// Title fix runs last, on the name the other triggers produced, so
	// their tokens are kept and only the title part changes.
	titleCheckErr := ""
	if criteria.TriggerOnTitleMismatch {
		fixed, reason, errMsg := s.grabRenameTitleFix(ctx, cfg, rule, payload, target)
		if fixed != "" {
			target = fixed
			reasons = append(reasons, reason)
		}
		titleCheckErr = errMsg
	}
	if len(reasons) == 0 {
		if titleCheckErr != "" {
			return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: "skipped (title check failed: " + titleCheckErr + ")"}
		}
		return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: "skipped (no enabled trigger detected a diff)"}
	}
	if target == currentName {
		return functionResult{
			Function: core.WebhookFnGrabRename, OK: true,
			Summary: fmt.Sprintf("skipped (target equals current after normalisation; from=%q; triggers fired: %s)", currentName, strings.Join(reasons, ", ")),
		}
	}

	// Apply rename.
	if err := client.RenameTorrent(ctx, hash, target); err != nil {
		return functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "qbit rename", Err: err}
	}
	// Summary includes both from + to so the History modal shows the
	// exact comparison qBit returned — no need to query qBit live to
	// understand why a given rename fired. Per-trigger diagnostics
	// (parser output, missing tokens) live inside reasons[].
	groupRecovered, tokensRecovered, nameCleanup := summariseGrabRenameRecovery(reasons, rg)
	return functionResult{
		Function: core.WebhookFnGrabRename, OK: true, Changed: true,
		Summary: fmt.Sprintf("renamed %q → %q (triggers: %s)", currentName, target, strings.Join(reasons, ", ")),
		Detail: GrabRenameDetail{
			From:            currentName,
			To:              target,
			Triggers:        reasons,
			QbitInstance:    qbitInstName,
			GroupRecovered:  groupRecovered,
			TokensRecovered: tokensRecovered,
			NameCleanup:     nameCleanup,
			CleanedInPlace:  base == currentName,
		},
	}
}

// grabRenameTitleFix returns a name for the grabbed torrent whose title
// part the Arr ties to the movie or series it grabbed for, or "" when
// name already matches or no such name is found. The Arr's parser
// decides; see suggestMatchingName. errMsg is set when the Arr could
// not be asked, so the skip says why.
func (s *Server) grabRenameTitleFix(ctx context.Context, cfg core.Config, rule *core.WebhookRule, payload *grabEventPayload, name string) (fixed, reason, errMsg string) {
	inst := findInstanceByID(cfg, rule.InstanceID)
	if inst == nil {
		return "", "", "instance not found"
	}
	itemID := 0
	if payload.Movie != nil {
		itemID = payload.Movie.ID
	}
	if payload.Series != nil {
		itemID = payload.Series.ID
	}
	res := suggestMatchingName(ctx, s.arrClientFor(inst), strings.ToLower(rule.AppType), itemID, name)
	switch res.Outcome {
	case titleFixFound:
		if res.YearFixed {
			return res.Suggested, fmt.Sprintf("title-mismatch (read as %q, year from Radarr)", res.ParsedTitle), ""
		}
		return res.Suggested, fmt.Sprintf("title-mismatch (read as %q)", res.ParsedTitle), ""
	case titleFixArrError:
		return "", "", res.Err
	}
	return "", "", ""
}

// summariseGrabRenameRecovery turns the engine's raw trigger labels
// into the user-friendly GroupRecovered + TokensRecovered split bash
// tagarr_import.sh surfaces in its embed. Pure string parsing — no
// engine state needed beyond the rg token already on hand.
//
// Mapping rules:
//
//   - "missing-release-group …"  → GroupRecovered = rg
//   - "movie-version: A/B/C"     → TokensRecovered += A, B, C
//   - "source: WEB-DL"           → TokensRecovered += WEB-DL
//   - "audio: TrueHD/Atmos"      → TokensRecovered += TrueHD, Atmos
//   - "scene-stripped …"         → TokensRecovered += "scene"
//   - "custom: Label1/Label2"    → TokensRecovered += Label1, Label2
//   - "always-rename"            → no recovery semantics (rename
//     fired without any specific trigger detecting a diff)
//
// Deduplicates token list — multiple triggers can surface the same
// token in pathological configs and the embed should show it once.
var yearMismatchReasonRE = regexp.MustCompile(`torrent (\d{4}), release (\d{4})`)

func summariseGrabRenameRecovery(reasons []string, rg string) (groupRecovered string, tokensRecovered []string, nameCleanup []string) {
	seen := map[string]bool{}
	appendToken := func(tok string) {
		t := strings.TrimSpace(tok)
		if t == "" || seen[t] {
			return
		}
		seen[t] = true
		tokensRecovered = append(tokensRecovered, t)
	}
	seenClean := map[string]bool{}
	appendCleanup := func(label string) {
		if seenClean[label] {
			return
		}
		seenClean[label] = true
		nameCleanup = append(nameCleanup, label)
	}
	for _, raw := range reasons {
		r := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(r, "missing-release-group"):
			if groupRecovered == "" {
				groupRecovered = strings.TrimSpace(rg)
			}
		case strings.HasPrefix(r, "foreign-bracket-prefix"):
			// Not a "recovered group" — the group was fine in the grab;
			// the rename stops Radarr mis-reading the leading bracket.
			appendCleanup("foreign bracket prefix")
		case strings.HasPrefix(r, "duplicate-year"):
			appendCleanup("duplicate year")
		case strings.HasPrefix(r, "file-extension"):
			appendCleanup("file extension")
		case strings.HasPrefix(r, "title-mismatch") && strings.Contains(r, "year from Radarr"):
			appendCleanup("year set from Radarr")
		case strings.HasPrefix(r, "title-mismatch"):
			appendCleanup("title swapped")
		case strings.HasPrefix(r, "year-mismatch"):
			// "year-mismatch (torrent 1989, release 1988)" → "year 1989 → 1988"
			label := "year"
			if m := yearMismatchReasonRE.FindStringSubmatch(r); m != nil {
				label = "year " + m[1] + " → " + m[2]
			}
			appendCleanup(label)
		case strings.HasPrefix(r, "movie-version: "):
			for _, t := range strings.Split(strings.TrimPrefix(r, "movie-version: "), "/") {
				appendToken(t)
			}
		case strings.HasPrefix(r, "source: "):
			for _, t := range strings.Split(strings.TrimPrefix(r, "source: "), "/") {
				appendToken(t)
			}
		case strings.HasPrefix(r, "audio: "):
			for _, t := range strings.Split(strings.TrimPrefix(r, "audio: "), "/") {
				appendToken(t)
			}
		case strings.HasPrefix(r, "hdr: "):
			for _, t := range strings.Split(strings.TrimPrefix(r, "hdr: "), "/") {
				appendToken(t)
			}
		case strings.HasPrefix(r, "language: "):
			for _, t := range strings.Split(strings.TrimPrefix(r, "language: "), "/") {
				appendToken(t)
			}
		case strings.HasPrefix(r, "scene-stripped"):
			appendToken("scene")
		case strings.HasPrefix(r, "custom: "):
			for _, t := range strings.Split(strings.TrimPrefix(r, "custom: "), "/") {
				appendToken(t)
			}
		}
	}
	return groupRecovered, tokensRecovered, nameCleanup
}

// evaluateGrabRenameTriggers walks each enabled trigger and returns a
// label-list of triggers that detected a diff. Pure function — testable
// without qBit involvement.
//
// Evaluated in canonical order (matches what the user toggles in the
// wizard): missing-rg → movie-version → source → audio → scene →
// custom-tokens. Order doesn't affect rename outcome (any trigger is
// enough); it affects summary readability.
// reasonsNeedGrabBase reports whether the rename should pull from the
// indexer release name (the grab) rather than clean the display name in
// place. True when a token-preservation trigger fired (the display lost
// tokens) or Always-rename is in play. The Bad-naming reasons
// (foreign-bracket / duplicate-year / file-extension) alone do NOT need
// the grab — the display's tokens are intact, so we clean it in place.
func reasonsNeedGrabBase(reasons []string) bool {
	for _, r := range reasons {
		switch {
		case r == "always-rename",
			strings.HasPrefix(r, "missing-release-group"),
			strings.HasPrefix(r, "movie-version:"),
			strings.HasPrefix(r, "source:"),
			strings.HasPrefix(r, "audio:"),
			strings.HasPrefix(r, "hdr:"),
			strings.HasPrefix(r, "language:"),
			strings.HasPrefix(r, "scene-stripped"),
			strings.HasPrefix(r, "year-mismatch"),
			strings.HasPrefix(r, "custom:"):
			return true
		}
	}
	return false
}

func evaluateGrabRenameTriggers(currentName, grabTitle, rg string, c *core.GrabRenameCriteria) []string {
	if c == nil {
		return nil
	}
	var reasons []string

	// Missing release group — uses Radarr's strict filename parser to
	// answer "would Radarr extract rg from the current name?" If parser
	// returns rg → no diff. If returns different value or empty → diff.
	//
	// Diagnostic suffix lands in the History summary so users can see
	// EXACTLY what the parser extracted vs what the grab payload claimed
	// — without needing live qBit access. Helps debug "rename fired but
	// the name looked fine" cases by surfacing the actual comparison.
	if c.TriggerOnMissingReleaseGroup && rg != "" {
		got, ok, reason := engine.ParseReleaseGroupFromFilename(currentName)
		if !ok {
			reasons = append(reasons, fmt.Sprintf("missing-release-group (parser rejected: %s)", reason))
		} else if !strings.EqualFold(got, rg) {
			reasons = append(reasons, fmt.Sprintf("missing-release-group (parsed=%q expected=%q)", got, rg))
		}
	}

	if c.TriggerOnMovieVersionMismatch {
		if missing := engine.DiffMissingMovieVersions(currentName, grabTitle); len(missing) > 0 {
			reasons = append(reasons, "movie-version: "+strings.Join(missing, "/"))
		}
	}

	if c.TriggerOnSourceMismatch {
		if missing := engine.DiffMissingSources(currentName, grabTitle); len(missing) > 0 {
			reasons = append(reasons, "source: "+strings.Join(missing, "/"))
		}
	}

	if c.TriggerOnAudioMismatch {
		if missing := engine.DiffMissingAudio(currentName, grabTitle); len(missing) > 0 {
			reasons = append(reasons, "audio: "+strings.Join(missing, "/"))
		}
	}

	if c.TriggerOnHdrMismatch {
		if missing := engine.DiffMissingHdr(currentName, grabTitle); len(missing) > 0 {
			reasons = append(reasons, "hdr: "+strings.Join(missing, "/"))
		}
	}

	if c.TriggerOnLanguageMismatch {
		if missing := engine.DiffMissingLanguage(currentName, grabTitle); len(missing) > 0 {
			reasons = append(reasons, "language: "+strings.Join(missing, "/"))
		}
	}

	// Bad naming — the umbrella for objective name defects Radarr
	// mis-parses. Both heuristics check the name directly (not a
	// grab-vs-current token diff) because the defect is in the name's
	// structure, and the grab title often carries the same defect.
	if c.TriggerOnBadNaming {
		// Leading non-Latin bracket: Radarr reads it as the release
		// group. Checked on the display name directly; the target is
		// cleaned regardless of the grab, so no "grab lacks it" guard.
		if engine.HasLeadingForeignBracket(currentName) {
			reasons = append(reasons, "foreign-bracket-prefix (Radarr would misparse the leading bracket as the release group)")
		}
		// Duplicate year: the same year twice back-to-back ("2026.2026").
		if engine.HasDuplicateYear(currentName) {
			reasons = append(reasons, "duplicate-year (same year twice; collapsed to one)")
		}
	}

	// File extension: its own opt-in trigger (split out of Bad naming so
	// users who want a trailing ".mkv" left alone can keep it). Fires the
	// rename and the strip is applied to the target only when this is on.
	if c.TriggerOnFileExtension {
		if engine.HasFileExtension(currentName) {
			reasons = append(reasons, "file-extension (.mkv/.mp4 etc in the torrent name)")
		}
	}

	// Year mismatch: the torrent name carries a different release year
	// than the indexer release name. The rename takes the grab title, which
	// has the right year.
	if c.TriggerOnYearMismatch {
		if cur, gr, ok := engine.ReleaseYearMismatch(currentName, grabTitle); ok {
			reasons = append(reasons, fmt.Sprintf("year-mismatch (torrent %s, release %s)", cur, gr))
		}
	}

	// Scene mismatch — nuanced. Fire when current looks scene-stripped
	// AND rg is NOT a known scene group (legit scene releases keep
	// their name). Replaces bash's blanket ExcludeSceneReleases skip.
	if c.TriggerOnSceneMismatch {
		if engine.IsSceneNamingPattern(currentName) && !engine.IsKnownSceneGroup(rg) {
			reasons = append(reasons, "scene-stripped (rg not a known scene group)")
		}
	}

	// Custom tokens — compile fresh per fire. Validator at save-time
	// guarantees compilable, but defence-in-depth: skip uncompilable
	// entries silently (rule's other triggers still fire).
	if len(c.CustomTokens) > 0 {
		compiled := compileCustomTokens(c.CustomTokens)
		if missing := engine.MatchCustomTokens(currentName, grabTitle, compiled); len(missing) > 0 {
			reasons = append(reasons, "custom: "+strings.Join(missing, "/"))
		}
	}

	return reasons
}

// videoFileRE matches the container extensions we rename inside a
// season pack. Non-video files (nfo / sample / subs) are left alone.
var videoFileRE = regexp.MustCompile(`(?i)\.(mkv|mp4|avi|m4v|mov|wmv|flv|webm|ts|mpg|mpeg)$`)

// dispatchGrabRenameFiles is the "file" rename target (Sonarr season
// packs). Sonarr scores a season pack per file at import — by each
// file's own name, not the torrent display name — so a scene-stripped
// inner file (e.g. "web" instead of "WEB-DL", missing "NF") scores far
// below the grab and the import can get stuck. This renames each
// episode file to the release title with that file's SxxEyy substituted
// in, so every file parses with the full release tokens.
//
// Per file: parse SxxEyy → build the per-episode title → run the SAME
// triggers the torrent path uses (comparing the file name to the grab
// title) → rename only files where ≥1 trigger fires (or TriggerAlways).
// Files with no SxxEyy, or when the grab title has no matching season
// token, are skipped (never guessed). One file's rename failure doesn't
// abort the rest.
func (s *Server) dispatchGrabRenameFiles(ctx context.Context, client *qbit.Client, hash, grabTitle, rg string, criteria *core.GrabRenameCriteria, qbitInstName string) functionResult {
	files, err := client.ListTorrentFiles(ctx, hash)
	if err != nil {
		return functionResult{Function: core.WebhookFnGrabRename, OK: false, Summary: "qbit list files", Err: err}
	}
	if len(files) == 0 {
		return functionResult{Function: core.WebhookFnGrabRename, OK: true, Summary: "skipped (torrent has no files listed yet)"}
	}
	res, _, _ := s.renameEpisodeFiles(ctx, client, hash, files, grabTitle, rg, criteria, qbitInstName)
	return res
}

// countEpisodeFiles counts the video files in a torrent that carry their
// own episode number. Two or more means a season pack (or a multi-file
// release), where Sonarr reads each file by its own name.
func countEpisodeFiles(files []qbit.TorrentFile) int {
	seen := map[string]bool{}
	for _, f := range files {
		if !videoFileRE.MatchString(f.Name) {
			continue
		}
		if token, _, ok := engine.ParseSeasonEpisodeToken(path.Base(f.Name)); ok {
			seen[strings.ToUpper(token)] = true
		}
	}
	return len(seen)
}

// combineGrabRename joins the torrent result and the episode file result
// of the "both" target into one line for the rule's history. n is the
// number of episode files renamed, failed the number qBit refused.
func combineGrabRename(tr, fr functionResult, n, failed int) functionResult {
	switch {
	case !fr.OK:
		if !tr.Changed {
			return fr
		}
		// The dispatcher prints Err in place of Summary, so the error
		// goes into the summary to keep the torrent rename visible.
		out := tr
		out.OK = false
		out.Err = nil
		msg := fr.Summary
		if fr.Err != nil {
			msg += ": " + fr.Err.Error()
		}
		out.Summary = strings.ReplaceAll("renamed the torrent, but the episode files failed: "+msg, "; ", ", ")
		return out
	case tr.Changed && fr.Changed:
		out := tr
		extra := fmt.Sprintf(", and %d episode file(s) inside the pack", n)
		if failed > 0 {
			extra += fmt.Sprintf(", %d episode file(s) failed", failed)
		}
		out.Summary = strings.TrimSuffix(tr.Summary, ")") + extra + ")"
		return out
	case fr.Changed:
		return fr
	}
	return tr
}

// renameEpisodeFiles renames the episode files of a season pack (see
// dispatchGrabRenameFiles) and returns the result plus how many files
// it renamed and how many qBit refused.
func (s *Server) renameEpisodeFiles(ctx context.Context, client *qbit.Client, hash string, files []qbit.TorrentFile, grabTitle, rg string, criteria *core.GrabRenameCriteria, qbitInstName string) (functionResult, int, int) {

	var renamed, skipped, failed int
	var lastErr error
	var firstFrom, firstTo string
	reasonSet := map[string]bool{}
	// Guard against two files mapping to the same target name (e.g. a
	// pack carrying a dupe of an episode, or a sample that parses to a
	// real SxxEyy). qBit would reject the second with 409; skip it
	// ourselves so the tally stays honest and we don't churn the API.
	usedTargets := map[string]bool{}

	for _, f := range files {
		if !videoFileRE.MatchString(f.Name) {
			continue
		}
		base := path.Base(f.Name)
		token, season, ok := engine.ParseSeasonEpisodeToken(base)
		if !ok {
			skipped++
			continue
		}
		stem := strings.TrimSuffix(base, path.Ext(base))
		// When this file states other audio channels than the pack title
		// (a 2.0 special in a 5.1 Atmos pack), the file keeps its own
		// audio: the audio trigger then has nothing to add, and a rename
		// for another reason does not overwrite it with the pack's.
		title := grabTitle
		if t, ok := engine.KeepFileAudio(grabTitle, stem); ok {
			title = t
		}
		perEp, ok := engine.BuildSeasonPackEpisodeTitle(title, token, season)
		if !ok {
			skipped++
			continue
		}
		// Triggers see the name without its extension: a file is meant to
		// end in .mkv, so the file-extension trigger (about a ".mkv" in the
		// torrent name) must not fire on every episode file.
		reasons := evaluateGrabRenameTriggers(stem, title, rg, criteria)
		if criteria.TriggerAlways && len(reasons) == 0 {
			reasons = append(reasons, "always-rename")
		}
		if len(reasons) == 0 {
			skipped++
			continue
		}
		newBase := engine.NormalizeRgSegment(perEp, rg) + path.Ext(f.Name)
		newPath := newBase
		if dir := path.Dir(f.Name); dir != "." && dir != "" {
			newPath = dir + "/" + newBase
		}
		if newPath == f.Name {
			skipped++
			continue
		}
		if usedTargets[newPath] {
			// Another file in this pass already took this target name.
			skipped++
			continue
		}
		if err := client.RenameFile(ctx, hash, f.Name, newPath); err != nil {
			failed++
			lastErr = err
			continue
		}
		usedTargets[newPath] = true
		renamed++
		for _, r := range reasons {
			reasonSet[r] = true
		}
		if firstFrom == "" {
			firstFrom, firstTo = base, newBase
		}
	}

	if renamed == 0 {
		if failed > 0 {
			return functionResult{
				Function: core.WebhookFnGrabRename, OK: false,
				Summary: fmt.Sprintf("no files renamed (%d failed)", failed), Err: lastErr,
			}, 0, failed
		}
		return functionResult{
			Function: core.WebhookFnGrabRename, OK: true,
			Summary: fmt.Sprintf("skipped (no episode files needed renaming, %d files examined)", len(files)),
		}, 0, 0
	}

	reasonList := make([]string, 0, len(reasonSet))
	for r := range reasonSet {
		reasonList = append(reasonList, r)
	}
	sort.Strings(reasonList)

	summary := fmt.Sprintf("renamed %d episode file(s) inside the pack", renamed)
	if skipped > 0 {
		summary += fmt.Sprintf(", skipped %d", skipped)
	}
	if failed > 0 {
		summary += fmt.Sprintf(", %d failed", failed)
	}
	summary += fmt.Sprintf(" (triggers: %s)", strings.Join(reasonList, ", "))

	return functionResult{
		Function: core.WebhookFnGrabRename, OK: true, Changed: true,
		Summary: summary,
		Detail: GrabRenameDetail{
			From:         firstFrom,
			To:           firstTo,
			Triggers:     reasonList,
			QbitInstance: qbitInstName,
		},
	}, renamed, failed
}

// compileCustomTokens converts the rule's user-supplied "Label:regex"
// pairs into compiled regex form for engine.MatchCustomTokens. Skip-
// uncompilable behaviour matches the validator's "fail-soft on
// runtime-bad-regex" semantics — rule's other triggers still get
// evaluated.
func compileCustomTokens(tokens []core.GrabRenameCustomToken) []engine.CompiledCustomToken {
	out := make([]engine.CompiledCustomToken, 0, len(tokens))
	for _, t := range tokens {
		re, err := regexp.Compile("(?i)" + t.Regex)
		if err != nil {
			continue
		}
		out = append(out, engine.CompiledCustomToken{Label: t.Label, Pattern: re})
	}
	return out
}
