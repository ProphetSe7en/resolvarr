package agents

import "testing"

func TestDiscordActionWebhooks(t *testing.T) {
	d := discordProvider{}
	stored := Config{
		DiscordWebhook:        "https://discord.com/api/webhooks/1/main",
		DiscordActionWebhooks: map[string]string{"discover": "https://discord.com/api/webhooks/2/other"},
	}
	agent := Agent{Type: "discord", Config: stored}

	if got := d.resolveWebhook(agent, ActionRoute("discover")); got != "https://discord.com/api/webhooks/2/other" {
		t.Errorf("discover route = %q", got)
	}
	if got := d.resolveWebhook(agent, ActionRoute("tagAudio")); got != "https://discord.com/api/webhooks/1/main" {
		t.Errorf("an action without its own webhook uses the main one, got %q", got)
	}

	masked := d.MaskConfig(stored)
	if masked.DiscordActionWebhooks["discover"] != maskedDiscordWebhook {
		t.Errorf("action webhook not masked: %q", masked.DiscordActionWebhooks["discover"])
	}
	if stored.DiscordActionWebhooks["discover"] != "https://discord.com/api/webhooks/2/other" {
		t.Fatal("masking changed the stored webhook")
	}

	incoming := Config{DiscordWebhook: maskedDiscordWebhook, DiscordActionWebhooks: map[string]string{
		"discover":   maskedDiscordWebhook,                       // unchanged: keep the stored one
		"grabRename": " https://discord.com/api/webhooks/3/new ", // new
		"tagAudio":   "",                                         // cleared
		"recover":    maskedDiscordWebhook,                       // masked but never stored: dropped
	}}
	got := d.PreserveConfig(incoming, stored).DiscordActionWebhooks
	want := map[string]string{"discover": "https://discord.com/api/webhooks/2/other", "grabRename": "https://discord.com/api/webhooks/3/new"}
	if len(got) != len(want) || got["discover"] != want["discover"] || got["grabRename"] != want["grabRename"] {
		t.Errorf("preserved = %v, want %v", got, want)
	}

	bad := agent
	bad.Config.DiscordActionWebhooks = map[string]string{"discover": "https://example.com/hook"}
	if d.Validate(bad) == nil {
		t.Error("a non-Discord action webhook must be refused")
	}
	bad.Config.DiscordActionWebhooks = map[string]string{"discover": maskedDiscordWebhook}
	if d.Validate(bad) == nil {
		t.Error("the masked placeholder must be refused")
	}
	if err := d.Validate(agent); err != nil {
		t.Errorf("valid agent refused: %v", err)
	}
}
