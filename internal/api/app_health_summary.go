package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"time"

	"github.com/robfig/cron/v3"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/core"
	"resolvarr/internal/core/agents"
)

// summaryPause is how long an app that does not answer gets before the
// summary is sent, so a restart is not sent as a problem.
const summaryPause = 2 * time.Minute

// reSummaryCron allows at most one summary an hour.
var reSummaryCron = regexp.MustCompile(`^\d{1,2} [0-9*/,-]+ [0-9*/,-]+ [0-9*/,-]+ [0-9*/,-]+$`)

// summaryNext returns when the summary is to be sent after t, or zero.
func summaryNext(expr string, t time.Time) time.Time {
	if expr == "" {
		return time.Time{}
	}
	sched, err := cron.ParseStandard(expr)
	if err != nil {
		return time.Time{}
	}
	return sched.Next(t)
}

type summaryView struct {
	core.AppHealthSummary
	Next *time.Time `json:"next,omitempty"`
}

func newSummaryView(c core.AppHealthConfig) summaryView {
	v := summaryView{AppHealthSummary: c.Summary}
	if v.AgentIDs == nil {
		v.AgentIDs = []string{}
	}
	if next := summaryNext(c.Summary.Cron, time.Now()); !next.IsZero() {
		v.Next = &next
	}
	return v
}

