package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

// scan_groups_run.go: "Scan and tag" on the Release groups page. One run
// that can look for new release groups, add them, and set the release
// group tags and / or the one tag for everything that passes the
// filters. It is a combined rule that is never saved: the same steps in
// the same order (schedule_chain.go), so the result and the notification
// are what a rule with the same choices gives.

// What a run does with release groups that are not on the list yet.
const (
	newGroupsIgnore = ""    // don't look
	newGroupsAddOff = "off" // find, add switched off
	newGroupsAddTag = "tag" // find, add switched on, tag in the same run
)

type groupsRunRequest struct {
	InstanceID string `json:"instanceId"`
	Mode       string `json:"mode"` // preview | apply
	// What to tag. Neither set means the run only looks for new groups.
	GroupTags bool   `json:"groupTags"`
	FilterTag string `json:"filterTag"` // "" = off
	NewGroups string `json:"newGroups"`

	SyncToInstanceID  string `json:"syncToInstanceId,omitempty"`
	CleanupUnusedTags bool   `json:"cleanupUnusedTags,omitempty"`
	// Notify sends the notification a rule with these choices sends.
	Notify bool `json:"notify,omitempty"`
}

type groupsRunResponse struct {
	Discover *scanResponse `json:"discover,omitempty"`
	Tag      *scanResponse `json:"tag,omitempty"`
	// GroupsAdded: new groups this run put on the list.
	GroupsAdded int `json:"groupsAdded"`
	// Error is set when a later step failed after an earlier one
	// finished (new groups added, then tagging failed), so the caller
	// can show both.
	Error string `json:"error,omitempty"`
	// Notified is how many notification agents the message went to.
	Notified int `json:"notified"`
}

// job turns the request into the rule it stands for.
func (q groupsRunRequest) job() core.ScheduledJob {
	job := core.ScheduledJob{Name: "Scan and tag", Mode: core.JobModeCombined, InstanceID: q.InstanceID}
	o := &job.Options
	o.RunMode = q.Mode
	if q.NewGroups != newGroupsIgnore {
		o.CombinedModes = append(o.CombinedModes, core.JobModeDiscover)
		o.DiscoverWriteBack = true
		o.AutoActivateDiscovered = q.NewGroups == newGroupsAddTag
		o.DiscoverPreviewOff = q.NewGroups != newGroupsAddTag
		// Every group with its count, the new ones marked.
		o.DiscoverIncludeKnown = true
	}
	if q.GroupTags || q.FilterTag != "" {
		o.CombinedModes = append(o.CombinedModes, core.JobModeTag)
		o.TagSource = "active"
		o.FilterOnlyTag = q.FilterTag
		if !q.GroupTags {
			o.TagSource = "filter-only"
		} else {
			o.AlsoFilterTag = q.FilterTag != ""
		}
		o.CleanupUnusedTags = q.CleanupUnusedTags
		o.SyncToSecondary = q.SyncToInstanceID != ""
		o.SyncToInstanceID = q.SyncToInstanceID
	}
	o.NotifyAlways = q.Notify
	// The Discover part lists every group already.
	o.NotifyGroupCounts = q.Notify && q.NewGroups == newGroupsIgnore
	return job
}

