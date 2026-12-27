package api

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
)

const (
	hookMain  = "https://discord.com/api/webhooks/1/main"
	hookOther = "https://discord.com/api/webhooks/2/other"
)

func routedAgent(functions []string, hooks map[string]string) core.NotificationAgent {
	return core.NotificationAgent{
		ID: "a1", Name: "Discord", Type: "discord", Enabled: true,
		Events:    agents.Events{OnImport: true, OnScheduleSuccess: true, OnScheduleFailure: true},
		Functions: functions,
		Config:    agents.Config{DiscordWebhook: hookMain, DiscordActionWebhooks: hooks},
	}
}

func TestAgentDestinations(t *testing.T) {
	if got := agentDestinations(routedAgent(nil, nil)); len(got) != 1 || got[0].route != agents.RouteDefault || got[0].functions != nil {
		t.Fatalf("an agent that sends everything has one unfiltered destination, got %+v", got)
	}
	a := routedAgent([]string{"tagAudio", "discover", "tagVideo", "recover", "grabRename"}, map[string]string{
		"discover":   hookOther,
		"recover":    hookOther,
		"grabRename": hookMain, // the main webhook again: stays on the main channel
	})
	got := agentDestinations(a)
	if len(got) != 2 {
		t.Fatalf("want 2 destinations, got %+v", got)
	}
	if got[0].route != agents.RouteDefault || strings.Join(got[0].functions, ",") != "tagAudio,tagVideo,grabRename" {
		t.Errorf("main destination = %+v", got[0])
	}
	if got[1].route != agents.ActionRoute("discover") || strings.Join(got[1].functions, ",") != "discover,recover" {
		t.Errorf("other destination = %+v", got[1])
	}
	// Action webhooks only count on Discord.
	a.Type = "ntfy"
	if got := agentDestinations(a); len(got) != 1 || len(got[0].functions) != 5 {
		t.Errorf("a non-Discord agent sends everything it chose to its one channel, got %+v", got)
	}
}

// A combined run: an agent gets only the steps it chose, each on its
// channel, and the run time lands on the last message it gets.
func TestScheduleMessagesForAgent(t *testing.T) {
	run := discoverTagRun(t)
	run.job.Name = "nightly"
	run.job.Options.NotifyRunSummary = true
	msgs := buildSchedulePayloads(run.inst, run.job, run.sum, nil, 0, core.NotificationSeverityInfo)

	everything := msgs.forAgent(routedAgent(nil, nil))
	if len(everything) != 3 {
		t.Fatalf("an agent that sends everything gets all 3 messages, got %v", payloadTitles(everything))
	}

	onlyDiscover := msgs.forAgent(routedAgent([]string{"discover"}, map[string]string{"discover": hookOther}))
	if len(onlyDiscover) != 1 || !strings.HasSuffix(onlyDiscover[0].Title, "· Discover new release groups") {
		t.Fatalf("want only the discover message, got %v", payloadTitles(onlyDiscover))
	}
	if onlyDiscover[0].Route != agents.ActionRoute("discover") {
		t.Errorf("discover goes to its own webhook, route = %q", onlyDiscover[0].Route)
	}
	if fieldValue(onlyDiscover[0].Fields, "Runtime") == "" || !strings.Contains(onlyDiscover[0].Message, "Runtime") {
		t.Errorf("the only message an agent gets carries the run time, fields = %v", fieldNames(onlyDiscover[0].Fields))
	}

	tagAndSummary := msgs.forAgent(routedAgent([]string{"tagReleaseGroups", core.AgentFunctionRunSummary}, nil))
	if len(tagAndSummary) != 2 || !strings.HasSuffix(tagAndSummary[1].Title, "· Summary") {
		t.Fatalf("want the tag step and the summary, got %v", payloadTitles(tagAndSummary))
	}
	if fieldValue(tagAndSummary[0].Fields, "Runtime") != "" {
		t.Errorf("only the last message carries the run time")
	}
	for _, p := range tagAndSummary {
		if p.Route != agents.RouteDefault {
			t.Errorf("%q should use the main webhook, route = %q", p.Title, p.Route)
		}
	}

	if got := msgs.forAgent(routedAgent([]string{"grabRename"}, nil)); len(got) != 0 {
		t.Errorf("an agent that sends none of the steps gets nothing, got %v", payloadTitles(got))
	}

	// Asking twice gives the same answer: forAgent copies, never
	// changes the run's messages.
	again := msgs.forAgent(routedAgent(nil, nil))
	if fieldValue(again[0].Fields, "Runtime") != "" || fieldValue(again[2].Fields, "Runtime") == "" {
		t.Errorf("the run time must stay on the last message only")
	}
}

