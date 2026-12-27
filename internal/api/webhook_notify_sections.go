// webhook_notify_sections.go — per-function embed section builders.
//
// Each function family (Tag-Q-R, Auto-tags, Discover, Recover, Grab
// Rename, qBit S/E, qBit Category Fix, File Delete) produces a
// section of embed fields rendered as agents.PayloadField entries.
// Section builders read the typed Detail payload populated by the
// adapter (webhook_dispatch.go's canonical chain) and translate it
// into plain-language fields like "Sound: TrueHD Atmos 7.1".
//
// Rules honoured by every section:
//
//  1. Only actual changes. A section is omitted entirely when the
//     adapter didn't populate Detail (legacy / unwired) OR the
//     populated Detail has no concrete values to render. No
//     "did not happen" lines, no "skipped because X" stubs.
//
//  2. Plain language, not jargon. Field names ("Audio", "Video",
//     "Was", "Now", "Client") never use internal terms ("audio bucket",
//     "WebhookFnTagAudio", "Detail.PlainSummary"). The Adapter
//     pre-formats values; the builder just places them.
//
//  3. Bundling matches bash tagarr_import.sh. Tag-RG + Audio + Video
//     + DV all fire on one Download → ONE bundled section. Grab
//     Rename always gets its own section (different event class).
//     File-delete bundles the per-bucket strip + auto-strip Tag-RG
//     into one section.
//
//  4. Discord-friendly. Short values inline (3 per row at typical
//     client width); long values (torrent names, file paths) take
//     their own row.
//
// The dispatcher calls composeFields() once per fire to produce the
// agents.Payload.Fields slice.

package api

import (
	"fmt"
	"sort"
	"strings"

	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
)

// filterResultsByFunctions reduces a results slice to only those
// entries whose Function is in `allowedFunctions`. Empty/nil filter
// = no filtering ("all functions" — the backward-compat default
// matching agents.Agent.Functions semantics).
//
// Shared by composeFields, composeTitle, and pickColor so a single
// agent's view of the fire is consistent across title, color, and
// embed body — the title combo can't include functions whose
// section will be filtered out, etc.
func filterResultsByFunctions(results []functionResult, allowedFunctions []string) []functionResult {
	if len(allowedFunctions) == 0 {
		return results
	}
	allowed := make(map[string]bool, len(allowedFunctions))
	for _, f := range allowedFunctions {
		allowed[f] = true
	}
	// The automatic quality-tag strip on file delete shows in the same
	// message as the tag removal, so it follows that choice.
	if allowed[string(core.WebhookFnFileDeleteClean)] {
		allowed[string(webhookFnAutoStripTagRgOnDelete)] = true
	}
	out := make([]functionResult, 0, len(results))
	for _, r := range results {
		if allowed[string(r.Function)] {
			out = append(out, r)
		}
	}
	return out
}

// displayBucketForEngine remaps the engine's per-sub-bucket names
// to the three display-buckets the FileDeleteDetail section renders
// ("audio" / "video" / "dv"). The engine emits finer-grained bucket
// names ("resolution" / "codec" / "hdr" for the video family,
// "dvdetail" for DV) which would otherwise leak through to the embed
// as five separate labels — the user thinks in three buckets
// regardless of the engine's internal sub-categorisation. Unknown
// engine buckets pass through unchanged so a future bucket addition
// surfaces visibly rather than silently disappearing.
func displayBucketForEngine(engineBucket string) string {
	switch engineBucket {
	case "audio":
		return "audio"
	case "resolution", "codec", "hdr":
		return "video"
	case "dvdetail":
		return "dv"
	}
	return engineBucket
}

