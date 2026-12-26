package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"resolvarr/internal/core"
)

const syntheticAppKey = "synthetic-app-key-0123456789"

func newAppHealthServer(t *testing.T) (*Server, http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	store := core.NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
	ctx, cancel := context.WithCancel(context.Background())
	// A reading started by the test can still be saving when it ends: wait
	// for it, or the temporary folder cannot be removed.
	t.Cleanup(func() { cancel(); s.waitAppHealth() })
	s.AttachAppHealth(ctx, filepath.Join(dir, "app-health.json"))
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	return s, mux, dir
}

func call(t *testing.T, h http.Handler, method, path, body string) (int, string) {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(method, path, strings.NewReader(body)))
	if strings.Contains(rr.Body.String(), syntheticAppKey) {
		t.Errorf("%s %s gave away the key: %s", method, path, rr.Body.String())
	}
	return rr.Code, rr.Body.String()
}

func TestAppConnections(t *testing.T) {
	gotKey := ""
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("X-API-Token")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer app.Close()
	s, h, _ := newAppHealthServer(t)
	body := func(name, url, key string) string {
		return `{"kind":"autobrr","name":"` + name + `","url":"` + url + `","apiKey":"` + key + `"}`
	}
	for name, bad := range map[string]string{
		"no name":     body("", app.URL, syntheticAppKey),
		"no key":      body("a", app.URL, ""),
		"masked key":  body("a", app.URL, maskSentinel),
		"bad url":     body("a", "file:///etc", syntheticAppKey),
		"user in url": body("a", "http://user:secret@10.0.0.5", syntheticAppKey),
		"bad kind":    `{"kind":"radarr","name":"a","url":"` + app.URL + `","apiKey":"` + syntheticAppKey + `"}`,
	} {
		if code, _ := call(t, h, "POST", "/api/app-connections", bad); code != 400 {
			t.Errorf("%s: HTTP %d", name, code)
		}
	}
	code, out := call(t, h, "POST", "/api/app-connections", body("brr", app.URL, syntheticAppKey))
	var made core.AppConnection
	if err := json.Unmarshal([]byte(out), &made); code != 200 || err != nil || made.ID == "" || made.APIKey != maskSentinel {
		t.Fatalf("create: %d %s", code, out)
	}
	if code, _ := call(t, h, "POST", "/api/app-connections", body("BRR", app.URL, syntheticAppKey)); code != 400 {
		t.Errorf("same name twice: HTTP %d", code)
	}
	call(t, h, "GET", "/api/app-connections", "")
	call(t, h, "GET", "/api/config", "")

	// A masked or empty key keeps the saved one, and the kind is fixed.
	for _, key := range []string{maskSentinel, ""} {
		upd := strings.Replace(body("renamed", app.URL, key), "autobrr", "bazarr", 1)
		if code, out := call(t, h, "PUT", "/api/app-connections/"+made.ID, upd); code != 200 {
			t.Fatalf("update: %d %s", code, out)
		}
		got := s.App.Config.Get().AppConnections[0]
		if got.APIKey != syntheticAppKey || got.Name != "renamed" || got.Kind != "autobrr" {
			t.Errorf("after update: kind %q, name %q, key kept %v", got.Kind, got.Name, got.APIKey == syntheticAppKey)
		}
	}
	code, out = call(t, h, "POST", "/api/app-connections/test",
		`{"id":"`+made.ID+`","kind":"autobrr","url":"`+app.URL+`","apiKey":"`+maskSentinel+`"}`)
	if code != 200 || !strings.Contains(out, `"ok":true`) || gotKey != syntheticAppKey {
		t.Errorf("test with the saved key: %d %s", code, out)
	}
	// The saved key must not be sent to another host.
	for method, path := range map[string]string{"POST": "/api/app-connections/test", "PUT": "/api/app-connections/" + made.ID} {
		code, out := call(t, h, method, path, `{"id":"`+made.ID+`","kind":"autobrr","name":"x","url":"http://other.example:1","apiKey":""}`)
		if code != 400 || !strings.Contains(out, "API key again") {
			t.Errorf("%s with another host: %d %s", method, code, out)
		}
	}
	if code, _ := call(t, h, "DELETE", "/api/app-connections/"+made.ID, ""); code != 200 || len(s.App.Config.Get().AppConnections) != 0 {
		t.Errorf("delete: HTTP %d", code)
	}
}

