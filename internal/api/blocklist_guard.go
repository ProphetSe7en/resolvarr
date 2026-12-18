package api

// blocklist_guard.go: blocklisting must never delete a download. Radarr and
// Sonarr take a blocklisted download for a failed one. When Remove Failed
// and Remove Completed are on for the download client, they delete a failed
// one with its files as soon as it has finished seeding and is stopped.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/arr"
	"resolvarr/internal/core"
)

type clientSettings interface {
	ClientsThatRemove(ctx context.Context) (map[string]arr.ClientRemoval, error)
	RefreshDownloads(ctx context.Context) error
}

type blocklistGuard struct {
	arr     clientSettings
	app     string // Radarr or Sonarr
	qbitID  string // the qBittorrent the user chose for it
	qbits   *qbitFinder
	read    bool
	clients map[string]arr.ClientRemoval
	fresh   time.Time // when the app last read its download clients
	noFresh error     // why it did not; not tried again in this run
}

func newBlocklistGuard(settings clientSettings, inst *core.Instance, qbits *qbitFinder) *blocklistGuard {
	return &blocklistGuard{arr: settings, app: apphealth.AppLabel(inst.Type), qbitID: inst.DefaultQbitInstanceID, qbits: qbits}
}

// check returns why a download in the queue cannot be blocklisted without
// the risk that it is deleted, or nil. client is the app's name for the
// download client. Nobody knowing counts as a risk. Ask before the torrent
// is moved.
func (g *blocklistGuard) check(ctx context.Context, client, hash string) error {
	if !g.read {
		g.read = true
		g.clients, _ = g.arr.ClientsThatRemove(ctx)
	}
	if c, known := g.clients[client]; known && !c.Removes {
		return nil
	}
	advice := fmt.Sprintf("To blocklist it anyway, turn off Remove Failed for the download client in %s first.", g.app)
	if hash == "" {
		return errors.New("not blocklisted: the torrent could not be found, and " + g.app + " could delete it. " + advice)
	}
	// The app goes by what it saw last, which can be a torrent that was
	// stopped then and has been started since.
	if g.noFresh == nil && time.Since(g.fresh) > 20*time.Second {
		g.noFresh = g.arr.RefreshDownloads(ctx)
		g.fresh = time.Now()
	}
	if g.noFresh != nil {
		return fmt.Errorf("not blocklisted: %s did not check its downloads (%w), and could delete the torrent. %s", g.app, g.noFresh, advice)
	}
	found, _, err := g.qbits.holders(ctx, hash)
	if err != nil {
		return fmt.Errorf("not blocklisted: %w, and %s could delete the torrent. %s", err, g.app, advice)
	}
	if len(found) == 0 {
		return errors.New("not blocklisted: the torrent is not in any qBittorrent connected here, and " + g.app + " could delete it. " + advice)
	}
	// Another qBittorrent can have the same torrent. What that one does says
	// nothing about the one the app deletes from.
	if !slices.ContainsFunc(found, func(c reconcileClient) bool { return g.same(client, c) }) {
		return fmt.Errorf("not blocklisted: the torrent is in %s, but %s calls its download client %q, so it could be another one. "+
			"Give them the same name, or set it as Default qBittorrent instance for %s under Connections.", found[0].name, g.app, client, g.app)
	}
	for _, c := range found {
		if !c.seeding {
			return fmt.Errorf("not blocklisted: the torrent is not seeding in %s, so %s could delete it with its files. %s", c.name, g.app, advice)
		}
	}
	return nil
}

// same says whether c is the download client the app calls client: the name
// or the address is the same, or the user chose it for the app and the app
// has no other.
func (g *blocklistGuard) same(client string, c reconcileClient) bool {
	if client != "" && strings.EqualFold(strings.TrimSpace(client), strings.TrimSpace(c.name)) {
		return true
	}
	known := g.clients[client]
	if known.Only && g.qbitID != "" && g.qbitID == c.id {
		return true
	}
	// A path is a proxy, which can hold several clients on one address.
	u, err := url.Parse(c.url)
	return err == nil && u.Port() != "" && strings.Trim(u.Path, "/") == "" && strings.EqualFold(u.Host, known.Address)
}
