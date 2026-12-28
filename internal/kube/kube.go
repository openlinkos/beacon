// Package kube is Beacon's Kubernetes proxy and the custody of clusters' credentials: people and agents
// use a cluster through Beacon with kubectl and their own Beacon credentials, and never hold the
// cluster's. Beacon keeps each cluster's credential (a bearer token, or a client certificate and key)
// sealed with the master key, forwards each request to the cluster's API server with it, and records
// what was done: every request in the audit log with its metadata and a write's body (Secrets'
// values taken out), and every exec, attach and port-forward as a session of the bastion (package
// sshgate), recorded, watched live and ended there.
//
// Its job is the channel and the record, not policy: an access rule lets a person or an agent use a
// cluster or not (a rule that selects it), the pause switch stops everything, and what each may do inside the
// cluster is the cluster's own RBAC (with impersonation, per person and agent). It speaks the API with
// net/http and the standard library alone: requests and their answers pass as they are, watches and
// followed logs stream, and exec, attach and port-forward upgrade to WebSocket (v5.channel.k8s.io and
// the older channel protocols kubectl negotiates), or to SPDY for a port-forward.
package kube

import (
	"context"
	"crypto/cipher"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// sealDomain derives the key clusters' credentials are sealed with from the master key.
const sealDomain = "beacon/kubernetes-credentials/v1"

// Errors the API and the command line turn into answers. They are wrapped with details.
var (
	ErrNoCluster   = errors.New("no such cluster")
	ErrForbidden   = errors.New("you may not do this with clusters")
	ErrBadInput    = errors.New("bad input")
	ErrExists      = errors.New("a cluster with this name exists")
	ErrConflict    = errors.New("the cluster changed since it was read")
	ErrUnavailable = errors.New("the Kubernetes proxy is not available")
	// ErrPlugin is an imported kubeconfig whose user gets its credential by running something (an exec
	// or auth-provider plugin): Beacon keeps a credential itself and runs nothing.
	ErrPlugin = errors.New("the kubeconfig's user runs a plugin for its credential")
)

// Auth checks the bearer credentials the proxy is given, counting failures as the API does (api.Auth).
type Auth interface {
	// Attempt runs verify for secret from r's client unless that address is locked out: an error with a
	// wait is a lockout, any other a refusal.
	Attempt(r *http.Request, secret string, verify func() (accepted, genuine bool)) (time.Duration, error)
	// ClientAddr is the request's client, through trusted proxies.
	ClientAddr(r *http.Request) netip.Addr
}

// Deps are what the proxy needs. Gate records sessions and closes what is open when access ends; a
// nil Gate (the SSH channel off) leaves the proxy unavailable.
type Deps struct {
	Store *store.Store
	Gate  *sshgate.Gate
	Key   []byte // the master key
	Auth  Auth
	Log   *slog.Logger
	Now   func() time.Time
	// PublicURL is where people and agents reach Beacon, for the kubeconfigs it writes.
	PublicURL func() string
	// LocalClusters lets anyone who may add a cluster add one at a loopback or link-local address, as
	// beacon on the host may. Tests whose API server listens on loopback set it; the service never does.
	LocalClusters bool
	// Dial connects to API servers; nil uses a net.Dialer. Tests replace it.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Service keeps clusters and proxies requests to them.
type Service struct {
	d     Deps
	aead  cipher.AEAD
	vault *vault.Service // whose items credentials may come from (UseVault); nil without a vault

	mu    sync.Mutex
	conns map[string]*clusterConn // by cluster name: its transport, for its registration and version
}

// New makes the service.
func New(d Deps) (*Service, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if d.PublicURL == nil {
		d.PublicURL = func() string { return "" }
	}
	a, err := secrets.DeriveAEAD(d.Key, sealDomain)
	if err != nil {
		return nil, fmt.Errorf("kubernetes credentials: %w", err)
	}
	return &Service{d: d, aead: a, conns: map[string]*clusterConn{}}, nil
}

func (s *Service) now() time.Time { return s.d.Now() }

// PublicURL is Beacon's public URL, where kubectl reaches the proxy; none when it is not set.
func (s *Service) PublicURL() string { return s.d.PublicURL() }

// ---- credentials

// credential is what a cluster keeps sealed: a bearer token, or a client certificate and its key.
type credential struct {
	Kind  string `json:"kind"`
	Token string `json:"token,omitempty"`
	Cert  string `json:"cert,omitempty"`
	Key   string `json:"key,omitempty"`
}

// aad binds a sealed credential to the cluster and the registration it was sealed for.
func aad(c store.Cluster) string { return sealDomain + "/" + c.Name + "/" + c.Registration }

// seal puts cred in c, sealed to its name and registration, with the mark of the vault's link it came by; none for a
// typed one.
func (s *Service) seal(c *store.Cluster, cred credential, link string) error {
	plain, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	defer clear(plain)
	box, err := secrets.SealValue(s.aead, plain, aad(*c))
	if err != nil {
		return err
	}
	c.Sealed, c.Credential, c.Link = box, cred.Kind, link
	return nil
}

// unseal opens the credential c keeps.
func (s *Service) unseal(c store.Cluster) (credential, error) {
	if len(c.Sealed) == 0 {
		return credential{}, fmt.Errorf("%w: cluster %s keeps no credential", ErrUnavailable, c.Name)
	}
	plain, err := secrets.UnsealValue(s.aead, c.Sealed, aad(c))
	if err != nil {
		return credential{}, fmt.Errorf("%w: the credential of cluster %s cannot be opened with this master key", ErrUnavailable, c.Name)
	}
	defer clear(plain)
	var cred credential
	if err := json.Unmarshal(plain, &cred); err != nil {
		return credential{}, fmt.Errorf("%w: the credential of cluster %s cannot be read", ErrUnavailable, c.Name)
	}
	return cred, nil
}

// checkCredential checks a credential before it is sealed, never saying what it holds.
func checkCredential(cred credential) error {
	switch cred.Kind {
	case store.CredentialToken:
		if cred.Token == "" || len(cred.Token) > 16<<10 || strings.ContainsFunc(cred.Token, unicode.IsSpace) {
			return fmt.Errorf("%w: a token is one word of at most 16 KiB", ErrBadInput)
		}
	case store.CredentialClientCert:
		if _, err := tls.X509KeyPair([]byte(cred.Cert), []byte(cred.Key)); err != nil {
			return fmt.Errorf("%w: the client certificate and key are not a PEM certificate and its private key", ErrBadInput)
		}
	default:
		return fmt.Errorf("%w: give a token, or a client certificate and key", ErrBadInput)
	}
	return nil
}

// checkCA checks a CA bundle: PEM certificates.
func checkCA(pem string) error {
	if pem == "" {
		return nil
	}
	if !x509.NewCertPool().AppendCertsFromPEM([]byte(pem)) {
		return fmt.Errorf("%w: the CA bundle holds no PEM certificate", ErrBadInput)
	}
	return nil
}

// ---- who may manage clusters

// cli reports whether who is beacon on the host, through the admin socket.
func cli(who sshgate.Actor) bool { return who.Key == "" && who.Via == "cli" }

// principal resolves who afresh, from where it came.
func (s *Service) principal(who sshgate.Actor) (store.Principal, bool) {
	if who.Key == "" {
		return store.Principal{}, false
	}
	p, ok := s.d.Store.PrincipalWith(who.Key, who.Cred)
	if !ok {
		return store.Principal{}, false
	}
	if who.Cred != "" && !s.d.Store.CredentialLive(who.Cred, p) {
		return store.Principal{}, false
	}
	return p, true
}

// mayManage reports whether who may add, change or remove a cluster, critical before or after the
// change, as machines are changed: beacon on the host; or a principal with machines:write and access
// to all machines, who administers (store.Principal.Administers) for a critical cluster or its mark.
func (s *Service) mayManage(who sshgate.Actor, critical bool) error {
	if cli(who) {
		return nil
	}
	p, _ := s.principal(who) // nobody has no scope
	return manages(p, critical)
}

// manages is mayManage for a principal as it is now.
func manages(p store.Principal, critical bool) error {
	if !p.Has("machines:write") {
		return fmt.Errorf("%w: changing clusters requires the machines:write scope%s", ErrForbidden, p.RequestHint())
	}
	if !p.IsAll() {
		return fmt.Errorf("%w: changing clusters requires access to all machines, as changing machines does%s", ErrForbidden, p.RequestHint())
	}
	if critical && !p.Administers() {
		return fmt.Errorf("%w: only an owner, their agent with the owner role, or beacon kube on the host, marks a cluster critical or changes a critical one%s", ErrForbidden, p.RequestHint())
	}
	return nil
}

// manager reports whether p may manage clusters (mayManage), for what the API shows it.
func manager(p store.Principal) bool { return p.Has("machines:write") && p.IsAll() }

// sees reports whether p may see cluster c: who may manage clusters sees every one, anyone else those their rules give
// them.
func sees(p store.Principal, c store.Cluster) bool {
	return p.CoversCluster(c) || manager(p) || p.Owner()
}

// localServer reports whether a cluster's API server is at this host's own address or link, by the
// name given: only beacon on the host adds one there (the dialer checks the address reached too).
func localServer(server string) bool {
	u, err := store.CheckClusterServer(server)
	return err == nil && sshgate.LocalHost(u.Hostname())
}

// ---- clusters as the API shows them

// ClusterView is a cluster as the API, the command line and the console show it: never its credential,
// only its kind and that it is set. URL is where kubectl reaches it through Beacon; Use whether the
// caller may use it now; Link the vault's link its credential came by.
type ClusterView struct {
	Name          string            `json:"name"`
	Server        string            `json:"server"`
	CA            string            `json:"ca,omitempty"`
	Insecure      bool              `json:"insecure_skip_tls_verify,omitempty"`
	TLSServerName string            `json:"tls_server_name,omitempty"`
	Credential    CredentialView    `json:"credential"`
	Link          *vault.LinkView   `json:"link,omitempty"`
	Impersonate   bool              `json:"impersonate"`
	Labels        map[string]string `json:"labels,omitempty"`
	Groups        []string          `json:"groups,omitempty"`
	Critical      bool              `json:"critical,omitempty"`
	Note          string            `json:"note,omitempty"`
	URL           string            `json:"url,omitempty"`
	Use           bool              `json:"use"`
	Version       int64             `json:"version"`
	Added         time.Time         `json:"added"`
	AddedBy       string            `json:"added_by,omitempty"`
	Updated       time.Time         `json:"updated,omitzero"`
	UpdatedBy     string            `json:"updated_by,omitempty"`
}

// CredentialView says what credential a cluster keeps, never its value.
type CredentialView struct {
	Kind string `json:"kind,omitempty"`
	Set  bool   `json:"set"`
}

// ProxyURL is where kubectl reaches cluster name through Beacon at base (Beacon's public URL).
func ProxyURL(base, name string) string {
	if base == "" {
		return ""
	}
	return strings.TrimSuffix(base, "/") + "/k8s/" + name
}

func (s *Service) view(c store.Cluster, use bool, link *vault.LinkView) ClusterView {
	return ClusterView{Name: c.Name, Server: c.Server, CA: c.CA, Insecure: c.Insecure, TLSServerName: c.TLSServerName,
		Credential: CredentialView{Kind: c.Credential, Set: len(c.Sealed) > 0}, Link: link, Impersonate: c.Impersonate, Labels: c.Labels,
		Groups: c.Groups, Critical: c.Critical, Note: c.Note, URL: ProxyURL(s.d.PublicURL(), c.Name), Use: use, Version: c.Version,
		Added: c.Added, AddedBy: c.AddedBy, Updated: c.Updated, UpdatedBy: c.UpdatedBy}
}

// Clusters lists the clusters p may see: every one for whoever may manage them, else those its rules
// give it.
func (s *Service) Clusters(p store.Principal) []ClusterView {
	out := []ClusterView{}
	link := s.links(p)
	for _, c := range s.d.Store.Clusters() {
		if sees(p, c) {
			out = append(out, s.view(c, p.UsesCluster(c), link(c)))
		}
	}
	return out
}

// AllClusters lists every cluster, for beacon on the host.
func (s *Service) AllClusters() []ClusterView {
	out := []ClusterView{}
	for _, c := range s.d.Store.Clusters() {
		out = append(out, s.view(c, false, nil))
	}
	return out
}

// Cluster returns cluster name as p may see it; ErrNoCluster when it does not exist or p may not see it.
func (s *Service) Cluster(p store.Principal, name string) (ClusterView, error) {
	c, ok := s.d.Store.Cluster(name)
	if !ok {
		return ClusterView{}, fmt.Errorf("%w called %q", ErrNoCluster, name)
	}
	if !sees(p, c) {
		return ClusterView{}, fmt.Errorf("%w called %q", ErrNoCluster, name)
	}
	return s.view(c, p.UsesCluster(c), s.links(p)(c)), nil
}

// ---- adding, changing and removing clusters

// ClusterInput adds a cluster: its API server and how to trust it, and its credential, given as a token,
// as a client certificate and key, as the vault item that holds one of these, or as a kubeconfig (YAML) of which
// Context's cluster and user are taken (none: its current context). Replace replaces a cluster of the same name.
type ClusterInput struct {
	Name          string            `json:"name"`
	Server        string            `json:"server,omitempty"`
	CA            string            `json:"ca,omitempty"`
	Insecure      bool              `json:"insecure_skip_tls_verify,omitempty"`
	TLSServerName string            `json:"tls_server_name,omitempty"`
	Token         string            `json:"token,omitempty"`
	ClientCert    string            `json:"client_certificate,omitempty"`
	ClientKey     string            `json:"client_key,omitempty"`
	Kubeconfig    string            `json:"kubeconfig,omitempty"`
	Context       string            `json:"context,omitempty"`
	Impersonate   bool              `json:"impersonate,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Groups        []string          `json:"groups,omitempty"`
	Critical      bool              `json:"critical,omitempty"`
	Note          string            `json:"note,omitempty"`
	Replace       bool              `json:"replace,omitempty"`
	FromVault
}

// credentialOf is the credential given: a token, or a client certificate and key; none when none is.
func credentialOf(token, cert, key string) (credential, bool, error) {
	token, cert, key = strings.TrimSpace(token), strings.TrimSpace(cert), strings.TrimSpace(key)
	switch {
	case token != "" && (cert != "" || key != ""):
		return credential{}, false, fmt.Errorf("%w: give a token or a client certificate and key, not both", ErrBadInput)
	case token != "":
		return credential{Kind: store.CredentialToken, Token: token}, true, nil
	case cert != "" || key != "":
		if cert == "" || key == "" {
			return credential{}, false, fmt.Errorf("%w: a client certificate needs its key, and a key its certificate", ErrBadInput)
		}
		return credential{Kind: store.CredentialClientCert, Cert: cert + "\n", Key: key + "\n"}, true, nil
	}
	return credential{}, false, nil
}

// Pointing is where a cluster made of in points: its API server, and what that one's certificate is checked against.
// Of a kubeconfig that is refused it says nothing.
func (in ClusterInput) Pointing() store.Cluster {
	if strings.TrimSpace(in.Kubeconfig) != "" {
		imp, _ := ImportKubeconfig([]byte(in.Kubeconfig), in.Context)
		return store.Cluster{Server: imp.Server, CA: imp.CA, Insecure: imp.Insecure, TLSServerName: imp.TLSServerName}
	}
	return store.Cluster{Server: in.Server, CA: strings.TrimSpace(in.CA), Insecure: in.Insecure, TLSServerName: in.TLSServerName}
}

// Add adds a cluster for who.
func (s *Service) Add(ctx context.Context, who sshgate.Actor, in ClusterInput) (ClusterView, error) {
	c := store.Cluster{Name: strings.TrimSpace(in.Name), Server: in.Server, CA: strings.TrimSpace(in.CA), Insecure: in.Insecure,
		TLSServerName: in.TLSServerName, Impersonate: in.Impersonate, Labels: in.Labels, Groups: in.Groups, Critical: in.Critical, Note: in.Note}
	cred, given, err := credentialOf(in.Token, in.ClientCert, in.ClientKey)
	if err != nil {
		return ClusterView{}, err
	}
	if strings.TrimSpace(in.Kubeconfig) != "" {
		if given || in.Server != "" || in.CA != "" || in.Insecure || in.TLSServerName != "" {
			return ClusterView{}, fmt.Errorf("%w: a kubeconfig gives the server, its CA and the credential; give it alone", ErrBadInput)
		}
		imp, err := ImportKubeconfig([]byte(in.Kubeconfig), in.Context)
		if err != nil {
			return ClusterView{}, err
		}
		c.Server, c.CA, c.Insecure, c.TLSServerName = imp.Server, imp.CA, imp.Insecure, imp.TLSServerName
		cred, given = imp.cred, true
	}
	if err := in.check(who, given); err != nil {
		return ClusterView{}, err
	}
	if !given && in.Item == "" {
		return ClusterView{}, fmt.Errorf("%w: a cluster needs a credential: a token, a client certificate and key, a vault item, or a kubeconfig", ErrBadInput)
	}
	if given {
		if err := checkCredential(cred); err != nil {
			return ClusterView{}, err
		}
	}
	if err := checkCA(c.CA); err != nil {
		return ClusterView{}, err
	}
	if _, err := store.CheckClusterServer(c.Server); err != nil {
		return ClusterView{}, fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	if localServer(c.Server) && !cli(who) && !s.d.LocalClusters {
		return ClusterView{}, fmt.Errorf("%w: %s is this host's own address or link; only beacon kube on the host adds a cluster there", ErrForbidden, c.Server)
	}
	c.Local = cli(who) // its server, by address or by a name, may be this host's own
	var before *store.Cluster
	var after store.Cluster
	save := func(cred credential, v vault.LinkValue) (_ store.Cluster, err error) {
		before, after, err = s.d.Store.AddCluster(c, in.Replace, who.Name, who.Via, func(c *store.Cluster) error { return s.seal(c, cred, v.Link) },
			func(before, after *store.Cluster) error {
				return s.mayManage(who, after.Critical || before != nil && before.Critical)
			}, store.Cause{Run: who.Run, Reason: who.Reason})
		if err != nil {
			after = store.Cluster{} // there is none, or it is as it was
		}
		return after, storeError(err)
	}
	if in.Item != "" {
		was, _ := s.d.Store.Cluster(c.Name)
		if err := s.mayManage(who, c.Critical || was.Critical); err != nil { // before the vault is asked
			return ClusterView{}, err
		}
		err = s.link(ctx, who, c.Name, in.FromVault, true, save)
	} else {
		_, err = save(cred, vault.LinkValue{})
	}
	if after.Name != "" { // stored, whatever the vault then said
		s.forget(after.Name)
		s.d.Gate.Recheck() // what was open on a cluster replaced closes
		s.echo(ctx, i18n.T(s.lang(), "%s added Kubernetes cluster %s (%s)", who.Name, after.Name, after.Server))
		if before != nil && before.Link != "" && in.Item == "" {
			s.unlinked(ctx, who, after.Name)
		}
	}
	if err != nil {
		return ClusterView{}, err
	}
	return s.view(after, false, s.links(in.As)(after)), nil
}

// ClusterUpdate changes a cluster: what is given changes, the rest stays. A credential given (a token,
// a client certificate and key, or a vault item) replaces the one kept, which is never shown. A kept token goes only
// to the server it was given for: another one, or a weaker check of its certificate, needs the token again.
type ClusterUpdate struct {
	Server        *string            `json:"server,omitempty"`
	CA            *string            `json:"ca,omitempty"`
	Insecure      *bool              `json:"insecure_skip_tls_verify,omitempty"`
	TLSServerName *string            `json:"tls_server_name,omitempty"`
	Token         string             `json:"token,omitempty"`
	ClientCert    string             `json:"client_certificate,omitempty"`
	ClientKey     string             `json:"client_key,omitempty"`
	Impersonate   *bool              `json:"impersonate,omitempty"`
	Labels        *map[string]string `json:"labels,omitempty"`
	Groups        *[]string          `json:"groups,omitempty"`
	Critical      *bool              `json:"critical,omitempty"`
	Note          *string            `json:"note,omitempty"`
	IfVersion     int64              `json:"if_version,omitempty"`
	FromVault
}

// Pointing is c with where in points it: its API server, and what that one's certificate is checked against.
func (in ClusterUpdate) Pointing(c store.Cluster) store.Cluster {
	if in.Server != nil {
		c.Server = strings.TrimSpace(*in.Server)
	}
	if in.CA != nil {
		c.CA = strings.TrimSpace(*in.CA)
		if c.CA != "" && in.Insecure == nil {
			c.Insecure = false
		}
	}
	if in.Insecure != nil {
		c.Insecure = *in.Insecure
		if c.Insecure && in.CA == nil {
			c.CA = ""
		}
	}
	if in.TLSServerName != nil {
		c.TLSServerName = *in.TLSServerName
	}
	return c
}

// sendsElsewhere reports whether b, changed from a, would send the token a keeps to another server, or to one
// whose certificate is checked less or against something else. A client certificate's key is never sent.
func sendsElsewhere(a, b store.Cluster) bool {
	if len(a.Sealed) == 0 || a.Credential == store.CredentialClientCert {
		return false
	}
	checked := a.Insecure || !b.Insecure && a.CA == b.CA && a.TLSServerName == b.TLSServerName
	return !checked || !secrets.SameDestination(a.Server, b.Server)
}

// Update changes cluster name for who.
func (s *Service) Update(ctx context.Context, who sshgate.Actor, name string, in ClusterUpdate) (ClusterView, error) {
	cred, given, err := credentialOf(in.Token, in.ClientCert, in.ClientKey)
	if err != nil {
		return ClusterView{}, err
	}
	if err := in.check(who, given); err != nil {
		return ClusterView{}, err
	}
	if given {
		if err := checkCredential(cred); err != nil {
			return ClusterView{}, err
		}
	}
	if in.CA != nil {
		if err := checkCA(strings.TrimSpace(*in.CA)); err != nil {
			return ClusterView{}, err
		}
	}
	if in.Server != nil {
		if _, err := store.CheckClusterServer(strings.TrimSpace(*in.Server)); err != nil {
			return ClusterView{}, fmt.Errorf("%w: %w", ErrBadInput, err)
		}
	}
	var before, after store.Cluster
	save := func(cred credential, v vault.LinkValue) (_ store.Cluster, err error) {
		before, after, err = s.d.Store.UpdateCluster(name, in.IfVersion, who.Name, who.Via, func(c *store.Cluster) error {
			was := *c
			if v.Link != "" { // the item's credential goes to the server who links it was shown, or to the one they give here
				if err := v.Fits(placeOf(was)); err != nil {
					return err
				}
			}
			*c = in.Pointing(*c)
			if in.Server != nil {
				c.Local = cli(who)
				if localServer(c.Server) && !cli(who) && !s.d.LocalClusters {
					return fmt.Errorf("%w: %s is this host's own address or link; only beacon kube on the host puts a cluster there", ErrForbidden, c.Server)
				}
			}
			if in.Impersonate != nil {
				c.Impersonate = *in.Impersonate
			}
			if in.Labels != nil {
				c.Labels = *in.Labels
			}
			if in.Groups != nil {
				c.Groups = *in.Groups
			}
			if in.Critical != nil {
				c.Critical = *in.Critical
			}
			if in.Note != nil {
				c.Note = *in.Note
			}
			if cred.Kind != "" {
				return s.seal(c, cred, v.Link)
			}
			if sendsElsewhere(was, *c) {
				return fmt.Errorf("%w: "+secrets.GiveAgain, ErrBadInput, "the token")
			}
			return nil
		}, func(before, after *store.Cluster) error {
			if err := s.mayManage(who, before.Critical || after.Critical); err != nil || cli(who) {
				return err
			}
			p, ok := s.principal(who)
			if !ok {
				return ErrForbidden
			}
			if err := s.d.Store.Reach(p).MovesCluster(*before, *after); err != nil {
				return fmt.Errorf("%w: %w", ErrForbidden, err)
			}
			return nil
		}, store.Cause{Run: who.Run, Reason: who.Reason})
		if err != nil {
			after = store.Cluster{} // it is as it was
		}
		return after, storeError(err)
	}
	if in.Item != "" {
		was, ok := s.d.Store.Cluster(name)
		if !ok {
			return ClusterView{}, fmt.Errorf("%w called %q", ErrNoCluster, name)
		}
		if err := s.mayManage(who, was.Critical || in.Critical != nil && *in.Critical); err != nil { // before the vault is asked
			return ClusterView{}, err
		}
		err = s.link(ctx, who, name, in.FromVault, false, save)
	} else {
		_, err = save(cred, vault.LinkValue{})
	}
	if after.Name != "" { // stored, whatever the vault then said
		s.forget(name)
		s.d.Gate.Recheck() // those who reached it through its groups or labels may not now
		if before.Link != "" && after.Link == "" {
			s.unlinked(ctx, who, name)
		}
		what := []string{}
		if given {
			what = append(what, "credential")
		}
		if before.Server != after.Server {
			what = append(what, "server")
		}
		if len(what) > 0 {
			s.echo(ctx, i18n.T(s.lang(), "%s changed Kubernetes cluster %s: %s", who.Name, name, strings.Join(what, ", ")))
		}
	}
	if err != nil {
		return ClusterView{}, err
	}
	return s.view(after, false, s.links(in.As)(after)), nil
}

// Remove removes cluster name for who: what is open on it closes.
func (s *Service) Remove(ctx context.Context, who sshgate.Actor, name string) error {
	was, err := s.d.Store.DeleteCluster(name, who.Name, who.Via, func(before, _ *store.Cluster) error {
		return s.mayManage(who, before.Critical)
	}, store.Cause{Run: who.Run, Reason: who.Reason})
	if err != nil {
		return storeError(err)
	}
	s.forget(name)
	s.d.Gate.Recheck()
	if was.Link != "" {
		s.unlinked(ctx, who, name)
	}
	s.echo(ctx, i18n.T(s.lang(), "%s removed Kubernetes cluster %s", who.Name, name))
	return nil
}

// storeError gives the store's errors the package's.
func storeError(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNoCluster, err)
	case errors.Is(err, store.ErrExists):
		return fmt.Errorf("%w: %w", ErrExists, err)
	case errors.Is(err, store.ErrConflict):
		return ErrConflict
	case errors.Is(err, store.ErrBadCluster):
		return fmt.Errorf("%w: %w", ErrBadInput, err)
	}
	return err
}

func (s *Service) echo(ctx context.Context, text string) {
	if s.d.Gate != nil {
		s.d.Gate.Echo(ctx, text)
	}
}

func (s *Service) lang() i18n.Lang { return s.d.Gate.Language() }

// Recheck forgets the transports of clusters that changed, so that the next request takes the new
// settings; what is open is closed by the channel's Recheck.
func (s *Service) forget(name string) {
	s.mu.Lock()
	cc := s.conns[name]
	delete(s.conns, name)
	s.mu.Unlock()
	if cc != nil {
		cc.transport.CloseIdleConnections()
	}
}

// groupNames are the names of the groups of people username is in, for impersonation.
func (s *Service) groupNames(username string) []string {
	out := slices.Clone(s.d.Store.UserGroupsOf(username))
	slices.Sort(out)
	return out
}
