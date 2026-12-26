package qbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Connection states qBittorrent reports in transfer/info.
const (
	ConnConnected    = "connected"
	ConnFirewalled   = "firewalled"
	ConnDisconnected = "disconnected"
)

// ErrForbidden is qBittorrent refusing a request after the login step:
// no username set while it asks for one, or a session it did not accept.
var ErrForbidden = errors.New("qBittorrent refused the request (HTTP 403)")

// TransferInfo is the part of qBittorrent's transfer/info that App health
// reads.
type TransferInfo struct {
	// ConnectionStatus is "connected", "firewalled" (no one from outside
	// has been able to connect, so the listening port is likely closed)
	// or "disconnected" (qBittorrent cannot listen at all).
	ConnectionStatus string `json:"connection_status"`
	DHTNodes         int    `json:"dht_nodes"`
}

// GetTransferInfo reads qBittorrent's connection state. Read-only.
func (c *Client) GetTransferInfo(ctx context.Context) (TransferInfo, error) {
	resp, err := c.Do(ctx, "GET", "/api/v2/transfer/info", nil, nil)
	if err != nil {
		return TransferInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 403 {
		// Not logged in, or the session cookie did not come back. Only a
		// refused login risks a ban, so this is an ordinary error.
		return TransferInfo{}, ErrForbidden
	}
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return TransferInfo{}, fmt.Errorf("transfer info HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var ti TransferInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&ti); err != nil {
		return TransferInfo{}, fmt.Errorf("decode transfer info: %w", err)
	}
	return ti, nil
}