// composeFields walks the per-rule fire results and produces the
// ordered list of embed fields for the agents.Payload. Order follows
// the user's visual scan path: what action was performed first (Tag
// + Auto-tags as the headline), auxiliary context next (Discover /
// Recover), qBit-side actions, then delete-cleanup. Mirrors the
// titleDisplayOrder grouping.
//
// The orchestrator collects typed details from every changed result
// then delegates to per-section append helpers. Each helper short-
// circuits on nil/empty inputs, so a fire with only Tag-RG produces
// the Tag section + nothing else — no empty headers, no padding.
//
// `allowedFunctions` is the per-agent Functions whitelist (from
// agents.Agent.Functions). Empty/nil = no filter ("all functions");
// non-empty = render only results whose Function is in the list.
// Each agent gets its own composeFields call with its own filter so
// the embed body is tailored to what THAT agent subscribed to.
func composeFields(event core.WebhookConnectEvent, results []functionResult, allowedFunctions []string, instanceName, ruleName, filename, release string) []agents.PayloadField {
	results = filterResultsByFunctions(results, allowedFunctions)
	// Local names use `rec` for RecoverDetail to avoid shadowing
	// the built-in `recover()` (vet -predeclared flags it; a future
	// `defer func() { recover() }()` added to this scope would
	// silently fail).
	var tag *TagDetail
	var audio *AudioDetail
	var video *VideoDetail
	var dv *DvDetail
	var discover *DiscoverDetail
	var rec *RecoverDetail
	var grab *GrabRenameDetail
	var qbitSe *QbitSeDetail
	var qbitCat *QbitCategoryFixDetail
	var stuckRec *StuckReconcileDetail
	var fileDel *FileDeleteDetail
	var plexSync *PlexSyncDetail
	var hardlink *HardlinkDetail

	for _, r := range results {
		if !r.Changed && !r.Warning {
			continue
		}
		switch r.Function {
		case core.WebhookFnTagReleaseGroups:
			if d, ok := r.Detail.(TagDetail); ok {
				tag = &d
			}
		case core.WebhookFnTagAudio:
			if d, ok := r.Detail.(AudioDetail); ok {
				audio = &d
			}
		case core.WebhookFnTagVideo:
			if d, ok := r.Detail.(VideoDetail); ok {
				video = &d
			}
		case core.WebhookFnTagDvDetail:
			if d, ok := r.Detail.(DvDetail); ok {
				dv = &d
			}
		case core.WebhookFnDiscover:
			if d, ok := r.Detail.(DiscoverDetail); ok {
				discover = &d
			}
		case core.WebhookFnRecover:
			if d, ok := r.Detail.(RecoverDetail); ok {
				rec = &d
			}
		case core.WebhookFnGrabRename:
			if d, ok := r.Detail.(GrabRenameDetail); ok {
				grab = &d
			}
		case core.WebhookFnQbitSeTag:
			if d, ok := r.Detail.(QbitSeDetail); ok {
				qbitSe = &d
			}
		case core.WebhookFnQbitCategoryFix:
			if d, ok := r.Detail.(QbitCategoryFixDetail); ok {
				qbitCat = &d
			}
		case core.WebhookFnStuckReconcile:
			if d, ok := r.Detail.(StuckReconcileDetail); ok {
				stuckRec = &d
			}
		case core.WebhookFnPlexLabelSync:
			if d, ok := r.Detail.(PlexSyncDetail); ok {
				plexSync = &d
			}
		case core.WebhookFnHardlinkCheck:
			if d, ok := r.Detail.(HardlinkDetail); ok {
				hardlink = &d
			}
		}
		// File-delete details: TWO dispatchers fire on the same
		// delete event (per-bucket strip via dispatchFileDeleteCleanup
		// + Tag-RG strip via dispatchAutoStripTagRgOnDelete) and each
		// emits its OWN FileDeleteDetail covering its scope. Merge
		// here so the embed renders one consolidated section. First
		// match seeds the struct; subsequent matches union PerBucket +
		// take first-non-empty for scalars (only one dispatcher
		// populates each scalar in practice).
		if d, ok := r.Detail.(FileDeleteDetail); ok {
			if fileDel == nil {
				cp := d
				if cp.PerBucket != nil {
					// Defensive deep-copy so we don't mutate the
					// adapter's map when merging below.
					merged := make(map[string][]string, len(cp.PerBucket))
					for k, v := range cp.PerBucket {
						merged[k] = append([]string(nil), v...)
					}
					cp.PerBucket = merged
				}
				fileDel = &cp
			} else {
				for bucket, tags := range d.PerBucket {
					if fileDel.PerBucket == nil {
						fileDel.PerBucket = make(map[string][]string)
					}
					fileDel.PerBucket[bucket] = append(fileDel.PerBucket[bucket], tags...)
				}
				if fileDel.TagRgRemoved == "" {
					fileDel.TagRgRemoved = d.TagRgRemoved
				}
				if fileDel.Primary == "" {
					fileDel.Primary = d.Primary
				}
				if d.MirroredSecondary {
					fileDel.MirroredSecondary = true
				}
				if fileDel.SecondaryName == "" {
					fileDel.SecondaryName = d.SecondaryName
				}
			}
		}
	}

	// Cross-result coordination: fold Sync info into the Tag section.
	// Sync's Detail carries only the SecondaryName because the section
	// builder reads Mirrored + SecondaryName off TagDetail (single
	// "Tagged in: primary · secondary" line). When both Tag-RG and
	// Sync fired with Changed=true, mark Mirrored + populate Secondary
	// Name so the Tag section reads as a complete sentence.
	if tag != nil {
		for _, r := range results {
			if r.Function != core.WebhookFnSyncToSecondary || !r.Changed {
				continue
			}
			// Only flip Mirrored when the Sync result also carries a
			// SyncDetail. A defensive mismatch (wrong Detail type for
			// the function) would otherwise produce Mirrored=true
			// with empty SecondaryName, rendering "primary · secondary"
			// fallback — inconsistent with the actual fire state.
			if d, ok := r.Detail.(SyncDetail); ok {
				tag.Mirrored = true
				tag.SecondaryName = d.SecondaryName
			}
			break
		}
	}

	// Resolve the mirrored-secondary name once. Used by the
	// universal "Tagged in" line at the top of non-delete embeds so
	// auto-tag-only events (where no TagDetail exists) still surface
	// the mirror target. Falls back to TagDetail's own mirrored info
	// when TagDetail is present, which keeps the legacy Tag-RG +
	// Sync path unchanged.
	var mirroredSecondary string
	for _, r := range results {
		if r.Function != core.WebhookFnSyncToSecondary || !r.Changed {
			continue
		}
		if d, ok := r.Detail.(SyncDetail); ok {
			mirroredSecondary = strings.TrimSpace(d.SecondaryName)
		}
		break
	}
	if mirroredSecondary == "" && tag != nil && tag.Mirrored {
		mirroredSecondary = strings.TrimSpace(tag.SecondaryName)
	}

	// Defence-in-depth: if the caller didn't thread instanceName
	// (e.g. legacy tests or future call paths that forgot to pass
	// inst.Name) fall back to whatever the Detail layer populated.
	// Production callers should always pass inst.Name explicitly —
	// the fallbacks here just avoid a "primary Arr" placeholder
	// landing in real embeds when the data is sitting right there
	// on Detail.
	resolvedInstance := strings.TrimSpace(instanceName)
	if resolvedInstance == "" {
		if tag != nil {
			resolvedInstance = strings.TrimSpace(tag.Primary)
		}
		if resolvedInstance == "" && fileDel != nil {
			resolvedInstance = strings.TrimSpace(fileDel.Primary)
		}
	}

	// Build detail sections first into a separate slice so the
	// universal "Tagged in" lead + "Rule"/"Event"/"Filename" suffix
	// only emit when at least one detail field was added. This keeps
	// the legacy "empty fire → empty embed" contract: a results
	// slice with no Changed=true entries (or filtered out by the
	// agent's Functions whitelist) returns nil rather than emitting
	// a metadata-only embed.
	var detail []agents.PayloadField
	if isDeleteEvent(event) {
		// On delete events, the per-bucket strip + Tag-RG strip
		// collapse into one File-Delete section. The Tag /
		// Auto-tag / Discover / Recover sections are unreachable
		// per EventsForFunction — but defence-in-depth: skip them
		// here too if they somehow arrived.
		detail = appendFileDeleteSection(detail, fileDel)
		// Plex sync fires on delete events too — surface the
		// label/collection removal as its own section so the user
		// sees the Plex-side cleanup, not just the Arr-side strip.
		detail = appendPlexSyncSection(detail, plexSync)
	} else {
		// Non-delete events: build detail sections in user-scan
		// order. Tag section now emits only the Quality tag
		// (Tagged-in moved out to the universal lead below).
		detail = appendTagSection(detail, tag)
		detail = appendAutoTagsSection(detail, audio, video, dv)
		detail = appendDiscoverSection(detail, discover)
		detail = appendRecoverSection(detail, rec)
		detail = appendPlexSyncSection(detail, plexSync)
		detail = appendGrabRenameSection(detail, grab)
		detail = appendQbitSeSection(detail, qbitSe)
		detail = appendQbitCategoryFixSection(detail, qbitCat)
		detail = appendStuckReconcileSection(detail, stuckRec)
		detail = appendHardlinkSection(detail, hardlink)
	}

	if len(detail) == 0 {
		return nil
	}

	var fields []agents.PayloadField
	// Universal "Tagged in" lead — non-Grab, non-delete events get
	// the instance name surfaced as the first row. Grab events
	// integrate the instance into the Grab Rename section's
	// "Renamed in"; delete events use the File-Delete section's
	// own "Cleaned in" line.
	if !isDeleteEvent(event) && event != core.WebhookEventGrab {
		fields = appendTaggedInSection(fields, resolvedInstance, mirroredSecondary)
	}
	fields = append(fields, detail...)
	// Universal Release field: the grabbed release title, shown once on every
	// per-item embed when known. Skipped when the Grab Rename block is present
	// (it already shows the torrent + restored release names as a pair, so a
	// separate Release row would duplicate).
	if grab == nil {
		if rel := strings.TrimSpace(release); rel != "" {
			fields = append(fields, agents.PayloadField{Name: "Release", Value: truncateField(rel), Inline: false})
		}
	}
	fields = appendRuleSection(fields, ruleName)
	fields = appendEventFilenameSection(fields, event, filename)
	return fields
}

