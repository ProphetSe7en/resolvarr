package apphealth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testKey = "synthetic-key-0001"

// fakeApp answers GET requests with the right key from routes. Anything
// that is not a GET fails the test: App health must never change an app.
func fakeApp(t *testing.T, kind string, routes map[string]string) App {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("%s %s: only GET is allowed", r.Method, r.URL.Path)
		}
		if strings.Contains(r.URL.String(), testKey) {
			t.Errorf("the key is in the address: %s", r.URL)
		}
		if h := keyHeader[kind]; h != "" && r.Header.Get(h) != testKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return App{ID: kind + ":1", Kind: kind, Name: kind, URL: srv.URL, Key: testKey}
}

func mustRead(t *testing.T, a App) []Issue {
	t.Helper()
	issues, err := Read(context.Background(), a)
	if err != nil {
		t.Fatalf("read %s: %v", a.Kind, err)
	}
	return issues
}

func titles(is []Issue) string {
	var out []string
	for _, i := range is {
		if i.Key != "" { // not shown
			out = append(out, i.Severity+" "+i.Key+" "+i.Title)
		}
	}
	return strings.Join(out, "\n")
}

func byKey(is []Issue, key string) Issue {
	for _, i := range is {
		if i.Key == key {
			return i
		}
	}
	return Issue{}
}

func TestReadArr(t *testing.T) {
	for _, kind := range []string{KindRadarr, KindSonarr} {
		a := fakeApp(t, kind, map[string]string{"/api/v3/health": `[
			{"source":"RootFolderCheck","type":"error","message":"Missing root folder: /data","wikiUrl":"https://wiki.servarr.com/x#y","new":1},
			{"source":"IndexerStatusCheck","type":"warning","message":"Indexers unavailable due to failures: A"},
			{"source":"UpdateCheck","type":"notice","message":"New update"},
			{"source":"X","type":"ok","message":""}]`})
		want := "error health:RootFolderCheck Missing root folder: /data\n" +
			"warning health:IndexerStatusCheck Indexers unavailable due to failures: A"
		if got := titles(mustRead(t, a)); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", kind, got, want)
		}
	}
	if got := mustRead(t, fakeApp(t, KindRadarr, map[string]string{"/api/v3/health": `[]`})); len(got) != 0 {
		t.Errorf("no issues expected, got %v", got)
	}
}

