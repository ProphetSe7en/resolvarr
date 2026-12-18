package apphealth

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestKindOf(t *testing.T) {
	for _, c := range []struct{ app, key, want string }{
		{KindRadarr, "health:UpdateCheck", "updates"},
		{KindRadarr, "health:RemovedMovieCheck#2", "movies"},
		{KindSonarr, "health:RemovedSeriesCheck", "series"},
		{KindSonarr, "health:ImportListRootFolderCheck", "lists"},
		{KindSonarr, "health:DownloadClientRootFolderCheck", "clients"},
		{KindSonarr, "health:RootFolderCheck", "folders"},
		{KindSonarr, "health:MadeUpLaterCheck", "other"},
		{KindSonarr, "loop:abc", "loops"},
		{KindSonarr, "stuck:abc", "stuck"},
		{KindSonarr, "waiting:name", "waiting"},
		{KindProwlarr, "indexer:4", "indexers"},
		{KindProwlarr, "health:ApplicationStatusCheck", "apps"},
		{KindQui, "cross-seed", "cross-seed"},
		{KindQui, "instance:1:firewalled", "instances"},
		// These say that the app itself cannot be read.
		{KindRadarr, keyUnreachable, ""},
		{KindRadarr, keyRefused, ""},
		{KindAutobrr, "access:lists", ""},
		{KindAutobrr, "unread", ""},
		{KindPlex, keyUnreachable, ""},
	} {
		if got := kindOf(c.app, c.key); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.app, c.key, got, c.want)
		}
	}
	for app := range warningKinds {
		ids := map[string]bool{}
		for _, k := range WarningKinds(app) {
			if ids[k.ID] || k.Label == "" {
				t.Errorf("%s: %+v", app, k)
			}
			ids[k.ID] = true
		}
	}
}

func TestMuted(t *testing.T) {
	apps := []App{{ID: "prowlarr:p", Kind: KindProwlarr}, {ID: "radarr:1", Kind: KindRadarr}, {ID: "sonarr:1", Kind: KindSonarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	update := Issue{Key: "health:UpdateCheck", Severity: SevWarning, Title: "New update"}
	paused := Issue{Key: "health:IndexerStatusCheck", Severity: SevWarning, Title: "Indexers", Indexers: []string{"One"}}
	m.hist.good("prowlarr:p", []Issue{{Key: "indexer:1", Severity: SevError, Title: "One", Indexers: []string{"One"}}}, at(0))
	m.hist.good("radarr:1", []Issue{update, paused}, at(0))
	m.hist.good("sonarr:1", []Issue{update, paused}, at(time.Minute))
	check := func(name, want, counts string) {
		t.Helper()
		var rows, n []string
		v := m.View()
		for _, i := range v.Issues {
			rows = append(rows, i.App+" "+i.Kind+" ["+strings.Join(i.Also, " ")+"]")
		}
		for _, a := range v.Apps {
			n = append(n, strings.Repeat("x", a.Issues))
		}
		slices.Sort(rows)
		if got := strings.Join(rows, ", "); got != want || strings.Join(n, ",") != counts {
			t.Errorf("%s: %s (%s)", name, got, strings.Join(n, ","))
		}
	}
	check("all on", "prowlarr:p indexers [radarr:1 sonarr:1], radarr:1 updates [sonarr:1]", "x,xx,xx")
	apps[1].Muted = []string{"updates"}
	check("the other app takes the row", "prowlarr:p indexers [radarr:1 sonarr:1], sonarr:1 updates []", "x,x,xx")
	apps[1].Muted = []string{"indexers"}
	check("one app less", "prowlarr:p indexers [sonarr:1], radarr:1 updates [sonarr:1]", "x,x,xx")
	apps[1].Muted, apps[0].Muted = nil, []string{"indexers"}
	check("off in Prowlarr is off for those that repeat it", "radarr:1 updates [sonarr:1]", ",x,x")
	m.hist.good("radarr:1", []Issue{update, {Key: paused.Key, Severity: SevWarning, Title: "Indexers", Indexers: []string{"One", "Two"}}}, at(time.Hour))
	check("another indexer is still shown", "radarr:1 indexers [], radarr:1 updates [sonarr:1]", ",xx,x")

	// Radarr goes on about an indexer for a while after Prowlarr is done.
	m.hist.good("radarr:1", []Issue{update, paused}, at(2*time.Hour))
	m.hist.good("prowlarr:p", nil, at(2*time.Hour))
	check("off in Prowlarr, solved there first", "radarr:1 updates [sonarr:1]", ",x,x")
	// Another time it is Radarr's own problem.
	m.hist.good("radarr:1", []Issue{update}, at(3*time.Hour))
	m.hist.good("sonarr:1", []Issue{update}, at(3*time.Hour))
	m.hist.good("radarr:1", []Issue{update, paused}, at(80*time.Hour))
	check("not when Prowlarr had nothing at the time", "radarr:1 indexers [], radarr:1 updates [sonarr:1]", ",xx,x")
}

// A stuck download can be a grab loop. The key stays, the kind does not.
func TestMuted_StuckThatIsALoop(t *testing.T) {
	apps := []App{{ID: "radarr:1", Kind: KindRadarr}}
	m := New(filepath.Join(t.TempDir(), "h.json"), func() (bool, []App) { return true, apps })
	m.hist.good("radarr:1", []Issue{{Key: "stuck:a", Severity: SevWarning, Title: "Not imported"}, {Key: "stuck:b", Severity: SevWarning, Title: "Loop", Kind: KindLoops}}, at(0))
	for off, want := range map[string]string{"": "stuck:a stuck:b", "loops": "stuck:a", "stuck": "stuck:b"} {
		apps[0].Muted = []string{off}
		var keys []string
		for _, i := range m.View().Issues {
			keys = append(keys, i.Key)
		}
		slices.Sort(keys)
		if got := strings.Join(keys, " "); got != want {
			t.Errorf("%q off: %s, want %s", off, got, want)
		}
	}
}
