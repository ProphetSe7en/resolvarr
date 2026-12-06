package api

import (
	"testing"

	"resolvarr/internal/core"
)

// A webhook rule's group list keeps its meaning across save and restart:
// nil = all groups that are on, empty = none, otherwise only those.
func TestRuleGroupList_SurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	store := core.NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "r1", Name: "Radarr", Type: "radarr", URL: "http://radarr.test", APIKey: "k"}}
		c.WebhookRules = []core.WebhookRule{
			{ID: "none", Name: "none", AppType: "radarr", InstanceID: "r1", ReleaseGroupIDs: []string{}},
			{ID: "all", Name: "all", AppType: "radarr", InstanceID: "r1", ReleaseGroupIDs: nil},
			{ID: "some", Name: "some", AppType: "radarr", InstanceID: "r1", ReleaseGroupIDs: []string{"g1"}},
		}
	}); err != nil {
		t.Fatal(err)
	}
	check := func(label string, cfg core.Config) {
		t.Helper()
		got := map[string][]string{}
		for _, r := range cfg.WebhookRules {
			got[r.ID] = r.ReleaseGroupIDs
		}
		if got["none"] == nil || len(got["none"]) != 0 {
			t.Errorf("%s: empty webhook list became %v (nil=%v)", label, got["none"], got["none"] == nil)
		}
		if got["all"] != nil {
			t.Errorf("%s: all-groups webhook list became %v", label, got["all"])
		}
		if len(got["some"]) != 1 {
			t.Errorf("%s: some = %v", label, got["some"])
		}
	}
	check("in memory", store.Get())
	reread := core.NewConfigStore(dir)
	if err := reread.Load(); err != nil {
		t.Fatal(err)
	}
	check("after restart", reread.Get())
}

func TestWebhookRuleRequest_AllReleaseGroups(t *testing.T) {
	rule := core.WebhookRule{ReleaseGroupIDs: []string{"g1"}}
	(&webhookRuleRequest{AllReleaseGroups: true, ReleaseGroupIDs: []string{"g2"}}).applyTo(&rule, true)
	if rule.ReleaseGroupIDs != nil {
		t.Fatalf("all groups: got %v, want nil", rule.ReleaseGroupIDs)
	}
	(&webhookRuleRequest{ReleaseGroupIDs: []string{}}).applyTo(&rule, true)
	if rule.ReleaseGroupIDs == nil || len(rule.ReleaseGroupIDs) != 0 {
		t.Fatalf("back to an empty pick: got %v (nil=%v)", rule.ReleaseGroupIDs, rule.ReleaseGroupIDs == nil)
	}
	if got := mergeRuleGroupIDs([]string{"a"}, []string{}, []string{"a"}); got == nil || len(got) != 0 {
		t.Errorf("merge of an empty pick: %v (nil=%v)", got, got == nil)
	}
}