// appendTaggedInSection emits the universal "Tagged in: <instance>"
// line at the top of non-delete embeds. Always called for Import/
// Auto-tag events so the user knows WHERE the change landed
// regardless of which function families fired — fixes the legacy
// gap where auto-tag-only events (Audio + Video + DV with no
// Tag-RG) surfaced no instance context at all.
//
//	Tagged in    Radarr Movies
//	Tagged in    Radarr Movies · Radarr 4K   (mirrored)
//
// Always non-inline so the instance name has its own row — keeps
// the visual hierarchy "where → what" stable across single- and
// multi-function fires.
func appendTaggedInSection(fields []agents.PayloadField, primary, mirroredSecondary string) []agents.PayloadField {
	value := buildInstanceList(primary, mirroredSecondary != "", mirroredSecondary)
	if value == "" || value == "primary Arr" {
		// Empty primary name produces the generic fallback; suppress
		// the field entirely rather than emit "Tagged in: primary Arr"
		// — the user knows nothing concrete and the embed reads as
		// a debug stub.
		return fields
	}
	fields = append(fields, agents.PayloadField{
		Name:   "Tagged in",
		Value:  value,
		Inline: false,
	})
	return fields
}

// appendTagSection renders the release-group / filter-only tag
// outcome. Shown on Download events; on delete events the Tag-RG
// strip is folded into the File-Delete section (see
// joinLinesWithinField joins lines, dropping trailing ones behind an
// "…and N more" marker to stay under Discord's 1024-char field limit.
func joinLinesWithinField(lines []string) string {
	const maxField = 1000 // same headroom as truncateField
	const markerRoom = 24 // room kept for "\n…and N more"
	var b strings.Builder
	for i, l := range lines {
		sep := ""
		if b.Len() > 0 {
			sep = "\n"
		}
		limit := maxField
		if i < len(lines)-1 {
			limit = maxField - markerRoom
		}
		if b.Len()+len(sep)+len(l) > limit {
			if b.Len() == 0 {
				// One title alone is too long: cut it, keep the count.
				b.WriteString(truncateRune(l, maxField-markerRoom))
				i++
			}
			if rest := len(lines) - i; rest > 0 {
				fmt.Fprintf(&b, "\n…and %d more", rest)
			}
			return b.String()
		}
		b.WriteString(sep)
		b.WriteString(l)
	}
	return b.String()
}

