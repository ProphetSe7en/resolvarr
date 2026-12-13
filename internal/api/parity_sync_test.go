package api

// Sync to secondary parity: the tags a second Radarr ends up with are
// the same whether the mirror runs from Library scan, a scheduled Tag
// rule or the webhook, for release groups and for filter-only.
//
// The secondary holds the same movies under other IDs and with its own
// (different) files, so a path that decided from the secondary's file
// instead of the primary's shows up. It also lacks two of the primary's
// movies and has one movie the primary does not.
//
// Reference: what the primary should carry (Library scan preview). For
// every movie on both sides where the primary has a file, the
// secondary must end with exactly that set of managed tags. Tags the
// rule does not manage are never touched.
//
// Where the paths differ by design, the test pins it:
//   - Library scan and schedules also clean up the secondary: a movie
//     only the secondary has, or one whose primary copy has no file,
//     loses its managed tags.
//   - The webhook only acts on the imported movie, so those movies are
//     left alone.
//   - "Adds only" (SyncSkipOrphanCleanup) on a rule never removes.

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
	"resolvarr/internal/core/engine"
)

const (
	syncSecOnlyID = 9001 // movie only the secondary has
	syncForeign   = "foreign-tag"
)

// syncMissing: primary movies the secondary does not have.
var syncMissing = map[int]bool{3: true, 7: true}

func secID(primaryID int) int { return 1000 + primaryID }

// newSyncSecondary builds the secondary library. With tagged, every
// movie starts with all labels plus a tag the rule does not manage.
func newSyncSecondary(t *testing.T, labels []string, tagged bool) *parityArr {
	t.Helper()
	var items []arr.Item
	for _, m := range parityLibrary {
		if syncMissing[m.ID] {
			continue
		}
		items = append(items, arr.Item{
			ID: secID(m.ID), TmdbID: m.Tmdb, Title: "Movie " + strconv.Itoa(m.ID),
			// A different release: no group, no quality, no audio. If
			// the secondary's own file drove the decision, nothing
			// would ever be tagged there.
			MovieFile: &arr.MovieFile{ID: 5000 + m.ID, RelativePath: "Other.Release.mkv", ReleaseGroup: "OTHER"},
		})
	}
	items = append(items, arr.Item{ID: syncSecOnlyID, TmdbID: 999999, Title: "Secondary only",
		MovieFile: &arr.MovieFile{ID: 5999, RelativePath: "Secondary.Only.mkv"}})
	f := newFakeLibrary(t, items, append(append([]string(nil), labels...), syncForeign), false)
	if tagged {
		f.mu.Lock()
		var all []int
		for _, tg := range f.tags {
			all = append(all, tg.ID)
		}
		for i := range f.items {
			f.items[i].Tags = append([]int(nil), all...)
		}
		f.mu.Unlock()
	}
	return f
}

// newSyncServer: primary radarr-1 and secondary radarr-2.
func newSyncServer(t *testing.T, primary, secondary *parityArr, filters engine.FilterConfig) *Server {
	t.Helper()
	s := newParityServer(t, primary, filters)
	if err := s.App.Config.Update(func(c *core.Config) {
		c.Instances = append(c.Instances, core.Instance{ID: "radarr-2", Type: "radarr", Name: "Radarr 2", URL: secondary.server.URL, APIKey: "test-key"})
	}); err != nil {
		t.Fatalf("add secondary: %v", err)
	}
	return s
}

// secondaryFinal: the secondary's tags after the edits it received,
// keyed by the primary movie ID (secondary-only movie under its own ID).
func secondaryFinal(labels []string, tagged bool, f *parityArr) map[int][]string {
	out := map[int][]string{}
	ids := []int{syncSecOnlyID}
	for _, m := range parityLibrary {
		if !syncMissing[m.ID] {
			ids = append(ids, m.ID)
		}
	}
	for _, id := range ids {
		sid := id
		if id != syncSecOnlyID {
			sid = secID(id)
		}
		set := map[string]bool{}
		if tagged {
			for _, l := range labels {
				set[l] = true
			}
			set[syncForeign] = true
		}
		f.mu.Lock()
		for key, got := range f.edits {
			if !got[sid] {
				continue
			}
			action, tag, _ := strings.Cut(key, ":")
			set[tag] = action == "add"
		}
		f.mu.Unlock()
		var tags []string
		for tg, on := range set {
			if on {
				tags = append(tags, tg)
			}
		}
		sort.Strings(tags)
		out[id] = tags
	}
	return out
}