func TestArrHelp(t *testing.T) {
	const wiki = "https://wiki.servarr.com/sonarr/system#"
	for name, c := range map[string]struct{ source, url, want string }{
		"one thing":                  {"AllowedHostsCheck", wiki + "allowed-hosts-not-configured", "Allowed Hosts"},
		"removed series":             {"RemovedSeriesCheck", wiki + "series-removed-from-thetvdb", "season numbers"},
		"one check, first thing":     {"DownloadClientCheck", wiki + "no-download-client-is-available", "Add a download client"},
		"one check, second thing":    {"DownloadClientCheck", wiki + "unable-to-communicate-with-download-client", "is running"},
		"paused for long":            {"IndexerLongTermStatusCheck", wiki + "indexers-are-unavailable-due-to-failures", "press Test to see the reason"},
		"all paused":                 {"IndexerRssCheck", wiki + "indexers-are-unavailable-due-to-failures", "by itself"},
		"address we do not know":     {"RootFolderCheck", wiki + "something-new", "mounted"},
		"no address":                 {"RootFolderCheck", "", "mounted"},
		"a check we do not know yet": {"BrandNewCheck", wiki + "brand-new", ""},
	} {
		got := arrHelp(c.source, c.url)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestReadProwlarr(t *testing.T) {
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	past := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	indexers := `[{"id":1,"name":"Foo","enable":true},{"id":2,"name":"Foo, Bar","enable":true},{"id":3,"name":"Off","enable":false},{"id":4,"name":"Old","enable":true}]`
	status := `[{"indexerId":1,"disabledTill":"` + future + `"},{"indexerId":2,"disabledTill":"` + future + `"},
		{"indexerId":3,"disabledTill":"` + future + `"},{"indexerId":4,"disabledTill":"` + past + `"},{"indexerId":5,"disabledTill":null}]`
	rows := "warning indexer:1 Indexer Foo is paused after failures\nwarning indexer:2 Indexer Foo, Bar is paused after failures"
	cases := []struct{ name, health, extra string }{
		{"covered", `[{"source":"IndexerStatusCheck","type":"warning","message":"Indexers unavailable due to failures: Foo, Foo, Bar"}]`, ""},
		{"a name without a row", `[{"source":"IndexerStatusCheck","type":"warning","message":"Indexers unavailable due to failures: Foo, Gone"}]`,
			"\nwarning health:IndexerStatusCheck Indexers unavailable due to failures: Foo, Gone"},
		{"all of them", `[{"source":"IndexerStatusCheck","type":"error","message":"All indexers are unavailable due to failures"}]`,
			"\nerror health:IndexerStatusCheck All indexers are unavailable due to failures"},
		{"still named after its pause", `[{"source":"IndexerLongTermStatusCheck","type":"warning","message":"Unavailable for more than 6 hours: Old, Foo"}]`,
			"\nwarning indexer:4 Indexer Old is paused after failures"},
		{"another check", `[{"source":"ApplicationStatusCheck","type":"warning","message":"Applications unavailable due to failures: Foo"}]`,
			"\nwarning health:ApplicationStatusCheck Applications unavailable due to failures: Foo"},
	}
	for _, c := range cases {
		a := fakeApp(t, KindProwlarr, map[string]string{
			"/api/v1/health": c.health, "/api/v1/indexer": indexers, "/api/v1/indexerstatus": status})
		if got := titles(mustRead(t, a)); got != rows+c.extra {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, rows+c.extra)
		}
	}
}

func TestReadBazarr(t *testing.T) {
	a := fakeApp(t, KindBazarr, map[string]string{
		"/api/providers": `{"data":[{"name":"good","status":"Good","retry":"-"},
			{"name":"subs","status":"AuthenticationError","retry":"in 11 hours"},
			{"name":"odd","status":"SomethingNew","retry":"-"}]}`,
		"/api/system/health": `{"data":[{"object":"/tv","issue":"Path not found"},{"object":"/tv","issue":"Again"}]}`})
	got := mustRead(t, a)
	want := "error provider:subs Subtitle provider subs refused the login\n" +
		"warning provider:odd Subtitle provider odd is paused\n" +
		"warning health:/tv /tv\nwarning health:/tv#2 /tv"
	if titles(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", titles(got), want)
	}
	if got[0].Message != "AuthenticationError, tries again in 11 hours" || got[0].Help == "" || !got[0].ComesAndGoes {
		t.Errorf("provider row: %+v", got[0])
	}
	if got[1].Help != "" {
		t.Errorf("an unknown reason must not get a guessed fix: %q", got[1].Help)
	}
}

func TestReadAutobrr(t *testing.T) {
	a := fakeApp(t, KindAutobrr, map[string]string{"/api/irc": `[
		{"id":1,"name":"Up","enabled":true,"connected":true,"nick":"secretnick","connection_errors":["old error"],"channels":[
			{"id":1,"name":"#ok","enabled":true,"monitoring":true},{"id":2,"name":"#off","enabled":false},{"id":3,"name":"#out","enabled":true,"monitoring":false}]},
		{"id":2,"name":"Down","enabled":true,"connected":false,"connection_errors":["first","SASL authentication failed"],"channels":[{"id":4,"name":"#x","enabled":true}]},
		{"id":3,"name":"Silent","enabled":true,"connected":false,"connection_errors":null,"channels":null},
		{"id":4,"name":"Off","enabled":false,"connected":false}]`})
	got := mustRead(t, a)
	want := "error irc:1:channel:3 autobrr is not in #out on Up\n" +
		"error irc:2 IRC network Down is not connected\n" +
		"error irc:3 IRC network Silent is not connected"
	if titles(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", titles(got), want)
	}
	if byKey(got, "irc:1:channel:3").Help != helpIRCChannel || byKey(got, "irc:2").Help != helpIRCLogin || byKey(got, "irc:3").Help != helpIRCDown {
		t.Errorf("wrong help: %+v", got)
	}
}

func TestReadAutobrrParts(t *testing.T) {
	next, never := "2026-01-01T12:00:00Z", "0001-01-01T00:00:00Z"
	feed := func(id, name, enabled, next string) string {
		return `{"id":` + id + `,"name":"` + name + `","enabled":` + enabled + `,"interval":30,"url":"https://x.example/rss?passkey=secret","cookie":"c","last_run":"2026-01-01T11:30:00Z","next_run":"` + next + `"}`
	}
	a := fakeApp(t, KindAutobrr, map[string]string{
		"/api/irc": `[]`,
		"/api/matrix": `[
			{"id":1,"name":"Up","enabled":true,"health":{"connected":true,"healthy":false},"rooms":[
				{"id":1,"name":"#ok:x","enabled":true,"health":{"joined":true}},{"id":2,"name":"#off:x","enabled":false},{"id":3,"name":"#out:x","enabled":true,"health":{"joined":false,"error":"not invited"}}]},
			{"id":2,"name":"Login","enabled":true,"health":{"connected":false,"login_required":true,"error":"not logged in"}},
			{"id":3,"name":"Down","enabled":true,"health":{"connected":false,"error":"timeout"},"rooms":[{"id":4,"name":"#y:x","enabled":true}]},
			{"id":4,"name":"Off","enabled":false,"health":{"connected":false}}]`,
		"/api/feeds": `[` + strings.Join([]string{
			feed("1", "On", "true", next), feed("2", "Off", "false", never), feed("3", "Indexer off", "true", never),
		}, ",") + `]`,
		"/api/lists":                `[{"id":1,"name":"Good","enabled":true,"last_refresh_status":"SUCCESS"},{"id":2,"name":"Bad","enabled":true,"last_refresh_status":"ERROR","last_refresh_error":"HTTP 401"},{"id":3,"name":"Off","enabled":false,"last_refresh_status":"ERROR"}]`,
		"/api/indexer/deprecations": `[{"identifier":"old","name":"Old","reason":"closed","filter_count":2},{"identifier":"unused","name":"Unused","filter_count":0}]`,
	})
	got := mustRead(t, a)
	want := "error matrix:1:room:3 autobrr does not follow the Matrix room #out:x on Up\n" +
		"error matrix:2:login Matrix network Login needs a new login\n" +
		"error matrix:3 Matrix network Down is not connected\n" +
		"error feed:1 The feed On keeps failing\n" +
		"error list:2 The list Bad could not be updated\n" +
		"warning retired:old autobrr no longer supports Old, but filters still use it"
	if titles(got) != want {
		t.Fatalf("got\n%s\nwant\n%s", titles(got), want)
	}
	if f := byKey(got, "feed:1"); f.mark == "" || f.stuckFor != 90*time.Minute || Certain(got) != 5 {
		t.Errorf("a feed is only watched: %+v", f)
	}

}

// A key limited to some parts must say so, and one limited to none is refused.
func TestReadAutobrrLimitedKey(t *testing.T) {
	for open, want := range map[string]string{"/api/irc": "Matrix, Feeds, Lists, Indexers", "/api/feeds": "IRC, Matrix, Lists, Indexers", "": ""} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != open {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(`[]`))
		}))
		got, err := Read(context.Background(), App{Kind: KindAutobrr, URL: srv.URL, Key: testKey})
		srv.Close()
		if want == "" {
			var re *readError
			if !errors.As(err, &re) || !re.refused {
				t.Errorf("no access at all: %v %v", got, err)
			}
			continue
		}
		if err != nil || len(got) != 1 || got[0].Key != "access:"+strings.ReplaceAll(want, ", ", ",") || !strings.Contains(got[0].Help, ": "+want+". ") {
			t.Errorf("only %s: %+v %v", open, got, err)
		}
	}
}

