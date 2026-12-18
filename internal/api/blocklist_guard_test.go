package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"resolvarr/internal/arr"
)

type removeSettings map[string]arr.ClientRemoval

func (r removeSettings) ClientsThatRemove(context.Context) (map[string]arr.ClientRemoval, error) {
	if r == nil {
		return nil, errors.New("no answer")
	}
	return r, nil
}

func (r removeSettings) RefreshDownloads(context.Context) error {
	if _, ok := r["no refresh"]; ok {
		return errors.New("no answer")
	}
	return nil
}

// Sonarr and Radarr delete a blocklisted torrent that is done and stopped.
func TestBlocklistGuard(t *testing.T) {
	state := ""
	q := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/auth/login"):
			_, _ = w.Write([]byte("Ok."))
		case strings.EqualFold(r.URL.Query().Get("hashes"), hashSingle):
			_, _ = fmt.Fprintf(w, `[{"hash":%q,"name":"x","state":%q}]`, hashSingle, state)
		default:
			_, _ = w.Write([]byte("[]"))
		}
	}))
	defer q.Close()
	const named = "QBIT" // blocklistServer calls it qBit
	on, off := arr.ClientRemoval{Removes: true, Address: "elsewhere:1"}, arr.ClientRemoval{}
	address := arr.ClientRemoval{Removes: true, Address: strings.TrimPrefix(q.URL, "http://")}
	only := arr.ClientRemoval{Removes: true, Only: true}
	for _, c := range []struct {
		name, state, hash, client, chosen string
		settings                          removeSettings
		safe                              bool
	}{
		{"seeding", "stalledUP", hashSingle, named, "", removeSettings{named: on}, true},
		{"stopped", "stoppedUP", hashSingle, named, "", removeSettings{named: on}, false},
		{"stopped, older qBittorrent", "pausedUP", hashSingle, named, "", removeSettings{named: on}, false},
		{"its files are being moved", "moving", hashSingle, named, "", removeSettings{named: on}, false},
		{"a state that comes later", "madeUp", hashSingle, named, "", removeSettings{named: on}, false},
		{"stopped, but the app does not remove", "stoppedUP", hashSingle, named, "", removeSettings{named: off}, true},
		{"stopped, settings not known", "stoppedUP", hashSingle, named, "", nil, false},
		{"stopped, another client name", "stoppedUP", hashSingle, named, "", removeSettings{"other": off}, false},
		{"not in a client we know", "stalledUP", hashPack, named, "", removeSettings{named: on}, false},
		{"no hash", "stalledUP", "", named, "", removeSettings{named: on}, false},
		{"seeding, but in another qBittorrent", "stalledUP", hashSingle, "seedbox", "", removeSettings{"seedbox": on}, false},
		{"same address", "stalledUP", hashSingle, "seedbox", "", removeSettings{"seedbox": address}, true},
		{"chosen for the app, its only one", "stalledUP", hashSingle, "seedbox", "q1", removeSettings{"seedbox": only}, true},
		{"chosen for the app, which has more", "stalledUP", hashSingle, "seedbox", "q1", removeSettings{"seedbox": on}, false},
		{"the app may know it as stopped", "stalledUP", hashSingle, named, "", removeSettings{named: on, "no refresh": on}, false},
		{"no client name", "stalledUP", hashSingle, "", "", removeSettings{named: on}, false},
	} {
		state = c.state
		s := blocklistServer(t, "http://127.0.0.1:1", q.URL)
		inst := &s.App.Config.Get().Instances[0]
		inst.DefaultQbitInstanceID = c.chosen
		err := newBlocklistGuard(c.settings, inst, newQbitFinder(s)).check(context.Background(), c.client, c.hash)
		if (err == nil) != c.safe {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

type failingRefresh struct {
	removeSettings
	asked int
}

func (f *failingRefresh) RefreshDownloads(context.Context) error {
	f.asked++
	return errors.New("no answer")
}

// A refresh can take half a minute to fail. One is enough in a run.
func TestBlocklistGuard_OneFailedRefresh(t *testing.T) {
	s := blocklistServer(t, "http://127.0.0.1:1", "")
	f := &failingRefresh{removeSettings: removeSettings{"qbit": {Removes: true}}}
	g := newBlocklistGuard(f, &s.App.Config.Get().Instances[0], newQbitFinder(s))
	for range 5 {
		if err := g.check(context.Background(), "qbit", hashSingle); err == nil || !strings.Contains(err.Error(), "no answer") {
			t.Errorf("got %v", err)
		}
	}
	if f.asked != 1 {
		t.Errorf("asked %d times", f.asked)
	}
}
