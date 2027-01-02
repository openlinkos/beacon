package main

import (
	"context"
	"log/slog"
	"net"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/secevents"
	"github.com/openlinkos/beacon/internal/store"
)

// securityEventsEvery is how often the alerts of machines' security events are looked at for their end.
const securityEventsEvery = 5 * time.Second

// machineDial, when set, is how the SSH channel connects to machines (sshgate.Deps.Dial): as a net.Dialer
// does, telling the security events which local address each connection left by. That address is what the
// machine sees of Beacon where nothing translates addresses between them, and a login from it is Beacon's own
// (secevents' sources.go). newSecurityEvents sets it before the channel is made.
var machineDial func(ctx context.Context, network, address string) (net.Conn, error)

// newSecurityEvents makes what receives, keeps and judges the security events machines' collectors send. Its
// Receive is what the gateway calls for POST /api/v1/events (gateway.Deps.Events), and its Seen what takes
// that a collector pushed anything at all.
func newSecurityEvents(st *store.Store, mgr *config.Manager, post func(sender string, alerts []router.Postable) error, m *metrics.Metrics, log *slog.Logger) *secevents.Service {
	s := secevents.New(secevents.Deps{
		Store: st,
		Post:  post,
		Settings: func() secevents.Settings {
			c, _ := mgr.Current()
			return secevents.SettingsOf(c)
		},
		OwnCAs: func() []string {
			if _, ca := mgr.SSHSigners(); ca != nil {
				return []string{ssh.FingerprintSHA256(ca.PublicKey())}
			}
			return nil
		},
		Dropped: func(why string) {
			m.Inc("beacon_security_events_dropped_total", "Security events of machines that were not kept, by why: the kind of an event over the machine's budget, invalid or old",
				metrics.Labels("why", why))
		},
		Duplicate: func() {
			m.Inc("beacon_security_events_duplicates_total", "Security events of machines that came again with the id of one before, and were kept once", "")
		},
		Log: log,
	})
	// In a container Beacon's own addresses are the container's, which no machine elsewhere sees.
	if !config.InContainer() {
		machineDial = func(ctx context.Context, network, address string) (net.Conn, error) {
			var d net.Dialer
			c, err := d.DialContext(ctx, network, address)
			if err == nil {
				s.Dialled(address, c.LocalAddr())
			}
			return c, err
		}
	}
	return s
}

// endOwnAlert ends one of Beacon's own alerts before its time (bridge.Deps.EndOwn): one about accounts and
// records, or one of machines' security events.
func endOwnAlert(ends ...func(labels map[string]string) (bool, error)) func(map[string]string) (bool, error) {
	return func(labels map[string]string) (bool, error) {
		for _, end := range ends {
			if ended, err := end(labels); ended || err != nil {
				return ended, err
			}
		}
		return false, nil
	}
}
