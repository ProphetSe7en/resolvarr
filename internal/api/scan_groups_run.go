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
	if f := cfg.Filters.Radarr; !f.Quality && !f.Audio && !f.Video && (req.FilterTag != "" || req.NewGroups != newGroupsIgnore || hasFilteredGroup(cfg, inst.Type)) {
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
// other instance, as a run with a copy does. Each tag is looked at on its
// own (tagOrigin): when some tags are copied here, one that is neither
// copied nor set here has no Matches. The result on the page, if any, is
// described by ?from= (the instance it copied from, or "none"), ?ranGroups=1,
// ?skipped= (tags of groups it left out) and ?ranTag= (what it tagged);
// otherwise the rules decide.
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
		Own     []string       `json:"own,omitempty"`  // with From: groups whose tag is set here, not copied
		// FromBy is the source per group ID or "shared:" + tag, when tags
		// come from more than one instance. From then names them all.
		FromBy map[string]string `json:"fromBy,omitempty"`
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
	q := r.URL.Query()
	shown := shownRun{from: q.Get("from"), groups: q.Get("ranGroups") == "1", tag: strings.ToLower(q.Get("ranTag"))}
	if v := q.Get("skipped"); v != "" {
		shown.skipped = strings.Split(strings.ToLower(v), ",")
	}
	releaseGroupRunsMu.Lock()
	runs := readReleaseGroupRuns()
	releaseGroupRunsMu.Unlock()

	groupOrigin := map[string]tagOrigin{}
	sharedOrigin := map[string]tagOrigin{}
	fromBy := map[string]string{}
	sources := []string{}
	see := func(row string, o tagOrigin) tagOrigin {
		if o.from != nil {
			fromBy[row] = o.from.Name
			if !slices.Contains(sources, o.from.Name) {
				sources = append(sources, o.from.Name)
			}
		}
		return o
	}
	for _, g := range cfg.ReleaseGroups {
		if g.Type == inst.Type {
			groupOrigin[g.ID] = see(g.ID, originOf(cfg, inst, runs, shown, &g, ""))
		}
	}
	shared := filterTagsInUse(cfg, tagID, q.Get("tag"))
	for _, t := range shared {
		sharedOrigin[t.Tag] = see("shared:"+t.Tag, originOf(cfg, inst, runs, shown, nil, t.Tag))
	}
	copied := len(sources) > 0 // some tag is copied here
	out.From = strings.Join(sources, " and ")
	if len(sources) > 1 {
		out.FromBy = fromBy
	}

	// The movies that decide who gets a copied tag, per instance, as the
	// file there and the movie here. A movie not here is left out.
	type decided struct {
		file engine.MovieFile
		here *arr.Item
	}
	own := make([]decided, 0, len(items))
	byTmdb := make(map[int]*arr.Item, len(items))
	for i := range items {
		if mf, ok := engineFile(&items[i]); ok {
			own = append(own, decided{mf, &items[i]})
		}
		if items[i].TmdbID > 0 {
			byTmdb[items[i].TmdbID] = &items[i]
		}
	}
	bySource := map[string][]decided{}
	deciding := func(o tagOrigin) ([]decided, error) {
		if o.from == nil {
			return own, nil
		}
		if d, ok := bySource[o.from.ID]; ok {
			return d, nil
		}
		there, err := s.arrClientFor(o.from).ListItems(r.Context(), o.from.Type)
		if err != nil {
			return nil, err
		}
		d := []decided{}
		for i := range there {
			mf, ok := engineFile(&there[i])
			if here := byTmdb[there[i].TmdbID]; ok && here != nil {
				d = append(d, decided{mf, here})
			}
		}
		bySource[o.from.ID] = d
		return d, nil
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
		for _, d := range own {
			if engine.DecideTag(d.file, gc, cfg.Filters.Radarr).Matched {
				inLibrary++
				seen[d.here.ID] = struct{}{}
			}
		}
		out.Library[g.ID] = inLibrary
		o := groupOrigin[g.ID]
		if copied && o.from == nil {
			if !o.own {
				continue
			}
			out.Own = append(out.Own, g.ID)
		}
		movies, err := deciding(o)
		if err != nil {
			writeError(w, 502, "arr list items: "+err.Error())
			return
		}
		for _, d := range movies {
			if engine.DecideTag(d.file, gc, cfg.Filters.Radarr).ShouldHave {
				n++
				if !hasTag(d.here, g.Tag) {
					missing++
				}
			}
		}
		out.Matches[g.ID] = n
		out.Missing[g.ID] = missing
	}
	out.Total = len(seen)
	out.Files = len(own)

	for _, t := range shared {
		o := sharedOrigin[t.Tag]
		if copied && o.from == nil {
			if !o.own {
				continue
			}
			t.Own = true
		}
		movies, err := deciding(o)
		if err != nil {
			writeError(w, 502, "arr list items: "+err.Error())
			return
		}
		for _, d := range movies {
			if engine.DecideFilterTag(d.file, true, t.filters).ShouldHave {
				t.Matches++
				if !hasTag(d.here, t.Tag) {
					t.Missing++
				}
			}
		}
		out.Shared = append(out.Shared, t)
	}
	writeJSON(w, out)
}

// engineFile is the part of a movie's file the tag decision reads. False
// without a file.
func engineFile(it *arr.Item) (engine.MovieFile, bool) {
	if it.MovieFile == nil {
		return engine.MovieFile{}, false
	}
	return movieFileOf(*it), true
}

