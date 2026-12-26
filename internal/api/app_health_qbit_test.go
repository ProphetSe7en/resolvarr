package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/core"
)

// fakeQbitHealth answers login and transfer/info. status is the connection
// state it reports; okLogin false refuses every login.
func fakeQbitHealth(t *testing.T, status string, okLogin bool) (*httptest.Server, *int32, *int32) {
	t.Helper()
	var logins, reads int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			atomic.AddInt32(&logins, 1)
			if !okLogin {
				_, _ = w.Write([]byte("Fails."))
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "x"})
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/transfer/info":
			if r.Method != http.MethodGet {
				t.Errorf("transfer/info must be read with GET, got %s", r.Method)
			}
			atomic.AddInt32(&reads, 1)
			_, _ = w.Write([]byte(`{"connection_status":"` + status + `","dht_nodes":12}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &logins, &reads
}

func qbitHealthServer(t *testing.T, url string) *Server {
	t.Helper()
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(func(c *core.Config) {
		c.QbitInstances = append(c.QbitInstances, core.QbitInstance{ID: "q1", Name: "qBit", URL: url, Username: "u", Password: "p"})
	}); err != nil {
		t.Fatal(err)
	}
	return &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
}

var qbitApp = apphealth.App{ID: "qbittorrent:q1", Kind: apphealth.KindQbit, Name: "qBit"}

func shownKeys(issues []apphealth.Issue) map[string]apphealth.Issue {
	m := map[string]apphealth.Issue{}
	for _, i := range issues {
		if i.Key != "" {
			m[i.Key] = i
		}
	}
	return m
}

func TestAppHealthQbit_States(t *testing.T) {
	for _, c := range []struct {
		status string
		key    string
		sev    string
	}{
		{"firewalled", ahKeyQbitFirewalled, apphealth.SevWarning},
		{"disconnected", ahKeyQbitOffline, apphealth.SevError},
		{"connected", "", ""},
	} {
		srv, _, reads := fakeQbitHealth(t, c.status, true)
		s := qbitHealthServer(t, srv.URL)
		got := shownKeys(s.appHealthQbit(context.Background(), qbitApp))
		if c.key == "" {
			if len(got) != 0 {
				t.Errorf("%s: want no problem, got %v", c.status, got)
			}
		} else if i, ok := got[c.key]; !ok || i.Severity != c.sev || len(got) != 1 {
			t.Errorf("%s: want %s (%s), got %+v", c.status, c.key, c.sev, got)
		}
		if *reads != 1 {
			t.Errorf("%s: transfer/info read %d times", c.status, *reads)
		}
	}
}

func TestAppHealthQbit_LoginRefusedNotRetried(t *testing.T) {
	srv, logins, reads := fakeQbitHealth(t, "connected", false)
	s := qbitHealthServer(t, srv.URL)
	for n := 0; n < 3; n++ {
		got := shownKeys(s.appHealthQbit(context.Background(), qbitApp))
		if _, ok := got[ahKeyQbitLogin]; !ok || len(got) != 1 {
			t.Fatalf("round %d: want the login problem, got %+v", n, got)
		}
	}
	if *logins != 1 || *reads != 0 {
		t.Errorf("a refused login must not be tried again: logins=%d reads=%d", *logins, *reads)
	}
}

func TestAppHealthQbit_OtherKindsAndUnknown(t *testing.T) {
	s := qbitHealthServer(t, "http://127.0.0.1:1")
	if out := s.appHealthQbit(context.Background(), apphealth.App{ID: "radarr:x", Kind: apphealth.KindRadarr}); out != nil {
		t.Errorf("radarr: %+v", out)
	}
	if out := s.appHealthQbit(context.Background(), apphealth.App{ID: "qbittorrent:gone", Kind: apphealth.KindQbit}); out != nil {
		t.Errorf("unknown qBit: %+v", out)
	}
	// Not reachable: says nothing, shows nothing.
	if got := shownKeys(s.appHealthQbit(context.Background(), qbitApp)); len(got) != 0 {
		t.Errorf("unreachable: %+v", got)
	}
}

// A qBittorrent that wants a login while none is set answers 403; that is
// shown as a login problem, not silently skipped.
func TestAppHealthQbit_NoLoginSet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	store := core.NewConfigStore(t.TempDir())
	if err := store.Load(); err != nil {
		t.Fatal(err)
	}
	_ = store.Update(func(c *core.Config) {
		c.QbitInstances = append(c.QbitInstances, core.QbitInstance{ID: "q1", Name: "qBit", URL: srv.URL})
	})
	s := &Server{App: &core.App{Config: store, HTTPClient: http.DefaultClient}}
	if _, ok := shownKeys(s.appHealthQbit(context.Background(), qbitApp))[ahKeyQbitLogin]; !ok {
		t.Error("want the login problem")
	}
}