func TestAppHealthOffAndOn(t *testing.T) {
	calls := 0
	arr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`[{"source":"S","type":"error","message":"M"}]`))
	}))
	defer arr.Close()
	s, h, dir := newAppHealthServer(t)
	if err := s.App.Config.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "1", Name: "Movies", Type: "radarr", URL: arr.URL, APIKey: syntheticAppKey}}
	}); err != nil {
		t.Fatal(err)
	}
	if code, out := call(t, h, "GET", "/api/app-health", ""); code != 200 || !strings.Contains(out, `"enabled":false`) {
		t.Fatalf("off: %d %s", code, out)
	}
	if code, _ := call(t, h, "POST", "/api/app-health/check", ""); code != 409 {
		t.Errorf("check while off: HTTP %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "app-health.json")); calls != 0 || err == nil {
		t.Errorf("off must not read or write: %d calls", calls)
	}
	call(t, h, "PUT", "/api/app-health/enabled", `{"enabled":true}`)
	if _, out := call(t, h, "POST", "/api/app-health/check", ""); !strings.Contains(out, `"title":"M"`) || !strings.Contains(out, `"count":1`) {
		t.Fatalf("on: %s", out)
	}
	if code, out := call(t, h, "POST", "/api/app-health/ignore", `{"app":"radarr:1","key":"health:S","mode":"always"}`); code != 200 || !strings.Contains(out, `"count":0`) {
		t.Errorf("ignore: %d %s", code, out)
	}
	if code, _ := call(t, h, "PUT", "/api/app-health/shown", `{"app":"radarr:9","shown":false}`); code != 404 {
		t.Errorf("unknown app: HTTP %d", code)
	}
	call(t, h, "PUT", "/api/app-health/shown", `{"app":"radarr:1","shown":false}`)
	if _, out := call(t, h, "GET", "/api/app-health", ""); !strings.Contains(out, `"status":"off"`) || !strings.Contains(out, `"issues":[]}`) {
		t.Errorf("a hidden app is on the page: %s", out)
	}
	call(t, h, "PUT", "/api/app-health/shown", `{"app":"radarr:1","shown":true}`)
	if got := s.App.Config.Get().AppHealth; len(got.Hidden) != 0 || !got.Enabled {
		t.Errorf("shown again: %+v", got)
	}
}

func TestAppHealthLogos(t *testing.T) {
	s, h, _ := newAppHealthServer(t)
	if _, out := call(t, h, "GET", "/api/app-health", ""); !strings.Contains(out, `"logos":true`) || !strings.Contains(out, `"issues":[]`) {
		t.Errorf("shown until turned off: %s", out)
	}
	if code, _ := call(t, h, "PUT", "/api/app-health/logos", `{"show":false}`); code != 200 || !s.App.Config.Get().AppHealth.HideLogos {
		t.Errorf("not saved: HTTP %d", code)
	}
	if _, out := call(t, h, "GET", "/api/app-health", ""); !strings.Contains(out, `"logos":false`) {
		t.Errorf("turned off: %s", out)
	}
}

func TestAppHealthWarnings(t *testing.T) {
	s, h, _ := newAppHealthServer(t)
	if err := s.App.Config.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "r1", Name: "Movies", Type: "radarr", URL: "http://127.0.0.1:1", APIKey: syntheticAppKey}}
		c.PlexInstances = []core.PlexInstance{{ID: "p1", Name: "Plex", URL: "http://127.0.0.1:1"}}
	}); err != nil {
		t.Fatal(err)
	}
	id, plain := "radarr:r1", "plex:p1"
	put := func(app, kind string, on bool) int {
		code, _ := call(t, h, "PUT", "/api/app-health/warnings", fmt.Sprintf(`{"apps":[%q],"kind":%q,"on":%t}`, app, kind, on))
		return code
	}
	muted := func() []string { return s.App.Config.Get().AppHealth.Muted[id] }
	if code := put(id, "updates", false); code != 200 || !slices.Equal(muted(), []string{"updates"}) {
		t.Fatalf("off: HTTP %d, %v", code, muted())
	}
	put(id, "updates", false)
	put(id, "other", false)
	if !slices.Equal(muted(), []string{"updates", "other"}) {
		t.Errorf("twice and one more: %v", muted())
	}
	put(id, "updates", true)
	put(id, "other", true)
	if len(s.App.Config.Get().AppHealth.Muted) != 0 {
		t.Errorf("on again: %v", muted())
	}
	if code := put("radarr:gone", "updates", false); code != 404 {
		t.Errorf("unknown app: HTTP %d", code)
	}
	if code := put(id, "app", false); code != 400 {
		t.Errorf("unknown kind: HTTP %d", code)
	}
	if code := put(plain, "updates", false); code != 400 {
		t.Errorf("an app without kinds: HTTP %d", code)
	}
	if code, _ := call(t, h, "PUT", "/api/app-health/warnings", `{"kind":"updates"}`); code != 400 {
		t.Errorf("no app: HTTP %d", code)
	}
}