// wantSecondary: what the secondary should carry on movies both sides
// have, from the primary reference. keepOthers adds the starting tags
// the reference does not manage.
func wantSecondary(ref tagSet, tagged bool) map[int][]string {
	out := map[int][]string{}
	for _, m := range parityLibrary {
		if syncMissing[m.ID] || m.NoFile {
			continue
		}
		tags := append([]string(nil), ref[m.ID]...)
		if tagged {
			tags = append(tags, syncForeign)
		}
		sort.Strings(tags)
		out[m.ID] = tags
	}
	return out
}

func compareSecondary(t *testing.T, path string, got, want map[int][]string) {
	t.Helper()
	for id, w := range want {
		g := got[id]
		if strings.Join(g, ",") != strings.Join(w, ",") {
			t.Errorf("%s: secondary copy of movie %d has %v, primary decision %v", path, id, g, w)
		}
	}
}

// fireSync runs the rule's Tag Release Groups then Sync on one movie,
// as the dispatcher does on a Download event.
func fireSync(t *testing.T, s *Server, primary *parityArr, rule *core.WebhookRule, m parityMovie) {
	t.Helper()
	fireTagWebhook(t, s, primary, rule, m)
	body, _ := json.Marshal(map[string]any{
		"eventType":          "Download",
		"downloadClientType": "qBittorrent",
		"movie":              map[string]any{"id": m.ID, "tmdbId": m.Tmdb, "title": "Movie " + strconv.Itoa(m.ID)},
		"movieFile":          map[string]any{"id": 100 + m.ID, "relativePath": m.Rel, "sceneName": m.Scene, "releaseGroup": m.RG},
	})
	env := &connectEventEnvelope{EventType: string(core.WebhookEventDownload)}
	res := s.dispatchSyncToSecondary(context.Background(), rule, s.App.Config.Get(), env, body)
	if !res.OK {
		t.Fatalf("sync movie %d: %s (%v)", m.ID, res.Summary, res.Err)
	}
}

type syncMode struct {
	name      string
	labels    []string
	tagSource string
	also      bool // group tags and the one tag for everything
}

func syncModes() []syncMode {
	return []syncMode{
		{"release-groups", allGroupLabels(), "", false},
		{"filter-only", append(allGroupLabels(), parityFilterOnlyTag), "filter-only", false},
		{"both", append(allGroupLabels(), parityFilterOnlyTag), "", true},
	}
}

