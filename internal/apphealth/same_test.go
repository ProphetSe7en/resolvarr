package apphealth

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestIndexerNames(t *testing.T) {
	for msg, want := range map[string]string{
		"Indexers unavailable due to failures: One (Prowlarr)":          "One",
		"Indeksere utilgjengelige: One (Prowlarr), Two (HD) (Prowlarr)": "One|Two (HD)",
		"Indexers unavailable due to failures: One (Prowlarr), Own":     "One|own: Own",
		"All indexers are unavailable due to failures":                  "",
		"Indexers unavailable due to failures: ":                        "",
	} {
		if got := strings.Join(indexerNames("IndexerStatusCheck", msg), "|"); got != want {
			t.Errorf("%s: %q", msg, got)
		}
	}
	if indexerNames("RootFolderCheck", "Missing: One (Prowlarr)") != nil {
		t.Error("only indexer checks")
	}
}

func TestSameProblem(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr}, {ID: "radarr:1", Kind: KindRadarr}, {ID: "sonarr:1", Kind: KindSonarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	one := []Issue{{Key: "indexer:1", Severity: SevError, Title: "One", Indexers: []string{"One"}}}
	arr := func(names ...string) []Issue {
		return []Issue{{Key: "health:IndexerStatusCheck", Severity: SevWarning, Title: "Indexers", Indexers: names}}
	}
	view := func() (string, View) {
		v := m.View()
		var out []string
		for _, i := range v.Issues {
			s := i.App
			if i.SolvedAt != nil {
				s += " solved"
			}
			out = append(out, s+" ["+strings.Join(i.Also, " ")+"]")
		}
		slices.Sort(out)
		return strings.Join(out, ", "), v
	}
	count := func(v View, id string) int {
		i := slices.IndexFunc(v.Apps, func(a AppView) bool { return a.ID == id })
		return v.Apps[i].Issues
	}
	step := func(name string, p, r, s []Issue, when time.Duration, want string) View {
		t.Helper()
		m.hist.good("prowlarr:p", p, at(when))
		m.hist.good("radarr:1", r, at(when))
		m.hist.good("sonarr:1", s, at(when))
		got, v := view()
		if got != want {
			t.Errorf("%s: %s", name, got)
		}
		return v
	}
	ignore := func(app, key, mode string) {
		t.Helper()
		if err := m.Ignore(app, key, mode); err != nil {
			t.Fatal(err)
		}
	}
	v := step("one row for all", one, arr("One"), arr("One"), 0, "prowlarr:p [radarr:1 sonarr:1]")
	if count(v, "radarr:1") != 1 || count(v, "prowlarr:p") != 1 || v.Count != 1 {
		t.Errorf("counts: %+v", v)
	}
	step("one more that Prowlarr does not report", one, arr("One", "Two"), arr("One"), time.Minute, "prowlarr:p [sonarr:1], radarr:1 []")
	ignore("prowlarr:p", "indexer:1", IgnoreAlways)
	v = step("ignored in one place is ignored for all", one, arr("One"), arr("One"), 2*time.Minute, "prowlarr:p [radarr:1 sonarr:1]")
	if v.Count != 0 || count(v, "radarr:1") != 0 {
		t.Errorf("ignored must not count: %+v", v)
	}
	ignore("prowlarr:p", "indexer:1", "")
	step("works again in one app", one, arr("One"), nil, 3*time.Minute, "prowlarr:p [radarr:1]")
	const check = "health:IndexerStatusCheck"
	step("fixed in Prowlarr, the others are slower", nil, arr("One"), arr("One"), 4*time.Minute, "prowlarr:p solved [], radarr:1 [sonarr:1]")
	ignore("radarr:1", check, IgnoreUntilSolved)
	v = step("ignored as one", nil, arr("One"), arr("One"), 5*time.Minute, "prowlarr:p solved [], radarr:1 [sonarr:1]")
	if v.Count != 0 || count(v, "sonarr:1") != 0 || m.hist.find("sonarr:1", check).Ignored == "" {
		t.Errorf("ignored as one: %+v", v)
	}
	step("all solved", nil, nil, nil, 6*time.Minute, "prowlarr:p solved [radarr:1 sonarr:1]")
	step("a new one only in Radarr", nil, arr("One"), nil, time.Hour, "prowlarr:p solved [sonarr:1], radarr:1 []")
	apps[0].Off = true
	step("Prowlarr is not on the page", nil, arr("One"), nil, 2*time.Hour, "radarr:1 [], sonarr:1 solved []")
}