// One part that fails must not hide the rest, or call its old problems solved.
func TestPartFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/irc":
			_, _ = w.Write([]byte(`[{"id":1,"name":"Down","enabled":true}]`))
		case "/api/lists":
			w.WriteHeader(http.StatusInternalServerError)
		case "/api/feeds":
			w.WriteHeader(http.StatusForbidden)
		case "/api/indexer/deprecations": // as in autobrr before v1.85
			w.WriteHeader(http.StatusInternalServerError)
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer srv.Close()
	got := mustRead(t, App{Kind: KindAutobrr, URL: srv.URL, Key: testKey})
	if titles(got) != "error irc:1 IRC network Down is not connected\nwarning access:Feeds The API key resolvarr uses for autobrr cannot read everything\nwarning unread Could not read everything in autobrr" {
		t.Fatalf("got\n%s", titles(got))
	}
	h := newHistory()
	h.good("a", []Issue{{Key: "list:2", Severity: SevError}, {Key: "feed:1", Severity: SevError}, {Key: "matrix:1", Severity: SevError}}, at(0))
	h.good("a", got, at(15*time.Minute))
	if h.find("a", "list:2").SolvedAt != nil || h.find("a", "feed:1").SolvedAt != nil || h.find("a", "matrix:1").SolvedAt == nil {
		t.Error("only what was read can be solved")
	}
}

