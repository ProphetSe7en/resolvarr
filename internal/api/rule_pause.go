package api

import (
	"encoding/json"
	"net/http"
	"slices"

	"resolvarr/internal/core"
)

// webhookRuleRow and scheduleRow are a saved rule on the Rules page.
// Problem tells what is missing when the rule could not be saved as it is
// now, such as a step without its settings. The rest of the rule still runs.
type webhookRuleRow struct {
	core.WebhookRule
	Problem string `json:"problem,omitempty"`
}

type scheduleRow struct {
	core.ScheduledJob
	Problem string `json:"problem,omitempty"`
}

func webhookRuleProblem(rule core.WebhookRule, cfg core.Config) string {
	var req webhookRuleRequest
	if !copyInto(rule, &req) {
		return ""
	}
	return problemText(req.validate(cfg))
}

func scheduleProblem(sj core.ScheduledJob, cfg core.Config) string {
	var req scheduleRequest
	if !copyInto(sj, &req) {
		return ""
	}
	req.dropUnusedSteps()
	if text := problemText(req.validate(cfg)); text != "" {
		return text
	}
	// A run goes on without these steps.
	if req.hasStep(core.JobModePlexSync) && sj.PlexSync == nil {
		return "Sync Plex labels needs its settings: pick a Plex server, libraries and tags"
	}
	if req.hasStep(core.JobModeQbitSeTag) && sj.QbitSe == nil {
		return "qBit Season/Episode tags needs its settings: pick a qBittorrent and the tags"
	}
	return ""
}

func problemText(err *apiError) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// copyInto fills a request with the same fields of a saved rule. The check
// tidies up what it is given, so it gets a copy of its own.
func copyInto(from, to any) bool {
	b, err := json.Marshal(from)
	return err == nil && json.Unmarshal(b, to) == nil
}

// handlePauseWebhookRule turns a rule off and changes nothing else. The rule
// is not checked: one with a problem must be possible to stop.
func (s *Server) handlePauseWebhookRule(w http.ResponseWriter, r *http.Request) {
	id, found := r.PathValue("id"), false
	if err := s.App.Config.Update(func(c *core.Config) {
		for i := range c.WebhookRules {
			if c.WebhookRules[i].ID == id {
				c.WebhookRules[i].Enabled, found = false, true
			}
		}
	}); err != nil {
		writeError(w, 500, "save webhook rule: "+err.Error())
		return
	}
	if !found {
		writeError(w, 404, "webhook rule not found")
		return
	}
	writeJSON(w, map[string]bool{"enabled": false})
}

// handlePauseSchedule does the same for a rule that runs at set times.
func (s *Server) handlePauseSchedule(w http.ResponseWriter, r *http.Request) {
	id, found := r.PathValue("id"), false
	if err := s.App.Config.Update(func(c *core.Config) {
		for i := range c.Schedules {
			if c.Schedules[i].ID == id {
				c.Schedules[i].Enabled, found = false, true
			}
		}
	}); err != nil {
		writeError(w, 500, "save schedule: "+err.Error())
		return
	}
	if !found {
		writeError(w, 404, "schedule not found")
		return
	}
	if s.Scheduler != nil {
		s.Scheduler.Reload()
	}
	writeJSON(w, map[string]bool{"enabled": false})
}

func (req *scheduleRequest) hasStep(m core.JobMode) bool {
	return req.Mode == m || (req.Mode == core.JobModeCombined && slices.Contains(req.Options.CombinedModes, m))
}

// dropUnusedSteps leaves out the settings of steps the rule does not have.
// They are not used, and a server deleted since must not stop a save.
func (req *scheduleRequest) dropUnusedSteps() {
	if !req.hasStep(core.JobModeMissingEpisodes) {
		req.MissingEpisodes = nil
	}
	if !req.hasStep(core.JobModePlexSync) {
		req.PlexSync = nil
	}
	if !req.hasStep(core.JobModeTbaRefresh) {
		req.TbaRefresh = nil
	}
	if !req.hasStep(core.JobModeQbitSeTag) {
		req.QbitSe = nil
	}
	if !req.hasStep(core.JobModeReconcile) {
		req.Reconcile = nil
	}
}
