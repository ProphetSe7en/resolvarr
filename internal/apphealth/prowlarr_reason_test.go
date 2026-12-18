package apphealth

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestWhyPaused(t *testing.T) {
	all := []prowlarrIndexer{
		{ID: 1, Name: "One", Implementation: "OneSite", URLs: []string{"https://one.example/"}},
		{ID: 2, Name: "Two", Implementation: "Cardigann", URLs: []string{"https://two.example/", "https://old.two.example/"}},
		{ID: 3, Name: "Three", Implementation: "Cardigann", URLs: []string{"https://three.example/"}},
	}
	failed := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	const key = "abcdef0123456789abcdef0123456789"
	line := func(logger, msg string) prowlarrLog { return prowlarrLog{failed, logger, msg} }
	for name, c := range map[string]struct {
		ix      int
		logs    []prowlarrLog
		title   string
		message string
	}{
		"refused login": {0, []prowlarrLog{
			line("OneSite", "https://one.example/api.php?passkey="+key+": Unexpected response status Forbidden code from indexer request"),
			line("OneSite", "HTTP Error - Res: HTTP/2.0 [GET] https://one.example/api.php?passkey="+key+": 403.Forbidden (38 bytes)\n{\"error\":\"Invalid passkey\\/username!\"}"),
		}, "the site refused the login", "The site answered with HTTP 403: Invalid passkey/username!"},
		"refused, no reason": {0, []prowlarrLog{line("OneSite", "HTTP Error - Res: HTTP/2.0 [GET] https://one.example/: 403.Forbidden (9 bytes)\n<html>"+key)},
			"the site refused access", "The site answered with HTTP 403."},
		"credentials": {0, []prowlarrLog{line("OneSite", "Invalid Credentials for One [https://one.example/x]")}, "the site refused the login", ""},
		"limit, by address": {1, []prowlarrLog{line("Cardigann", "Request Limit reached for Two. Disabled for 01:00:00: HTTP request failed: [429:TooManyRequests] [GET] at [https://old.two.example/x?c[]=72]")},
			"too many requests", "The site answered with HTTP 429."},
		"site down":                            {0, []prowlarrLog{line("HttpClient", "HTTP Error - Res: HTTP/2.0 [GET] https://one.example/a: 502.BadGateway (16 bytes)\nerror code: 502")}, "the site does not work right now", "The site answered with HTTP 502."},
		"no answer":                            {0, []prowlarrLog{line("OneSite", "Unable to connect to indexer [https://one.example/?a[]=2]. This is typically caused by DNS/SSL issues.")}, "the site does not answer", ""},
		"timed out":                            {0, []prowlarrLog{line("OneSite", "One server is currently unavailable. https://one.example/ Http request timed out")}, "the site does not answer", ""},
		"cloudflare":                           {0, []prowlarrLog{line("OneSite", "Cloudflare protection detected for [One], Flaresolverr may be required.")}, "the site is behind Cloudflare", ""},
		"login form":                           {1, []prowlarrLog{line("Cardigann", "An error occurred while processing indexer feed. [https://two.example/x]: Error: Invalid username or password")}, "the site refused the login", ""},
		"proxy fails":                          {1, []prowlarrLog{line("Cardigann", "Unable to connect to Two at [https://two.example/x]. Indexer's server is unavailable. Try again later. HTTP request failed: [500:InternalServerError] [POST] at [http://tower.local:8191/v1]")}, "its proxy failed", ""},
		"proxy is off":                         {1, []prowlarrLog{line("Cardigann", "Unable to connect to indexer [https://two.example/x]. This is typically caused by DNS/SSL issues.: Connection refused (10.0.0.5:8191)")}, "its proxy failed", ""},
		"a link in the answer of another site": {1, []prowlarrLog{line("Cardigann", "HTTP Error - Res: HTTP/2.0 [GET] https://three.example/: 401.Unauthorized (9 bytes)\n<a href=\"https://two.example/\">")}, "", ""},
		"words from the search":                {0, []prowlarrLog{line("OneSite", "An error occurred while processing indexer feed. [https://one.example/?apikey=(removed)&q=Timeout]: Object reference not set")}, "", ""},
		"another indexer with the same logger": {1, []prowlarrLog{line("Cardigann", "Invalid Credentials for Three [https://three.example/]")}, "", ""},
		"another time":                         {0, []prowlarrLog{{failed.Add(-time.Hour), "OneSite", "Invalid Credentials for One [https://one.example/]"}}, "", ""},
		"not told":                             {0, []prowlarrLog{line("OneSite", "Something else")}, "", ""},
		"no log":                               {0, nil, "", ""},
	} {
		got, ok := whyPaused(all[c.ix], all, failed, c.logs)
		if ok != (c.title != "") || got.title != c.title || got.message != c.message {
			t.Errorf("%s: %v %+v", name, ok, got)
		}
		if strings.Contains(got.title+got.message+got.help, key) {
			t.Errorf("%s: the passkey got out", name)
		}
	}
}