// movieFileOf is the part of a movie's file every tag decision reads:
// the names for the quality and audio filters, and the media info the
// Arr read from the file for the Video filter. Empty without a file.
func movieFileOf(it arr.Item) engine.MovieFile {
	f := it.MovieFile
	if f == nil {
		return engine.MovieFile{}
	}
	mf := engine.MovieFile{RelativePath: f.RelativePath, SceneName: f.SceneName, ReleaseGroup: f.ReleaseGroup}
	if f.MediaInfo != nil {
		mf.VideoRange, mf.MediaInfoKnown = f.MediaInfo.VideoDynamicRangeType, true
	}
	return mf
}

// tagOrigin says who decides which movies in an instance get a tag: another
// instance the tag is copied from, or (own) the instance itself. Neither
// when nothing sets the tag there.
type tagOrigin struct {
	from *core.Instance
	own  bool
}

// shownRun is the result on the page, seen from one instance: the instance
// it copied from, "none" when it ran there, or empty when it did not touch
// it; and whether it set release group tags and which one tag for
// everything.
type shownRun struct {
	from    string
	groups  bool
	skipped []string // tags of groups it left out
	tag     string
}

// originOf finds the origin of a release group's tag (group) or, with a nil
// group, of one tag for everything (shared) in inst: the result on the page first, then the
// rules that are on, then the last runs.
func originOf(cfg core.Config, inst *core.Instance, runs map[string]lastTagRun, shown shownRun, group *core.ReleaseGroup, shared string) tagOrigin {
	other := func(id string) *core.Instance {
		if f := byIDAny(cfg, id); f != nil && id != inst.ID && f.Type == inst.Type {
			return f
		}
		return nil
	}
	isGroup := group != nil
	if (isGroup && shown.groups && !slices.Contains(shown.skipped, strings.ToLower(group.Tag))) || (!isGroup && shown.tag == shared) {
		if shown.from == "none" {
			return tagOrigin{own: true}
		}
		if f := other(shown.from); f != nil {
			return tagOrigin{from: f}
		}
	}

	// Whether a rule sets this tag. ids: the rule's own list of groups.
	sets := func(source string, also bool, filterTag string, all bool, ids []string) bool {
		if isGroup {
			return source != "filter-only" && (all || slices.Contains(ids, group.ID))
		}
		return (source == "filter-only" || also) && strings.EqualFold(strings.TrimSpace(filterTag), shared)
	}
	// A rule that copies the tag from inst: then inst decides, and is no copy.
	var from *core.Instance
	source, own := false, false
	rule := func(at, to string) {
		switch f := other(at); {
		case at == inst.ID:
			own = true
			source = source || to != ""
		case f != nil && from == nil && to == inst.ID:
			from = f
		}
	}
	for _, j := range cfg.Schedules {
		o := j.Options
		tags := j.Mode == core.JobModeTag || (j.Mode == core.JobModeCombined && slices.Contains(o.CombinedModes, core.JobModeTag))
		f := byIDAny(cfg, j.InstanceID)
		if !j.Enabled || strings.EqualFold(o.RunMode, "preview") || !tags || f == nil || !sets(o.TagSource, o.AlsoFilterTag, o.FilterOnlyTag, len(j.ReleaseGroupIDs) == 0, j.ReleaseGroupIDs) ||
			(isGroup && len(o.RunForGroups) > 0 && !slices.Contains(o.RunForGroups, group.ID)) {
			continue
		}
		to := ""
		if o.SyncToSecondary {
			to = resolveSyncTarget(cfg, f, f.Type, o.SyncToInstanceID)
		}
		rule(j.InstanceID, to)
	}
	for i := range cfg.WebhookRules {
		r := &cfg.WebhookRules[i]
		if !r.Enabled || !slices.Contains(r.Functions, core.WebhookFnTagReleaseGroups) ||
			!sets(r.TagSource, r.AlsoFilterTag, r.FilterOnlyTag, r.ReleaseGroupIDs == nil, r.ReleaseGroupIDs) {
			continue
		}
		to := ""
		if slices.Contains(r.Functions, core.WebhookFnSyncToSecondary) {
			if t := pickSyncTarget(r, cfg); t != nil {
				to = t.ID
			}
		}
		rule(r.InstanceID, to)
	}
	if source {
		return tagOrigin{own: true}
	}
	if from != nil {
		return tagOrigin{from: from}
	}
	if own {
		return tagOrigin{own: true}
	}

	// The last runs. For a group only rows of the newest run that set
	// release group tags count, not rows an older run left behind. A group
	// that is on must be among them; one that is off never is, and goes by
	// the others.
	var newest time.Time
	var res tagOrigin
	for id, run := range runs {
		var at time.Time
		copiedHere, listed := false, false
		for _, g := range run.Groups {
			if g.At == nil || (g.GroupID != "") != isGroup || (!isGroup && !strings.EqualFold(g.Tag, shared)) || g.At.Before(at) {
				continue
			}
			same := g.At.Equal(at)
			copiedHere = g.SecondaryInstanceID == inst.ID || (same && copiedHere)
			listed = !isGroup || strings.EqualFold(g.Tag, group.Tag) || (same && listed)
			at = *g.At
		}
		if isGroup && group.Enabled && !listed {
			continue
		}
		if !at.After(newest) {
			continue
		}
		if id == inst.ID {
			newest, res = at, tagOrigin{own: true}
		} else if f := other(id); f != nil && copiedHere {
			newest, res = at, tagOrigin{from: f}
		}
	}
	return res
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
	Own     bool   `json:"own,omitempty"`  // set here, in an instance that gets other tags copied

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
