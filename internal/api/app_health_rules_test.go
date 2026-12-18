package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/core"
)

func TestAppHealthRules(t *testing.T) {
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{Config: store}}
	t0 := time.Now().Add(-3 * time.Hour)
	plex := []core.WebhookFunction{core.WebhookFnRecover, core.WebhookFnPlexLabelSync}
	fine := []core.WebhookFunction{core.WebhookFnRecover}
	nightly := core.JobOptions{RunMode: "preview", CombinedModes: []core.JobMode{core.JobModeRecover, core.JobModePlexSync}}
	ok := core.JobOptions{RunMode: "preview", CombinedModes: []core.JobMode{core.JobModeRecover}}
	if err := s.App.Config.Update(func(c *core.Config) {
		c.Instances = []core.Instance{
			{ID: "s1", Name: "Series", Type: "sonarr", URL: "http://127.0.0.1:1", APIKey: "synthetic"},
			{ID: "s2", Name: "Other", Type: "sonarr", URL: "http://127.0.0.1:2", APIKey: "synthetic"},
		}
		c.WebhookRules = []core.WebhookRule{
			{ID: "w1", Name: "Plex", Enabled: true, InstanceID: "s1", AppType: "sonarr", Functions: plex},
			{ID: "w2", Name: "Off", Enabled: false, InstanceID: "s1", AppType: "sonarr", Functions: plex},
			{ID: "w3", Name: "Other app", Enabled: true, InstanceID: "s2", AppType: "sonarr", Functions: plex},
			{ID: "w4", Name: "Fails on import", Enabled: true, InstanceID: "s1", AppType: "sonarr", Functions: fine, History: []core.WebhookRuleRun{
				{StartedAt: t0, Status: "partial", EventType: "Download", ItemTitle: "Show", ItemContext: "S01E01", Summary: "recover: error: boom"},
				{StartedAt: t0.Add(time.Hour), Status: "ok", EventType: "Grab"},
			}},
			{ID: "w6", Name: "Long ago", Enabled: true, InstanceID: "s1", AppType: "sonarr", Functions: fine, History: []core.WebhookRuleRun{
				{StartedAt: t0.Add(-8 * 24 * time.Hour), Status: "partial", EventType: "Grab"},
			}},
			{ID: "w5", Name: "Fixed", Enabled: true, InstanceID: "s1", AppType: "sonarr", Functions: fine, History: []core.WebhookRuleRun{
				{StartedAt: t0, Status: "partial", EventType: "Download"},
				{StartedAt: t0.Add(time.Hour), Status: "ok", EventType: "Download"},
			}},
		}
		c.Schedules = []core.ScheduledJob{
			{ID: "j1", Name: "Nightly", Enabled: true, InstanceID: "s1", Cron: "0 3 * * *", Mode: core.JobModeCombined, Options: nightly},
			{ID: "j2", Name: "By hand", Enabled: true, InstanceID: "s1", Mode: core.JobModeCombined, Options: nightly},
			{ID: "j3", Name: "Broke", Enabled: true, InstanceID: "s1", Cron: "0 3 * * *", Mode: core.JobModeCombined, Options: ok,
				History: []core.JobRun{{StartedAt: t0, Status: "error", Summary: "Sonarr did not answer"}}},
		}
	}); err != nil {
		t.Fatal(err)
	}
	got := map[string]apphealth.Issue{}
	for _, i := range s.appHealthRules(apphealth.App{ID: "sonarr:s1", Kind: apphealth.KindSonarr}) {
		got[i.Key] = i
	}
	want := map[string]string{
		"rule:webhook:w1":      `Rule "Plex" needs attention`,
		"rule:webhook:w4:run":  `Rule "Fails on import" failed when it last ran`,
		"rule:schedule:j1":     `Rule "Nightly" needs attention`,
		"rule:schedule:j3:run": `Rule "Broke" failed when it last ran`,
	}
	if len(got) != len(want) {
		t.Errorf("got %d rows: %v", len(got), got)
	}
	for k, title := range want {
		if got[k].Title != title {
			t.Errorf("%s: %q", k, got[k].Title)
		}
	}
	if !strings.Contains(got["rule:webhook:w1"].Message, "Sync Plex labels needs its settings") || got["rule:webhook:w1"].Severity != apphealth.SevWarning {
		t.Errorf("setup row: %+v", got["rule:webhook:w1"])
	}
	if !strings.Contains(got["rule:webhook:w4:run"].Message, "Show S01E01: recover: error: boom") {
		t.Errorf("run row: %+v", got["rule:webhook:w4:run"])
	}
	if got["rule:schedule:j3:run"].Severity != apphealth.SevWarning {
		t.Errorf("a failed run is a warning: %+v", got["rule:schedule:j3:run"])
	}
	if n := s.appHealthRules(apphealth.App{ID: "radarr:s1", Kind: apphealth.KindQbit}); n != nil {
		t.Errorf("only Radarr and Sonarr: %v", n)
	}
	// The rows can be turned off as their own kind.
	if k := apphealth.WarningKinds(apphealth.KindSonarr); !strings.Contains(fmtKinds(k), "rules") {
		t.Errorf("kinds: %v", k)
	}
}

func fmtKinds(k []apphealth.WarningKind) string {
	var s []string
	for _, x := range k {
		s = append(s, x.ID)
	}
	return strings.Join(s, ",")
}

// A Plex step without its settings is left out, so the run is not a
// failure and the other steps count as they are.
func TestPlexStepWithoutSettingsIsSkipped(t *testing.T) {
	s := &Server{}
	rule := &core.WebhookRule{ID: "w1", AppType: "sonarr", Functions: []core.WebhookFunction{core.WebhookFnPlexLabelSync}}
	env := &connectEventEnvelope{EventType: string(core.WebhookEventDownload)}
	r := s.dispatchPlexLabelSync(context.Background(), rule, core.Config{}, env, nil)
	if !r.OK || !strings.HasPrefix(r.Summary, "skipped") {
		t.Errorf("%+v", r)
	}
}