// appendFileDeleteSection).
//
//	Quality tag  FLUX
//
// "Tagged in" moved out to the universal appendTaggedInSection so
// every non-delete embed surfaces the instance regardless of which
// function families fired. This section now carries only what's
// Tag-RG-specific: the actual tag(s) added.
func appendTagSection(fields []agents.PayloadField, d *TagDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	// "Quality tag" line — the tag(s) added on this fire. The Added
	// slice is the post-change state from the user's perspective;
	// Removed lands in History but not in the embed (the user cares
	// what's tagged NOW, not what was unchecked).
	if tag := joinNonEmpty(d.Added, " · "); tag != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Quality tag",
			Value:  tag,
			Inline: true,
		})
	}
	return fields
}

// appendAutoTagsSection renders the bundled Audio + Video + DV
// detail outcome:
//
//	Audio         TrueHD Atmos 7.1
//	Video         4K · HDR · Dolby Vision
//	Dolby Vision  Profile 8 · MEL · CM v4.0
//
// Each sub-bucket is shown only when its PlainSummary is non-empty
// (Changed=true alone isn't sufficient — a future adapter could
// legitimately produce an empty PlainSummary if no user-facing tag
// landed). Inline so a typical "Audio + Video" packs side-by-side.
//
// DV is its own row when present because the Video line is often
// already long ("4K · HEVC · HDR10+"). Separating DV detail keeps
// each line readable. The raw DV tag tokens (dvprofile8 / mel / cm4)
// are run through humaniseDvSummary so the embed reads "Profile 8 ·
// MEL · CM v4.0" rather than the engine's internal vocabulary.
func appendAutoTagsSection(fields []agents.PayloadField, a *AudioDetail, v *VideoDetail, dv *DvDetail) []agents.PayloadField {
	if a != nil {
		if val := autoTagFieldValue(a.PlainSummary, a.Removed, "audio-", false); val != "" {
			fields = append(fields, agents.PayloadField{Name: "Audio", Value: val, Inline: true})
		}
	}
	if v != nil {
		if val := autoTagFieldValue(v.PlainSummary, v.Removed, "video-", false); val != "" {
			fields = append(fields, agents.PayloadField{Name: "Video", Value: val, Inline: true})
		}
	}
	if dv != nil {
		if val := autoTagFieldValue(humaniseDvSummary(dv.PlainSummary), dv.Removed, "dv-", true); val != "" {
			fields = append(fields, agents.PayloadField{Name: "Dolby Vision", Value: val, Inline: true})
		}
	}
	return fields
}

// autoTagFieldValue builds an auto-tag field value from the added-tag
// summary (already formatted by the caller) plus the removed tags, so a
// removal-only change still renders a row instead of going blank. dvHumanise
// runs the removed tokens through the DV display map for the Dolby Vision row.
func autoTagFieldValue(addedSummary string, removed []string, prefix string, dvHumanise bool) string {
	added := strings.TrimSpace(addedSummary)
	rem := formatAutoTagPlainSummary(removed, prefix)
	if dvHumanise && rem != "" {
		rem = humaniseDvSummary(rem)
	}
	switch {
	case added != "" && rem != "":
		return added + " (removed " + rem + ")"
	case added != "":
		return added
	case rem != "":
		return "removed " + rem
	default:
		return ""
	}
}

// humaniseDvSummary turns the engine's raw DV-detail token list into a
// human-readable string for the embed. The DV PlainSummary arrives as
// the engine vocabulary joined with " · " (e.g. "dvprofile8 · mel ·
// cm4"); each token is mapped to its display form ("Profile 8 · MEL ·
// CM v4.0"). Tokens the map doesn't recognise — most importantly a
// user's custom Labels override — pass through verbatim so we never
// clobber a deliberate rename.
func humaniseDvSummary(summary string) string {
	parts := strings.Split(summary, " · ")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, dvDetailHumanLabel(p))
	}
	return strings.Join(out, " · ")
}