func (s *Server) handleScanGroupsRun(w http.ResponseWriter, r *http.Request) {
	var req groupsRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "invalid body")
		return
	}
	if req.Mode != "preview" && req.Mode != "apply" {
		writeError(w, 400, "mode must be preview or apply")
		return
	}
	switch req.NewGroups {
	case newGroupsIgnore, newGroupsAddOff, newGroupsAddTag:
	default:
		writeError(w, 400, `newGroups must be "", "off" or "tag"`)
		return
	}
	req.FilterTag = strings.TrimSpace(req.FilterTag)
	if !req.GroupTags && req.FilterTag == "" && req.NewGroups == newGroupsIgnore {
		writeError(w, 400, "Pick what to tag, or look for new release groups.")
		return
	}
	inst := s.instanceByID(w, req.InstanceID)
	if inst == nil {
		return
	}
	if inst.Type != "radarr" {
		writeError(w, 501, "Release group tags are available for Radarr only.")
		return
	}
	cfg := s.App.Config.Get()
	// Without a filter every file passes, so the shared tag, new groups and
	// Filtered groups would cover the whole library.
	if f := cfg.Filters.Radarr; !f.Quality && !f.Audio && (req.FilterTag != "" || req.NewGroups != newGroupsIgnore || hasFilteredGroup(cfg, inst.Type)) {
		writeError(w, 400, "Turn on at least one filter first.")
		return
	}
	if req.FilterTag != "" && !reRadarrTagLabel.MatchString(req.FilterTag) {
		writeError(w, 400, "The tag name can have lowercase letters, digits and dashes.")
		return
	}
	if req.FilterTag != "" {
		if apiErr := s.checkFilterTag(cfg, inst.Type, req.FilterTag); apiErr != nil {
			writeAPIError(w, apiErr)
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), scanTimeout)
	defer cancel()
	runner := newSchedulerRunner(s)
	job := req.job()
	groupsBefore := len(cfg.ReleaseGroups)
	start := time.Now()
	summary, runErr := runner.runCombinedSchedule(ctx, cfg, inst, inst.Type, cfg.Filters.Radarr, job)
	took := time.Since(start)

	res, _ := summary.Result.(combinedScheduleResult)
	if res.Discover != nil {
		s.dumpScanJSON("discover", res.Discover)
	}
	if res.Tag != nil {
		s.dumpScanJSON("tag", res.Tag)
	}
	// Stopped by the user: no notification.
	cancelled := runJobFrom(ctx).settle()
	out := groupsRunResponse{Discover: res.Discover, Tag: res.Tag}
	if req.Mode == "apply" && res.Discover != nil {
		out.GroupsAdded = max(0, len(s.App.Config.Get().ReleaseGroups)-groupsBefore)
	}
	if req.Notify && !cancelled {
		out.Notified = runner.notifyScheduleResult(inst, job, summary, runErr, took)
	}
	if runErr != nil {
		if res.Discover == nil && res.Tag == nil {
			var apiErr *apiError
			if errors.As(runErr, &apiErr) {
				writeAPIError(w, apiErr)
			} else {
				writeError(w, 500, runErr.Error())
			}
			return
		}
		out.Error = runErr.Error()
	} else if res.discoverWriteErr != "" {
		out.Error = "Could not save the new groups: " + res.discoverWriteErr
	}
	writeJSON(w, out)
}

// hasFilteredGroup: is a group that needs the filters switched on?
func hasFilteredGroup(cfg core.Config, appType string) bool {
	for _, g := range cfg.ReleaseGroups {
		if g.Type == appType && g.Enabled && g.Mode != "simple" {
			return true
		}
	}
	return false
}

