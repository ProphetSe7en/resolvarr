package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"resolvarr/internal/auth"
	"resolvarr/internal/core"
	"resolvarr/internal/netsec"
)

// newEnvLockedAuthServer builds a server whose trusted proxies and
// trusted networks are locked by env vars, the same way main.go sets
// them up when TRUSTED_PROXIES / TRUSTED_NETWORKS are present.
func newEnvLockedAuthServer(t *testing.T, savedProxies string) (*Server, *core.ConfigStore) {
	t.Helper()
	dir := t.TempDir()
	store := core.NewConfigStore(dir)
	if err := store.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := store.Update(func(c *core.Config) {
		c.Authentication = "forms"
		c.AuthenticationRequired = "enabled"
		c.SessionTTLDays = 30
		c.TrustedProxies = savedProxies
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	const envProxies = "172.18.0.2"
	const envNets = "10.0.0.0/8"
	ips, err := netsec.ParseTrustedProxies(envProxies)
	if err != nil {
		t.Fatalf("ParseTrustedProxies: %v", err)
	}
	nets, err := netsec.ParseTrustedNetworks(envNets)
	if err != nil {
		t.Fatalf("ParseTrustedNetworks: %v", err)
	}
	cfg := auth.DefaultConfig()
	cfg.AuthFilePath = filepath.Join(dir, "auth.json")
	cfg.SessionsFilePath = filepath.Join(dir, "sessions.json")
	cfg.Requirement = auth.RequireAll
	cfg.TrustedProxies = ips
	cfg.TrustedProxiesLocked = true
	cfg.TrustedProxiesRaw = envProxies
	cfg.TrustedNetworks = nets
	cfg.TrustedNetworksLocked = true
	cfg.TrustedNetworksRaw = envNets

	return &Server{App: &core.App{Config: store}, AuthStore: auth.NewStore(cfg)}, store
}

func postUpdateAuth(t *testing.T, s *Server, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/auth/config", bytes.NewReader(b))
	rec := httptest.NewRecorder()
	s.handleUpdateAuth(rec, req)
	return rec
}

// TestUpdateAuth_EnvLockedFieldsDoNotBlockOtherChanges covers a save from
// the Security panel while TRUSTED_PROXIES / TRUSTED_NETWORKS are set. The
// panel sends every field, so sending the env value or the saved value
// back must not block a change to Authentication Required.
func TestUpdateAuth_EnvLockedFieldsDoNotBlockOtherChanges(t *testing.T) {
	cases := []struct {
		name     string
		saved    string
		proxies  string
		networks string
	}{
		{"env values sent back", "", "172.18.0.2", "10.0.0.0/8"},
		{"empty saved values sent back", "", "", ""},
		{"older saved value sent back", "172.18.0.9", "172.18.0.9", "10.0.0.0/8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, store := newEnvLockedAuthServer(t, tc.saved)
			rec := postUpdateAuth(t, s, map[string]any{
				"authentication":         "forms",
				"authenticationRequired": "disabled_for_local_addresses",
				"trustedProxies":         tc.proxies,
				"trustedNetworks":        tc.networks,
				"sessionTtlDays":         30,
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if got := store.Get().AuthenticationRequired; got != "disabled_for_local_addresses" {
				t.Errorf("saved authenticationRequired = %q", got)
			}
			if got := s.AuthStore.Config().Requirement; got != auth.RequireExtLocal {
				t.Errorf("runtime requirement = %q", got)
			}
			// The locked values themselves are never written.
			if got := store.Get().TrustedProxies; got != tc.saved {
				t.Errorf("saved trustedProxies changed to %q", got)
			}
			if got := s.AuthStore.TrustedProxiesRaw(); got != "172.18.0.2" {
				t.Errorf("runtime trusted proxies changed to %q", got)
			}
		})
	}
}

// TestUpdateAuth_EnvLockedFieldRejectsNewValue keeps the lock itself: a
// value that is neither the env value nor the saved value is refused and
// nothing is saved.
func TestUpdateAuth_EnvLockedFieldRejectsNewValue(t *testing.T) {
	for _, field := range []string{"trustedProxies", "trustedNetworks"} {
		t.Run(field, func(t *testing.T) {
			s, store := newEnvLockedAuthServer(t, "")
			body := map[string]any{
				"authentication":         "forms",
				"authenticationRequired": "disabled_for_local_addresses",
				"trustedProxies":         "172.18.0.2",
				"trustedNetworks":        "10.0.0.0/8",
				"sessionTtlDays":         30,
			}
			body[field] = "203.0.113.0/24"
			rec := postUpdateAuth(t, s, body)
			if rec.Code != http.StatusConflict {
				t.Fatalf("status = %d, want 409; body = %s", rec.Code, rec.Body.String())
			}
			if got := store.Get().AuthenticationRequired; got != "enabled" {
				t.Errorf("authenticationRequired saved despite rejection: %q", got)
			}
		})
	}
}
