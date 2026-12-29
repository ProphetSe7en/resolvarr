package agents

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// urlErrorPoster fails every request the way net/http does on a network
// error: a *url.Error that carries the full request URL.
type urlErrorPoster struct{ mockPoster }

func (p *urlErrorPoster) Do(req *http.Request) (*http.Response, error) {
	return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: errors.New("dial tcp: connection refused")}
}

func TestHideURLInError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"discord token", &url.Error{Op: "Post", URL: "https://discord.com/api/webhooks/123/secret-token", Err: errors.New("timeout")},
			`Post "https://discord.com/(rest hidden)": timeout`},
		{"credentials in URL", &url.Error{Op: "Post", URL: "https://user:pass@apprise.example/notify/key", Err: errors.New("refused")},
			`Post "https://apprise.example/(rest hidden)": refused`},
		{"unparseable", &url.Error{Op: "parse", URL: "::not a url secret", Err: errors.New("missing protocol scheme")},
			`parse "(address hidden)": missing protocol scheme`},
		{"other error left alone", errors.New("plain failure"), "plain failure"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := hideURLInError(tc.err).Error()
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHideURLInErrorKeepsCause(t *testing.T) {
	err := hideURLInError(&url.Error{Op: "Post", URL: "https://discord.com/api/webhooks/1/x", Err: context.DeadlineExceeded})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cause lost: %v", err)
	}
}

func TestDiscordNetworkErrorHidesWebhook(t *testing.T) {
	rt := Runtime{Version: "v9.9.9", SafeClient: &urlErrorPoster{}}
	agent := Agent{Name: "Discord", Type: "discord", Config: Config{
		DiscordWebhook: "https://discord.com/api/webhooks/111/main-secret",
		DiscordActionWebhooks: map[string]string{
			"tagAudio": "https://discord.com/api/webhooks/222/action-secret",
		},
	}}

	results, err := discordProvider{}.Test(context.Background(), rt, agent)
	if err != nil {
		t.Fatalf("Test() error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	for _, r := range results {
		if strings.Contains(r.Error, "secret") || strings.Contains(r.Error, "/webhooks/") {
			t.Fatalf("result %q shows the webhook: %q", r.Label, r.Error)
		}
		if !strings.Contains(r.Error, "discord.com") || !strings.Contains(r.Error, "connection refused") {
			t.Fatalf("result %q lost the useful part: %q", r.Label, r.Error)
		}
	}

	err = discordProvider{}.Notify(context.Background(), rt, agent, Payload{Title: "t", Message: "m"})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("Notify error shows the webhook or is missing: %v", err)
	}
}

func TestGotifyTokenDoesNotFollowRedirectToOtherHost(t *testing.T) {
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Gotify-Key") != "" {
			leaked = true
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	// Same loopback address, other port: a different host to the client.
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer first.Close()

	client := &http.Client{CheckRedirect: SameHostRedirectsOnly}
	rt := Runtime{Version: "v9.9.9", NotifyClient: client}
	agent := Agent{Name: "Gotify", Type: "gotify", Config: Config{GotifyURL: first.URL, GotifyToken: "app-token"}}
	results, err := gotifyProvider{}.Test(context.Background(), rt, agent)
	if err != nil {
		t.Fatalf("Test() error: %v", err)
	}
	if leaked {
		t.Fatal("the Gotify token was sent to the redirect target")
	}
	if len(results) != 1 || results[0].Status != statusError || !strings.Contains(results[0].Error, "307") {
		t.Fatalf("expected the redirect to show as an error, got %+v", results)
	}
}

func TestSameHostRedirectIsFollowed(t *testing.T) {
	var reached bool
	mux := http.NewServeMux()
	mux.HandleFunc("/old/message", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/message", http.StatusPermanentRedirect)
	})
	mux.HandleFunc("/message", func(w http.ResponseWriter, r *http.Request) {
		reached = r.Header.Get("X-Gotify-Key") == "app-token"
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	rt := Runtime{Version: "v9.9.9", NotifyClient: &http.Client{CheckRedirect: SameHostRedirectsOnly}}
	agent := Agent{Name: "Gotify", Type: "gotify", Config: Config{GotifyURL: srv.URL + "/old", GotifyToken: "app-token"}}
	results, err := gotifyProvider{}.Test(context.Background(), rt, agent)
	if err != nil || len(results) != 1 || results[0].Status != statusOK || !reached {
		t.Fatalf("same-host redirect not followed: err=%v results=%+v reached=%v", err, results, reached)
	}
}

func TestSameHostRedirectsOnlyRules(t *testing.T) {
	mk := func(method, raw string) *http.Request {
		r, _ := http.NewRequest(method, raw, nil)
		return r
	}
	cases := []struct {
		name   string
		from   string
		next   *http.Request
		follow bool
	}{
		{"same host, method kept (307/308)", "http://gotify.lan/message", mk("POST", "http://gotify.lan/v2/message"), true},
		{"host case differs", "http://gotify.lan/message", mk("POST", "http://GOTIFY.lan/message"), true},
		{"http to https, same host name", "http://gotify.lan/message", mk("POST", "https://gotify.lan/message"), true},
		{"POST turned into GET (301/302/303)", "http://gotify.lan/message", mk("GET", "http://gotify.lan/message/"), false},
		{"other host", "http://gotify.lan/message", mk("POST", "http://auth.example/login"), false},
		{"other port", "http://gotify.lan/message", mk("POST", "http://gotify.lan:8080/message"), false},
		{"https to http", "https://gotify.lan/message", mk("POST", "http://gotify.lan/message"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := SameHostRedirectsOnly(tc.next, []*http.Request{mk("POST", tc.from)})
			if tc.follow && err != nil {
				t.Fatalf("expected the redirect to be followed, got %v", err)
			}
			if !tc.follow && err != http.ErrUseLastResponse {
				t.Fatalf("expected the redirect to be refused, got %v", err)
			}
		})
	}
}

func TestSameHostPostToGetRedirectIsAnError(t *testing.T) {
	var gets int
	mux := http.NewServeMux()
	mux.HandleFunc("/topic", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/topic/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/topic/", func(w http.ResponseWriter, r *http.Request) {
		gets++
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	rt := Runtime{Version: "v9.9.9", NotifyClient: &http.Client{CheckRedirect: SameHostRedirectsOnly}}
	agent := Agent{Name: "ntfy", Type: "ntfy", Config: Config{NtfyURL: srv.URL, NtfyTopic: "topic"}}
	results, err := ntfyProvider{}.Test(context.Background(), rt, agent)
	if err != nil {
		t.Fatalf("Test() error: %v", err)
	}
	if gets != 0 || len(results) != 1 || results[0].Status != statusError {
		t.Fatalf("a 301 must not pass as sent: gets=%d results=%+v", gets, results)
	}
}

func TestRedirectErrorText(t *testing.T) {
	resp := &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://user:pw@auth.example/login?rd=secret"}}, Body: http.NoBody}
	got := httpError("gotify", resp).Error()
	want := "gotify returned 302, a redirect to https://auth.example, so the message was not sent. Check the address, or the proxy in front of gotify"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	resp = &http.Response{StatusCode: 301, Header: http.Header{"Location": {"/message/"}}, Body: http.NoBody}
	if got := httpError("ntfy", resp).Error(); strings.Contains(got, "message/") || !strings.Contains(got, "a redirect, so") {
		t.Fatalf("relative Location handled badly: %q", got)
	}
}
