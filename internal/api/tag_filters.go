package api

import (
	"encoding/json"
	"net/http"

	"resolvarr/internal/core"
)

// tag_filters.go: the saved filters on the Tag inventory page, per app
// type.
//
//   GET /api/tag-filters/{appType} -> {"filters": [...]}
//   PUT /api/tag-filters/{appType}    body {"filters": [...]}, replaces the list
//
// PUT answers with the stored list.

type tagFiltersBody struct {
	Filters []core.TagFilter `json:"filters"`
}

const tagFiltersMaxBodyBytes = 32 * 1024

func writeTagFilters(w http.ResponseWriter, list []core.TagFilter) {
	if list == nil {
		list = []core.TagFilter{}
	}
	writeJSON(w, tagFiltersBody{Filters: list})
}

func (s *Server) handleGetTagFilters(w http.ResponseWriter, r *http.Request) {
	appType, apiErr := discoverNamesAppType(r)
	if apiErr != nil {
		writeAPIError(w, apiErr)
		return
	}
	writeTagFilters(w, s.App.Config.Get().TagFilters[appType])
}

func (s *Server) handleSetTagFilters(w http.ResponseWriter, r *http.Request) {
	appType, apiErr := discoverNamesAppType(r)
	if apiErr != nil {
		writeAPIError(w, apiErr)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, tagFiltersMaxBodyBytes)
	var body tagFiltersBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, 400, "invalid body: "+err.Error())
		return
	}
	list, err := core.NormalizeTagFilters(body.Filters)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if err := s.App.Config.Update(func(c *core.Config) {
		if len(list) == 0 {
			delete(c.TagFilters, appType)
			return
		}
		if c.TagFilters == nil {
			c.TagFilters = make(map[string][]core.TagFilter)
		}
		c.TagFilters[appType] = list
	}); err != nil {
		writeError(w, 500, "save: "+err.Error())
		return
	}
	writeTagFilters(w, list)
}
