// release_group_stats.go: how many movies each release group tag is on,
// and what a Tag run changed.
//
// Every Tag run (Preview and Apply, every trigger) fills
// scanResponse.GroupStats: per group the movies with the tag after the
// run, plus how many it added and removed, on the primary and on the
// mirror instance. The numbers come from the run's own data (the
// movies' tags before the run and the add / remove sets), so no extra
// calls to Radarr are made.
//
// An Apply run also stores its numbers as the instance's "last Tag
// run", which the Release groups page shows as the change per group.

package api

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/utils"
)

// scanGroupStat is one release group's numbers in a Tag run.
type scanGroupStat struct {
	GroupID string `json:"groupId,omitempty"` // empty for the Filters only tag
	Tag     string `json:"tag"`
	Display string `json:"display"`
	Tagged  int    `json:"tagged"`  // movies with the tag after the run (would have, in a Preview)
	Added   int    `json:"added"`   // movies the run added the tag to
	Removed int    `json:"removed"` // movies the run took the tag off
	// The mirror instance, when the run copies the tags there.
	SecondaryTagged  int `json:"secondaryTagged,omitempty"`
	SecondaryAdded   int `json:"secondaryAdded,omitempty"`
	SecondaryRemoved int `json:"secondaryRemoved,omitempty"`
	// Set on stored rows only (release-group-runs.json): when the run
	// that last covered this group ran, and its mirror instance.
	At                  *time.Time `json:"at,omitempty"`
	SecondaryInstanceID string     `json:"secondaryInstanceId,omitempty"`
}

// groupStatSide is one instance's view: its movies with their tags
// before the run, the label to id map, and the run's add / remove sets
// keyed by label.
type groupStatSide struct {
	items   []arr.Item
	tagToID map[string]int
	add     map[string]map[int]struct{}
	remove  map[string]map[int]struct{}
}

// count returns the movies with the tag after the run, and how many the
// run added and removed.
func (sd groupStatSide) count(tag string) (tagged, added, removed int) {
	have := make(map[int]struct{})
	if id, ok := sd.tagToID[tag]; ok {
		for _, it := range sd.items {
			for _, t := range it.Tags {
				if t == id {
					have[it.ID] = struct{}{}
					break
				}
			}
		}
	}
	for id := range sd.add[tag] {
		if _, ok := have[id]; !ok {
			have[id] = struct{}{}
			added++
		}
	}
	for id := range sd.remove[tag] {
		if _, ok := have[id]; ok {
			delete(have, id)
			removed++
		}
	}
	return len(have), added, removed
}

// buildGroupStats returns one row per tag, most tagged first. Groups
// that share a tag share one row (the numbers are per tag), named after
// all of them. sec is nil when the run does not mirror to another
// instance.
func buildGroupStats(groups []core.ReleaseGroup, prim groupStatSide, sec *groupStatSide) []scanGroupStat {
	out := make([]scanGroupStat, 0, len(groups))
	byTag := map[string]int{}
	for _, g := range groups {
		name := g.Display
		if name == "" {
			name = g.Tag
		}
		if i, ok := byTag[g.Tag]; ok {
			out[i].Display += ", " + name
			continue
		}
		byTag[g.Tag] = len(out)
		row := scanGroupStat{GroupID: g.ID, Tag: g.Tag, Display: name}
		row.Tagged, row.Added, row.Removed = prim.count(g.Tag)
		if sec != nil {
			row.SecondaryTagged, row.SecondaryAdded, row.SecondaryRemoved = sec.count(g.Tag)
		}
		out = append(out, row)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Tagged != out[j].Tagged {
			return out[i].Tagged > out[j].Tagged
		}
		return out[i].Display < out[j].Display
	})
	return out
}

// secStatSide returns the mirror side, or nil when the run has none.
func secStatSide(sync bool, items []arr.Item, tagToID map[string]int, add, remove map[string]map[int]struct{}) *groupStatSide {
	if !sync {
		return nil
	}
	return &groupStatSide{items: items, tagToID: tagToID, add: add, remove: remove}
}

func secStatID(sync bool, sec *core.Instance) string {
	if !sync || sec == nil {
		return ""
	}
	return sec.ID
}

// ===== Last Tag run per instance =====

// releaseGroupRunsPath holds the last Apply Tag run per instance. A var
// so tests can point it at a temp dir.
var releaseGroupRunsPath = "/config/release-group-runs.json"

var releaseGroupRunsMu sync.Mutex

// lastTagRun is what the Release groups page reads: per tag, the
// numbers from the last Apply run that covered it. Runs that cover only
// some groups (a rule's own group list, Filters only) update just those
// rows. At is the newest run.
type lastTagRun struct {
	At     time.Time       `json:"at"`
	Groups []scanGroupStat `json:"groups"`
}

func readReleaseGroupRuns() map[string]lastTagRun {
	out := map[string]lastTagRun{}
	data, err := os.ReadFile(releaseGroupRunsPath)
	if err != nil {
		return out
	}
	if json.Unmarshal(data, &out) != nil {
		return map[string]lastTagRun{}
	}
	return out
}

// saveLastTagRun stores an Apply run's numbers for the instance. Best
// effort: a failed write only loses the change column on the page.
func saveLastTagRun(instanceID, secondaryID string, stats []scanGroupStat, at time.Time) {
	if instanceID == "" {
		return
	}
	releaseGroupRunsMu.Lock()
	defer releaseGroupRunsMu.Unlock()
	all := readReleaseGroupRuns()
	run := all[instanceID]
	at = at.UTC()
	idx := map[string]int{}
	for i, g := range run.Groups {
		idx[g.Tag] = i
	}
	for _, g := range stats {
		g.At = &at
		g.SecondaryInstanceID = secondaryID
		if i, ok := idx[g.Tag]; ok {
			run.Groups[i] = g
		} else {
			idx[g.Tag] = len(run.Groups)
			run.Groups = append(run.Groups, g)
		}
	}
	run.At = at
	all[instanceID] = run
	data, err := json.Marshal(all)
	if err != nil {
		return
	}
	_ = utils.AtomicWriteFile(releaseGroupRunsPath, data, 0o644)
}

// handleLastTagRun: GET /api/instances/{id}/release-groups/last-run.
// Returns {} when the instance has no Apply Tag run yet.
func (s *Server) handleLastTagRun(w http.ResponseWriter, r *http.Request) {
	inst := s.instanceByID(w, r.PathValue("id"))
	if inst == nil {
		return
	}
	releaseGroupRunsMu.Lock()
	run, ok := readReleaseGroupRuns()[inst.ID]
	releaseGroupRunsMu.Unlock()
	if !ok {
		writeJSON(w, map[string]any{})
		return
	}
	// The page is about release groups: the time is the last run that
	// tagged groups. A run that only set the one tag for everything
	// keeps its row but does not count as one.
	run.At = time.Time{}
	for _, g := range run.Groups {
		if g.GroupID != "" && g.At != nil && g.At.After(run.At) {
			run.At = *g.At
		}
	}
	if run.At.IsZero() {
		writeJSON(w, map[string]any{"groups": run.Groups})
		return
	}
	writeJSON(w, run)
}
