package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"resolvarr/internal/core"
)

func TestBulkGroups(t *testing.T) {
	run := func(body string) (int, string) {
		t.Helper()
		s, store := newTestServerWithPlex(t)
		if err := store.Update(func(c *core.Config) {
			c.ReleaseGroups = []core.ReleaseGroup{
				{ID: "a", Search: "A", Tag: "a", Display: "A", Mode: "filtered", Type: "radarr", Enabled: true},
				{ID: "b", Search: "B", Tag: "b", Display: "B", Mode: "simple", Type: "radarr"},
				{ID: "c", Search: "C", Tag: "c", Display: "C", Mode: "filtered", Type: "radarr"},
			}
		}); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		s.handleBulkGroups(w, httptest.NewRequest("POST", "/api/groups/bulk", strings.NewReader(body)))
		state := ""
		for _, g := range store.Get().ReleaseGroups {
			state += g.ID + "/" + g.Mode[:1]
			if g.Enabled {
				state += "+"
			}
			state += " "
		}
		return w.Code, strings.TrimSpace(state)
	}
	const untouched = "a/f+ b/s c/f"
	for _, tc := range []struct {
		name, body string
		code       int
		state      string
	}{
		{"enable", `{"ids":["b","c"],"action":"enable"}`, 200, "a/f+ b/s+ c/f+"},
		{"disable", `{"ids":["a","b"],"action":"disable"}`, 200, "a/f b/s c/f"},
		{"delete on and paused", `{"ids":["a","b"],"action":"delete"}`, 200, "c/f"},
		{"gone ids are skipped", `{"ids":["x","c"],"action":"delete"}`, 200, "a/f+ b/s"},
		{"only gone ids", `{"ids":["x"],"action":"delete"}`, 404, untouched},
		{"no ids", `{"ids":[],"action":"delete"}`, 400, untouched},
		{"unknown action", `{"ids":["a"],"action":"wipe"}`, 400, untouched},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, state := run(tc.body)
			if code != tc.code || state != tc.state {
				t.Errorf("got %d %q, want %d %q", code, state, tc.code, tc.state)
			}
		})
	}
}
