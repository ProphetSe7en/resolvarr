package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"resolvarr/internal/core"
)

// A rule that lacks a setting cannot be saved as it is, but it can be paused,
// and the list tells what is missing.
func TestPauseRuleWithAProblem(t *testing.T) {
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store}}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	ask := func(method, path string) (int, string) {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(method, path, nil))
		return rr.Code, rr.Body.String()
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "s1", Name: "Series", Type: "sonarr", URL: "http://127.0.0.1:1", APIKey: "synthetic"}}
		c.WebhookRules = []core.WebhookRule{
			{ID: "w1", Name: "Plex", Enabled: true, InstanceID: "s1", AppType: "sonarr", Functions: []core.WebhookFunction{core.WebhookFnRecover, core.WebhookFnPlexLabelSync}},
			{ID: "w2", Name: "Fine", Enabled: true, InstanceID: "s1", AppType: "sonarr", Functions: []core.WebhookFunction{core.WebhookFnRecover}},
		}
		c.Schedules = []core.ScheduledJob{
			{ID: "j1", Name: "Nightly", Enabled: true, InstanceID: "s1", Cron: "0 3 * * *", Mode: core.JobModeCombined, Options: core.JobOptions{RunMode: "preview", CombinedModes: []core.JobMode{core.JobModeRecover, core.JobModePlexSync}}},
			{ID: "j2", Name: "Fine", Enabled: true, InstanceID: "s1", Cron: "0 3 * * *", Mode: core.JobModeCombined, Options: core.JobOptions{RunMode: "preview", CombinedModes: []core.JobMode{core.JobModeRecover}}},
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{"/api/webhook-rules", "/api/schedules"} {
		code, body := ask("GET", list)
		if code != 200 || strings.Count(body, `"problem":"Sync Plex labels needs its settings`) != 1 || strings.Count(body, `"problem"`) != 1 {
			t.Errorf("%s: %d %s", list, code, body)
		}
	}
	for _, p := range []string{"/api/webhook-rules/w1/pause", "/api/schedules/j1/pause"} {
		if code, body := ask("POST", p); code != 200 {
			t.Errorf("%s: %d %s", p, code, body)
		}
	}
	c := s.App.Config.Get()
	if w := c.WebhookRules; w[0].Enabled || !w[1].Enabled || len(w[0].Functions) != 2 {
		t.Errorf("webhook rules %+v", w)
	}
	if j := c.Schedules; j[0].Enabled || !j[1].Enabled || j[0].Cron != "0 3 * * *" {
		t.Errorf("schedules %+v", j)
	}
	for _, p := range []string{"/api/webhook-rules/gone/pause", "/api/schedules/gone/pause"} {
		if code, _ := ask("POST", p); code != 404 {
			t.Errorf("%s: %d", p, code)
		}
	}
}

// Settings left from a step that was removed are no problem, do not stop a
// save, and are cleared by it. Those of a step the rule has are kept.
func TestScheduleWithSettingsOfARemovedStep(t *testing.T) {
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store}}
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	gone := func() *core.ReconcileConfig {
		return &core.ReconcileConfig{Targets: []core.StuckReconcileTarget{{QbitInstanceID: "gone", PostCategory: "done"}}}
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "r1", Name: "Movies", Type: "radarr", URL: "http://127.0.0.1:1", APIKey: "synthetic"}}
		for _, steps := range [][]core.JobMode{{core.JobModeRecover}, {core.JobModeRecover, core.JobModePlexSync}} {
			c.Schedules = append(c.Schedules, core.ScheduledJob{ID: string(steps[len(steps)-1]), Name: "Nightly", InstanceID: "r1", Cron: "0 3 * * *",
				Mode: core.JobModeCombined, Options: core.JobOptions{RunMode: "preview", CombinedModes: steps},
				PlexSync: &core.PlexLabelSyncConfig{PlexInstanceID: "gone"}, Reconcile: gone()})
		}
	}); err != nil {
		t.Fatal(err)
	}
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", "/api/schedules", nil))
	if body := rr.Body.String(); strings.Count(body, `"problem"`) != 1 || !strings.Contains(body, `"problem":"plexSync`) {
		t.Errorf("only the rule with the Plex step has a problem: %s", body)
	}
	for id, steps := range map[string]string{"recover": `"recover"`, "plexsync": `"recover","plexsync"`} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest("PUT", "/api/schedules/"+id, strings.NewReader(`{"name":"Nightly","mode":"combined","instanceId":"r1","cron":"0 3 * * *","enabled":true,"options":{"runMode":"preview","combinedModes":[`+steps+`]}}`)))
		if rr.Code != 200 {
			t.Errorf("%s: %d %s", id, rr.Code, rr.Body.String())
		}
	}
	for _, sj := range store.Get().Schedules {
		if sj.Reconcile != nil || (sj.PlexSync != nil) != (sj.ID == "plexsync") || !sj.Enabled {
			t.Errorf("%s: plex %v, stuck downloads %v, on %v", sj.ID, sj.PlexSync, sj.Reconcile, sj.Enabled)
		}
	}
}