// runAppHealthSummary sends the summary when it is time, until ctx ends. The
// setting is looked up each time, so a change needs nothing more.
func (s *Server) runAppHealthSummary(ctx context.Context) {
	expr, last := "", time.Now()
	for ctx.Err() == nil {
		c, now := s.App.Config.Get().AppHealth, time.Now()
		if !c.Enabled || c.Summary.Cron != expr {
			// Nothing is sent afterwards for the time it was off.
			expr, last = c.Summary.Cron, now
		}
		next := summaryNext(expr, last)
		if c.Enabled && !next.IsZero() && !now.Before(next) {
			last = now
			s.sendDueSummary(ctx, summaryPause)
			continue
		}
		wait := 30 * time.Second
		if until := next.Sub(now); !next.IsZero() && until < wait {
			wait = max(until, time.Second)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// sendDueSummary reads the apps and sends what is wrong now.
func (s *Server) sendDueSummary(ctx context.Context, pause time.Duration) {
	if s.AppHealth.Check(ctx) != nil {
		return
	}
	rep := s.AppHealth.View().Report(time.Now())
	if rep.Unread > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		if s.AppHealth.Check(ctx) != nil {
			return
		}
		rep = s.AppHealth.View().Report(time.Now())
	}
	// Read again: it can have been changed or turned off in the meantime.
	cfg := s.App.Config.Get()
	sum := cfg.AppHealth.Summary
	if !cfg.AppHealth.Enabled || sum.Cron == "" || rep.Watched == 0 || (rep.OK() && !sum.WhenOK) {
		return
	}
	for _, a := range summaryAgents(cfg) {
		if err := s.sendSummary(ctx, a, rep); err != nil {
			log.Printf("app-health: the summary was not sent to %s: %s", a.Name, sendError(err))
		}
	}
}

// summaryAgents returns the chosen notifications that are turned on.
func summaryAgents(cfg core.Config) []core.NotificationAgent {
	var out []core.NotificationAgent
	for _, a := range cfg.NotificationAgents {
		if a.Enabled && slices.Contains(cfg.AppHealth.Summary.AgentIDs, a.ID) {
			out = append(out, a)
		}
	}
	return out
}

func (s *Server) sendSummary(ctx context.Context, a core.NotificationAgent, rep apphealth.Report) error {
	p := agents.Payload{Title: rep.Title(), Color: embedColorRecover, Severity: agents.SeverityInfo, Timestamp: time.Now()}
	if !rep.OK() {
		p.Color, p.Severity = embedColorRadarr, agents.SeverityWarning
	}
	if rep.Errors > 0 {
		p.Color = embedColorDelete
	}
	limit := 3500 // Discord and ntfy take about 4000
	if a.Type == "pushover" {
		limit = 1000
	}
	p.Message = rep.Text(slices.Contains([]string{"discord", "gotify", "apprise"}, a.Type), limit)
	// The summary was chosen for this one, so it is sent also when the
	// priority it would normally have is turned off there.
	for _, sev := range []agents.Severity{p.Severity, agents.SeverityInfo, agents.SeverityWarning, agents.SeverityCritical} {
		if severityOn(a, sev) {
			p.Severity = sev
			return s.App.SendNotificationAgent(ctx, a, p)
		}
	}
	return errors.New("every priority is turned off in this notification")
}

// severityOn tells whether Gotify or ntfy is set to send that priority.
func severityOn(a core.NotificationAgent, sev agents.Severity) bool {
	on := map[agents.Severity]bool{agents.SeverityInfo: true, agents.SeverityWarning: true, agents.SeverityCritical: true}
	switch c := a.Config; a.Type {
	case "gotify":
		on = map[agents.Severity]bool{agents.SeverityInfo: c.GotifyPriorityInfo, agents.SeverityWarning: c.GotifyPriorityWarning, agents.SeverityCritical: c.GotifyPriorityCritical}
	case "ntfy":
		on = map[agents.Severity]bool{agents.SeverityInfo: c.NtfyPriorityInfo, agents.SeverityWarning: c.NtfyPriorityWarning, agents.SeverityCritical: c.NtfyPriorityCritical}
	}
	return on[sev]
}

// sendError is the reason without the address, which can hold the login.
func sendError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	return apphealth.Clean(err.Error())
}

// handleAppHealthSummary saves when the summary is sent, and where. What is
// not in the request is kept.
func (s *Server) handleAppHealthSummary(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cron     *string   `json:"cron"`
		AgentIDs *[]string `json:"agentIds"`
		WhenOK   *bool     `json:"whenOk"`
	}
	if !decodeSmall(w, r, &req) {
		return
	}
	if req.Cron != nil && *req.Cron != "" && (!reSummaryCron.MatchString(*req.Cron) || summaryNext(*req.Cron, time.Now()).IsZero()) {
		writeError(w, 400, "that is not a time the summary can be sent")
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		sum := &c.AppHealth.Summary
		if req.Cron != nil {
			sum.Cron = *req.Cron
		}
		if req.WhenOK != nil {
			sum.WhenOK = *req.WhenOK
		}
		if req.AgentIDs != nil {
			// A new slice, never in place: a reader may hold the old one.
			sum.AgentIDs = []string{}
			for _, a := range c.NotificationAgents {
				if slices.Contains(*req.AgentIDs, a.ID) {
					sum.AgentIDs = append(sum.AgentIDs, a.ID)
				}
			}
		}
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	s.appHealthView(w)
}

// handleAppHealthSummarySend reads the apps and sends the summary now, also
// when nothing is wrong, so the user can see what it looks like.
func (s *Server) handleAppHealthSummarySend(w http.ResponseWriter, r *http.Request) {
	if s.AppHealth == nil {
		writeError(w, 503, "App health is not available")
		return
	}
	to := summaryAgents(s.App.Config.Get())
	if len(to) == 0 {
		writeError(w, 409, "choose at least one notification that is turned on")
		return
	}
	if err := s.AppHealth.Check(r.Context()); err != nil {
		if errors.Is(err, apphealth.ErrOff) {
			writeError(w, 409, err.Error())
		}
		return // the page was closed while waiting
	}
	rep := s.AppHealth.View().Report(time.Now())
	if rep.Watched == 0 {
		writeError(w, 409, "there are no apps to read")
		return
	}
	type sent struct {
		Name  string `json:"name"`
		Error string `json:"error,omitempty"`
	}
	out := []sent{}
	for _, a := range to {
		res := sent{Name: a.Name}
		if err := s.sendSummary(r.Context(), a, rep); err != nil {
			res.Error = sendError(err)
		}
		out = append(out, res)
	}
	writeJSON(w, map[string]any{"sent": out})
}
