package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
)

func TestAppHealthSummary(t *testing.T) {
	s, h, _ := newAppHealthServer(t)
	s.App.NotifyClient = http.DefaultClient
	var mu sync.Mutex
	var health string
	var msgs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/message" {
			b, _ := io.ReadAll(r.Body)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			msgs = append(msgs, m)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/health") {
			_, _ = io.WriteString(w, health)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer srv.Close()
	answer := func(s string) { mu.Lock(); health = s; mu.Unlock() }
	taken := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		out := msgs
		msgs = nil
		return out
	}
	answer(`[{"source":"UpdateCheck","type":"warning","message":"New update is available"}]`)
	five := 5
	if err := s.App.Config.Update(func(c *core.Config) {
		c.AppConnections = []core.AppConnection{{ID: "p1", Kind: "prowlarr", Name: "Prowlarr", URL: srv.URL, APIKey: syntheticAppKey}}
		// Only the highest priority is on, and the summary still comes.
		c.NotificationAgents = []core.NotificationAgent{
			{ID: "g1", Name: "Phone", Type: "gotify", Enabled: true, Config: agents.Config{GotifyURL: srv.URL, GotifyToken: "synthetic", GotifyPriorityCritical: true, GotifyCriticalValue: &five}},
			{ID: "g2", Name: "Off", Type: "gotify", Config: agents.Config{GotifyURL: srv.URL, GotifyToken: "synthetic", GotifyPriorityInfo: true}},
		}
	}); err != nil {
		t.Fatal(err)
	}

	const sum = "/api/app-health/summary"
	for _, bad := range []string{"@every 1s", "* * * * *", "*/5 * * * *", "0 25 * * *", "0 0 31 2 *", "TZ=UTC 0 8 * * *", "0 8"} {
		if code, _ := call(t, h, "PUT", sum, `{"cron":"`+bad+`"}`); code != 400 {
			t.Errorf("%q: %d", bad, code)
		}
	}
	if code, _ := call(t, h, "POST", sum+"/send", ""); code != 409 {
		t.Errorf("nothing chosen: %d", code)
	}
	code, body := call(t, h, "PUT", sum, `{"cron":"30 8 * * 1","agentIds":["g1","g2","gone"],"whenOk":false}`)
	if code != 200 || !strings.Contains(body, `"agentIds":["g1","g2"]`) || !strings.Contains(body, `"next":"`) {
		t.Errorf("save: %d %s", code, body)
	}
	// App health is off.
	if code, _ := call(t, h, "POST", sum+"/send", ""); code != 409 {
		t.Errorf("off: %d", code)
	}
	s.sendDueSummary(context.Background(), 0)
	if m := taken(); len(m) != 0 {
		t.Errorf("sent while off: %v", m)
	}

	call(t, h, "PUT", "/api/app-health/enabled", `{"enabled":true}`)
	if code, body := call(t, h, "POST", sum+"/send", ""); code != 200 || !strings.Contains(body, `"sent":[{"name":"Phone"}]`) {
		t.Errorf("send: %d %s", code, body)
	}
	s.sendDueSummary(context.Background(), 0)
	m := taken()
	if len(m) != 2 || m[1]["title"] != "App health: 1 warning" || !strings.Contains(m[1]["message"].(string), "**Prowlarr**") {
		t.Fatalf("got %v", m)
	}

	// Solved since the last reading: not sent, unless asked for.
	answer(`[]`)
	s.sendDueSummary(context.Background(), 0)
	if m := taken(); len(m) != 0 {
		t.Errorf("sent though it is solved: %v", m)
	}
	call(t, h, "PUT", sum, `{"cron":"30 8 * * 1","agentIds":["g1"],"whenOk":true}`)
	s.sendDueSummary(context.Background(), 0)
	if m := taken(); len(m) != 1 || m[0]["title"] != "App health: nothing to fix" {
		t.Errorf("all is fine: %v", m)
	}
	// An app that cannot be read is never fine.
	answer(`<html>`)
	s.sendDueSummary(context.Background(), 0)
	if m := taken(); len(m) != 1 || m[0]["title"] != "App health: 1 app not read" {
		t.Errorf("not read: %v", m)
	}
	// Only what is sent is changed.
	if _, body := call(t, h, "PUT", sum, `{"whenOk":false}`); !strings.Contains(body, `"cron":"30 8 * * 1","agentIds":["g1"],"whenOk":false`) {
		t.Errorf("the rest must be kept: %s", body)
	}
	// Turned off.
	call(t, h, "PUT", sum, `{"cron":"","agentIds":["g1"]}`)
	s.sendDueSummary(context.Background(), 0)
	if m := taken(); len(m) != 0 {
		t.Errorf("sent though it is never: %v", m)
	}
}

func TestSummaryNext(t *testing.T) {
	at := time.Date(2026, 12, 14, 8, 30, 0, 0, time.UTC) // a Monday
	for expr, want := range map[string]string{"": "", "30 8 * * *": "15 08:30", "30 8 * * 1": "21 08:30", "0 */6 * * *": "14 12:00"} {
		got := ""
		if n := summaryNext(expr, at); !n.IsZero() {
			got = n.Format("02 15:04")
		}
		if got != want {
			t.Errorf("%q: %s", expr, got)
		}
	}
}

func TestSendErrorHidesTheAddress(t *testing.T) {
	err := &url.Error{Op: "Post", URL: "https://discord.example/api/webhooks/1/synthetic", Err: errors.New("no such host")}
	if got := sendError(err); got != "no such host" {
		t.Error(got)
	}
}