// handleReleaseGroupMatches: GET /api/instances/{id}/release-groups/matches.
// For every group on the list, also those switched off: how many movies
// have a file from it, and how many of those qualify for its tag with the
// filters on the Filters page (the same decision a run makes), and how many
// of those do not have the tag yet. The same for each one tag for
// everything that is in use, and the one in ?tag= (the last one picked in
// Scan and tag, which no rule or run may have used yet). Reads only.
//
// An instance that gets its tags copied from another one does not decide
// for itself: there, Matches is the movies it has that qualify in the
// other instance, as a run with a copy does. ?from= is the instance the
// result on the page copied from, or "none"; without it the rules decide
// (copySource).
func (s *Server) handleReleaseGroupMatches(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	out := struct {
		Library map[string]int `json:"library"` // group ID -> movies with a file from the group
		Matches map[string]int `json:"matches"` // group ID -> those that qualify for the tag
		Missing map[string]int `json:"missing"` // group ID -> those that qualify but do not have it
		Total   int            `json:"total"`   // movies with a file from any group, each counted once
		Files   int            `json:"files"`   // movies with a file, whatever the group
		Shared  []sharedTag    `json:"shared"`
		From    string         `json:"from,omitempty"` // name of the instance the tags are copied from
	}{Shared: []sharedTag{}, Library: map[string]int{}, Matches: map[string]int{}, Missing: map[string]int{}}
	if inst.Type != "radarr" {
		writeJSON(w, out)
		return
	}
	cfg := s.App.Config.Get()
	items, err := s.arrClientFor(inst).ListItems(r.Context(), inst.Type)
	if err != nil {
		writeError(w, 502, "arr list items: "+err.Error())
		return
	}
	tags, err := s.arrClientFor(inst).ListTagDetails(r.Context())
	if err != nil {
		writeError(w, 502, "arr list tags: "+err.Error())
		return
	}
	tagID := make(map[string]int, len(tags))
	for _, t := range tags {
		tagID[strings.ToLower(t.Label)] = t.ID
	}
	// deciding: the movies that decide who gets a tag. target: the movie
	// here that gets it, or nil when this instance does not have it.
	deciding, target := items, func(it *arr.Item) *arr.Item { return it }
	if src := copySource(cfg, inst, r.URL.Query().Get("from")); src != nil {
		if deciding, err = s.arrClientFor(src).ListItems(r.Context(), src.Type); err != nil {
			writeError(w, 502, "arr list items: "+err.Error())
			return
		}
		out.From = src.Name
		byTmdb := make(map[int]*arr.Item, len(items))
		for i := range items {
			if items[i].TmdbID > 0 {
				byTmdb[items[i].TmdbID] = &items[i]
			}
		}
		target = func(it *arr.Item) *arr.Item { return byTmdb[it.TmdbID] }
	}
	hasTag := func(it *arr.Item, tag string) bool {
		id, ok := tagID[strings.ToLower(tag)]
		return ok && slices.Contains(it.Tags, id)
	}

	seen := map[int]struct{}{}
	for _, g := range cfg.ReleaseGroups {
		if g.Type != inst.Type || g.Tag == "" || g.Search == "" {
			continue
		}
		gc := engine.GroupConfig{Search: g.Search, Tag: g.Tag, Display: g.Display, Mode: g.Mode}
		inLibrary, n, missing := 0, 0, 0
		for i := range items {
			if mf, ok := engineFile(&items[i]); ok && engine.DecideTag(mf, gc, cfg.Filters.Radarr).Matched {
				inLibrary++
				seen[items[i].ID] = struct{}{}
			}
		}
		for i := range deciding {
			mf, ok := engineFile(&deciding[i])
			if !ok || !engine.DecideTag(mf, gc, cfg.Filters.Radarr).ShouldHave {
				continue
			}
			if here := target(&deciding[i]); here != nil {
				n++
				if !hasTag(here, g.Tag) {
					missing++
				}
			}
		}
		out.Library[g.ID] = inLibrary
		out.Matches[g.ID] = n
		out.Missing[g.ID] = missing
	}
	out.Total = len(seen)

	out.Shared = filterTagsInUse(cfg, tagID, r.URL.Query().Get("tag"))
	for i := range items {
		if items[i].MovieFile != nil {
			out.Files++
		}
	}
	for i := range deciding {
		mf, ok := engineFile(&deciding[i])
		here := target(&deciding[i])
		if !ok || here == nil {
			continue
		}
		for k := range out.Shared {
			t := &out.Shared[k]
			if !engine.DecideFilterTag(mf, true, t.filters).ShouldHave {
				continue
			}
			t.Matches++
			if !hasTag(here, t.Tag) {
				t.Missing++
			}
		}
	}
	writeJSON(w, out)
}

// engineFile is the part of a movie's file the tag decision reads. False
// without a file.
func engineFile(it *arr.Item) (engine.MovieFile, bool) {
	if it.MovieFile == nil {
		return engine.MovieFile{}, false
	}
	return engine.MovieFile{RelativePath: it.MovieFile.RelativePath, SceneName: it.MovieFile.SceneName, ReleaseGroup: it.MovieFile.ReleaseGroup}, true
}