// qui sends every article along. They are read past, not kept.
func TestRSSLarge(t *testing.T) {
	article := `{"id":"1","title":"t","hasError":true,"nested":[{"a":[1]}],"description":"` + strings.Repeat("x", 8000) + `"}`
	list := `[` + strings.Repeat(article+",", 1500) + article + `]`
	a := fakeApp(t, KindQui, map[string]string{"/big": `{"F":{"Bad":{"articles":` + list + `,"hasError":true,"title":"","uid":"b","url":"https://x.example/?passkey=secret"}},"Fine":{"uid":"f","url":"u","hasError":false}}`,
		"/null": `null`, "/list": `[]`, "/cut": `{"F":{"uid":"b"`, "/html": `<html>`})
	c, err := newClient(a)
	if err != nil {
		t.Fatal(err)
	}
	read := func(path string) (got []rssFeed, err error) {
		err = c.stream(context.Background(), path, func(d *json.Decoder) (err error) { got, err = failingFeeds(d); return err })
		return got, err
	}
	if got, err := read("/big"); err != nil || len(got) != 1 || got[0] != (rssFeed{"b", "Bad"}) {
		t.Errorf("large: %v %v", got, err)
	}
	if got, err := read("/null"); err != nil || len(got) != 0 {
		t.Errorf("empty: %v %v", got, err)
	}
	for _, p := range []string{"/list", "/cut", "/html"} {
		if _, err := read(p); err == nil || err.Error() != errOddAnswer().Error() {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestLastFailed(t *testing.T) {
	failed := quiRun{Status: "failed", Error: "x"}
	for name, c := range map[string]struct {
		runs []quiRun
		want bool
	}{
		"none":                 {nil, false},
		"waits for an answer":  {[]quiRun{{Status: "preview_ready"}, failed}, false},
		"stopped by a restart": {[]quiRun{{Status: "failed", Error: "Scan interrupted by restart"}, {Status: "completed"}, failed}, false},
		"new one is under way": {[]quiRun{{Status: "scanning"}, failed, {Status: "completed"}}, true},
		"stopped by the user":  {[]quiRun{{Status: "canceled"}, failed}, true},
	} {
		if _, got := lastFailed(c.runs); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestHeadline(t *testing.T) {
	long := "Allowed Hosts is not configured, any address is accepted. Set Allowed Hosts in General settings to restrict which can be used."
	for msg, want := range map[string][2]string{
		"Short one. With two.":   {"Short one. With two.", ""},
		long:                     {"Allowed Hosts is not configured, any address is accepted", long},
		strings.Repeat("x", 150): {strings.Repeat("x", 150), ""},
	} {
		if title, whole := headline(msg); title != want[0] || whole != want[1] {
			t.Errorf("%q gave %q, %q", msg, title, whole)
		}
	}
}

func TestReadQui(t *testing.T) {
	a := fakeApp(t, KindQui, map[string]string{
		"/api/instances": `[
			{"id":1,"name":"fine","connected":true,"isActive":true,"connectionStatus":"connected","hasLocalFilesystemAccess":true,"filesystemMode":"local"},
			{"id":2,"name":"off","connected":false,"isActive":false,"connectionStatus":"disabled"},
			{"id":3,"name":"down","connected":false,"isActive":true,"recentErrors":[
				{"errorMessage":"older","occurredAt":"2026-01-01T00:00:00Z"},{"errorMessage":"newest","occurredAt":"2026-01-02T00:00:00Z"}]},
			{"id":4,"name":"locked","connected":false,"isActive":true,"hasDecryptionError":true},
			{"id":5,"name":"offline","connected":true,"isActive":true,"connectionStatus":"disconnected"},
			{"id":6,"name":"closed","connected":true,"isActive":true,"connectionStatus":"firewalled"}]`,
		"/api/system-notices":                   `[{"kind":"low_disk","severity":"warning","cause":"1 GB left"},{"kind":"something_new","severity":"error","cause":"x"}]`,
		"/api/instances/1/backups/settings":     `{"enabled":true}`,
		"/api/instances/1/backups/runs":         `{"runs":[{"status":"running"},{"status":"failed","errorMessage":"no space"},{"status":"success"}]}`,
		"/api/instances/3/backups/settings":     `{"enabled":false}`,
		"/api/instances/4/backups/settings":     `{"enabled":true}`,
		"/api/instances/4/backups/runs":         `{"runs":[{"status":"success"},{"status":"failed"}]}`,
		"/api/instances/5/backups/settings":     `{"enabled":false}`,
		"/api/instances/6/backups/settings":     `{"enabled":false}`,
		"/api/cross-seed/runs":                  `[{"status":"running"},{"status":"failed","errorMessage":"timeout"}]`,
		"/api/cross-seed/settings":              `{"enabled":true}`,
		"/api/instances/1/orphan-scan/settings": `{"enabled":true}`,
		"/api/instances/1/orphan-scan/runs":     `[{"status":"failed","errorMessage":"Scan interrupted by restart"},{"status":"failed","errorMessage":"unreadable"}]`,
		"/api/dir-scan/settings":                `{"enabled":true}`,
		"/api/dir-scan/directories":             `[{"id":1,"path":"/data/a","enabled":true},{"id":2,"path":"/data/b","enabled":false}]`,
		"/api/instances/1/rss/items":            `{"Good":{"uid":"a","url":"https://x.example/?passkey=secret","title":"Good","hasError":false},"Folder":{"Bad":{"uid":"b","url":"https://x.example/?passkey=secret","hasError":true},"Empty":{}}}`,
		"/api/instances/5/rss/items":            `{}`,
		"/api/instances/6/rss/items":            `{}`,
		"/api/torznab/indexers/health": `[
			{"indexer_id":1,"indexer_name":"Fine","enabled":true,"requests_last_7d":500,"success_rate_pct":98.4,"unresolved_errors":228},
			{"indexer_id":2,"indexer_name":"Broken","enabled":true,"requests_last_7d":40,"success_rate_pct":5},
			{"indexer_id":3,"indexer_name":"Off","enabled":false,"requests_last_7d":40,"success_rate_pct":0},
			{"indexer_id":4,"indexer_name":"Quiet","enabled":true,"requests_last_7d":2,"success_rate_pct":0},
			{"indexer_id":5,"indexer_name":"Unused","enabled":true}]`,
		"/api/dir-scan/directories/1/runs": `[{"status":"canceled"},{"status":"failed","errorMessage":null}]`,
	})
	got := mustRead(t, a)
	want := strings.Join([]string{
		"error instance:3 qui is not connected to down",
		"error instance:4:password qui cannot read the saved password for locked",
		"error instance:5:network offline has no network connection",
		"warning instance:6:firewalled closed cannot be reached by other peers",
		"warning notice:low_disk The disk with the qui database is almost full",
		"error notice:something_new qui: something new",
		"error backup:1 The last backup of fine failed",
		"warning cross-seed The last cross-seed run failed",
		"warning orphan-scan:1 The last orphan scan of fine failed",
		"warning dir-scan:1 The last Dir Scan of /data/a failed",
		"warning rss:1:b The RSS feed Bad in fine could not be updated",
		"warning indexer:2 Most searches in Broken from qui fail",
	}, "\n")
	if titles(got) != want || got[0].Message != "newest" || got[6].Message != "no space" {
		t.Fatalf("got\n%s\nwant\n%s", titles(got), want)
	}
}

// An older qui has only some of the parts, and a key can be limited.
func TestReadQuiLimited(t *testing.T) {
	for status, want := range map[int]string{http.StatusNotFound: "", http.StatusForbidden: "System, Backups, Cross-seed, Orphan scan, Dir Scan, RSS, Indexers"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/instances" {
				w.WriteHeader(status)
				return
			}
			_, _ = w.Write([]byte(`[{"id":1,"name":"a","connected":true,"isActive":true,"hasLocalFilesystemAccess":true}]`))
		}))
		got, err := Read(context.Background(), App{Kind: KindQui, URL: srv.URL, Key: testKey})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if (want == "") != (len(got) == 0) || (want != "" && !strings.Contains(got[0].Help, ": "+want+". ")) {
			t.Errorf("HTTP %d: %+v", status, got)
		}
	}
}

// qBittorrent and Plex are only asked whether they answer, with no login.
func TestAnswersOnly(t *testing.T) {
	for _, kind := range []string{KindQbit, KindPlex} {
		for status, ok := range map[int]bool{200: true, 401: kind == KindQbit, 403: kind == KindQbit, 404: false, 502: false} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					t.Errorf("%s sent %s", kind, r.Method)
				}
				w.WriteHeader(status)
				_, _ = w.Write([]byte(map[string]string{KindQbit: "v5.0.1", KindPlex: `<MediaContainer machineIdentifier="x"/>`}[kind]))
			}))
			_, err := Read(context.Background(), App{Kind: kind, URL: srv.URL})
			srv.Close()
			if (err == nil) != ok {
				t.Errorf("%s with HTTP %d: err %v", kind, status, err)
			}
		}
	}
}

