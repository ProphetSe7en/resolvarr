package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"resolvarr/internal/core"
)

// discover_names.go: the user's verdicts on names Discover found, per
// app type.
//
//   GET /api/discover/names/{appType}  -> {"ignored": [...], "confirmed": [...]}
//   PUT /api/discover/names/{appType}  body {"name": "...", "status": "ignored"|"group"|"none"}
//
// "ignored" means "it's a message, never suggest it", "group" means
// "this long name is a real group", "none" clears both (Include again).
// PUT answers with the updated lists.

type discoverNamesResponse struct {
	AppType   string   `json:"appType"`
	Ignored   []string `json:"ignored"`
	Confirmed []string `json:"confirmed"`
}

type discoverNameRequest struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

const discoverNamesMaxBodyBytes = 4 * 1024

func discoverNamesAppType(r *http.Request) (string, *apiError) {
	t := strings.ToLower(r.PathValue("appType"))
	if t != "radarr" && t != "sonarr" {
		return "", newAPIError(400, "appType must be radarr or sonarr")
	}
	return t, nil
}

func writeDiscoverNames(w http.ResponseWriter, appType string, d core.DiscoverNames) {
	resp := discoverNamesResponse{AppType: appType, Ignored: []string{}, Confirmed: []string{}}
	resp.Ignored = append(resp.Ignored, d.Ignored...)
	resp.Confirmed = append(resp.Confirmed, d.Confirmed...)
	writeJSON(w, resp)
}

func (s *Server) handleGetDiscoverNames(w http.ResponseWriter, r *http.Request) {
	appType, apiErr := discoverNamesAppType(r)
	if apiErr != nil {
		writeAPIError(w, apiErr)
		return
	}
	writeDiscoverNames(w, appType, s.App.Config.Get().DiscoverNamesFor(appType))
}

func (s *Server) handleSetDiscoverName(w http.ResponseWriter, r *http.Request) {
	appType, apiErr := discoverNamesAppType(r)
	if apiErr != nil {
		writeAPIError(w, apiErr)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, discoverNamesMaxBodyBytes)
	var body discoverNameRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, 400, "invalid body: "+err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, 400, "name is required")
		return
	}
	if utf8.RuneCountInString(name) > core.DiscoverNameMaxLen {
		writeError(w, 400, "name is too long")
		return
	}
	switch body.Status {
	case core.DiscoverNameIgnored, core.DiscoverNameGroup, core.DiscoverNameNone:
	default:
		writeError(w, 400, "status must be ignored, group or none")
		return
	}

	var tooMany bool
	var updated core.DiscoverNames
	if err := s.App.Config.Update(func(c *core.Config) {
		d := c.DiscoverNames[appType]
		next := core.DiscoverNames{
			Ignored:   append([]string(nil), d.Ignored...),
			Confirmed: append([]string(nil), d.Confirmed...),
		}
		next.SetStatus(name, body.Status)
		if len(next.Ignored) > core.DiscoverNamesMax || len(next.Confirmed) > core.DiscoverNamesMax {
			tooMany = true
			updated = d
			return
		}
		if c.DiscoverNames == nil {
			c.DiscoverNames = make(map[string]core.DiscoverNames)
		}
		if next.IsEmpty() {
			delete(c.DiscoverNames, appType)
		} else {
			c.DiscoverNames[appType] = next
		}
		updated = next
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	if tooMany {
		writeError(w, 400, "the list is full; include some names again first")
		return
	}
	writeDiscoverNames(w, appType, updated)
}
