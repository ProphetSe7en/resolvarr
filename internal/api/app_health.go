package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/core"
	"resolvarr/internal/utils"
)

// AttachAppHealth starts the App health monitor. It stays idle, without
// calls or files, until App health is turned on.
func (s *Server) AttachAppHealth(ctx context.Context, historyPath string) {
	s.AppHealth = apphealth.New(historyPath, s.appHealthSource)
	s.AppHealth.More = s.appHealthMore
	s.ahRunning.Add(2)
	utils.SafeGo("app-health-timer", func() { defer s.ahRunning.Done(); s.AppHealth.Run(ctx) })
	utils.SafeGo("app-health-summary", func() { defer s.ahRunning.Done(); s.runAppHealthSummary(ctx) })
}

// waitAppHealth waits, after the ctx given to AttachAppHealth has ended,
// until App health has stopped and its last reading is saved.
func (s *Server) waitAppHealth() {
	s.ahRunning.Wait()
	s.AppHealth.Wait()
}

// appHealthSource lists every connected app. Radarr, Sonarr, qBittorrent
// and Plex are used as they are set up for the rest of resolvarr.
func (s *Server) appHealthSource() (bool, []apphealth.App) {
	cfg := s.App.Config.Get()
	var apps []apphealth.App
	add := func(kind, id, name, url, key string, trusted bool) {
		full := kind + ":" + id
		apps = append(apps, apphealth.App{
			ID: full, Kind: kind, Name: name, URL: url, Key: key, TrustedCerts: trusted,
			Off: slices.Contains(cfg.AppHealth.Hidden, full), Muted: cfg.AppHealth.Muted[full],
		})
	}
	for _, i := range cfg.Instances {
		add(i.Type, i.ID, i.Name, i.URL, i.APIKey, false)
	}
	for _, a := range cfg.AppConnections {
		add(a.Kind, a.ID, a.Name, a.URL, a.APIKey, a.TrustedCerts)
	}
	for _, q := range cfg.QbitInstances {
		add(apphealth.KindQbit, q.ID, q.Name, q.URL, "", q.TrustedCerts)
	}
	for _, p := range cfg.PlexInstances {
		add(apphealth.KindPlex, p.ID, p.Name, p.URL, "", p.TrustedCerts)
	}
	return cfg.AppHealth.Enabled, apps
}

func (s *Server) appHealthRefresh() {
	if s.AppHealth != nil {
		s.AppHealth.Refresh()
	}
}

// thenRefresh reads the apps again after a connection was changed.
func (s *Server) thenRefresh(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		next(w, r)
		s.appHealthRefresh()
	}
}

// appHealthView writes the last reading.
func (s *Server) appHealthView(w http.ResponseWriter) {
	if s.AppHealth == nil {
		writeError(w, 503, "App health is not available")
		return
	}
	c := s.App.Config.Get().AppHealth
	writeJSON(w, struct {
		Logos   bool        `json:"logos"`
		Summary summaryView `json:"summary"`
		apphealth.View
	}{!c.HideLogos, newSummaryView(c), s.AppHealth.View()})
}

func (s *Server) handleAppHealth(w http.ResponseWriter, r *http.Request) { s.appHealthView(w) }

func decodeSmall(w http.ResponseWriter, r *http.Request, out any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(out); err != nil {
		writeError(w, 400, "invalid body")
		return false
	}
	return true
}

// handleAppHealthEnabled turns App health on or off. Saved connections and
// history are kept when it is turned off.
func (s *Server) handleAppHealthEnabled(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decodeSmall(w, r, &req) {
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) { c.AppHealth.Enabled = req.Enabled }); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	s.appHealthRefresh()
	writeJSON(w, map[string]any{"enabled": req.Enabled})
}

// handleAppHealthLogos chooses whether the page shows the logo of each app.
func (s *Server) handleAppHealthLogos(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Show bool `json:"show"`
	}
	if !decodeSmall(w, r, &req) {
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) { c.AppHealth.HideLogos = !req.Show }); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"show": req.Show})
}

