package store

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// What Beacon's Kubernetes proxy (package kube) records of each request, in the audit log, so that a
// person or an agent can tell afterwards what was done to a cluster: one entry per request
// (KubeRequestAction), its fields in the entry's Kube; a stream (a watch, logs followed) has an entry
// as it starts too (KubeStreamAction). A write's body is kept with the values of Secrets taken out,
// never a response's. exec, attach and port-forward are sessions besides (store.SessionRecord with a
// Cluster), and a command run with exec is a command record.

// Audit actions of the Kubernetes proxy.
const (
	KubeRequestAction = "kube_request" // a request, as it ended (or was refused)
	KubeStreamAction  = "kube_stream"  // a watch or logs followed, as it started
)

// KubeRequest is one request to a cluster: what kubectl or another client asked (the verb, the API
// group, version, resource, subresource, namespace and name, as Kubernetes' own request info reads
// them), what the cluster answered (Status, 0 when Beacon refused it before asking) and how long it
// took. Path is the request's path under the cluster, with its query. Run is the agent run the client
// said it acts for (an alert's id and a delivery), as given. Session is the session an exec, attach or
// port-forward opened. Body is a write's body, as JSON with the values of every Secret's data and
// stringData (and their last-applied annotation) and every TokenReview's token replaced by
// "(redacted)"; BodyOmitted says why a write's body is not kept (too large, not JSON).
type KubeRequest struct {
	Cluster      string          `json:"cluster"`
	Verb         string          `json:"verb"`
	Method       string          `json:"method"`
	Path         string          `json:"path"`
	APIGroup     string          `json:"api_group,omitempty"`
	APIVersion   string          `json:"api_version,omitempty"`
	Resource     string          `json:"resource,omitempty"`
	Subresource  string          `json:"subresource,omitempty"`
	Namespace    string          `json:"namespace,omitempty"`
	Name         string          `json:"name,omitempty"`
	Status       int             `json:"status"`
	Ms           int64           `json:"duration_ms"`
	BytesIn      int64           `json:"bytes_in,omitempty"`
	BytesOut     int64           `json:"bytes_out,omitempty"`
	Run          string          `json:"run,omitempty"`
	Reason       string          `json:"reason,omitempty"`
	Session      string          `json:"session,omitempty"`
	Impersonated string          `json:"impersonated,omitempty"`
	UserAgent    string          `json:"user_agent,omitempty"`
	Refused      string          `json:"refused,omitempty"` // Beacon's error code, when Beacon refused it
	Error        string          `json:"error,omitempty"`   // why the cluster could not be reached
	Body         json.RawMessage `json:"body,omitempty"`
	BodyOmitted  string          `json:"body_omitted,omitempty"`
	BodyBytes    int64           `json:"body_bytes,omitempty"`
}

// auditContext is what an audit entry keeps in its event's context: a Kubernetes request, and the agent
// run the caller acted for with its reason (run.go). A request through the proxy keeps its run in Kube.
// Machine and Session are where a secret of the vault was used, when a command or a file had it.
type auditContext struct {
	Kube    *KubeRequest `json:"kube,omitempty"`
	Run     string       `json:"run,omitempty"`
	Reason  string       `json:"reason,omitempty"`
	Vault   string       `json:"vault,omitempty"`
	Machine string       `json:"machine,omitempty"`
	Session string       `json:"session,omitempty"`
}

// What an entry about the vault says of its own detail (AuditEntry.Vault; internal/vault's audit.go).
const (
	VaultShared   = "shared"   // it is about an item in a collection, for whoever sees the item
	VaultPersonal = "personal" // it may tell something of an item in someone's own vault, for them alone
	VaultOpen     = "open"     // it tells nothing private
)

// VaultContext is the context of an event about the vault: VaultShared, VaultPersonal or VaultOpen.
func VaultContext(vault string) string { return contextOf(AuditEntry{Vault: vault}) }

// VaultPlace is the context of an event about the vault with the machine and the session where a secret
// was used.
func VaultPlace(vault, machine, session string) string {
	return contextOf(AuditEntry{Vault: vault, Machine: machine, Session: session})
}

// MachineContext is the JSON fragment the context of an event about the vault holds for the machine where a
// secret was used, to find them with ContextAny.
func MachineContext(machine string) string { return `"machine":"` + machine + `"` }

// VaultRun adds to the context of an event about the vault the agent run it was for and why. The reason is
// the caller's own words, so an entry that told nothing private tells something then, for whoever it is
// about alone.
func VaultRun(context, run, reason string) string {
	if run == "" && reason == "" {
		return context
	}
	e := entryOf(events.Event{Context: context})
	e.Run, e.Reason = run, reason
	if reason != "" && e.Vault == VaultOpen {
		e.Vault = VaultPersonal
	}
	return contextOf(e)
}