// copySource returns the instance whose tags are copied to inst, or nil
// when inst is tagged on its own. picked is what the result on the
// page did: an instance id, "none", or empty to go by the rules that are on and
// then the last runs.
func copySource(cfg core.Config, inst *core.Instance, picked string) *core.Instance {
	byID := func(id string) *core.Instance {
		for i := range cfg.Instances {
			if cfg.Instances[i].ID == id && id != inst.ID && cfg.Instances[i].Type == inst.Type {
				return &cfg.Instances[i]
			}
		}
		return nil
	}
	if picked == "none" {
		return nil
	}
	if src := byID(picked); src != nil {
		return src
	}
	// A rule that copies from inst: then inst decides, and is no copy.
	var src *core.Instance
	source := false
	rule := func(from, to string) {
		if from == inst.ID {
			source = true
		} else if f := byID(from); f != nil && src == nil && to == inst.ID {
			src = f
		}
	}
	for _, j := range cfg.Schedules {
		if f := byIDAny(cfg, j.InstanceID); j.Enabled && j.Options.SyncToSecondary && f != nil {
			rule(j.InstanceID, resolveSyncTarget(cfg, f, f.Type, j.Options.SyncToInstanceID))
		}
	}
	for i := range cfg.WebhookRules {
		r := &cfg.WebhookRules[i]
		if !r.Enabled || !slices.Contains(r.Functions, core.WebhookFnSyncToSecondary) {
			continue
		}
		if t := pickSyncTarget(r, cfg); t != nil {
			rule(r.InstanceID, t.ID)
		}
	}
	if source {
		return nil
	}
	if src != nil {
		return src
	}
	releaseGroupRunsMu.Lock()
	runs := readReleaseGroupRuns()
	releaseGroupRunsMu.Unlock()
	var newest time.Time
	for id, run := range runs {
		f := byID(id)
		if f == nil {
			continue
		}
		for _, g := range run.Groups {
			// Rows an older run left behind do not count.
			if g.SecondaryInstanceID == inst.ID && g.At != nil && g.At.Equal(run.At) && g.At.After(newest) {
				newest, src = *g.At, f
			}
		}
	}
	// A later run on inst itself: no copy any more.
	if runs[inst.ID].At.After(newest) {
		return nil
	}
	return src
}

func byIDAny(cfg core.Config, id string) *core.Instance {
	for i := range cfg.Instances {
		if cfg.Instances[i].ID == id {
			return &cfg.Instances[i]
		}
	}
	return nil
}

// sharedTag is one tag for everything that passes the filters, such as
// lossless-web, with the same numbers as a release group.
type sharedTag struct {
	Tag     string `json:"tag"`
	Rule    string `json:"rule,omitempty"` // the rule whose own filters were used; empty = the Filters page
	Matches int    `json:"matches"`        // movies that pass the filters
	Missing int    `json:"missing"`        // those without the tag

	filters engine.FilterConfig
}

// filterTagsInUse lists the one tags for everything: those a rule sets,
// those an earlier run set that still exist in the instance, and picked
// when it is a valid name. Sorted, each once, without names a release
// group on the list has. A rule has its own filters, so its tag is
// counted with those; picked is counted with the Filters page, as in
// Scan and tag. With more than one rule, one that is on goes first.
func filterTagsInUse(cfg core.Config, tagID map[string]int, picked string) []sharedTag {
	groups := map[string]bool{}
	for _, g := range cfg.ReleaseGroups {
		if g.Type == "radarr" {
			groups[strings.ToLower(g.Tag)] = true
		}
	}
	out := []sharedTag{}
	add := func(tag, rule string, filters *engine.FilterConfig) {
		tag = strings.ToLower(strings.TrimSpace(tag))
		if tag == "" || groups[tag] || slices.ContainsFunc(out, func(t sharedTag) bool { return t.Tag == tag }) {
			return
		}
		t := sharedTag{Tag: tag, filters: cfg.Filters.Radarr}
		if filters != nil {
			t.Rule, t.filters = rule, *filters
		}
		out = append(out, t)
	}
	if reTagName.MatchString(picked) {
		add(picked, "", nil)
	}
	for _, on := range []bool{true, false} {
		for _, j := range cfg.Schedules {
			if j.Enabled == on && (j.Options.TagSource == "filter-only" || j.Options.AlsoFilterTag) {
				add(j.Options.FilterOnlyTag, j.Name, j.Filters)
			}
		}
		for _, r := range cfg.WebhookRules {
			if r.Enabled == on && (r.TagSource == "filter-only" || r.AlsoFilterTag) {
				add(r.FilterOnlyTag, r.Name, r.Filters)
			}
		}
	}
	releaseGroupRunsMu.Lock()
	runs := readReleaseGroupRuns()
	releaseGroupRunsMu.Unlock()
	for _, run := range runs {
		for _, g := range run.Groups {
			if _, exists := tagID[strings.ToLower(g.Tag)]; g.GroupID == "" && exists {
				add(g.Tag, "", nil)
			}
		}
	}
	slices.SortFunc(out, func(a, b sharedTag) int { return strings.Compare(a.Tag, b.Tag) })
	return out
}
