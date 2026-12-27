package config

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/exercise"
)

// Where Beacon is reached is known to whoever runs the container, and changes with it: a trial on a laptop
// gets a host name, a proxy comes in front. So BEACON_PUBLIC_URL, BEACON_SSH_PUBLIC_ADDRESS and
// BEACON_TRUSTED_PROXIES are more than the first start's seeds: a variable that says something else than
// when Beacon last started is a change of its setting, made once. While it says the same, what the console
// changed stays.

// environmentSeen is where the store keeps what those variables last said.
const environmentSeen = "environment"

// environment is what those variables say; an empty one says nothing.
type environment struct {
	PublicURL        string `json:"public_url,omitempty"`
	SSHPublicAddress string `json:"ssh_public_address,omitempty"`
	TrustedProxies   string `json:"trusted_proxies,omitempty"`
}

// FollowEnvironment makes the settings follow the variables that changed since Beacon last started, and
// names those variables. A Beacon that never looked at them before only remembers them, but for a compose
// file that says docker: no older one did, so it is new, and its networks are too.
func (m *Manager) FollowEnvironment(ctx context.Context, s Seed) ([]string, error) {
	says := environment{PublicURL: s.PublicURL, SSHPublicAddress: s.SSHPublicAddress, TrustedProxies: strings.Join(s.TrustedProxies, ",")}
	before, err := m.store.SwapString(environmentSeen, mustString(says))
	if err != nil {
		return nil, err
	}
	was := says
	if before != "" {
		was = environment{}
		_ = json.Unmarshal([]byte(before), &was)
	} else if slices.Contains(s.TrustedProxies, ContainerNetworks) {
		was.TrustedProxies = ""
	}
	keep := says // a variable that is gone is remembered, so that it can come back without being a change
	for _, v := range []struct{ now, old *string }{{&keep.PublicURL, &was.PublicURL}, {&keep.SSHPublicAddress, &was.SSHPublicAddress},
		{&keep.TrustedProxies, &was.TrustedProxies}} {
		if *v.now == "" {
			*v.now = *v.old
		}
	}

	m.mu.Lock()
	next, version := stripRuntime(m.raw), m.version
	m.givenURL = keep.PublicURL
	m.mu.Unlock()
	held := stripRuntime(next)
	var changed []string
	if says.PublicURL != "" && says.PublicURL != was.PublicURL {
		if next.Gateway.ExerciseTarget != "" && next.Gateway.ExerciseTarget == exercise.Endpoint(next.PublicURL) {
			next.Gateway.ExerciseTarget = exercise.Endpoint(says.PublicURL)
		}
		if a := sshAddress(next.PublicURL, s.SSHPort); a != "" && a == next.SSH.PublicAddress {
			next.SSH.PublicAddress = sshAddress(says.PublicURL, s.SSHPort)
		}
		next.PublicURL, changed = says.PublicURL, append(changed, "BEACON_PUBLIC_URL")
	}
	if says.SSHPublicAddress != "" && says.SSHPublicAddress != was.SSHPublicAddress {
		next.SSH.PublicAddress, changed = says.SSHPublicAddress, append(changed, "BEACON_SSH_PUBLIC_ADDRESS")
	}
	if says.TrustedProxies != "" && says.TrustedProxies != was.TrustedProxies {
		next.TrustedProxies, changed = slices.Clone(s.TrustedProxies), append(changed, "BEACON_TRUSTED_PROXIES")
	}
	if reflect.DeepEqual(next, held) {
		changed = nil
	} else if _, _, err = m.Update(ctx, "beacon", "start", SettingsInput{Settings: &next, IfVersion: version,
		Note: strings.Join(changed, ", ") + " changed in the environment"}); err != nil {
		_, _ = m.store.SwapString(environmentSeen, before) // tried again at the next start
		return nil, err
	}
	if keep != says {
		_, err = m.store.SwapString(environmentSeen, mustString(keep))
	}
	return changed, err
}

// AddressGiven reports whether the public address is the one the environment gave, which nobody had to set.
func (m *Manager) AddressGiven() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.givenURL != "" && m.raw.PublicURL == m.givenURL
}

func mustString(v any) string { return string(mustJSON(v)) }

// sshAddress is where the SSH channel is when only Beacon's public URL is known: its host, at the port the
// channel listens on. "" when either is missing.
func sshAddress(publicURL, port string) string {
	u, err := url.Parse(publicURL)
	if err != nil || u.Hostname() == "" || port == "" {
		return ""
	}
	return net.JoinHostPort(u.Hostname(), port)
}