// handleAppHealthShown chooses whether one app is watched.
func (s *Server) handleAppHealthShown(w http.ResponseWriter, r *http.Request) {
	var req struct {
		App   string `json:"app"`
		Shown bool   `json:"shown"`
	}
	if !decodeSmall(w, r, &req) {
		return
	}
	_, apps := s.appHealthSource()
	if !slices.ContainsFunc(apps, func(a apphealth.App) bool { return a.ID == req.App }) {
		writeError(w, 404, "app not found")
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		// A new slice, never in place: a reader may hold the old one.
		hidden := []string{}
		for _, id := range c.AppHealth.Hidden {
			if id != req.App && slices.ContainsFunc(apps, func(a apphealth.App) bool { return a.ID == id }) {
				hidden = append(hidden, id)
			}
		}
		if !req.Shown {
			hidden = append(hidden, req.App)
		}
		c.AppHealth.Hidden = hidden
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	s.appHealthRefresh()
	writeJSON(w, map[string]string{"status": "ok"})
}

// handleAppHealthWarnings turns one kind of warning on or off for some apps.
// The apps are read as before, so a kind that is turned on again shows at
// once what is there.
func (s *Server) handleAppHealthWarnings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Apps []string `json:"apps"`
		Kind string   `json:"kind"`
		On   bool     `json:"on"`
	}
	if !decodeSmall(w, r, &req) {
		return
	}
	_, apps := s.appHealthSource()
	known := map[string]bool{}
	for _, a := range apps {
		known[a.ID] = slices.ContainsFunc(apphealth.WarningKinds(a.Kind), func(k apphealth.WarningKind) bool { return k.ID == req.Kind })
	}
	if len(req.Apps) == 0 {
		writeError(w, 400, "choose an app")
		return
	}
	for _, id := range req.Apps {
		if can, found := known[id]; !found {
			writeError(w, 404, "app not found")
			return
		} else if !can {
			writeError(w, 400, "that cannot be turned off for this app")
			return
		}
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		// A new map, never in place: a reader may hold the old one.
		muted := map[string][]string{}
		for id, kinds := range c.AppHealth.Muted {
			if _, found := known[id]; found {
				muted[id] = kinds
			}
		}
		for _, id := range req.Apps {
			kinds := []string{}
			for _, k := range muted[id] {
				if k != req.Kind {
					kinds = append(kinds, k)
				}
			}
			if !req.On {
				kinds = append(kinds, req.Kind)
			}
			if len(kinds) > 0 {
				muted[id] = kinds
			} else {
				delete(muted, id)
			}
		}
		c.AppHealth.Muted = muted
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	s.appHealthView(w)
}

// handleAppHealthCheck reads every app now and returns the result.
func (s *Server) handleAppHealthCheck(w http.ResponseWriter, r *http.Request) {
	if s.AppHealth == nil {
		writeError(w, 503, "App health is not available")
		return
	}
	if err := s.AppHealth.Check(r.Context()); err != nil {
		if errors.Is(err, apphealth.ErrOff) {
			writeError(w, 409, err.Error())
		}
		return // the page was closed while waiting
	}
	s.appHealthView(w)
}

func (s *Server) handleAppHealthIgnore(w http.ResponseWriter, r *http.Request) {
	if s.AppHealth == nil {
		writeError(w, 503, "App health is not available")
		return
	}
	var req struct {
		App  string `json:"app"`
		Key  string `json:"key"`
		Mode string `json:"mode"` // solved, always, or empty to show it again
	}
	if !decodeSmall(w, r, &req) {
		return
	}
	switch err := s.AppHealth.Ignore(req.App, req.Key, req.Mode); {
	case errors.Is(err, apphealth.ErrNotFound):
		writeError(w, 404, err.Error())
		return
	case err != nil:
		writeError(w, 400, err.Error())
		return
	}
	s.appHealthView(w)
}

// ---- Other apps: Prowlarr, Bazarr, autobrr, qui, Clonarr ----

var appConnectionKinds = []string{
	apphealth.KindProwlarr, apphealth.KindBazarr, apphealth.KindAutobrr, apphealth.KindQui, apphealth.KindClonarr,
}

func maskAppConnection(a core.AppConnection) core.AppConnection {
	if a.APIKey != "" {
		a.APIKey = maskSentinel
	}
	return a
}

// cleanAppConnection trims and checks what the user typed.
func cleanAppConnection(req *core.AppConnection) error {
	req.Name, req.URL, req.APIKey = strings.TrimSpace(req.Name), strings.TrimSpace(req.URL), strings.TrimSpace(req.APIKey)
	if !slices.Contains(appConnectionKinds, req.Kind) {
		return errors.New("choose an app")
	}
	if err := apphealth.CheckURL(req.URL); err != nil {
		return err
	}
	u, _ := url.Parse(req.URL)
	if u == nil || u.User != nil {
		return errors.New("leave the user name and password out of the address")
	}
	if strings.ContainsAny(req.APIKey, "\r\n") {
		return errors.New("the API key must be on one line")
	}
	return nil
}

