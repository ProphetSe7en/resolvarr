package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"resolvarr/internal/core"
)

func TestInstanceOrder(t *testing.T) {
	cr := groupsRunServer(t)
	if err := cr.s.App.Config.Update(func(c *core.Config) {
		c.Instances = []core.Instance{
			{ID: "a", Type: "radarr"}, {ID: "b", Type: "radarr"}, {ID: "c", Type: "radarr"}, {ID: "s", Type: "sonarr", Order: 1},
		}
	}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		body string
		code int
		want string // the order of a, b, c and s afterwards
	}{
		{`{"ids":["c","a","b"]}`, 200, "2 3 1 1"},
		{`{"ids":["b","c","a"]}`, 200, "3 1 2 1"},
		{`{"ids":["a","gone"]}`, 400, "3 1 2 1"},
		{`{"ids":["a","a"]}`, 400, "3 1 2 1"},
		{`{"ids":["a","s"]}`, 400, "3 1 2 1"},
		{`{"ids":[]}`, 400, "3 1 2 1"},
		{`{"ids":["a"]}`, 200, "1 0 0 1"}, // the others go back to their names
	} {
		w := httptest.NewRecorder()
		cr.s.handleInstanceOrder(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(step.body)))
		got := []string{}
		for _, i := range cr.s.App.Config.Get().Instances {
			got = append(got, fmt.Sprint(i.Order))
		}
		if w.Code != step.code || strings.Join(got, " ") != step.want {
			t.Errorf("%s: status %d, order %v; want %d, %s", step.body, w.Code, got, step.code, step.want)
		}
	}
}
