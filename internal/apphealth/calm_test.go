package apphealth

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A problem that is not there now is shown as solved at once, and comes
// back on the same row if it returns within a day.
func TestGoneIsShownSolved(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr, Name: "Prowlarr"}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	paused := []Issue{{Key: "indexer:6", Severity: SevWarning, Title: "Indexer NB is paused", Indexers: []string{"NB"}, ComesAndGoes: true}}
	m.hist.good("prowlarr:p", paused, at(0))
	m.hist.good("prowlarr:p", paused, at(time.Hour))
	m.hist.good("prowlarr:p", nil, at(2*time.Hour))
	v := m.View()
	i := v.Issues[0]
	if i.SolvedAt == nil || !i.SolvedAt.Equal(at(2*time.Hour)) || i.Watching == nil || !i.Watching.Equal(at(time.Hour).Add(stayOpen)) {
		t.Fatalf("not there now must show as solved and watched: %+v", i)
	}
	if v.Count != 0 || v.Apps[0].Issues != 0 || v.Apps[0].Status != "ok" {
		t.Errorf("must not count: %+v", v)
	}
	if !v.Report(at(2 * time.Hour)).OK() {
		t.Error("must not be in the summary")
	}
	m.hist.good("prowlarr:p", paused, at(5*time.Hour))
	v = m.View()
	if len(v.Issues) != 1 || v.Issues[0].SolvedAt != nil || v.Issues[0].Watching != nil || v.Issues[0].Times != 2 {
		t.Errorf("back within a day: the same row, open again: %+v", v.Issues)
	}
}

// Radarr can wait out its own pause of an indexer from Prowlarr after
// Prowlarr has no problem with it any more. That needs nothing done.
func TestArrWaitsWhileProwlarrIsClear(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr, Name: "Prowlarr"}, {ID: "radarr:1", Kind: KindRadarr, Name: "Radarr (Web)"}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	arr := func(names ...string) []Issue {
		return []Issue{{Key: "health:IndexerStatusCheck", Severity: SevWarning, Title: "Indexers unavailable", Help: "Press Test.", Indexers: names}}
	}
	phd := []Issue{{Key: "indexer:17", Severity: SevWarning, Title: "Indexer PHD is paused", Indexers: []string{"PHD"}, ComesAndGoes: true}}
	row := func(v View, app string) IssueView {
		for _, i := range v.Issues {
			if i.App == app {
				return i
			}
		}
		return IssueView{}
	}
	m.hist.good("prowlarr:p", nil, at(0))
	m.hist.good("radarr:1", arr("PHD"), at(0))
	v := m.View()
	r := row(v, "radarr:1")
	if r.Severity != SevInfo || !strings.Contains(r.Help, "Radarr (Web) paused it") || v.Count != 0 {
		t.Errorf("Prowlarr clear: %+v, count %d", r, v.Count)
	}
	if v.Apps[1].Issues != 0 || v.Apps[1].Status != "ok" {
		t.Errorf("the app must show as fine: %+v", v.Apps[1])
	}
	if rep := v.Report(at(0)); !rep.OK() {
		t.Errorf("must not be in the summary: %+v", rep)
	}
	// Prowlarr has it paused too: then the row is Prowlarr's, a warning.
	m.hist.good("prowlarr:p", phd, at(time.Minute))
	m.hist.good("radarr:1", arr("PHD"), at(time.Minute))
	v = m.View()
	if r := row(v, "prowlarr:p"); r.Severity != SevWarning || r.SolvedAt != nil {
		t.Errorf("Prowlarr paused: %+v", v.Issues)
	}
	// An indexer Radarr has of its own is not Prowlarr's to clear.
	m2 := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	m2.hist.good("prowlarr:p", nil, at(0))
	m2.hist.good("radarr:1", arr(ownIndexer+"Own"), at(0))
	if r := row(m2.View(), "radarr:1"); r.Severity != SevWarning {
		t.Errorf("own indexer: %+v", r)
	}
	// Prowlarr not read: nobody knows, so the warning stays.
	m3 := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	m3.hist.good("prowlarr:p", nil, at(0))
	m3.hist.bad("prowlarr:p", "", errors.New("down"), at(time.Minute))
	m3.hist.good("radarr:1", arr("PHD"), at(time.Minute))
	if r := row(m3.View(), "radarr:1"); r.Severity != SevWarning {
		t.Errorf("Prowlarr not read: %+v", r)
	}
	// No Prowlarr on the page at all.
	apps[0].Off = true
	if r := row(m2.View(), "radarr:1"); r.Severity != SevWarning {
		t.Errorf("Prowlarr off: %+v", r)
	}
}