func TestSyncParity(t *testing.T) {
	for _, mode := range syncModes() {
		for _, pf := range parityFilters {
			fc := pf.Cfg
			fo := ""
			if mode.tagSource == "filter-only" || mode.also {
				fo = parityFilterOnlyTag
			}
			name := mode.name + "/" + pf.Name

			// Reference: the primary's decisions (all groups).
			p := newParityArr(t, mode.labels, false)
			sec := newSyncSecondary(t, mode.labels, false)
			s := newSyncServer(t, p, sec, fc)
			ref := desiredFromScan(t, postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "preview", Action: "tag", TagSource: mode.tagSource, FilterOnlyTag: fo, AlsoFilterTag: mode.also}))
			// Managed: enabled Radarr groups, or the filter-only tag. Any
			// other starting tag (disabled group, Sonarr group) stays.
			var managed []string
			if fo != "" {
				managed = []string{fo}
			}
			if mode.tagSource == "" {
				for _, g := range parityGroups {
					if g.Enabled && g.Type == "radarr" {
						managed = append(managed, g.Tag)
					}
				}
			}
			var unmanaged []string
			for _, l := range mode.labels {
				if !contains(managed, l) {
					unmanaged = append(unmanaged, l)
				}
			}

			for _, tagged := range []bool{false, true} {
				start := "clean"
				if tagged {
					start = "tagged"
				}
				want := wantSecondary(ref, tagged)
				// Tags the mode does not manage stay as they started.
				if tagged {
					for id := range want {
						want[id] = append(want[id], unmanaged...)
						sort.Strings(want[id])
					}
				}

				// A. Library scan with sync.
				p = newParityArr(t, mode.labels, false)
				sec = newSyncSecondary(t, mode.labels, tagged)
				s = newSyncServer(t, p, sec, fc)
				postScanRun(t, s, scanRunRequest{InstanceID: "radarr-1", Mode: "apply", Action: "tag", TagSource: mode.tagSource, FilterOnlyTag: fo, AlsoFilterTag: mode.also, SyncToInstanceID: "radarr-2"})
				scanFinal := secondaryFinal(mode.labels, tagged, sec)
				compareSecondary(t, name+"/"+start+" Library scan", scanFinal, want)
				// Cleanup: secondary-only movie and the no-file primary movie
				// lose every managed tag.
				for _, id := range []int{syncSecOnlyID, noFileMovieID()} {
					for _, tg := range scanFinal[id] {
						if contains(managed, tg) {
							t.Errorf("%s/%s Library scan: movie %d kept managed tag %q", name, start, id, tg)
						}
					}
				}

				// B. Scheduled Tag rule with sync.
				p = newParityArr(t, mode.labels, false)
				sec = newSyncSecondary(t, mode.labels, tagged)
				s = newSyncServer(t, p, sec, decoyFor(fc))
				runParitySchedule(t, s, core.ScheduledJob{
					ID: "job-sync", Mode: core.JobModeTag, InstanceID: "radarr-1", Filters: &fc,
					Options: core.JobOptions{RunMode: "apply", TagSource: mode.tagSource, FilterOnlyTag: fo, AlsoFilterTag: mode.also, SyncToSecondary: true, SyncToInstanceID: "radarr-2"},
				})
				compareSecondary(t, name+"/"+start+" Scheduled Tag", secondaryFinal(mode.labels, tagged, sec), scanFinal)
				if got := secondaryFinal(mode.labels, tagged, sec); strings.Join(flat(got), "|") != strings.Join(flat(scanFinal), "|") {
					t.Errorf("%s/%s: schedule left the secondary as %v, Library scan as %v", name, start, got, scanFinal)
				}

				// C. Webhook: Tag Release Groups + Sync on every import.
				for _, addsOnly := range []bool{false, true} {
					p = newParityArr(t, mode.labels, false)
					sec = newSyncSecondary(t, mode.labels, tagged)
					s = newSyncServer(t, p, sec, decoyFor(fc))
					rule := &core.WebhookRule{
						ID: "rule-sync", InstanceID: "radarr-1", AppType: "radarr",
						Functions:             []core.WebhookFunction{core.WebhookFnTagReleaseGroups, core.WebhookFnSyncToSecondary},
						Filters:               &fc,
						TagSource:             mode.tagSource,
						FilterOnlyTag:         fo,
						AlsoFilterTag:         mode.also,
						SyncToInstanceID:      "radarr-2",
						SyncSkipOrphanCleanup: addsOnly,
					}
					if mode.tagSource == "" {
						rule.ReleaseGroupIDs = allGroupIDs()
					}
					for _, m := range parityLibrary {
						if !m.NoFile {
							fireSync(t, s, p, rule, m)
						}
					}
					got := secondaryFinal(mode.labels, tagged, sec)
					label := name + "/" + start + " Webhook"
					if addsOnly {
						label += " (adds only)"
						// Adds only: the reference tags are there, nothing removed.
						for id, w := range want {
							for _, tg := range w {
								if !contains(got[id], tg) {
									t.Errorf("%s: movie %d missing %q", label, id, tg)
								}
							}
						}
						if tagged {
							for id, g := range got {
								if len(g) != len(mode.labels)+1 {
									t.Errorf("%s: movie %d lost tags: %v", label, id, g)
								}
							}
						}
						continue
					}
					compareSecondary(t, label, got, want)
					// Outside the imported movies the webhook changes nothing.
					wantUntouched := secondaryFinal(mode.labels, tagged, newSyncSecondary(t, mode.labels, tagged))
					for _, id := range []int{syncSecOnlyID, noFileMovieID()} {
						if strings.Join(got[id], ",") != strings.Join(wantUntouched[id], ",") {
							t.Errorf("%s: movie %d outside the import changed to %v", label, id, got[id])
						}
					}
				}
			}
		}
	}
}

func noFileMovieID() int {
	for _, m := range parityLibrary {
		if m.NoFile {
			return m.ID
		}
	}
	return -1
}

func allGroupIDs() []string {
	var out []string
	for _, g := range parityGroups {
		out = append(out, g.ID)
	}
	return out
}

func contains(vs []string, v string) bool {
	for _, x := range vs {
		if x == v {
			return true
		}
	}
	return false
}

func flat(m map[int][]string) []string {
	var out []string
	for id, tags := range m {
		out = append(out, strconv.Itoa(id)+"="+strings.Join(tags, ","))
	}
	sort.Strings(out)
	return out
}