// A login page or another app on the address must not look like the app.
func TestAnswersFromSomethingElse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/proxy/"):
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path != "/login":
			http.Redirect(w, r, "/login", http.StatusFound)
		default:
			_, _ = w.Write([]byte("<html>Log in to v5.0.1</html>"))
		}
	}))
	defer srv.Close()
	for _, a := range []App{{Kind: KindQbit, URL: srv.URL}, {Kind: KindPlex, URL: srv.URL}, {Kind: KindQbit, URL: srv.URL + "/proxy/0123456789abcdef"}} {
		if _, err := Read(context.Background(), a); err == nil {
			t.Errorf("%s at %s looks fine", a.Kind, a.URL)
		}
	}
}

func TestCheckRedirect(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"http://host:1/a", "http://HOST:1/b", true},
		{"http://host/a", "https://host/a", true},
		{"http://host:1/a", "https://host:2/a", true},
		{"http://host:1/a", "http://host:2/a", false},
		{"https://host/a", "http://host/a", false},
		{"https://host/a", "https://other/a", false},
	} {
		from, _ := http.NewRequest(http.MethodGet, c.from, nil)
		to, _ := http.NewRequest(http.MethodGet, c.to, nil)
		if err := checkRedirect(to, []*http.Request{from}); (err == nil) != c.ok {
			t.Errorf("%s to %s: %v", c.from, c.to, err)
		}
	}
}

