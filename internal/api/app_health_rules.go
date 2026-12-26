package api

import (
	"context"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/core"
)

// App health also shows resolvarr's own rules that need attention, on the
// Radarr or Sonarr they belong to: a rule that is set up wrong, and a rule
// whose last run failed. Only rules that run by themselves are shown: a
// webhook rule that is on, and a schedule that is on and has a time. A rule
// that is only run by hand shows its problem on its card.

const (
	ahKeyRule    = "rule:"
	ahRuleHelp   = "Open the rule under Rules in resolvarr and fill in the settings, or take the step out. The other steps keep running."
	ahRunHelp    = "Open the rule's history under Rules in resolvarr to see what went wrong. The row goes away when the rule runs without errors."
	ahRunMaxText = 300
	// ahRunMaxAge is how long a failed run is shown when the rule has not
	// run again since, for example when that event no longer comes.
	ahRunMaxAge = 7 * 24 * time.Hour
)

// appHealthMore adds the problems resolvarr finds itself to what an app
// reports.
func (s *Server) appHealthMore(ctx context.Context, a apphealth.App, found []apphealth.Issue) []apphealth.Issue {
	out := s.appHealthQueue(ctx, a, found)
	out = append(out, s.appHealthQbit(ctx, a)...)
	return append(out, s.appHealthRules(a)...)
}

// appHealthRules lists the rules of one Radarr or Sonarr that need
// attention.
func (s *Server) appHealthRules(a apphealth.App) (out []apphealth.Issue) {
	if a.Kind != apphealth.KindRadarr && a.Kind != apphealth.KindSonarr {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("app-health: checking the rules failed: %v\n%s", r, debug.Stack())
			out = []apphealth.Issue{apphealth.NotLooked(ahKeyRule)}
		}
	}()
	cfg := s.App.Config.Get()
	id := strings.TrimPrefix(a.ID, a.Kind+":")
	for _, r := range cfg.WebhookRules {
		if !r.Enabled || r.InstanceID != id {
			continue
		}
		key := ahKeyRule + "webhook:" + r.ID
		if p := webhookRuleProblem(r, cfg); p != "" {
			out = append(out, ruleSetupIssue(key, r.Name, p))
		} else if i, ok := webhookRunIssue(key, r); ok {
			out = append(out, i)
		}
	}
	for _, sj := range cfg.Schedules {
		if !sj.Enabled || sj.InstanceID != id || strings.TrimSpace(sj.Cron) == "" {
			continue
		}
		key := ahKeyRule + "schedule:" + sj.ID
		if p := scheduleProblem(sj, cfg); p != "" {
			out = append(out, ruleSetupIssue(key, sj.Name, p))
		} else if n := len(sj.History); n > 0 && runFailed(sj.History[n-1].Status) && recent(sj.History[n-1].StartedAt) {
			last := sj.History[n-1]
			out = append(out, ruleRunIssue(key, sj.Name, last.Summary, last.StartedAt))
		}
	}
	return out
}

func ruleSetupIssue(key, name, problem string) apphealth.Issue {
	return apphealth.Issue{
		Key: key, Severity: apphealth.SevWarning,
		Title:   "Rule " + quoteName(name) + " needs attention",
		Message: problem,
		Help:    ahRuleHelp,
	}
}

// A failed run is a warning, also when the rule could not run at all: that
// is mostly because Radarr or Sonarr did not answer, which is shown as its
// own error.
func ruleRunIssue(key, name, summary string, at time.Time) apphealth.Issue {
	if len(summary) > ahRunMaxText {
		summary = summary[:ahRunMaxText] + "..."
	}
	return apphealth.Issue{
		Key: key + ":run", Severity: apphealth.SevWarning,
		Title:   "Rule " + quoteName(name) + " failed when it last ran",
		Message: at.UTC().Format("2006-01-02 15:04 UTC") + ": " + summary,
		Help:    ahRunHelp,
	}
}

// webhookRunIssue looks at the last run for each kind of event, since a
// rule can work on a grab and fail on an import.
func webhookRunIssue(key string, r core.WebhookRule) (apphealth.Issue, bool) {
	last := map[string]core.WebhookRuleRun{}
	for _, h := range r.History {
		if p, ok := last[h.EventType]; !ok || !h.StartedAt.Before(p.StartedAt) {
			last[h.EventType] = h
		}
	}
	var bad *core.WebhookRuleRun
	for _, h := range last {
		if runFailed(h.Status) && recent(h.StartedAt) && (bad == nil || h.StartedAt.After(bad.StartedAt)) {
			h := h
			bad = &h
		}
	}
	if bad == nil {
		return apphealth.Issue{}, false
	}
	what := bad.Summary
	if t := strings.TrimSpace(bad.ItemTitle + " " + bad.ItemContext); t != "" {
		what = t + ": " + what
	}
	return ruleRunIssue(key, r.Name, what, bad.StartedAt), true
}

func recent(t time.Time) bool { return time.Since(t) < ahRunMaxAge }

func runFailed(status string) bool { return status == "partial" || status == "error" }

func quoteName(name string) string {
	if strings.TrimSpace(name) == "" {
		return "without a name"
	}
	return "\"" + name + "\""
}