// contextOf is an audit entry's context as the event keeps it; none for an entry with nothing there.
func contextOf(e AuditEntry) string {
	c := auditContext{Kube: e.Kube, Run: e.Run, Reason: e.Reason, Vault: e.Vault, Machine: e.Machine, Session: e.Session}
	if c.Kube != nil && c.Kube.Run == c.Run && c.Kube.Reason == c.Reason {
		c.Run, c.Reason = "", "" // the request has them
	}
	if c == (auditContext{}) {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

// AuditEntryOf reads an audit log's record as an entry.
func AuditEntryOf(e events.Event) AuditEntry { return entryOf(e) }

// entryOf reads an audit event back as an entry.
func entryOf(e events.Event) AuditEntry {
	out := AuditEntry{Seq: e.Seq, Time: e.Time, Actor: e.Actor, Via: e.Via, Action: e.Action, Target: e.Object, Detail: e.Detail}
	if strings.HasPrefix(e.Context, `{"`) {
		var c auditContext
		if json.Unmarshal([]byte(e.Context), &c) == nil {
			out.Kube, out.Run, out.Reason, out.Vault, out.Machine, out.Session = c.Kube, c.Run, c.Reason, c.Vault, c.Machine, c.Session
			if c.Kube != nil && out.Run == "" && out.Reason == "" {
				out.Run, out.Reason = c.Kube.Run, c.Kube.Reason
			}
		}
	}
	return out
}

// ---- people's credentials for kubectl

// A person's kubectl takes a Beacon credential of its own: issued in a console session with a recent
// sign-in, for one cluster, for a few hours (KubeCredentialLifetime). It is kept beside the console
// sessions (bucketConsole, Kind SessionKube), so that it is listed with them and ends with them (a new
// password, a reset, signing out everywhere, disabling or removing the account); only the SHA-256 of its
// secret is stored. It is presented as a bearer token (KubePrefix) to the Kubernetes proxy only:
// neither the console's cookie (ConsoleSessionByID refuses it) nor the API takes it.

// KubePrefix starts a person's credential for kubectl.
const KubePrefix = "lbk_"

// SessionKube is the Kind of a person's credential for kubectl.
const SessionKube = "kubernetes"

// KubeCredentialLifetime is how long a person's credential for kubectl lasts by default.
const KubeCredentialLifetime = 12 * time.Hour

// IsKubeSecret reports whether secret has the form of a person's credential for kubectl.
func IsKubeSecret(secret string) bool { return strings.HasPrefix(secret, KubePrefix) }

// CreateKubeCredential issues the account a credential for kubectl on cluster, valid for ttl, and
// returns its secret, which is not stored and cannot be shown again.
func (s *Store) CreateKubeCredential(a Account, cluster string, ttl time.Duration, info SessionInfo) (string, ConsoleSession, error) {
	if a.Disabled {
		return "", ConsoleSession{}, ErrDisabled
	}
	id, err := randomID(32)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	secret := KubePrefix + id
	now := s.now().UTC()
	cs := ConsoleSession{Hash: hashSession(secret), User: a.Username, Kind: SessionKube, Name: cluster,
		Created: now, Expires: now.Add(ttl), Address: info.Address, UserAgent: clip(info.UserAgent, 256), Method: info.Method, LastSeen: now}
	b, err := json.Marshal(cs)
	if err != nil {
		return "", ConsoleSession{}, err
	}
	err = s.db.Update(func(tx kv.Tx) error {
		cur, ok := getAccount(tx, a.Username)
		if !ok || cur.Disabled {
			return ErrDisabled
		}
		if err := deleteConsole(tx, func(x ConsoleSession) bool { return !now.Before(x.Expires) }); err != nil {
			return err
		}
		return tx.Put(bucketConsole, []byte(cs.Hash), b)
	})
	if err != nil {
		return "", ConsoleSession{}, err
	}
	return secret, cs, nil
}

// AuthenticateKube resolves a person's credential for kubectl: the person it was issued to, as their
// role and rules allow now, while their account is enabled and the credential has not ended; and the
// credential, whose Name is the cluster it is for.
func (s *Store) AuthenticateKube(secret string) (Principal, ConsoleSession, bool) {
	if !IsKubeSecret(secret) {
		return Principal{}, ConsoleSession{}, false
	}
	hash := hashSession(secret)
	now := s.now()
	var cs ConsoleSession
	var p Principal
	ok := false
	_ = s.db.View(func(tx kv.Tx) error {
		if !decodeKey(tx, bucketConsole, []byte(hash), &cs) || cs.Kind != SessionKube || cs.Hash != hash || !now.Before(cs.Expires) {
			return nil
		}
		a, found := getAccount(tx, cs.User)
		if !found || a.Disabled {
			return nil
		}
		p, ok = personPrincipal(tx, a, now), true
		p.Expires = cs.Expires
		return nil
	})
	if !ok {
		return Principal{}, ConsoleSession{}, false
	}
	return p, cs, true
}

// kubeCredentialLive reports whether the person's credential for kubectl with this ID
// (ConsoleSession.ID) still works.
func (s *Store) kubeCredentialLive(user, id string) bool {
	now := s.now()
	live := false
	_ = s.db.View(func(tx kv.Tx) error {
		found := false
		tx.Range(bucketConsole, kv.Range{}, func(_, v []byte) bool {
			var x ConsoleSession
			found = json.Unmarshal(v, &x) == nil && x.Kind == SessionKube && x.User == user && x.ID() == id && now.Before(x.Expires)
			return !found
		})
		if found {
			a, ok := getAccount(tx, user)
			live = ok && !a.Disabled
		}
		return nil
	})
	return live
}
