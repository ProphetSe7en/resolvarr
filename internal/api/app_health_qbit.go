package api

import (
	"context"
	"errors"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"resolvarr/internal/apphealth"
	"resolvarr/internal/qbit"
)

// app_health_qbit.go: App health reads whether each qBittorrent set up
// under Connections can be reached by other peers. qBittorrent only tells
// a logged-in client, so this uses the login from Connections. Read-only:
// one GET of transfer/info.

const (
	ahKeyQbitConn       = "connection:"
	ahKeyQbitFirewalled = ahKeyQbitConn + "firewalled"
	ahKeyQbitOffline    = ahKeyQbitConn + "offline"
	ahKeyQbitLogin      = "login"

	ahQbitTimeout = 15 * time.Second
	// qBittorrent says firewalled from a restart until someone from
	// outside connects, and a VPN can drop for a moment. Only a state that
	// lasts is a problem.
	ahQbitFirewalledAfter = 30 * time.Minute
	ahQbitOfflineAfter    = 5 * time.Minute

	ahHelpQbitFirewalled = "No one from outside has been able to connect to qBittorrent, so the listening port is most likely closed. Check that the port set in qBittorrent is open or forwarded, also in the VPN if it runs through one. Torrents still work, but with fewer peers. If you cannot open a port, turn this warning off."
	ahHelpQbitOffline    = "qBittorrent cannot listen for connections, so nothing goes up or down. If it runs through a VPN, check the VPN and the network interface set in qBittorrent."
	ahHelpQbitLogin      = "Check the username and password for this qBittorrent under Connections, qBittorrent. After several wrong logins qBittorrent refuses the address for a while, so resolvarr does not try the same login again until you change it."
	ahHelpQbitBanned     = "qBittorrent refuses logins from resolvarr's address for now, after too many wrong ones. It lets the address in again after a while (an hour by default). Check that the username and password under Connections, qBittorrent are right."
	ahHelpQbitForbidden  = "qBittorrent accepted the login step but refused the request. If no username is set under Connections, qBittorrent, enter one, or let resolvarr's address in without a login in qBittorrent's Web UI settings. Behind a reverse proxy, check that it passes qBittorrent's session cookie."
)

// appHealthQbit returns the connection problems of one qBittorrent.
func (s *Server) appHealthQbit(ctx context.Context, a apphealth.App) (out []apphealth.Issue) {
	if a.Kind != apphealth.KindQbit {
		return nil
	}
	unknown := apphealth.NotLooked(ahKeyQbitConn, ahKeyQbitLogin)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("app-health: reading qBittorrent failed: %v\n%s", r, debug.Stack())
			out = []apphealth.Issue{unknown}
		}
	}()
	id := strings.TrimPrefix(a.ID, a.Kind+":")
	var found bool
	var rc reconcileClient
	var cfgQ qbit.Config
	for _, qi := range s.App.Config.Get().QbitInstances {
		if qi.ID == id {
			found = true
			rc = reconcileClient{id: qi.ID, name: qi.Name, url: qi.URL, login: qi.URL + "\n" + qi.Username + "\n" + qi.Password}
			cfgQ = qbit.Config{URL: qi.URL, Username: qi.Username, Password: qi.Password, TrustedCerts: qi.TrustedCerts}
			break
		}
	}
	if !found {
		return nil
	}

	// A login qBittorrent refused is not tried again before it is changed
	// (or the ban is over), shared with the other App health readings.
	s.ahQbits.mu.Lock()
	defer s.ahQbits.mu.Unlock()
	now := time.Now()
	if err := s.ahQbits.down(rc, now); err != nil {
		return qbitFailIssues(a.Name, err, unknown)
	}
	client, err := qbit.New(cfgQ)
	if err != nil {
		return []apphealth.Issue{unknown}
	}
	ctx, cancel := context.WithTimeout(ctx, ahQbitTimeout)
	defer cancel()
	ti, err := client.GetTransferInfo(ctx)
	if err != nil {
		s.ahQbits.failed(rc, err, now)
		return qbitFailIssues(a.Name, err, unknown)
	}
	return qbitConnIssues(a.Name, ti.ConnectionStatus)
}

// qbitConnIssues turns the reported state into problems. An unknown state
// says nothing.
func qbitConnIssues(name, status string) []apphealth.Issue {
	switch status {
	case qbit.ConnFirewalled:
		return []apphealth.Issue{apphealth.Issue{
			Key: ahKeyQbitFirewalled, Severity: apphealth.SevWarning,
			Title: name + " cannot be reached by other peers (firewalled)", Help: ahHelpQbitFirewalled,
		}.Lasting(ahQbitFirewalledAfter)}
	case qbit.ConnDisconnected:
		return []apphealth.Issue{apphealth.Issue{
			Key: ahKeyQbitOffline, Severity: apphealth.SevError,
			Title: name + " has no network connection", Help: ahHelpQbitOffline,
		}.Lasting(ahQbitOfflineAfter)}
	case qbit.ConnConnected:
		return nil
	}
	return []apphealth.Issue{apphealth.NotLooked(ahKeyQbitConn)}
}

// qbitFailIssues is what a failed reading shows: a login problem when
// qBittorrent refused resolvarr, otherwise nothing (the connection state
// is left as it was).
func qbitFailIssues(name string, err error, unknown apphealth.Issue) []apphealth.Issue {
	help := ""
	switch {
	case qbit.IsBanned(err):
		help = ahHelpQbitBanned
	case qbit.IsLoginRefused(err):
		help = ahHelpQbitLogin
	case errors.Is(err, qbit.ErrForbidden):
		help = ahHelpQbitForbidden
	default:
		return []apphealth.Issue{unknown}
	}
	return []apphealth.Issue{unknown, {
		Key: ahKeyQbitLogin, Severity: apphealth.SevWarning,
		Title: "resolvarr cannot log in to " + name, Message: err.Error(), Help: help,
	}}
}
