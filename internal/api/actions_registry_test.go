package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"resolvarr/internal/core"
)

// TestActionRegistry_Bindings: every surface the registry declares has a
// runner bound in this package, and no runner exists for a surface the
// registry does not declare. This is what keeps a feature from being
// wired into one surface and forgotten in another without anyone
// noticing: adding it to the registry makes the missing runner fail
// here, and binding a runner without a registry entry fails too.
func TestActionRegistry_Bindings(t *testing.T) {
	var regScan, regModes, regFns []string
	for _, a := range core.Actions() {
		if a.ScanAction != "" {
			regScan = append(regScan, a.ScanAction)
		}
		if a.JobMode != "" {
			regModes = append(regModes, string(a.JobMode))
		}
		if a.WebhookFn != "" {
			regFns = append(regFns, string(a.WebhookFn))
		}
	}
	var boundScan, boundModes, boundFns []string
	for k := range scanRunners {
		boundScan = append(boundScan, k)
	}
	for k := range scheduleRunners {
		boundModes = append(boundModes, string(k))
	}
	for k := range webhookRunners {
		boundFns = append(boundFns, string(k))
	}
	sameSet(t, "scan actions", regScan, boundScan)
	sameSet(t, "schedule modes", regModes, boundModes)
	sameSet(t, "webhook functions", regFns, boundFns)
}

func sameSet(t *testing.T, what string, registry, bound []string) {
	t.Helper()
	sort.Strings(registry)
	sort.Strings(bound)
	if strings.Join(registry, ",") != strings.Join(bound, ",") {
		t.Errorf("%s: registry declares %v, runners bound for %v", what, registry, bound)
	}
}

// TestActionRegistry_OneOffPathsRouted: a feature's own one-off
// endpoint must be a registered route.
func TestActionRegistry_OneOffPathsRouted(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range core.Actions() {
		if a.OneOffPath == "" {
			continue
		}
		if !bytes.Contains(src, []byte(`"POST `+a.OneOffPath+`"`)) {
			t.Errorf("%s: OneOffPath %s is not routed", a.ID, a.OneOffPath)
		}
	}
}

// TestActionRegistry_Matrix pins the full feature x Arr x surface
// matrix as a readable golden file. Any change to where a feature can
// run shows up as a diff in testdata/parity/action_matrix.txt.
// Regenerate with -update-parity-golden.
func TestActionRegistry_Matrix(t *testing.T) {
	var b strings.Builder
	fmt.Fprintf(&b, "%-22s %-7s %-7s %-9s %-9s %s\n", "feature", "app", "one-off", "schedule", "combined", "webhook")
	for _, a := range core.Actions() {
		for _, app := range []string{"radarr", "sonarr"} {
			if !a.Applies(app) {
				continue
			}
			oneOff := "-"
			if a.ScanAction != "" {
				oneOff = "scan"
			} else if a.OneOffPath != "" {
				oneOff = "own"
			}
			sched, comb, hook := "-", "-", "-"
			if a.JobMode != "" {
				sched = "yes"
			}
			if a.CombinedPhase {
				comb = "yes"
			}
			if a.WebhookFn != "" {
				hook = string(a.WebhookFn)
			}
			fmt.Fprintf(&b, "%-22s %-7s %-7s %-9s %-9s %s\n", a.ID, app, oneOff, sched, comb, hook)
		}
	}
	got := b.String()
	path := filepath.Join("testdata", "parity", "action_matrix.txt")
	if *updateParityGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run with -update-parity-golden to create it)", path, err)
	}
	if got != string(want) {
		t.Errorf("action matrix changed:\n got:\n%s\n want:\n%s", got, want)
	}
}

func newRegistryGateServer(t *testing.T) *Server {
	t.Helper()
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	// Unroutable URLs: every case below must be refused before any
	// request to the Arr is made.
	if err := store.Update(func(c *core.Config) {
		c.Instances = append(c.Instances,
			core.Instance{ID: "r1", Name: "R", Type: "radarr", URL: "http://127.0.0.1:1", APIKey: "k"},
			core.Instance{ID: "s1", Name: "S", Type: "sonarr", URL: "http://127.0.0.1:1", APIKey: "k"},
		)
	}); err != nil {
		t.Fatal(err)
	}
	return &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
}

// TestScanRun_RegistryGate: /api/scan/run refuses an action on an Arr
// type the registry does not declare it for.
func TestScanRun_RegistryGate(t *testing.T) {
	s := newRegistryGateServer(t)
	cases := []struct {
		inst, action string
		code         int
	}{
		{"s1", "tag", 501},
		{"s1", "discover", 501},
		{"s1", "cleanup", 501},
		{"s1", "dvdetail", 501},
		{"r1", "release-type-overview", 501},
		{"r1", "release-type-recover", 501},
		{"r1", "bogus", 400},
		{"r1", "combined", 501},
	}
	for _, c := range cases {
		body, _ := json.Marshal(map[string]string{"instanceId": c.inst, "action": c.action, "mode": "preview"})
		rr := httptest.NewRecorder()
		s.handleScanRun(rr, httptest.NewRequest("POST", "/api/scan/run", bytes.NewReader(body)))
		if rr.Code != c.code {
			t.Errorf("%s on %s: HTTP %d (%s), want %d", c.action, c.inst, rr.Code, strings.TrimSpace(rr.Body.String()), c.code)
		}
	}
}