func TestSameMessage(t *testing.T) {
	apps := []App{{ID: "bazarr:1", Kind: KindBazarr}, {ID: "bazarr:2", Kind: KindBazarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	hosts := Issue{Key: "health:hosts", Severity: SevWarning, Title: "Host name checking disabled"}
	other := hosts
	other.Message = "another reason"
	m.hist.good("bazarr:1", []Issue{hosts}, at(0))
	m.hist.good("bazarr:2", []Issue{hosts}, at(0))
	v := m.View()
	if len(v.Issues) != 1 || strings.Join(v.Issues[0].Also, " ") != "bazarr:2" || v.Apps[1].Issues != 1 {
		t.Errorf("one row for both: %+v", v)
	}
	if err := m.Ignore("bazarr:1", hosts.Key, IgnoreAlways); err != nil {
		t.Fatal(err)
	}
	if v = m.View(); len(v.Issues) != 1 || v.Issues[0].Ignored == "" || v.Apps[0].Issues+v.Apps[1].Issues != 0 {
		t.Errorf("ignored for both: %+v", v)
	}
	if err := m.Ignore("bazarr:1", hosts.Key, ""); err != nil {
		t.Fatal(err)
	}
	m.hist.good("bazarr:2", []Issue{other}, at(time.Minute))
	if v = m.View(); len(v.Issues) != 2 {
		t.Errorf("not the same message: %+v", v)
	}
}

// A problem that was fixed and comes back is a new one to look at, also when
// it was ignored until solved, and when Radarr never stopped reporting it.
func TestSameProblemAgain(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr}, {ID: "radarr:1", Kind: KindRadarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	login := Issue{Key: "indexer:1", Severity: SevError, Title: "Refused", Indexers: []string{"One"}}
	old := Issue{Key: "old", Severity: SevError, Title: "Another error"}
	arr := []Issue{{Key: "health:IndexerStatusCheck", Severity: SevWarning, Title: "Indexers", Indexers: []string{"One"}}}
	m.hist.good("prowlarr:p", []Issue{login}, at(0))
	m.hist.good("radarr:1", arr, at(0))
	if err := m.Ignore("prowlarr:p", "indexer:1", IgnoreUntilSolved); err != nil {
		t.Fatal(err)
	}
	m.hist.good("prowlarr:p", []Issue{old}, at(15*time.Minute))
	if r := m.hist.find("prowlarr:p", "indexer:1"); r.SolvedAt == nil || r.Ignored != "" {
		t.Errorf("fixed: %+v", r)
	}
	m.hist.good("prowlarr:p", []Issue{old, login}, at(30*time.Minute))
	v := m.View()
	if len(v.Issues) != 2 || v.Count != 2 {
		t.Fatalf("again: %+v", v)
	}
	i := v.Issues[0]
	if i.Title != "Refused" || !i.Since.Equal(at(30*time.Minute)) || i.Ignored != "" || i.SolvedAt != nil || i.Times != 2 {
		t.Errorf("not shown as a new one: %+v", i)
	}
}

func TestOneMoreAppIsNews(t *testing.T) {
	apps := []App{{ID: "bazarr:1", Kind: KindBazarr}, {ID: "bazarr:2", Kind: KindBazarr}}
	m := New("", func() (bool, []App) { return true, apps })
	a, b := Issue{Key: "a", Severity: SevWarning, Title: "A"}, Issue{Key: "b", Severity: SevWarning, Title: "B"}
	m.hist.good("bazarr:1", []Issue{a}, at(0))
	m.hist.good("bazarr:1", []Issue{a, b}, at(time.Hour))
	m.hist.good("bazarr:2", []Issue{a}, at(2*time.Hour))
	if v := m.View(); len(v.Issues) != 2 || v.Issues[0].Title != "A" || !v.Issues[0].Since.Equal(at(0)) {
		t.Errorf("got %+v", v.Issues)
	}
}

// Whatever was ignored or is gone, a problem that is there now and is
// another one must be on the page, and count.
func TestNothingIsHidden(t *testing.T) {
	const check = "health:IndexerStatusCheck"
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr}, {ID: "radarr:1", Kind: KindRadarr}, {ID: "radarr:2", Kind: KindRadarr}}
	var m *Monitor
	fresh := func() { m = New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps }) }
	one := []Issue{{Key: "indexer:1", Severity: SevWarning, Title: "One", Indexers: []string{"One"}, ComesAndGoes: true}}
	arr := func(names ...string) []Issue {
		return []Issue{{Key: check, Severity: SevWarning, Title: strings.Join(names, ", "), Indexers: names}}
	}
	rows := func() string {
		var out []string
		for _, i := range m.View().Issues {
			if i.SolvedAt == nil && i.Ignored == "" {
				s := i.App + " " + i.Title
				if i.Gone {
					s += " gone"
				}
				out = append(out, s)
			}
		}
		slices.Sort(out)
		return strings.Join(out, ", ")
	}
	want := func(name, want string) {
		t.Helper()
		if got := rows(); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	ignore := func(app, key, mode string) {
		t.Helper()
		if err := m.Ignore(app, key, mode); err != nil {
			t.Fatal(err)
		}
	}

	fresh()
	m.hist.good("prowlarr:p", one, at(0))
	m.hist.good("radarr:1", arr("One"), at(0))
	ignore("prowlarr:p", "indexer:1", IgnoreAlways)
	want("ignored", "")
	m.hist.good("radarr:1", arr(ownIndexer+"Other"), at(time.Hour))
	want("another indexer than the one ignored in Prowlarr", "radarr:1 own: Other")
	ignore("radarr:1", check, IgnoreAlways)
	want("ignored in Radarr", "")
	m.hist.good("radarr:1", arr("New"), at(2*time.Hour))
	want("another indexer than the one ignored in Radarr", "radarr:1 New")
	m.hist.good("prowlarr:p", nil, at(30*time.Hour))
	m.hist.good("radarr:1", arr("One"), at(30*time.Hour))
	want("always ignored, and only Radarr still reports it", "")

	fresh()
	m.hist.good("prowlarr:p", one, at(0))
	m.hist.good("prowlarr:p", nil, at(15*time.Minute))
	m.hist.good("radarr:1", arr("One"), at(time.Hour))
	m.hist.good("radarr:1", arr("One"), at(9*time.Hour))
	want("gone in Prowlarr, but there in Radarr", "radarr:1 One")
	if v := m.View(); v.Count != 1 {
		t.Errorf("must count: %+v", v)
	}

	fresh()
	m.hist.good("radarr:1", arr("One"), at(0))
	m.hist.good("radarr:2", arr("One"), at(time.Minute))
	m.hist.good("radarr:2", arr("One"), at(9*time.Hour))
	m.hist.state("radarr:1").Fails = 3
	want("the app that can be read has the row", "radarr:2 One")
	if v := m.View(); v.Count != 1 || v.Apps[1].Worst != SevWarning {
		t.Errorf("must count: %+v", v)
	}
}