// dvDetailHumanLabel maps a single engine DV-detail token to its
// display form. The recognised vocabulary mirrors engine
// dv_summary.go's vocabDvDetail: mel / fel / dvprofile8 /
// dvprofile8-1 / dvprofile8-4 / cm2 / cm4 / no-dv. Anything else (a custom label, a future token) is returned
// trimmed but otherwise unchanged.
func dvDetailHumanLabel(token string) string {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "dvprofile8":
		return "Profile 8"
	case "dvprofile8-1":
		return "Profile 8.1"
	case "dvprofile8-4":
		return "Profile 8.4"
	case "mel":
		return "MEL"
	case "fel":
		return "FEL"
	case "cm2":
		return "CM v2.0"
	case "cm4":
		return "CM v4.0"
	case "no-dv":
		return "No Dolby Vision"
	}
	return strings.TrimSpace(token)
}

// appendDiscoverSection renders the discovery outcome — a new
// release group landed in the user's Active list (or commented for
// manual review).
//
//	New group   FLUX
//
// "Auto-active" was deliberately dropped: if the group landed as
// active, the next tag-fire will surface that via Quality tag; if
// it landed disabled-for-review (default), it's not embed-worthy
// noise. The user's "only actual changes" rule favours brevity.
// AutoEnabled is still on DiscoverDetail for History debugging.
func appendDiscoverSection(fields []agents.PayloadField, d *DiscoverDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	group := strings.TrimSpace(d.NewGroup)
	if group == "" {
		return fields
	}
	fields = append(fields, agents.PayloadField{
		Name:   "New group",
		Value:  group,
		Inline: true,
	})
	return fields
}

// appendRecoverSection renders the release-group-recovery outcome:
// the engine backfilled a missing release-group from the Arr's grab
// history.
//
//	Recovered    FLUX
//	Source       grab history
func appendRecoverSection(fields []agents.PayloadField, d *RecoverDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	group := strings.TrimSpace(d.RecoveredGroup)
	if group == "" {
		return fields
	}
	fields = append(fields, agents.PayloadField{
		Name:   "Recovered",
		Value:  group,
		Inline: true,
	})
	if src := strings.TrimSpace(d.Source); src != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Source",
			Value:  src,
			Inline: true,
		})
	}
	return fields
}

// appendGrabRenameSection renders the qBittorrent-side torrent
// rename outcome — bash tagarr_import.sh:452-489 field shape with
// the user-friendly "Torrent Name / Restored to Release Name"
// wording rather than the earlier compact "Was / Now".
//
//	Renamed in                  qBit Movies
//	Release Group Recovered     FLUX                (when GroupRecovered set)
//	Tokens Recovered            Director's Cut · IMAX (when TokensRecovered)
//	⚠ Scene CF                  No longer matches after rename
//	Torrent Name                Dune.Part.Two.2024.2160p.WEB-DL.DV.HDR
//	Restored to Release Name    Dune.Part.Two.2024.2160p.WEB-DL.DV.HDR-FLUX
//
// Torrent Name + Restored to Release Name are both inline:false so
// they stack vertically with the same left-edge — makes the
// before/after diff scannable without horizontal offset.
//
// ⚠ Scene CF warning surfaces only when the rename changed CF
// matching (worth user review — affects Radarr scoring).
func appendGrabRenameSection(fields []agents.PayloadField, d *GrabRenameDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	from := strings.TrimSpace(d.From)
	to := strings.TrimSpace(d.To)
	if from == "" && to == "" {
		return fields
	}
	if qbit := strings.TrimSpace(d.QbitInstance); qbit != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Renamed in",
			Value:  qbit,
			Inline: false,
		})
	}
	if group := strings.TrimSpace(d.GroupRecovered); group != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Release Group Recovered",
			Value:  group,
			Inline: true,
		})
	}
	if tokens := joinNonEmpty(d.TokensRecovered, " · "); tokens != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Tokens Recovered",
			Value:  tokens,
			Inline: true,
		})
	}
	if cleanup := joinNonEmpty(d.NameCleanup, " · "); cleanup != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Cleaned up",
			Value:  cleanup,
			Inline: true,
		})
	}
	if d.SceneCFChanged {
		fields = append(fields, agents.PayloadField{
			Name:   "⚠ Scene CF",
			Value:  "No longer matches after rename",
			Inline: false,
		})
	}
	if from != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Torrent Name",
			Value:  from,
			Inline: false,
		})
	}
	if to != "" {
		// Label honestly: a clean-in-place rename cleaned the existing
		// torrent name (it did NOT restore the indexer release name —
		// e.g. it keeps the display's "iTunes", not the grab's "iT").
		toLabel := "Restored to Release Name"
		if d.CleanedInPlace {
			toLabel = "Cleaned Torrent Name"
		}
		fields = append(fields, agents.PayloadField{
			Name:   toLabel,
			Value:  to,
			Inline: false,
		})
	}
	return fields
}

