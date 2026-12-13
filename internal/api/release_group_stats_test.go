package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

// Tag runs in other tests (Apply) store their numbers; keep them out
// of /config.
func init() {
	releaseGroupRunsPath = filepath.Join(os.TempDir(), "resolvarr-test-release-group-runs.json")
}

func set(ids ...int) map[int]struct{} {
	m := map[int]struct{}{}
	for _, id := range ids {
		m[id] = struct{}{}
	}
	return m
}

func TestBuildGroupStats_CountsAfterRun(t *testing.T) {
	// Movies 1-4. Tag "grpa" (id 10) is on 1 and 2 before the run; the
	// run adds 3 and removes 2. Tag "grpb" does not exist yet; the run
	// adds it to 4.
	items := []arr.Item{
		{ID: 1, Tags: []int{10}},
		{ID: 2, Tags: []int{10, 99}},
		{ID: 3},
		{ID: 4},
	}
	prim := groupStatSide{
		items:   items,
		tagToID: map[string]int{"grpa": 10},
		add:     map[string]map[int]struct{}{"grpa": set(3), "grpb": set(4)},
		remove:  map[string]map[int]struct{}{"grpa": set(2)},
	}
	groups := []core.ReleaseGroup{
		{ID: "b", Tag: "grpb", Display: "GrpB"},
		{ID: "a", Tag: "grpa", Display: "GrpA"},
		{ID: "c", Tag: "grpc", Display: "GrpC"},
	}
	got := buildGroupStats(groups, prim, nil)
	if len(got) != 3 {
		t.Fatalf("rows = %d", len(got))
	}
	// Most tagged first.
	if got[0].Display != "GrpA" || got[0].Tagged != 2 || got[0].Added != 1 || got[0].Removed != 1 {
		t.Errorf("GrpA = %+v", got[0])
	}
	if got[1].Display != "GrpB" || got[1].Tagged != 1 || got[1].Added != 1 || got[1].Removed != 0 {
		t.Errorf("GrpB = %+v", got[1])
	}
	if got[2].Tagged != 0 || got[2].Added != 0 || got[2].Removed != 0 {
		t.Errorf("GrpC = %+v", got[2])
	}
	if got[0].SecondaryTagged != 0 {
		t.Errorf("no mirror, got secondary numbers %+v", got[0])
	}
}

func TestBuildGroupStats_Mirror(t *testing.T) {
	prim := groupStatSide{items: []arr.Item{{ID: 1, Tags: []int{5}}}, tagToID: map[string]int{"grpa": 5}}
	sec := &groupStatSide{
		items:   []arr.Item{{ID: 7, Tags: []int{3}}, {ID: 8, Tags: []int{3}}, {ID: 9}},
		tagToID: map[string]int{"grpa": 3},
		add:     map[string]map[int]struct{}{"grpa": set(9)},
		remove:  map[string]map[int]struct{}{"grpa": set(8)}, // e.g. an orphan
	}
	got := buildGroupStats([]core.ReleaseGroup{{Tag: "grpa", Display: "GrpA"}, {ID: "x", Tag: "grpa", Display: "GrpA2"}}, prim, sec)
	if len(got) != 1 || got[0].Display != "GrpA, GrpA2" {
		t.Fatalf("shared tag should give one row, got %+v", got)
	}
	g := got[0]
	if g.Tagged != 1 || g.SecondaryTagged != 2 || g.SecondaryAdded != 1 || g.SecondaryRemoved != 1 {
		t.Errorf("got %+v", g)
	}
}

func TestSaveLastTagRun_RoundTrip(t *testing.T) {
	old := releaseGroupRunsPath
	releaseGroupRunsPath = filepath.Join(t.TempDir(), "runs.json")
	defer func() { releaseGroupRunsPath = old }()

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	saveLastTagRun("inst1", "inst2", []scanGroupStat{{Tag: "grpa", Tagged: 4, Added: 1}}, at)
	saveLastTagRun("inst3", "", []scanGroupStat{{Tag: "grpb"}}, at)
	all := readReleaseGroupRuns()
	r, ok := all["inst1"]
	if !ok || !r.At.Equal(at) || len(r.Groups) != 1 || r.Groups[0].Tagged != 4 || r.Groups[0].SecondaryInstanceID != "inst2" {
		t.Fatalf("inst1 = %+v ok=%v", r, ok)
	}
	if _, ok := all["inst3"]; !ok {
		t.Fatal("second instance lost")
	}

	// A later run covering another tag (Filters only, or a rule's own
	// group list) keeps grpa and updates only its own row.
	later := at.Add(time.Hour)
	saveLastTagRun("inst1", "", []scanGroupStat{{Tag: "lossless-web", Tagged: 9}}, later)
	r = readReleaseGroupRuns()["inst1"]
	if len(r.Groups) != 2 || r.Groups[0].Tag != "grpa" || !r.Groups[0].At.Equal(at) || !r.At.Equal(later) {
		t.Fatalf("after second run = %+v", r)
	}
}

func TestGroupCountsDetail(t *testing.T) {
	resp := &scanResponse{
		Mode:     "apply",
		Instance: scanInstanceInfo{Name: "Radarr (Web)"},
		GroupStats: []scanGroupStat{
			{GroupID: "g1", Display: "FLUX", Tagged: 42, Added: 3},
			{GroupID: "g2", Display: "CRUX", Tagged: 18, Added: 1, Removed: 2},
			{GroupID: "g3", Display: "Quiet", Tagged: 0},
		},
	}
	job := core.ScheduledJob{}
	if d := groupCountsDetail(job, resp); d != "" {
		t.Fatalf("option off, got %q", d)
	}
	job.Options.NotifyGroupCounts = true
	d := groupCountsDetail(job, resp)
	for _, want := range []string{"**Release groups in Radarr (Web):**", "FLUX  42  +3", "CRUX  18  +1 -2"} {
		if !strings.Contains(d, want) {
			t.Errorf("missing %q in\n%s", want, d)
		}
	}
	if strings.Contains(d, "Quiet") {
		t.Errorf("group with nothing listed:\n%s", d)
	}

	resp.Mode = "preview"
	resp.MirrorInstance = &scanInstanceInfo{Name: "Radarr (Remux)"}
	resp.GroupStats[0].SecondaryTagged = 40
	d = groupCountsDetail(job, resp)
	if !strings.Contains(d, "then Radarr (Remux)") || !strings.Contains(d, "Preview") || !strings.Contains(d, "40") {
		t.Errorf("mirror / preview missing:\n%s", d)
	}

	// A run that sets one tag for everything lists that tag, not groups.
	one := &scanResponse{
		Mode:       "apply",
		Instance:   scanInstanceInfo{Name: "Radarr (Web)"},
		GroupStats: []scanGroupStat{{Tag: "lossless-web", Display: "lossless-web", Tagged: 431}},
	}
	d = groupCountsDetail(job, one)
	if !strings.Contains(d, "**Tagged in Radarr (Web):**") || strings.Contains(d, "Release groups") {
		t.Errorf("one tag for everything:\n%s", d)
	}
}
