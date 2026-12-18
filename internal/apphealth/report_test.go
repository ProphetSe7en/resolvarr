package apphealth

import (
	"strings"
	"testing"
	"time"
)

func TestReport(t *testing.T) {
	now := time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	read := ago(5 * time.Hour)
	v := View{
		Apps: []AppView{
			{ID: "radarr:1", Name: "Movies", Status: "issues"}, {ID: "sonarr:1", Name: "Series_HD", Status: "issues"},
			{ID: "qui:1", Name: "qui", Status: "unread", Error: "no answer", LastRead: &read}, {ID: "plex:1", Name: "Plex", Status: "off"},
		},
		Issues: []IssueView{
			{App: "sonarr:1", Severity: SevError, Title: "Missing *root* folder", Since: ago(72 * time.Hour), Also: []string{"radarr:1", "qui:1"}},
			{App: "radarr:1", Severity: SevWarning, Title: "Update", Since: ago(2 * time.Hour)},
			{App: "sonarr:1", Severity: SevWarning, Title: "Indexer", Since: ago(90 * time.Second)},
			{App: "radarr:1", Severity: SevError, Title: "Solved", SolvedAt: &now},
			{App: "radarr:1", Severity: SevError, Title: "Ignored", Ignored: "always"},
			{App: "radarr:1", Severity: SevError, Title: "Gone", Gone: true},
			{App: "qui:1", Severity: SevError, Title: "From before it stopped", Since: read},
		},
	}
	r := v.Report(now)
	if got := r.Title(); got != "App health: 1 error, 2 warnings and 1 app not read" || r.OK() || r.Watched != 3 {
		t.Errorf("title %q %+v", got, r)
	}
	want := `Series_HD
- Error: Missing *root* folder (3 days), also in Movies
- Warning: Indexer (2 minutes)

Movies
- Warning: Update (2 hours)

qui
- Not read: no answer (last read 5 hours ago)`
	if got := r.Text(false, 3500); got != want {
		t.Errorf("got\n%s", got)
	}
	if got := r.Text(true, 3500); !strings.HasPrefix(got, "**Series\\_HD**\n- Error: Missing \\*root\\* folder") {
		t.Errorf("markdown\n%s", got)
	}
	short := r.Text(false, 140)
	if len(short) > 140 || !strings.HasSuffix(short, "3 more in App health.") || !strings.Contains(short, "Missing") {
		t.Errorf("short %d\n%s", len(short), short)
	}

	ok := View{Apps: []AppView{{ID: "a", Status: "ok"}, {ID: "b", Status: "issues"}}, Issues: []IssueView{{App: "b", Title: "x", Gone: true}}}.Report(now)
	if !ok.OK() || ok.Title() != "App health: nothing to fix" || ok.Text(false, 100) != "2 apps read, and nothing to fix." {
		t.Errorf("%+v %q", ok, ok.Text(false, 100))
	}
}