// appendRuleSection emits the "Rule" field surfacing which webhook
// rule produced this notification. Replaces the previous
// FooterSuffix that crammed " · rule: X" onto the footer line
// alongside the version string — moving rule into the body keeps
// the footer clean for the embed timestamp and gives rule its own
// visual weight when multi-rule users need to attribute the fire.
//
//	Rule    4K imports
//
// Inline:false to keep the rule name on its own row even when
// short — visually consistent regardless of rule-name length.
// Empty ruleName suppresses the field entirely.
func appendRuleSection(fields []agents.PayloadField, ruleName string) []agents.PayloadField {
	name := strings.TrimSpace(ruleName)
	if name == "" {
		return fields
	}
	fields = append(fields, agents.PayloadField{
		Name:   "Rule",
		Value:  name,
		Inline: false,
	})
	return fields
}

// appendEventFilenameSection emits the universal Event + Filename
// suffix at the bottom of every embed. Mirrors bash
// tagarr_import.sh:1414-1421's "Event + Filename" tail block.
//
//	Event       Import
//	Filename    The.Substance.2024.2160p.WEB-DL.DV.HDR-FLUX.mkv
//
// Event is inline:true so on Grab events (where Filename is
// empty — file not imported yet) the row collapses gracefully.
// Filename is inline:false because import paths can be long and
// would wrap awkwardly in an inline slot.
//
// Empty event-label OR unknown event suppresses the Event field.
// Empty filename suppresses the Filename field. A Grab event with
// no relativePath simply omits Filename and only shows Event.
func appendEventFilenameSection(fields []agents.PayloadField, event core.WebhookConnectEvent, filename string) []agents.PayloadField {
	if label := eventLabel(event); label != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Event",
			Value:  label,
			Inline: true,
		})
	}
	if name := strings.TrimSpace(filename); name != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Filename",
			Value:  name,
			Inline: false,
		})
	}
	return fields
}

// appendPlexSyncSection renders the Plex label-sync outcome. Mirrors
// the user's mental model "labels (and/or collections) on Plex now
// match the Arr-side tags for this item":
//
//	Plex          Main Plex (labels)
//	Added on Plex +1 FEL, +1 MEL
//	Removed on Plex −1 hdr
//
// "Target" disambiguates label vs collection writes when the rule
// targets one of them; "labels and collections" appears when both
// are checked. Counts are per display label (post LabelDisplay
// override) so the user sees what shows up in Plex Web.
func appendPlexSyncSection(fields []agents.PayloadField, d *PlexSyncDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	addedTotal := 0
	for _, v := range d.Added {
		addedTotal += v
	}
	removedTotal := 0
	for _, v := range d.Removed {
		removedTotal += v
	}
	if addedTotal == 0 && removedTotal == 0 {
		return fields
	}
	// Plex instance header — includes target-type description so
	// the user can see at a glance which side was written.
	targetDesc := ""
	hasLabel := false
	hasCollection := false
	for _, t := range d.TargetTypes {
		if t == "label" {
			hasLabel = true
		}
		if t == "collection" {
			hasCollection = true
		}
	}
	switch {
	case hasLabel && hasCollection:
		targetDesc = "labels and collections"
	case hasCollection:
		targetDesc = "collections"
	case hasLabel:
		targetDesc = "labels"
	}
	plexHeader := strings.TrimSpace(d.PlexInstanceName)
	if plexHeader == "" {
		plexHeader = "Plex"
	}
	if targetDesc != "" {
		plexHeader = plexHeader + " (" + targetDesc + ")"
	}
	fields = append(fields, agents.PayloadField{
		Name:   "Plex",
		Value:  plexHeader,
		Inline: true,
	})
	if len(d.Libraries) > 0 {
		fields = append(fields, agents.PayloadField{
			Name:   "Libraries",
			Value:  strings.Join(d.Libraries, ", "),
			Inline: true,
		})
	}
	if addedTotal > 0 {
		fields = append(fields, agents.PayloadField{
			Name:   "Added on Plex",
			Value:  formatPlexCountMap(d.Added, "+"),
			Inline: false,
		})
	}
	if removedTotal > 0 {
		fields = append(fields, agents.PayloadField{
			Name:   "Removed on Plex",
			Value:  formatPlexCountMap(d.Removed, "−"),
			Inline: false,
		})
	}
	return fields
}

// formatPlexCountMap turns {"FEL":1,"MEL":1} into "+1 FEL, +1 MEL"
// (or "−1 hdr" with the unicode minus). Sorted by label so the
// output is deterministic across runs.
func formatPlexCountMap(m map[string]int, sign string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s%d %s", sign, m[k], k))
	}
	return strings.Join(parts, ", ")
}

// appendQbitSeSection renders the qBittorrent Season/Episode
// classification outcome (Sonarr-only).
//
//	Tag           Episode
//	Type          Episode
//	Client        qBit TV
//
// "Type" repeats Tag when they match (the common case). The Tag is
// what's WRITTEN to qBit; the Type is the engine's classification.
// If a future adapter diverges them (e.g. classify as "Season pack"
// but write tag "Season"), both surface — the user wants to see
// both decisions.
func appendQbitSeSection(fields []agents.PayloadField, d *QbitSeDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	tag := strings.TrimSpace(d.Tag)
	if tag == "" {
		return fields
	}
	fields = append(fields, agents.PayloadField{
		Name:   "Tag",
		Value:  tag,
		Inline: true,
	})
	if cls := strings.TrimSpace(d.Classification); cls != "" && cls != tag {
		fields = append(fields, agents.PayloadField{
			Name:   "Type",
			Value:  cls,
			Inline: true,
		})
	}
	if qbit := strings.TrimSpace(d.QbitInstance); qbit != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Client",
			Value:  qbit,
			Inline: true,
		})
	}
	return fields
}

