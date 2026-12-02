package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"resolvarr/internal/core"
)

func TestNonQbitClientSkip(t *testing.T) {
	cases := []struct {
		clientType string
		wantSkip   bool
	}{
		{"", false},            // older Arr versions don't send the field
		{"qBittorrent", false}, // Radarr/Sonarr implementation name
		{"QBITTORRENT", false}, // case-insensitive
		{"  qBittorrent ", false},
		{"SABnzbd", true},
		{"NZBGet", true},
		{"Transmission", true},
	}
	for _, c := range cases {
		msg, skip := nonQbitClientSkip(c.clientType)
		if skip != c.wantSkip {
			t.Errorf("nonQbitClientSkip(%q) skip = %v, want %v", c.clientType, skip, c.wantSkip)
		}
		if skip && !strings.Contains(msg, strings.TrimSpace(c.clientType)) {
			t.Errorf("nonQbitClientSkip(%q) msg = %q, want client name in it", c.clientType, msg)
		}
	}
}

// A Grab from a Usenet client must return straight away instead of
// polling qBit for a hash that will never appear. The qBit instance
// points at an unreachable port so any qBit call would show up as an
// error summary or a slow return.
func TestDispatchQbitFunctions_SkipNonQbitClient(t *testing.T) {
	dir := t.TempDir()
	store := core.NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Update(func(c *core.Config) {
		c.QbitInstances = []core.QbitInstance{
			{ID: "q1", URL: "http://127.0.0.1:1", Username: "x", Password: "y"},
		}
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	s := &Server{App: &core.App{Config: store}}
	body := []byte(`{"release":{"releaseTitle":"Movie 2024 1080p-FLUX","releaseGroup":"FLUX"},` +
		`"downloadId":"SABnzbd_nzo_abc123","downloadClient":"SABnzbd","downloadClientType":"SABnzbd"}`)
	env := &connectEventEnvelope{EventType: string(core.WebhookEventGrab)}

	t.Run("grabRename", func(t *testing.T) {
		rule := &core.WebhookRule{AppType: "radarr", GrabRename: &core.GrabRenameCriteria{
			QbitInstanceID: "q1", TriggerAlways: true,
		}}
		start := time.Now()
		res := s.dispatchGrabRename(context.Background(), rule, store.Get(), env, body)
		if !res.OK || !strings.Contains(res.Summary, "downloaded with SABnzbd") {
			t.Fatalf("got %+v, want OK skip naming SABnzbd", res)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("took %v, want an immediate skip", d)
		}
	})

	t.Run("qbitSeTag", func(t *testing.T) {
		rule := &core.WebhookRule{AppType: "sonarr", QbitSe: &core.QbitSeRules{QbitInstanceID: "q1", EpisodeEnabled: true, EpisodeTag: "Episode"}}
		res := s.dispatchQbitSeTag(context.Background(), rule, store.Get(), env, body)
		if !res.OK || !strings.Contains(res.Summary, "downloaded with SABnzbd") {
			t.Fatalf("got %+v, want OK skip naming SABnzbd", res)
		}
	})
}
