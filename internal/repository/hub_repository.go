package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"

	"github.com/william-dwe/hivellama/internal/entity"
)

// HubRepository is the worker's view of the hub.
type HubRepository interface {
	Checkin(ctx context.Context, r entity.Report) (entity.CheckinReply, error)
}

type HubRepositoryImpl struct {
	base, key string
	client    *http.Client
}

// NewHubRepository connects only to addresses that are allowed: entity.IsTailnet,
// except in tests. Each connection is checked as it is made, on the address it
// goes to, so a name that later points elsewhere does not get the key.
func NewHubRepository(base, key string, allowed func(netip.Addr) bool) *HubRepositoryImpl {
	client := NewHTTPClient(8 * time.Second)
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || !allowed(ap.Addr()) {
			return fmt.Errorf("hub address %s is not a Tailscale address", address)
		}
		return nil
	}}
	client.Transport.(*http.Transport).DialContext = func(ctx context.Context, _, address string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", address) // IsTailnet knows only IPv4
	}
	return &HubRepositoryImpl{base: base, key: key, client: client}
}

// Reach connects without the key and reports whether a hub answers. Every hub names
// itself when it asks for a worker key; the 401 of another server doesn't count.
func (r *HubRepositoryImpl) Reach(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+"/hive/download/darwin-arm64", nil)
	if err != nil {
		return err
	}
	res, err := r.client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(res.Header.Get("WWW-Authenticate"), `realm="hivellama"`) {
		return fmt.Errorf("no hub answers at %s: %s", r.base, res.Status)
	}
	return nil
}

func (r *HubRepositoryImpl) Checkin(ctx context.Context, rep entity.Report) (entity.CheckinReply, error) {
	var reply entity.CheckinReply
	b, err := json.Marshal(rep)
	if err != nil {
		return reply, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.base+"/hive/checkin", bytes.NewReader(b))
	if err != nil {
		return reply, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.key)
	res, err := r.client.Do(req)
	if err != nil {
		return reply, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return reply, fmt.Errorf("hub refused the check-in: %s", res.Status)
	}
	return reply, json.NewDecoder(res.Body).Decode(&reply)
}