// appendQbitCategoryFixSection renders the qBittorrent category-swap
// outcome. Mirrors the user's mental model "the torrent was in X,
// now it's in Y because Sonarr/Radarr's own swap silently failed".
//
//	Was in        movies
//	Moved to      movies-imported
//	Client        qBit Movies
//
// SkipReason from the Detail is NOT rendered — by definition the
// orchestrator only invokes this builder when Changed=true (an
// actual swap happened). SkipReason is for History debugging only.
func appendQbitCategoryFixSection(fields []agents.PayloadField, d *QbitCategoryFixDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	pre := strings.TrimSpace(d.PreCat)
	post := strings.TrimSpace(d.PostCat)
	if pre == "" && post == "" {
		return fields
	}
	if pre != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Was in",
			Value:  pre,
			Inline: true,
		})
	}
	if post != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Moved to",
			Value:  post,
			Inline: true,
		})
	}
	if qbit := strings.TrimSpace(d.QbitInstance); qbit != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Client",
			Value:  qbit,
			Inline: true,
		})
	}
	return fields
}

// appendStuckReconcileSection renders the sweep result. Nothing when
// nothing moved or failed, so routine imports stay quiet.
func appendStuckReconcileSection(fields []agents.PayloadField, d *StuckReconcileDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	if e := strings.TrimSpace(d.SweepError); e != "" {
		return append(fields, agents.PayloadField{
			Name:  "Stuck downloads sweep failed",
			Value: truncateField(e),
		})
	}
	if d.Moved+d.Failed+d.Blocklisted+d.BlocklistFailed == 0 {
		return fields
	}
	fields = append(fields, agents.PayloadField{
		Name:   "Stuck downloads moved",
		Value:  fmt.Sprintf("%d of %d stuck", d.Moved, d.Stuck),
		Inline: true,
	})
	// One line per move: "Release — client → category".
	if len(d.Moves) > 0 {
		lines := make([]string, 0, len(d.Moves))
		for _, m := range d.Moves {
			title := strings.TrimSpace(m.Title)
			if title == "" {
				title = "(untitled release)"
			}
			client := strings.TrimSpace(m.QbitInstance)
			if client != "" {
				client = " — " + client
			}
			lines = append(lines, fmt.Sprintf("%s%s → %s", title, client, m.Category))
		}
		fields = append(fields, agents.PayloadField{
			Name:  "Moved",
			Value: joinLinesWithinField(lines),
		})
	}
	if d.Blocklisted > 0 {
		fields = append(fields, agents.PayloadField{
			Name:   "Blocklisted",
			Value:  fmt.Sprintf("%d, so they are not grabbed again", d.Blocklisted),
			Inline: true,
		})
	}
	if d.BlocklistFailed > 0 {
		fields = append(fields, agents.PayloadField{
			Name:  "Not blocklisted",
			Value: truncateField(fmt.Sprintf("%d: %s", d.BlocklistFailed, d.BlocklistReason)),
		})
	}
	if d.NeedsAttention > 0 {
		fields = append(fields, agents.PayloadField{
			Name:   "Left alone",
			Value:  fmt.Sprintf("%d need attention", d.NeedsAttention),
			Inline: true,
		})
	}
	if d.Failed > 0 {
		value := fmt.Sprintf("%d", d.Failed)
		if r := strings.TrimSpace(d.FailReason); r != "" {
			value += " — " + r
		}
		fields = append(fields, agents.PayloadField{
			Name:  "Failed",
			Value: truncateField(value),
		})
	}
	return fields
}