// A warning that has lasted for hours is not a short pause any more, and an
// app that cannot reach Prowlarr looks the same to Prowlarr: it stays a
// warning. So does the long-term check.
func TestArrWaitsOnlyForAShortTime(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr}, {ID: "radarr:1", Kind: KindRadarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	short := []Issue{{Key: "health:IndexerStatusCheck", Severity: SevWarning, Title: "Indexers", Indexers: []string{"PHD"}}}
	sev := func() string {
		for _, i := range m.View().Issues {
			if i.App == "radarr:1" {
				return i.Severity
			}
		}
		return ""
	}
	for _, h := range []time.Duration{0, 5 * time.Hour} {
		m.hist.good("prowlarr:p", nil, at(h))
		m.hist.good("radarr:1", short, at(h))
	}
	if sev() != SevInfo {
		t.Errorf("5 hours: %s", sev())
	}
	m.hist.good("prowlarr:p", nil, at(6*time.Hour))
	m.hist.good("radarr:1", short, at(6*time.Hour))
	if sev() != SevWarning {
		t.Errorf("6 hours: %s", sev())
	}
	long := []Issue{{Key: "health:IndexerLongTermStatusCheck", Severity: SevWarning, Title: "Long", Indexers: []string{"PHD"}}}
	m2 := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	m2.hist.good("prowlarr:p", nil, at(0))
	m2.hist.good("radarr:1", long, at(0))
	if i := m2.View().Issues[0]; i.Severity != SevWarning {
		t.Errorf("long term: %+v", i)
	}
	// Prowlarr not read for hours: nobody knows what it says now.
	m3 := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	m3.hist.good("prowlarr:p", nil, at(0))
	m3.hist.good("radarr:1", short, at(2*time.Hour))
	if i := m3.View().Issues[0]; i.Severity != SevWarning {
		t.Errorf("Prowlarr read long ago: %+v", i)
	}
}

// A calm row that two apps share is calm in both, and an info row sorts
// after the warnings.
func TestCalmInEveryApp(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr}, {ID: "radarr:1", Kind: KindRadarr}, {ID: "sonarr:1", Kind: KindSonarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	phd := []Issue{{Key: "health:IndexerStatusCheck", Severity: SevWarning, Title: "Indexers unavailable: PHD", Indexers: []string{"PHD"}}}
	other := Issue{Key: "health:UpdateCheck", Severity: SevWarning, Title: "New update"}
	m.hist.good("prowlarr:p", nil, at(0))
	m.hist.good("radarr:1", phd, at(0))
	m.hist.good("sonarr:1", append([]Issue{other}, phd...), at(time.Minute))
	v := m.View()
	for _, a := range v.Apps[1:] {
		want := 0
		if a.ID == "sonarr:1" {
			want = 1
		}
		if a.Issues != want {
			t.Errorf("%s: %d open", a.ID, a.Issues)
		}
	}
	if len(v.Issues) != 2 || v.Issues[0].Severity != SevWarning || v.Issues[1].Severity != SevInfo || len(v.Issues[1].Also) != 1 {
		t.Errorf("order or sharing: %+v", v.Issues)
	}
	if !strings.Contains(v.Issues[1].Help, "Radarr paused it") {
		t.Errorf("an app without a name is named by its kind: %s", v.Issues[1].Help)
	}
}

// A problem that came back often stays open between its returns, as before.
func TestOftenBackStaysOpen(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	nb := []Issue{{Key: "indexer:6", Severity: SevWarning, Title: "NB", Indexers: []string{"NB"}, ComesAndGoes: true}}
	h := time.Duration(0)
	for range warnTimes + 1 {
		m.hist.good("prowlarr:p", nb, at(h))
		m.hist.good("prowlarr:p", nil, at(h+time.Hour))
		h += 2 * time.Hour
	}
	v := m.View()
	if i := v.Issues[0]; i.SolvedAt != nil || i.Watching != nil || v.Count != 1 {
		t.Errorf("comes and goes often: %+v, count %d", i, v.Count)
	}
	// When the day is over it is solved at the time it was last missing.
	m.hist.good("prowlarr:p", nil, at(h+stayOpen))
	if r := m.hist.find("prowlarr:p", "indexer:6"); r.SolvedAt == nil || !r.SolvedAt.Equal(at(h-time.Hour)) {
		t.Errorf("solved at: %v", r.SolvedAt)
	}
}