// TestScanRun_RegistryAllows: actions the registry declares for an Arr
// type get past the gate. Guards against a gate that refuses all.
func TestScanRun_RegistryAllows(t *testing.T) {
	s := newRegistryGateServer(t)
	for _, c := range []struct{ inst, action string }{
		{"s1", "recover"}, {"s1", "audiotags"}, {"s1", "release-type-overview"},
		{"r1", "tag"}, {"r1", "recover"}, {"r1", "videotags"},
	} {
		body, _ := json.Marshal(map[string]string{"instanceId": c.inst, "action": c.action, "mode": "preview"})
		rr := httptest.NewRecorder()
		s.handleScanRun(rr, httptest.NewRequest("POST", "/api/scan/run", bytes.NewReader(body)))
		// Past the gate the handler may still refuse for its own
		// reasons (bucket off, no groups); only the gate's answers count.
		b := rr.Body.String()
		if rr.Code == 501 || strings.Contains(b, "is not available for") || strings.Contains(b, "not a scan action") {
			t.Errorf("%s on %s refused: HTTP %d (%s)", c.action, c.inst, rr.Code, strings.TrimSpace(rr.Body.String()))
		}
	}
}

// TestRunSchedule_RegistryGate: a schedule naming a mode that does not
// apply to its instance's Arr type is refused before it runs.
func TestRunSchedule_RegistryGate(t *testing.T) {
	s := newRegistryGateServer(t)
	cases := []struct {
		inst string
		mode core.JobMode
	}{
		{"s1", core.JobModeTag},
		{"s1", core.JobModeDiscover},
		{"s1", core.JobModeDvDetail},
		{"r1", core.JobModeMissingEpisodes},
		{"r1", core.JobModeTbaRefresh},
		{"r1", core.JobModeQbitSeTag},
		{"r1", "bogus"},
	}
	for _, c := range cases {
		job := core.ScheduledJob{ID: "j", Name: "j", InstanceID: c.inst, Mode: c.mode}
		_, err := newSchedulerRunner(s).RunSchedule(context.Background(), job)
		if err == nil || !(strings.Contains(err.Error(), "do not support") || strings.Contains(err.Error(), "unsupported job mode")) {
			t.Errorf("%s on %s: err = %v, want a refusal", c.mode, c.inst, err)
		}
	}
}

// TestRunSchedule_RegistryAllows: modes the registry declares for an
// Arr type get past the gate (and then fail on the unreachable Arr).
func TestRunSchedule_RegistryAllows(t *testing.T) {
	s := newRegistryGateServer(t)
	for _, c := range []struct {
		inst string
		mode core.JobMode
	}{{"s1", core.JobModeRecover}, {"s1", core.JobModeAudioTags}, {"r1", core.JobModeRecover}, {"r1", core.JobModeVideoTags}} {
		job := core.ScheduledJob{ID: "j", Name: "j", InstanceID: c.inst, Mode: c.mode}
		_, err := newSchedulerRunner(s).RunSchedule(context.Background(), job)
		if err != nil && (strings.Contains(err.Error(), "do not support") || strings.Contains(err.Error(), "unsupported job mode")) {
			t.Errorf("%s on %s refused: %v", c.mode, c.inst, err)
		}
	}
}

// TestListActions serves the registry.
func TestListActions(t *testing.T) {
	s := newRegistryGateServer(t)
	rr := httptest.NewRecorder()
	s.handleListActions(rr, httptest.NewRequest("GET", "/api/actions", nil))
	var got []core.ActionDef
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(core.Actions()) {
		t.Fatalf("served %d actions, registry has %d", len(got), len(core.Actions()))
	}
}

// TestChainPhases_MatchRegistry: every mode the registry marks as a
// combined phase has a step in chainPhases, and every step's mode is
// such a registry mode. A feature added as a combined phase in the
// registry without a chain step (or the reverse) fails here.
func TestChainPhases_MatchRegistry(t *testing.T) {
	var reg, steps []string
	for _, a := range core.Actions() {
		if a.CombinedPhase {
			reg = append(reg, string(a.JobMode))
		}
	}
	seen := map[core.JobMode]bool{}
	for _, p := range chainPhases {
		if !seen[p.mode] {
			seen[p.mode] = true
			steps = append(steps, string(p.mode))
		}
	}
	sameSet(t, "combined phases", reg, steps)
}