func TestSiteError(t *testing.T) {
	for in, want := range map[string]string{
		`{"error":"Wrong <b>token</b>"}`:                     "Wrong token",
		`{"error":"Invalid passkey/username!"}`:              "Invalid passkey/username!",
		`{"error":"Invalid API key: 1a2b3c4d5e6f7a8b"}`:      "",
		`{"error":"Passkey 1234 5678 wrong"}`:                "",
		`{"error":"User johnsmith is banned"}`:               "",
		`{"error":"Not allowed from 203.0.113.9"}`:           "",
		`{"error":"Not allowed, Jørn"}`:                      "",
		`{"error":"` + strings.Repeat("invalid ", 40) + `"}`: "",
		`{"error":{"code":1}}`:                               "",
		`<html>secret</html>`:                                "",
		`"text"`:                                             "",
		``:                                                   "",
	} {
		if got := safeText(siteError(in)); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}

func TestLocalIndexerIsNoProxy(t *testing.T) {
	ix := prowlarrIndexer{ID: 1, Implementation: "Torznab"}
	if err := json.Unmarshal([]byte(`{"fields":[{"name":"baseUrl","value":"http://jackett:9117/"},{"name":"n","value":1}]}`), &ix); err != nil {
		t.Fatal(err)
	}
	now := at(0)
	got, _ := whyPaused(ix, nil, now, []prowlarrLog{{now, "Torznab", "Unable to connect to indexer [http://jackett:9117/api]: Connection refused (jackett:9117)"}})
	if got.title != "the site does not answer" {
		t.Errorf("got %+v", got)
	}
	for host, want := range map[string]bool{"flaresolverr": true, "tower.local": true, "100.101.1.2": true, "100.200.1.2": false, "site.example": false} {
		if isLocal(host) != want {
			t.Error(host)
		}
	}
}

// The reason is kept when the log cannot be read for a while, and the
// problem is solved at once when a refused login works again.
func TestReasonIsKept(t *testing.T) {
	m := New("", func() (bool, []App) { return true, nil })
	fail := at(0)
	told := Issue{Key: "indexer:1", Severity: SevError, Title: "Refused", failedAt: &fail}
	vague := Issue{Key: "indexer:1", Severity: SevWarning, Title: "Paused", ComesAndGoes: true, vague: true, failedAt: &fail}
	ended, again := vague, vague
	later := at(time.Hour)
	ended.failedAt, again.failedAt = nil, &later
	r := func() *record { return m.hist.find("prowlarr:p", "indexer:1") }
	m.hist.good("prowlarr:p", []Issue{told}, at(0))
	r().Ignored, r().IgnoredAs = IgnoreAlways, SevError
	for _, i := range []Issue{vague, ended} {
		if m.hist.good("prowlarr:p", []Issue{i}, at(15*time.Minute)); r().Title != "Refused" || r().Ignored == "" {
			t.Errorf("reason lost: %+v", r())
		}
	}
	if m.hist.good("prowlarr:p", nil, at(30*time.Minute)); r().SolvedAt == nil {
		t.Error("fixed, but still open")
	}
	m.hist.good("prowlarr:p", []Issue{told}, at(40*time.Minute))
	if m.hist.good("prowlarr:p", []Issue{again}, at(time.Hour)); r().Title != "Paused" {
		t.Error("a new failure must not get the old reason")
	}
}