func TestReadFailures(t *testing.T) {
	serve := func(f http.HandlerFunc) string {
		srv := httptest.NewServer(f)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	var leaked bool
	other := strings.Replace(serve(func(w http.ResponseWriter, r *http.Request) { leaked = true }), "127.0.0.1", "localhost", 1)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	cases := []struct {
		name, url string
		refused   bool
		text      string
	}{
		{"wrong key", serve(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }), true, "refused"},
		{"not json", serve(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>")) }), false, "not what the app"},
		{"a strange object", serve(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"message":"x"}`)) }), false, "not what the app"},
		{"redirect", serve(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other, 302) }), false, "redirects"},
		{"server error", serve(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }), false, "HTTP 500"},
		{"not running", closed.URL, false, "refused"},
		{"bad address", "ftp://x", false, "http://"},
	}
	for _, c := range cases {
		for kind := range keyHeader {
			_, err := Read(context.Background(), App{Kind: kind, URL: c.url, Key: testKey})
			var re *readError
			if !errors.As(err, &re) || re.refused != c.refused || !strings.Contains(re.text, c.text) {
				t.Errorf("%s, %s: %v", c.name, kind, err)
			}
		}
	}
	if leaked {
		t.Error("the key followed a redirect")
	}
}

// The rest of resolvarr follows a redirect to a base URL, so this must too.
func TestRedirectSameHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/radarr/") {
			http.Redirect(w, r, "/radarr"+r.URL.Path, http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("X-Api-Key") != testKey {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	if _, err := Read(context.Background(), App{Kind: KindRadarr, URL: srv.URL, Key: testKey}); err != nil {
		t.Error(err)
	}
}

func TestReadTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Read(ctx, App{Kind: KindRadarr, URL: srv.URL}); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("got %v", err)
	}
}

func TestBazarrTextsComplete(t *testing.T) {
	for status, x := range bazarrTexts {
		if x.title == "" || x.help == "" || (x.severity != SevError && x.severity != SevWarning) {
			t.Errorf("%s is not complete: %+v", status, x)
		}
	}
}

func TestClean(t *testing.T) {
	cases := map[string]string{
		"": "",
		"Failed http://t.example/rss/0123456789abcdef0123456789abcdef/x?passkey=abc123.": "Failed http://t.example/rss/[hidden]/x.",
		"See (https://user:pw@t.example/a?b=c), ok":                                      "See (https://t.example/a), ok",
		"bad apikey=abc123&x=1":                        "bad apikey=[hidden]&x=1",
		"key 0123456789abcdef0123456789abcdef refused": "key [hidden] refused",
		"Missing root folder: /data/media/movies":      "Missing root folder: /data/media/movies",
		"IndexerLongTermStatusCheck failed":            "IndexerLongTermStatusCheck failed",
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Clean(strings.Repeat("ø ", 2000)); len([]rune(got)) != maxText+3 {
		t.Errorf("long text is %d characters", len([]rune(got)))
	}
	for in, want := range map[string]string{
		"https://wiki.servarr.com/a#b": "https://wiki.servarr.com/a#b", "javascript:alert(1)": "", "//x": "", "": "",
	} {
		if got := cleanLink(in); got != want {
			t.Errorf("cleanLink(%q) = %q", in, got)
		}
	}
}