// appendFileDeleteSection renders the bundled per-bucket strip +
// auto-strip Tag-RG outcome for file-delete events. Plain-language
// surface — the user wants to know WHAT was cleaned up, not which
// internal function ran.
//
//	Cleaned in   primary · Radarr 4K
//	Removed      Audio · Video · Quality tag
//
// "Cleaned in" lists the instances where tags were stripped (primary
// + secondary when MirroredSecondary). Symmetric with Tag section's
// "Tagged in" — same mental model "{verb} in: {instances}" across
// the two lifecycle directions.
//
// "Removed" lists the categories of tags that were actually stripped
// (any non-empty bucket in PerBucket → its display name appears).
// "Quality tag" appended when TagRgRemoved is set (release-group
// tag OR filter-only tag — both are "the quality tag" to the user).
//
// Per-bucket TAG VALUES (e.g. "TrueHD 7.1") aren't shown by default
// — they'd push the embed past comfort on a multi-bucket strip. A
// future drill-in could surface them via Payload.Detail follow-up.
func appendFileDeleteSection(fields []agents.PayloadField, d *FileDeleteDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	var categories []string
	// Stable order so multi-bucket strips always read "Audio · Video · DV".
	for _, bucket := range []struct {
		key   string
		label string
	}{
		{"audio", "Audio"},
		{"video", "Video"},
		{"dv", "DV"},
	} {
		if tags := d.PerBucket[bucket.key]; len(tags) > 0 {
			categories = append(categories, bucket.label)
		}
	}
	if strings.TrimSpace(d.TagRgRemoved) != "" {
		categories = append(categories, "Quality tag")
	}
	if len(categories) == 0 {
		return fields
	}
	// "Cleaned in" instance list — folds the mirrored-to fact into
	// the primary instance name (symmetric with Tag section's
	// "Tagged in"). Always emit when something was cleaned, so the
	// user always knows WHICH Arr the cleanup hit.
	cleanedIn := buildInstanceList(d.Primary, d.MirroredSecondary, d.SecondaryName)
	if cleanedIn != "" {
		fields = append(fields, agents.PayloadField{
			Name:   "Cleaned in",
			Value:  cleanedIn,
			Inline: false,
		})
	}
	fields = append(fields, agents.PayloadField{
		Name:   "Removed",
		Value:  strings.Join(categories, " · "),
		Inline: false,
	})
	return fields
}

// buildInstanceList renders the instance-list shared by Tag section's
// "Tagged in" + File-Delete section's "Cleaned in". Single instance →
// primary name only. Mirrored → "primary · secondary" with both
// names. Adapter populates real names from
// Config.Instances[rule.InstanceID].Name + the secondary instance's
// name; missing names fall back to generic placeholders ("primary
// Arr" / "secondary") so the section reads as a complete sentence
// even on legacy / partial Detail.
func buildInstanceList(primary string, mirrored bool, secondary string) string {
	primaryName := strings.TrimSpace(primary)
	if primaryName == "" {
		primaryName = "primary Arr"
	}
	if !mirrored {
		return primaryName
	}
	secondaryName := strings.TrimSpace(secondary)
	if secondaryName == "" {
		secondaryName = "secondary"
	}
	return primaryName + " · " + secondaryName
}

// formatAutoTagPlainSummary builds the user-facing one-liner for an
// Audio/Video/DV section from the engine's emitted tag labels.
// Strips the supplied bucket-prefix when present so labels like
// "audio-truehd-71" render as "truehd-71" rather than the raw
// internal form. Multiple labels join with " · ".
//
// Best-effort plain-language: the engine emits canonical lowercase-
// dash labels (`^[a-z0-9-]+$`), which is constraint-driven, not
// human-readable. This helper makes the embed slightly less robotic
// without requiring a full mediaInfo → display-string converter.
// Showing actual tag labels is acceptable for the first cut; a
// future polish can build a proper formatter reading mediaInfo
// directly when the visual gap matters.
//
// TODO (deferred from task 7.2 review): the bucketPrefix argument is
// today hardcoded by each adapter ("audio-" / "video-" / "dv-"). The
// engine actually respects user-configured BucketConfig.Prefix
// (defaults to those values) and Video uses THREE distinct prefixes
// (Resolution.Prefix, Codec.Prefix, HDR.Prefix). A user with a
// non-default prefix sees their tags rendered verbatim (graceful
// fallback) but the strip is a no-op. Proper fix: thread engineCfg
// through to the adapter wrap site, pass the actual configured
// prefix(es). Defer until real-world soak shows the visual gap
// matters to non-default-prefix users.
func formatAutoTagPlainSummary(labels []string, bucketPrefix string) string {
	if len(labels) == 0 {
		return ""
	}
	stripped := make([]string, 0, len(labels))
	for _, l := range labels {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		stripped = append(stripped, strings.TrimPrefix(l, bucketPrefix))
	}
	return strings.Join(stripped, " · ")
}

// joinNonEmpty filters empty strings from the slice then joins with
// the separator. Used for tag-list and trigger-list fields where the
// adapter might have populated `["", "x", ""]` and we want "x" not
// " · x · ".
func joinNonEmpty(items []string, sep string) string {
	cleaned := make([]string, 0, len(items))
	for _, s := range items {
		if v := strings.TrimSpace(s); v != "" {
			cleaned = append(cleaned, v)
		}
	}
	return strings.Join(cleaned, sep)
}

// appendHardlinkSection renders a copied import:
//
//	Copied file   Movie.2024.2160p.mkv
//	Size          23.52 GiB
//	Why           Hardlinks are off in Radarr. Turn on ...
func appendHardlinkSection(fields []agents.PayloadField, d *HardlinkDetail) []agents.PayloadField {
	if d == nil {
		return fields
	}
	if f := strings.TrimSpace(d.File); f != "" {
		fields = append(fields, agents.PayloadField{Name: "Copied file", Value: f})
	}
	if d.Size > 0 {
		fields = append(fields, agents.PayloadField{Name: "Size", Value: formatFileSize(d.Size) + ", stored twice while the torrent seeds", Inline: false})
	}
	if r := strings.TrimSpace(d.Reason); r != "" {
		fields = append(fields, agents.PayloadField{Name: "Why", Value: r})
	}
	return fields
}