// A failed run reaches every agent that wants failures, whatever actions
// it chose, on its main channel.
func TestScheduleFailureIgnoresChoices(t *testing.T) {
	run := discoverTagRun(t)
	msgs := buildSchedulePayloads(run.inst, run.job, run.sum, errors.New("boom"), 0, core.NotificationSeverityCritical)
	got := msgs.forAgent(routedAgent([]string{"grabRename"}, map[string]string{"grabRename": hookOther}))
	if len(got) != 1 || fieldValue(got[0].Fields, "Error") != "boom" || got[0].Route != agents.RouteDefault {
		t.Fatalf("failure message = %+v", got)
	}
}

// A single-step rule's message belongs to its action.
func TestScheduleSingleStepUsesItsAction(t *testing.T) {
	run := discoverTagRun(t)
	run.job.Mode = core.JobModeTbaRefresh
	msgs := buildSchedulePayloads(run.inst, run.job, run.sum, nil, 0, core.NotificationSeverityInfo)
	if len(msgs.list) != 1 || msgs.list[0].function != "tbarefresh" {
		t.Fatalf("want one tbarefresh message, got %+v", msgs.list)
	}
}

// allCaptures records every request, for fires that send more than one.
type allCaptures struct {
	mu   sync.Mutex
	urls []string
	body []string
}

func (c *allCaptures) RoundTrip(req *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(req.Body)
	c.mu.Lock()
	c.urls = append(c.urls, req.URL.String())
	c.body = append(c.body, string(b))
	c.mu.Unlock()
	return &http.Response{StatusCode: 204, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
}

func (c *allCaptures) wait(t *testing.T, n int) ([]string, []string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		urls, body := slices.Clone(c.urls), slices.Clone(c.body)
		c.mu.Unlock()
		if len(urls) >= n || time.Now().After(deadline) {
			return urls, body
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// One webhook fire with tag and discover results: the tag part goes to
// the main channel and discover to its own, as two messages.
func TestFireWebhookNotificationsPerChannel(t *testing.T) {
	capture := &allCaptures{}
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Instances = []core.Instance{{ID: "arr1", Name: "Radarr Main", Type: "radarr", URL: "http://radarr.example", APIKey: "k"}}
		c.NotificationAgents = []core.NotificationAgent{routedAgent(
			[]string{"tagReleaseGroups", "discover"}, map[string]string{"discover": hookOther})}
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{App: &core.App{
		Config: store, Version: "test",
		NotifyClient: &http.Client{Transport: capture, Timeout: 5 * time.Second},
		SafeClient:   &http.Client{Transport: capture, Timeout: 5 * time.Second},
	}}
	rule := &core.WebhookRule{ID: "r1", Name: "Movies", Enabled: true, InstanceID: "arr1", AppType: "radarr", NotifyOnFire: true}
	results := []functionResult{
		{Function: core.WebhookFnTagReleaseGroups, OK: true, Changed: true, Detail: TagDetail{Added: []string{"FLUX"}, Primary: "Radarr Main"}},
		{Function: core.WebhookFnDiscover, OK: true, Changed: true, Detail: DiscoverDetail{NewGroup: "SiC"}},
	}
	s.fireWebhookNotifications(rule, &core.Instance{ID: "arr1", Name: "Radarr Main", Type: "radarr"},
		&connectEventEnvelope{EventType: string(core.WebhookEventDownload)}, []byte(`{}`), results,
		core.WebhookRuleRun{ItemTitle: "Example Movie", ItemContext: "2024"})

	urls, bodies := capture.wait(t, 2)
	if len(urls) != 2 {
		t.Fatalf("want 2 messages, got %d: %v", len(urls), urls)
	}
	byURL := map[string]string{}
	for i, u := range urls {
		byURL[u] = bodies[i]
	}
	if b := byURL[hookMain]; b == "" || strings.Contains(b, "SiC") || !strings.Contains(b, "FLUX") {
		t.Errorf("main channel should get the tag change only, got %s", b)
	}
	if b := byURL[hookOther]; b == "" || !strings.Contains(b, "SiC") || strings.Contains(b, "FLUX") {
		t.Errorf("the discover channel should get the new group only, got %s", b)
	}
}

// The quality-tag strip on file delete travels with the tag removal
// choice, so picking actions does not lose it.
func TestFilterKeepsAutoStripWithFileDelete(t *testing.T) {
	results := []functionResult{
		{Function: webhookFnAutoStripTagRgOnDelete, OK: true, Changed: true},
		{Function: core.WebhookFnTagAudio, OK: true, Changed: true},
	}
	if got := filterResultsByFunctions(results, []string{"fileDeleteClean"}); len(got) != 1 || got[0].Function != webhookFnAutoStripTagRgOnDelete {
		t.Errorf("want the auto strip only, got %+v", got)
	}
	if got := filterResultsByFunctions(results, []string{"tagAudio"}); len(got) != 1 || got[0].Function != core.WebhookFnTagAudio {
		t.Errorf("want tag audio only, got %+v", got)
	}
}
