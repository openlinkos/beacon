package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// Kubernetes clusters Beacon keeps the credentials of (package kube): people and agents reach a
// cluster's API through Beacon's proxy with their own Beacon credentials, and never hold the cluster's.
// A cluster is selected by access rules as machines are (its name, the machine groups it sits in, its
// labels), and a rule that selects one lets its subjects use it with kubectl through the proxy. The credential is sealed
// with the master key by package kube before it is stored here: the store keeps it as it is given and
// never answers it.

var bucketClusters = []byte("clusters")

// ClusterKubeScope is the scope that uses a cluster through Beacon's Kubernetes proxy.
const ClusterKubeScope = "kubernetes:access"

// Credential kinds a cluster keeps.
const (
	CredentialToken      = "token"              // a bearer token, such as a ServiceAccount's
	CredentialClientCert = "client_certificate" // a client certificate and its key
)

// Cluster is a Kubernetes cluster. Server is its API server's https URL; CA the PEM bundle its
// certificate chains to (none: the system's roots), or Insecure to check no certificate at all;
// TLSServerName the name to check it for, when not Server's host. Credential is the kind of credential
// it keeps, and Sealed that credential sealed by package kube, never shown. Impersonate has Beacon send
// Impersonate-User and Impersonate-Group headers naming who acts, so that the cluster's own RBAC can
// apply to each person and agent. Local says beacon on the host gave its server, which may then be at
// this host's own address or link, by address or by a name that leads there; nobody else's may (as for
// machines). Registration changes when the cluster is added again
// under the same name, so what was open on the old one is closed and the old seal does not open. Link is the mark
// of the vault's link the credential came by (vault.LinkValue; package kube), none when it was typed: it goes with
// the credential, and with where that is sent. CredentialBy and CredentialAt are who gave the credential, and when;
// none on a cluster last changed before Beacon kept them.
type Cluster struct {
	Name          string            `json:"name"`
	Server        string            `json:"server"`
	CA            string            `json:"ca,omitempty"`
	Insecure      bool              `json:"insecure_skip_tls_verify,omitempty"`
	TLSServerName string            `json:"tls_server_name,omitempty"`
	Credential    string            `json:"credential,omitempty"`
	Sealed        []byte            `json:"sealed,omitempty"`
	Link          string            `json:"link,omitempty"`
	CredentialBy  string            `json:"credential_by,omitempty"`
	CredentialAt  time.Time         `json:"credential_at,omitzero"`
	Impersonate   bool              `json:"impersonate,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Groups        []string          `json:"groups,omitempty"`
	Critical      bool              `json:"critical,omitempty"`
	Note          string            `json:"note,omitempty"`
	Local         bool              `json:"local,omitempty"`
	Registration  string            `json:"registration"`
	Version       int64             `json:"version"`
	Added         time.Time         `json:"added"`
	AddedBy       string            `json:"added_by,omitempty"`
	Updated       time.Time         `json:"updated,omitzero"`
	UpdatedBy     string            `json:"updated_by,omitempty"`
}

// HasLabel reports whether the cluster carries the label key with value ("" for any value).
func (c Cluster) HasLabel(key, value string) bool {
	v, ok := c.Labels[key]
	return ok && (value == "" || v == value)
}

// ClusterTarget is how the record names a cluster where it names machines: the audit log's targets,
// the sessions' and command records' machine. A machine's name has no colon, so the two never meet.
func ClusterTarget(name string) string { return "cluster:" + name }

// TargetCluster is the cluster a record's target or machine names (ClusterTarget), if it names one.
func TargetCluster(target string) (string, bool) {
	name, ok := strings.CutPrefix(target, "cluster:")
	return name, ok && name != ""
}

// Errors of clusters.
var (
	ErrBadCluster = errors.New("invalid cluster")
)

// ClusterName is what a cluster may be called: lower case letters, digits and dashes, as machines.
var ClusterName = subjectRe

// normalCluster tidies a cluster's lists.
func normalCluster(c *Cluster) {
	c.Server = strings.TrimSpace(c.Server)
	c.Note = strings.TrimSpace(c.Note)
	c.TLSServerName = strings.TrimSpace(c.TLSServerName)
	c.Groups = compactNames(c.Groups)
	if len(c.Labels) == 0 {
		c.Labels = nil
	}
	if strings.TrimSpace(c.CA) == "" {
		c.CA = ""
	}
	if len(c.Sealed) == 0 {
		c.Sealed, c.Credential, c.Link = nil, "", ""
	}
}

// sameServer reports whether b's credential goes where a's does: the same API server, proved in the same way.
func sameServer(a, b Cluster) bool {
	return a.Server == b.Server && a.CA == b.CA && a.Insecure == b.Insecure && a.TLSServerName == b.TLSServerName
}

// CheckClusterServer checks an API server's URL: https, with a host, without user information, a query
// or a fragment. A path is kept: some clusters' API is under one (a management server's proxy).
func CheckClusterServer(server string) (*url.URL, error) {
	u, err := url.Parse(server)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: the API server %q is not a URL", ErrBadCluster, server)
	case u.Scheme != "https":
		return nil, fmt.Errorf("%w: the API server is reached over https; %q is not", ErrBadCluster, server)
	case u.Host == "" || u.Hostname() == "":
		return nil, fmt.Errorf("%w: the API server's URL %q has no host", ErrBadCluster, server)
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return nil, fmt.Errorf("%w: the API server's URL has no user, query or fragment", ErrBadCluster)
	}
	return u, nil
}

// checkCluster checks a cluster against what exists in tx (its groups).
func checkCluster(tx kv.Tx, c Cluster) error {
	if !ClusterName.MatchString(c.Name) {
		return fmt.Errorf("%w: cluster %q: names are lower case letters, digits and dashes, up to 63", ErrBadCluster, c.Name)
	}
	if _, err := CheckClusterServer(c.Server); err != nil {
		return err
	}
	if c.Insecure && c.CA != "" {
		return fmt.Errorf("%w: give a CA bundle or insecure_skip_tls_verify, not both", ErrBadCluster)
	}
	if len(c.CA) > 64<<10 {
		return fmt.Errorf("%w: the CA bundle is at most 64 KiB", ErrBadCluster)
	}
	switch c.Credential {
	case CredentialToken, CredentialClientCert:
	default:
		return fmt.Errorf("%w: a cluster keeps a credential: a token, or a client certificate and key", ErrBadCluster)
	}
	if utf8.RuneCountInString(c.Note) > 500 || strings.ContainsAny(c.Note, "\r\n") {
		return fmt.Errorf("%w: the note is one line of at most 500 characters", ErrBadCluster)
	}
	if len(c.Labels) > 32 {
		return fmt.Errorf("%w: a cluster carries at most 32 labels", ErrBadCluster)
	}
	for k, v := range c.Labels {
		if err := CheckLabel(k, v); err != nil {
			return fmt.Errorf("%w: %w", ErrBadCluster, err)
		}
	}
	for _, id := range c.Groups {
		if tx.Get(bucketMachineGroups, []byte(id)) == nil {
			return fmt.Errorf("%w: no machine group %q", ErrBadCluster, id)
		}
	}
	return nil
}

func getCluster(tx kv.Tx, name string) (Cluster, bool) {
	var c Cluster
	return c, decodeKey(tx, bucketClusters, []byte(name), &c)
}

func clusters(tx kv.Tx) []Cluster {
	var out []Cluster
	tx.Range(bucketClusters, kv.Range{}, func(_, v []byte) bool {
		var c Cluster
		if json.Unmarshal(v, &c) == nil {
			out = append(out, c)
		}
		return true
	})
	return out
}

// Clusters lists the clusters by name.
func (s *Store) Clusters() []Cluster {
	out, _ := s.FindClusters()
	return out
}

// FindClusters is Clusters for whoever has to tell that there are none from that they could not be read.
func (s *Store) FindClusters() ([]Cluster, error) {
	var out []Cluster
	err := s.db.View(func(tx kv.Tx) error {
		out = clusters(tx)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// Cluster returns the cluster called name.
func (s *Store) Cluster(name string) (Cluster, bool) {
	c, err := s.FindCluster(name)
	return c, err == nil
}

// FindCluster is Cluster for whoever has to tell a cluster that is not there (ErrNotFound) from one that could not
// be read.
func (s *Store) FindCluster(name string) (Cluster, error) {
	var c Cluster
	err := s.db.View(func(tx kv.Tx) error {
		err := findKey(tx, bucketClusters, []byte(name), &c)
		if errors.Is(err, ErrNotFound) {
			return fmt.Errorf("%w: no cluster %q", ErrNotFound, name)
		}
		return err
	})
	return c, err
}

// ClusterCheck decides, in the same transaction, whether a cluster may change from before (nil: a new
// one) to after (nil: removed); its error is returned and nothing is written.
type ClusterCheck func(before, after *Cluster) error

func newRegistration() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// AddCluster stores a new cluster, or replaces the one of the same name with replace (a new
// registration: what was open on the old one closes). Seal is called in the same transaction with the
// registration the cluster is stored under, to seal its credential to it; nil keeps Sealed as given.
// The change and its audit entry are one write.
func (s *Store) AddCluster(c Cluster, replace bool, actor, via string, seal func(*Cluster) error, check ClusterCheck, why ...Cause) (before *Cluster, after Cluster, err error) {
	normalCluster(&c)
	now := s.now().UTC()
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		before = nil
		action := "cluster_add"
		if old, ok := getCluster(tx, c.Name); ok {
			if !replace {
				return fmt.Errorf("%w: a cluster is called %q already", ErrExists, c.Name)
			}
			if err := s.unheld(ClusterTarget(c.Name)); err != nil {
				return err
			}
			before = &old
			action = "cluster_replace"
		}
		c.Registration, c.Version, c.Added, c.AddedBy, c.Updated, c.UpdatedBy = newRegistration(), 1, now, actor, time.Time{}, ""
		if seal != nil {
			if err := seal(&c); err != nil {
				return err
			}
			normalCluster(&c)
		}
		c.CredentialBy, c.CredentialAt = actor, now
		if err := checkCluster(tx, c); err != nil {
			return err
		}
		if check != nil {
			if err := check(before, &c); err != nil {
				return err
			}
		}
		if err := putCluster(tx, c); err != nil {
			return err
		}
		after = c
		return s.audit.AppendTx(raw, &events.Event{Time: now, Actor: actor, Via: via, Context: causeContext(why), Action: action, Object: ClusterTarget(c.Name),
			Detail: ClusterSummary(c)})
	})
	return before, after, err
}

// UpdateCluster changes the cluster called name with change, when ifVersion is its version (0 skips
// the check). Change cannot alter its name or registration; it sees the stored cluster, its sealed
// credential included, and may seal a new one to the same registration. The mark of a link goes when the credential
// is from then on sent to another server, or to one that is checked in another way.
func (s *Store) UpdateCluster(name string, ifVersion int64, actor, via string, change func(*Cluster) error, check ClusterCheck, why ...Cause) (before Cluster, after Cluster, err error) {
	now := s.now().UTC()
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		old, ok := getCluster(tx, name)
		if !ok {
			return fmt.Errorf("%w: no cluster %q", ErrNotFound, name)
		}
		if ifVersion != 0 && ifVersion != old.Version {
			return ErrConflict
		}
		if err := s.unheldVersion(ClusterTarget(name)); err != nil {
			return err
		}
		before = old
		c := old
		c.Labels, c.Groups, c.Sealed = maps.Clone(old.Labels), slices.Clone(old.Groups), slices.Clone(old.Sealed)
		if err := change(&c); err != nil {
			return err
		}
		c.Name, c.Registration, c.Added, c.AddedBy = old.Name, old.Registration, old.Added, old.AddedBy
		c.Version, c.Updated, c.UpdatedBy = old.Version+1, now, actor
		normalCluster(&c)
		if c.Link == old.Link && !sameServer(old, c) {
			c.Link = ""
		}
		if !slices.Equal(c.Sealed, old.Sealed) {
			c.CredentialBy, c.CredentialAt = actor, now
		}
		if err := checkCluster(tx, c); err != nil {
			return err
		}
		if check != nil {
			if err := check(&before, &c); err != nil {
				return err
			}
		}
		if err := putCluster(tx, c); err != nil {
			return err
		}
		after = c
		return s.audit.AppendTx(raw, &events.Event{Time: now, Actor: actor, Via: via, Context: causeContext(why), Action: "cluster_update", Object: ClusterTarget(c.Name),
			Detail: clusterChange(before, c)})
	})
	return before, after, err
}

// UnlinkCluster takes the mark link off the cluster called name, if it is still there. The credential stays: nothing
// changes for who uses the cluster, so its version does not either, and the vault has the record.
func (s *Store) UnlinkCluster(name, link string) error {
	return s.db.Update(func(tx kv.Tx) error {
		c, ok := getCluster(tx, name)
		if !ok {
			return fmt.Errorf("%w: no cluster %q", ErrNotFound, name)
		}
		if link == "" || c.Link != link {
			return nil
		}
		c.Link = ""
		return putCluster(tx, c)
	})
}

// DeleteCluster removes the cluster called name. Rules that name it keep naming it, as they do a
// machine that is gone: a cluster added again under the name is reached as they say.
func (s *Store) DeleteCluster(name, actor, via string, check ClusterCheck, why ...Cause) (Cluster, error) {
	var old Cluster
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		var ok bool
		if old, ok = getCluster(tx, name); !ok {
			return fmt.Errorf("%w: no cluster %q", ErrNotFound, name)
		}
		if check != nil {
			if err := check(&old, nil); err != nil {
				return err
			}
		}
		if err := s.unheld(ClusterTarget(name)); err != nil {
			return err
		}
		if err := tx.Delete(bucketClusters, []byte(name)); err != nil {
			return err
		}
		return s.audit.AppendTx(raw, &events.Event{Time: s.now().UTC(), Actor: actor, Via: via, Context: causeContext(why), Action: "cluster_remove", Object: ClusterTarget(name),
			Detail: ClusterSummary(old)})
	})
	return old, err
}

func putCluster(tx kv.Tx, c Cluster) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return tx.Put(bucketClusters, []byte(c.Name), b)
}

// dropGroupFromClusters takes a machine group that is going out of every cluster in it.
func dropGroupFromClusters(tx kv.Tx, id string) error {
	for _, c := range clusters(tx) {
		if !slices.Contains(c.Groups, id) {
			continue
		}
		c.Groups = slices.DeleteFunc(c.Groups, func(g string) bool { return g == id })
		if err := putCluster(tx, c); err != nil {
			return err
		}
	}
	return nil
}

const linkedCluster = "linked to a vault item" // the credential, in the audit log

// ClusterSummary says a cluster in a line for the audit log, without its credential.
func ClusterSummary(c Cluster) string {
	parts := []string{c.Server}
	switch {
	case c.Insecure:
		parts = append(parts, "TLS unchecked")
	case c.CA != "":
		parts = append(parts, "own CA")
	}
	if c.TLSServerName != "" {
		parts = append(parts, "TLS name "+c.TLSServerName)
	}
	if c.Credential != "" {
		parts = append(parts, "credential: "+c.Credential)
	}
	if c.Link != "" {
		parts = append(parts, linkedCluster)
	}
	if c.Impersonate {
		parts = append(parts, "impersonates")
	}
	if len(c.Groups) > 0 {
		parts = append(parts, "groups "+strings.Join(c.Groups, ","))
	}
	if len(c.Labels) > 0 {
		parts = append(parts, "labels "+labelText(c.Labels))
	}
	if c.Critical {
		parts = append(parts, "critical")
	}
	return strings.Join(parts, "; ")
}

// clusterChange says what changed between two records of a cluster, without the credential's value.
func clusterChange(a, b Cluster) string {
	var parts []string
	if a.Server != b.Server {
		parts = append(parts, "server "+a.Server+" -> "+b.Server)
	}
	if a.CA != b.CA || a.Insecure != b.Insecure || a.TLSServerName != b.TLSServerName {
		parts = append(parts, "TLS settings")
	}
	if !slices.Equal(a.Sealed, b.Sealed) {
		parts = append(parts, "credential replaced ("+b.Credential+")")
	}
	switch {
	case a.Link != b.Link && b.Link != "":
		parts = append(parts, linkedCluster)
	case a.Link != b.Link:
		parts = append(parts, "vault item unlinked")
	}
	if a.Impersonate != b.Impersonate {
		parts = append(parts, fmt.Sprintf("impersonate %t", b.Impersonate))
	}
	if !slices.Equal(a.Groups, b.Groups) {
		parts = append(parts, "groups "+strings.Join(b.Groups, ","))
	}
	if !maps.Equal(a.Labels, b.Labels) {
		parts = append(parts, "labels "+labelText(b.Labels))
	}
	if a.Critical != b.Critical {
		parts = append(parts, fmt.Sprintf("critical %t", b.Critical))
	}
	if a.Note != b.Note {
		parts = append(parts, "note")
	}
	if len(parts) == 0 {
		return "no change"
	}
	return strings.Join(parts, "; ")
}

// ---- who reaches a cluster

// SelectsCluster reports whether the rule selects cluster c at now, as Selects does a machine: by name,
// every cluster, by machine group (and the groups under it) and by label.
func (r AccessRule) SelectsCluster(c Cluster, f MachineFacts, now time.Time) bool {
	if slices.Contains(r.Clusters.Names, c.Name) {
		return true
	}
	if r.Clusters.All {
		return true
	}
	for _, g := range r.Clusters.Groups {
		for _, d := range f.Descendants[g] {
			if slices.Contains(c.Groups, d) {
				return true
			}
		}
	}
	for _, l := range r.Clusters.Labels {
		if c.HasLabel(l.Key, l.Value) {
			return true
		}
	}
	return false
}

// allowsCluster reports whether the layer gives its principal cluster c.
func (l accessLayer) allowsCluster(c Cluster, f MachineFacts, now time.Time) bool {
	if l.every {
		return true
	}
	for _, r := range l.rules {
		if r.Live(now) && r.SelectsCluster(c, f, now) {
			return true
		}
	}
	return false
}

// CoversCluster reports whether every layer of the principal has a live rule that gives it cluster c
// (an owner's layer gives every cluster), whatever its scopes: what it may see of the cluster's record. A principal without layers (a machine's token) covers
// none.
func (p Principal) CoversCluster(c Cluster) bool {
	if len(p.layers) == 0 {
		return false
	}
	for _, l := range p.layers {
		if !l.allowsCluster(c, p.facts, p.at) {
			return false
		}
	}
	return true
}

// takesClusters reports whether the credential the principal came with goes with the use of clusters: any but
// an OAuth sign-in, and one whose consent page said that its agent has every cluster (Grant).
func (p Principal) takesClusters() bool { return p.Grant == "" || p.clustersAllowed }

// UsesCluster reports whether the principal may use cluster c through Beacon's proxy now: it holds
// kubernetes:access, its credential goes with clusters, and it covers the cluster.
func (p Principal) UsesCluster(c Cluster) bool {
	return p.Has(ClusterKubeScope) && p.takesClusters() && p.CoversCluster(c)
}

// ClustersCovered are the clusters p covers (CoversCluster) by name, each with when it was added: for
// showing what it may see, which begins there.
func (s *Store) ClustersCovered(p Principal) map[string]time.Time {
	out := map[string]time.Time{}
	for _, c := range s.Clusters() {
		if p.CoversCluster(c) {
			out[c.Name] = c.Added
		}
	}
	return out
}