// keepKey puts the saved key in req when the form left it out. The key only
// goes to the host and port it was saved for: for another one it must be
// typed again.
func keepKey(req *core.AppConnection, old core.AppConnection) error {
	if !isMasked(req.APIKey) {
		return nil
	}
	now, err1 := url.Parse(req.URL)
	was, err2 := url.Parse(old.URL)
	if err1 != nil || err2 != nil || !strings.EqualFold(now.Host, was.Host) {
		return errors.New("enter the API key again when the address changes")
	}
	req.APIKey = old.APIKey
	return nil
}

func nameTaken(all []core.AppConnection, req core.AppConnection) error {
	if req.Name == "" {
		return errors.New("name is required")
	}
	for _, a := range all {
		if a.ID != req.ID && strings.EqualFold(a.Name, req.Name) {
			return fmt.Errorf("the name %q is already used", req.Name)
		}
	}
	return nil
}

func findAppConnection(all []core.AppConnection, id string) (core.AppConnection, bool) {
	i := slices.IndexFunc(all, func(a core.AppConnection) bool { return a.ID == id })
	if id == "" || i < 0 {
		return core.AppConnection{}, false
	}
	return all[i], true
}

func (s *Server) handleListAppConnections(w http.ResponseWriter, r *http.Request) {
	out := []core.AppConnection{}
	for _, a := range s.App.Config.Get().AppConnections {
		out = append(out, maskAppConnection(a))
	}
	writeJSON(w, out)
}

func (s *Server) handleCreateAppConnection(w http.ResponseWriter, r *http.Request) {
	var req core.AppConnection
	if !decodeSmall(w, r, &req) {
		return
	}
	req.ID = ""
	err := cleanAppConnection(&req)
	if err == nil {
		err = nameTaken(s.App.Config.Get().AppConnections, req)
	}
	if err == nil && (req.APIKey == "" || isMasked(req.APIKey)) {
		err = errors.New("the API key is required")
	}
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	req.ID = genID()
	if err := s.App.Config.Update(func(c *core.Config) {
		c.AppConnections = append(slices.Clone(c.AppConnections), req)
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	s.appHealthRefresh()
	writeJSON(w, maskAppConnection(req))
}

// handleUpdateAppConnection saves changes. An empty or masked key keeps the
// saved one. The kind cannot change: what is remembered belongs to it.
func (s *Server) handleUpdateAppConnection(w http.ResponseWriter, r *http.Request) {
	var req core.AppConnection
	if !decodeSmall(w, r, &req) {
		return
	}
	all := s.App.Config.Get().AppConnections
	old, ok := findAppConnection(all, r.PathValue("id"))
	if !ok {
		writeError(w, 404, "app not found")
		return
	}
	req.ID, req.Kind = old.ID, old.Kind
	err := cleanAppConnection(&req)
	if err == nil {
		err = nameTaken(all, req)
	}
	if err == nil {
		err = keepKey(&req, old)
	}
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		c.AppConnections = slices.Clone(c.AppConnections)
		for i := range c.AppConnections {
			if c.AppConnections[i].ID == req.ID {
				c.AppConnections[i] = req
			}
		}
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	s.appHealthRefresh()
	writeJSON(w, maskAppConnection(req))
}

func (s *Server) handleDeleteAppConnection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := findAppConnection(s.App.Config.Get().AppConnections, id); !ok {
		writeError(w, 404, "app not found")
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		c.AppConnections = slices.DeleteFunc(slices.Clone(c.AppConnections), func(a core.AppConnection) bool { return a.ID == id })
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	s.appHealthRefresh()
	writeJSON(w, map[string]string{"status": "ok"})
}

// handleTestAppConnection reads the app once with the form as it stands.
// With an id and a masked key, the saved key is used.
func (s *Server) handleTestAppConnection(w http.ResponseWriter, r *http.Request) {
	var req core.AppConnection
	if !decodeSmall(w, r, &req) {
		return
	}
	if err := cleanAppConnection(&req); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if isMasked(req.APIKey) {
		old, ok := findAppConnection(s.App.Config.Get().AppConnections, req.ID)
		if !ok {
			writeError(w, 400, "the API key is required")
			return
		}
		if err := keepKey(&req, old); err != nil {
			writeError(w, 400, err.Error())
			return
		}
	}
	issues, err := apphealth.Read(r.Context(), apphealth.App{
		Kind: req.Kind, Name: req.Name, URL: req.URL, Key: req.APIKey, TrustedCerts: req.TrustedCerts,
	})
	if err != nil {
		log.Printf("app-health: test of %s failed: %v", req.Kind, err)
		writeJSON(w, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"ok": true, "issues": apphealth.Certain(issues)})
}
