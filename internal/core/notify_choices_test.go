package core

import (
	"testing"

	"resolvarr/internal/core/agents"
)

func TestValidAgentFunction(t *testing.T) {
	for _, v := range []string{"grabRename", "discover", "tbarefresh", "missingepisodes", AgentFunctionRunSummary, "fileDeleteClean"} {
		if !ValidAgentFunction(v) {
			t.Errorf("%q should be valid", v)
		}
	}
	for _, v := range []string{"", "bogus", "cleanup", "tag"} {
		if ValidAgentFunction(v) {
			t.Errorf("%q should not be valid", v)
		}
	}
	if got := AgentFunctionForJobMode(JobModeDiscover); got != "discover" {
		t.Errorf("discover step = %q", got)
	}
	if got := AgentFunctionForJobMode(JobModeReconcile); got != string(WebhookFnStuckReconcile) {
		t.Errorf("stuck downloads step = %q", got)
	}
	if got := AgentFunctionForJobMode(JobModeTbaRefresh); got != "tbarefresh" {
		t.Errorf("TBA step = %q", got)
	}
}

func TestNormalizeNotificationAgent(t *testing.T) {
	hooks := func() map[string]string {
		return map[string]string{"discover": "https://discord.com/api/webhooks/2/x", "recover": "https://discord.com/api/webhooks/3/y"}
	}
	a := NotificationAgent{Type: "discord", Functions: []string{"discover"}, Config: agents.Config{DiscordActionWebhooks: hooks()}}
	NormalizeNotificationAgent(&a)
	if len(a.Config.DiscordActionWebhooks) != 1 || a.Config.DiscordActionWebhooks["discover"] == "" {
		t.Errorf("only webhooks for chosen actions stay, got %v", a.Config.DiscordActionWebhooks)
	}
	same := NotificationAgent{Type: "discord", Functions: []string{"discover"}, Config: agents.Config{
		DiscordWebhook: "https://discord.com/api/webhooks/2/x", DiscordActionWebhooks: hooks()}}
	NormalizeNotificationAgent(&same)
	if same.Config.DiscordActionWebhooks != nil {
		t.Errorf("a webhook equal to the main one is dropped, got %v", same.Config.DiscordActionWebhooks)
	}
	all := NotificationAgent{Type: "discord", Config: agents.Config{DiscordActionWebhooks: hooks()}}
	NormalizeNotificationAgent(&all)
	if all.Config.DiscordActionWebhooks != nil {
		t.Errorf("an agent that sends everything keeps no action webhooks")
	}
	ntfy := NotificationAgent{Type: "ntfy", Functions: []string{"discover"}, Config: agents.Config{DiscordActionWebhooks: hooks()}}
	NormalizeNotificationAgent(&ntfy)
	if ntfy.Config.DiscordActionWebhooks != nil {
		t.Errorf("only Discord keeps action webhooks")
	}

	bad := NotificationAgent{Type: "discord", Name: "x", Functions: []string{"discover"},
		Config: agents.Config{DiscordWebhook: "https://discord.com/api/webhooks/1/m", DiscordActionWebhooks: map[string]string{"recover": "https://discord.com/api/webhooks/3/y"}}}
	if ValidateNotificationAgent(bad) == nil {
		t.Error("a webhook for an action the agent does not send must be refused")
	}
}

func TestConfigGetCopiesActionWebhooks(t *testing.T) {
	store := NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *Config) {
		c.NotificationAgents = []NotificationAgent{{ID: "a", Type: "discord", Functions: []string{"discover"},
			Config: agents.Config{DiscordActionWebhooks: map[string]string{"discover": "https://discord.com/api/webhooks/2/x"}}}}
	}); err != nil {
		t.Fatal(err)
	}
	got := store.Get()
	got.NotificationAgents[0].Config.DiscordActionWebhooks["discover"] = "changed"
	got.NotificationAgents[0].Functions[0] = "changed"
	again := store.Get().NotificationAgents[0]
	if again.Config.DiscordActionWebhooks["discover"] != "https://discord.com/api/webhooks/2/x" || again.Functions[0] != "discover" {
		t.Fatal("a caller changed the stored agent through a copy")
	}
}
