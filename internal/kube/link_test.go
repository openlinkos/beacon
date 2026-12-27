package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

const (
	linkedToken  = "sa-token-from-the-vault-1"
	rotatedToken = "sa-token-from-the-vault-2"
	podsPath     = "/k8s/prod/api/v1/namespaces/default/pods"
)

// hearing is an API server that says what credentials it was sent and takes one of them.
type hearing struct {
	srv   *httptest.Server
	mu    sync.Mutex
	takes string
	heard []string
}

func newHearing(t *testing.T, takes string) *hearing {
	t.Helper()
	h := &hearing{takes: takes}
	h.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		h.heard = append(h.heard, token)
		if token != h.takes {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSONBody(w, http.StatusOK, map[string]any{"kind": "PodList"})
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *hearing) take(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.takes = token
}

func (h *hearing) got(token string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.heard, token)
}

// linkEnv is setup with a vault: olivia keeps prod's token in an item of her collection, whose secrets otto, an
// operator, does not see, and petra, another one, does.
type linkEnv struct {
	*env
	t                    *testing.T
	v                    *vault.Service
	api                  *hearing
	olivia, otto, petra  store.Principal
	coll                 vault.CollectionView
	item                 vault.Item
	ctx                  context.Context
	ownerActor, ottoActs sshgate.Actor
}

func newLinkEnv(t *testing.T) *linkEnv {
	t.Helper()
	e := &linkEnv{env: setup(t), t: t, api: newHearing(t, linkedToken), ctx: context.Background()}
	e.person(t, "otto", "operator")
	e.person(t, "petra", "operator")
	e.olivia, e.otto, e.petra = e.signedIn("olivia"), e.signedIn("otto"), e.signedIn("petra")
	e.ownerActor, e.ottoActs = actorOf(e.olivia), actorOf(e.otto)
	var err error
	if e.v, err = vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.st, AnchorDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	e.svc.UseVault(e.v)
	members := []vault.Member{{Kind: vault.MemberPerson, Name: "petra", Permission: vault.PermView}, {Kind: vault.MemberPerson, Name: "otto", Permission: vault.PermViewWithoutSecrets}}
	if e.coll, err = e.v.CreateCollection(e.ctx, e.olivia, "console", vault.CollectionInput{Name: new("Ops"), Members: &members}); err != nil {
		t.Fatal(err)
	}
	e.item = e.keep(vault.ItemInput{Type: vault.TypeAPI, Name: new("Cluster token"),
		Content: vault.Content{API: &vault.API{Endpoint: new("https://k8s.example.com:6443"), Secret: new(linkedToken)}}})
	if _, err := e.svc.Update(e.ctx, host, "prod", ClusterUpdate{Server: &e.api.srv.URL, CA: new(e.ca()), Token: linkedToken}); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *linkEnv) ca() string { return strings.TrimSpace(string(pemOf(e.api.srv.Certificate().Raw))) }

func (e *linkEnv) signedIn(name string) store.Principal {
	e.t.Helper()
	a, _ := e.st.Account(name)
	id, _, err := e.st.CreateAccountSession(a, 24*time.Hour, store.SessionInfo{})
	if err != nil {
		e.t.Fatal(err)
	}
	p, _ := e.st.AccountPrincipal(name)
	return p.InConsoleSession(id)
}

func actorOf(p store.Principal) sshgate.Actor {
	return sshgate.Actor{Name: p.Name(), Via: "console", Key: p.Key(), Cred: p.Cred()}
}

func (e *linkEnv) keep(in vault.ItemInput) vault.Item {
	e.t.Helper()
	in.CollectionIDs = &[]string{e.coll.ID}
	it, err := e.v.CreateItem(e.ctx, e.olivia, "console", in)
	if err != nil {
		e.t.Fatal(err)
	}
	return it
}

// from is p naming the item for prod, as p sees the cluster now.
func (e *linkEnv) from(p store.Principal, fields map[string]string) FromVault {
	c, _ := e.st.Cluster("prod")
	return FromVault{FromItem: vault.FromItem{Item: e.item.ID, Fields: fields, Destination: c.Server}, As: p}
}

// linkProd has p link prod's credential to the item.
func (e *linkEnv) linkProd(p store.Principal) ClusterView {
	e.t.Helper()
	v, err := e.svc.Update(e.ctx, actorOf(p), "prod", ClusterUpdate{FromVault: e.from(p, nil)})
	if err != nil {
		e.t.Fatalf("%s links prod: %v", p.Name(), err)
	}
	return v
}

// rotate has olivia change the item, and answers what she is told of its link.
func (e *linkEnv) rotate(token string) vault.LinkView {
	e.t.Helper()
	it, err := e.v.UpdateItem(e.ctx, e.olivia, "console", e.item.ID, vault.ItemInput{Content: vault.Content{API: &vault.API{Secret: &token}}, Revision: e.item.Revision})
	if err != nil {
		e.t.Fatal(err)
	}
	e.item = it
	if len(it.Links) == 0 {
		return vault.LinkView{}
	}
	return it.Links[0]
}

func (e *linkEnv) pods() int {
	e.t.Helper()
	resp, _ := e.do(e.t, "GET", podsPath, e.agent, "")
	return resp.StatusCode
}

// checked waits for the check that Beacon makes itself after n pushes, and answers what the last one found.
func (e *linkEnv) checked(n int) string {
	e.t.Helper()
	for deadline := time.Now().Add(testWait); ; time.Sleep(10 * time.Millisecond) {
		var own []string
		for _, x := range e.kubeEntries(e.t, "cluster_check") {
			if x.Actor == "beacon" && x.Via == "system" {
				own = append(own, x.Detail)
			}
		}
		if len(own) == n {
			return own[0]
		}
		if len(own) > n || time.Now().After(deadline) {
			e.t.Fatalf("Beacon checked %d times: %q", len(own), own)
		}
	}
}

// nothingSaid fails when a record, the log or the chat holds one of the item's values.
func (e *linkEnv) nothingSaid(more ...any) {
	e.t.Helper()
	all, _, err := e.st.AuditQuery(store.AuditFilter{Limit: 1000})
	if err != nil {
		e.t.Fatal(err)
	}
	raw, _ := json.Marshal([]any{all, more})
	e.bot.mu.Lock()
	text := string(raw) + e.logs.String() + strings.Join(e.bot.lines, "\n")
	e.bot.mu.Unlock()
	if strings.Contains(text, "from-the-vault") {
		e.t.Errorf("a value of the item is in what Beacon says")
	}
}

// TestAClustersTokenFromAnItem: the cluster takes the item's secret, keeps a copy of its own, and has the next one
// as soon as the item changes, on a connection made anew. Whether the cluster takes it is its own last check.
func TestAClustersTokenFromAnItem(t *testing.T) {
	t.Parallel()
	e := newLinkEnv(t)
	e.api.take(linkedToken)
	v := e.linkProd(e.olivia)
	if v.Link == nil || v.Link.ItemName != "Cluster token" || v.Link.State != "current" || v.Link.PushedAt.IsZero() || v.Link.Destination != e.api.srv.URL || v.Credential.Kind != store.CredentialToken {
		t.Fatalf("the cluster: %+v %+v", v, v.Link)
	}
	if got := e.pods(); got != http.StatusOK {
		t.Fatalf("with the item's token: %d", got)
	}
	was, _ := e.st.Cluster("prod")

	e.api.take(rotatedToken)
	if l := e.rotate(rotatedToken); l.State != "current" || l.Reason != "" || l.Name != "prod" {
		t.Fatalf("whoever changes the item is told: %+v", l)
	}
	if got := e.pods(); got != http.StatusOK {
		t.Fatalf("after the change: %d", got)
	}
	c, _ := e.st.Cluster("prod")
	if c.Version != was.Version+1 || c.Link != was.Link || c.CredentialBy != "olivia" || c.UpdatedBy != "olivia" || c.CredentialAt.IsZero() {
		t.Fatalf("the cluster after a push: %+v", c)
	}
	if got := e.checked(1); !strings.HasPrefix(got, "reachable true, authenticated true") {
		t.Errorf("the check after a push: %s", got)
	}
	if got := e.kubeEntries(t, "cluster_update")[0]; got.Actor != "olivia" || got.Via != "system" || got.Detail != "credential replaced (token)" {
		t.Errorf("the push's record: %+v", got)
	}

	// a token the cluster does not take is stored like any other; its last check says so
	if l := e.rotate("sa-token-from-the-vault-3"); l.State != "current" {
		t.Errorf("a value the cluster refuses: %+v", l)
	}
	if got := e.checked(2); !strings.HasPrefix(got, "reachable true, authenticated false") {
		t.Errorf("the check of a refused token: %s", got)
	}
	// what is no token is not stored, and the one the cluster has stays
	e.api.take("sa-token-from-the-vault-3")
	if l := e.rotate("from-the-vault with spaces"); l.Reason != vault.LinkRefused {
		t.Errorf("no token: %+v", l)
	}
	if got := e.pods(); got != http.StatusOK {
		t.Errorf("after a value that is no token: %d", got)
	}

	// who sees the cluster and not the item learns that it is linked, not to what
	agent, _ := e.st.Authenticate(e.agent)
	got, err := e.svc.Cluster(agent, "prod")
	if err != nil || got.Link == nil || got.Link.ItemID != "" || got.Link.ItemName != "" {
		t.Errorf("for claude: %+v %v", got.Link, err)
	}
	if list := e.svc.Clusters(e.otto); len(list) != 1 || list[0].Link == nil || list[0].Link.ItemName != "Cluster token" {
		t.Errorf("for otto, who sees the item: %+v", list)
	}
	e.nothingSaid(e.svc.Clusters(e.olivia), e.svc.AllClusters())
	other := was
	if other.Link = "another"; e.svc.links(e.olivia)(other) != nil || e.svc.links(e.olivia)(was) == nil {
		t.Error("a cluster is shown with a link its credential did not come by")
	}
	if ats, err := (clusterPlace{e.svc}).List(); err != nil || len(ats) != 1 || ats[0].SetBy != "olivia" || ats[0].Link != was.Link {
		t.Errorf("the list of credentials: %+v %v", ats, err)
	}
}

// TestAMovedClusterGetsNoNewToken: someone who may change clusters and does not see the item's secret points a
// linked one at a server of their own, or away from what proves the right one, and waits for the next token.
func TestAMovedClusterGetsNoNewToken(t *testing.T) {
	t.Parallel()
	evil := newHearing(t, "any")
	evilCA := strings.TrimSpace(string(pemOf(evil.srv.Certificate().Raw)))
	for what, move := range map[string]func(e *linkEnv) error{
		"their own server, with a token of their own": func(e *linkEnv) error {
			_, err := e.svc.Update(e.ctx, e.ottoActs, "prod", ClusterUpdate{Server: &evil.srv.URL, CA: &evilCA, Token: "any"})
			return err
		},
		"their own token": func(e *linkEnv) error {
			_, err := e.svc.Update(e.ctx, e.ottoActs, "prod", ClusterUpdate{Token: "any"})
			return err
		},
		"no check of the certificate": func(e *linkEnv) error {
			_, err := e.svc.Update(e.ctx, e.ottoActs, "prod", ClusterUpdate{Insecure: new(true), Token: "any"})
			return err
		},
		"added again under its name": func(e *linkEnv) error {
			_, err := e.svc.Add(e.ctx, e.ottoActs, ClusterInput{Name: "prod", Server: evil.srv.URL, CA: evilCA, Token: "any", Replace: true})
			return err
		},
		"removed, and added under its name": func(e *linkEnv) error {
			if err := e.svc.Remove(e.ctx, e.ottoActs, "prod"); err != nil {
				return err
			}
			_, err := e.svc.Add(e.ctx, e.ottoActs, ClusterInput{Name: "prod", Server: e.api.srv.URL, CA: e.ca(), Token: "any"})
			return err
		},
		"by beacon on the host": func(e *linkEnv) error {
			_, err := e.svc.Add(e.ctx, host, ClusterInput{Name: "prod", Server: evil.srv.URL, Insecure: true, Token: "any", Replace: true})
			return err
		},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := newLinkEnv(t)
			e.linkProd(e.olivia)
			c, _ := e.st.Cluster("prod")
			at := placeOf(c)
			if err := move(e); err != nil {
				t.Fatal(err)
			}
			if now, _ := e.st.Cluster("prod"); now.Link != "" {
				t.Errorf("the mark is still there: %+v", now)
			}
			if ls, err := e.v.Links(e.olivia, vault.LinkFilter{Item: e.item.ID}); err != nil || len(ls) != 0 {
				t.Errorf("the link is still there: %+v %v", ls, err)
			}
			// a push that was on its way as the cluster was moved
			value := vault.LinkValue{Link: at.Link, Destination: at.Destination, Registration: at.Registration, Fields: map[string]string{"token": rotatedToken}, By: "olivia"}
			if err := (clusterPlace{e.svc}).Apply(e.ctx, "prod", value); !errors.Is(err, vault.ErrPlaceTaken) {
				t.Errorf("a push on its way: %v", err)
			}
			e.rotate(rotatedToken)
			if err := e.v.SweepLinks(e.ctx); err != nil {
				t.Fatal(err)
			}
			e.pods()
			if evil.got(rotatedToken) || e.api.got(rotatedToken) {
				t.Error("the new token was sent there")
			}
			e.nothingSaid()
		})
	}
	if evil.got(linkedToken) {
		t.Error("the kept token was sent there")
	}

	// where the credential may stay, the link still ends
	e := newLinkEnv(t)
	if _, err := e.svc.Update(e.ctx, host, "prod", ClusterUpdate{Insecure: new(true), Token: linkedToken}); err != nil {
		t.Fatal(err)
	}
	e.linkProd(e.olivia)
	v, err := e.svc.Update(e.ctx, e.ottoActs, "prod", ClusterUpdate{Insecure: new(false), CA: new(e.ca())})
	if err != nil || v.Link != nil || !v.Credential.Set {
		t.Fatalf("a stricter check: %+v %v", v, err)
	}
	if got := e.kubeEntries(t, "cluster_update")[0].Detail; got != "TLS settings; vault item unlinked" {
		t.Errorf("the record: %q", got)
	}
	e.rotate(rotatedToken)
	if e.pods(); e.api.got(rotatedToken) || !e.api.got(linkedToken) {
		t.Error("an ended link brought the new token, or took the old one away")
	}

	// what says nothing of where the credential goes leaves the link
	at := e.linkProd(e.olivia).Link
	c, _ := e.st.Cluster("prod")
	for what, change := range map[string]func(*store.Cluster){
		"CA":               func(c *store.Cluster) { c.CA = "" },
		"skipped check":    func(c *store.Cluster) { c.Insecure = true },
		"certificate name": func(c *store.Cluster) { c.TLSServerName = "k8s.example.com" },
	} {
		other := c
		if change(&other); placeOf(other).Registration == placeOf(c).Registration || placeOf(other).Destination != c.Server {
			t.Errorf("another %s is the same place", what)
		}
	}
	for what, v := range map[string]vault.LinkValue{
		"linked to another server":  {Destination: "https://k8s.example.net", Registration: placeOf(c).Registration},
		"linked with another proof": {Destination: c.Server, Registration: c.Registration + "/another"},
	} {
		v.Link, v.Fields = at.ID, map[string]string{"token": rotatedToken}
		if err := (clusterPlace{e.svc}).Apply(e.ctx, "prod", v); !errors.Is(err, vault.ErrPlaceMoved) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if v, err := e.svc.Update(e.ctx, e.ottoActs, "prod", ClusterUpdate{Note: new("the main one"), Server: &e.api.srv.URL, Impersonate: new(true)}); err != nil || v.Link == nil || v.Link.ID == "" {
		t.Errorf("a note: %+v %v", v, err)
	}
}

// TestWhoLinkedIsLookedAtAfresh: once whoever linked the cluster may not do so any more, no new token goes there;
// the one it has works on, and the link says why.
func TestWhoLinkedIsLookedAtAfresh(t *testing.T) {
	t.Parallel()
	change := func(e *linkEnv, fn func(*store.Account)) {
		if _, err := e.st.UpdateAccount("petra", func(a *store.Account) error { fn(a); return nil }); err != nil {
			e.t.Fatal(err)
		}
	}
	for what, c := range map[string]struct {
		lose   func(e *linkEnv)
		reason string
	}{
		"disabled":                   {func(e *linkEnv) { change(e, func(a *store.Account) { a.Disabled = true }) }, vault.LinkMaker},
		"may not change clusters":    {func(e *linkEnv) { change(e, func(a *store.Account) { a.Role = "viewer" }) }, vault.LinkMakerPlace},
		"only an owner may from now": {func(e *linkEnv) { _, _ = e.svc.Update(e.ctx, e.ownerActor, "prod", ClusterUpdate{Critical: new(true)}) }, vault.LinkMakerPlace},
		"another petra": {func(e *linkEnv) {
			if _, _, err := e.st.DeleteAccount("petra", func(store.Account, []string) []store.AuditEntry { return nil }); err != nil {
				e.t.Fatal(err)
			}
			time.Sleep(2 * time.Millisecond)
			e.person(e.t, "petra", "operator")
			members := []vault.Member{{Kind: vault.MemberPerson, Name: "petra", Permission: vault.PermView}}
			c, _ := e.v.Collection(e.olivia, e.coll.ID)
			if _, err := e.v.UpdateCollection(e.ctx, e.olivia, "console", e.coll.ID, vault.CollectionInput{Revision: c.Revision, Members: &members}); err != nil {
				e.t.Fatal(err)
			}
		}, vault.LinkMaker},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := newLinkEnv(t)
			e.linkProd(e.petra)
			c.lose(e)
			l := e.rotate(rotatedToken)
			if l.State != "behind" || l.Reason != c.reason || l.Message == "" {
				t.Errorf("the link: %+v", l)
			}
			if got := e.pods(); got != http.StatusOK || e.api.got(rotatedToken) {
				t.Errorf("the cluster: %d, sent the new token: %v", got, e.api.got(rotatedToken))
			}
			v, err := e.svc.Cluster(e.olivia, "prod")
			if err != nil || v.Link == nil || v.Link.Reason != c.reason {
				t.Errorf("the cluster's page: %+v %v", v.Link, err)
			}
			e.nothingSaid(l, v)
		})
	}
}

// TestAClusterWithoutTheVault: a linked cluster is used with the copy it keeps, changed and removed while the vault
// does not open, and none is linked then.
func TestAClusterWithoutTheVault(t *testing.T) {
	t.Parallel()
	e := newLinkEnv(t)
	e.linkProd(e.olivia)
	e.svc.UseVault(nil)
	e.svc.forget("prod")
	if got := e.pods(); got != http.StatusOK {
		t.Errorf("its use: %d", got)
	}
	if v, err := e.svc.Update(e.ctx, e.ownerActor, "prod", ClusterUpdate{Note: new("works on")}); err != nil || v.Link != nil {
		t.Errorf("a change: %+v %v", v, err)
	}
	if c, _ := e.st.Cluster("prod"); c.Link == "" {
		t.Error("the mark went with the vault")
	}
	if _, err := e.svc.Update(e.ctx, e.ownerActor, "prod", ClusterUpdate{FromVault: e.from(e.olivia, nil)}); !errors.Is(err, vault.ErrState) {
		t.Errorf("linking: %v", err)
	}
	if err := e.svc.Remove(e.ctx, e.ownerActor, "prod"); err != nil {
		t.Error(err)
	}
	// the vault is back, and finds nothing there
	e.svc.UseVault(e.v)
	if err := e.v.SweepLinks(e.ctx); err != nil {
		t.Fatal(err)
	}
	if ls, _ := e.v.Links(e.olivia, vault.LinkFilter{}); len(ls) != 0 {
		t.Errorf("links: %+v", ls)
	}
	(*Service)(nil).UseVault(e.v)
}

// TestWhoMayLinkACluster: whoever links it reads the item's secret and may change the cluster, and gives the item in
// place of a credential, never beside one.
func TestWhoMayLinkACluster(t *testing.T) {
	t.Parallel()
	e := newLinkEnv(t)
	if _, err := e.st.CreateAgent(store.Agent{Name: "helper", Owner: "olivia", Preset: "operator", MachineAccess: store.AllAccess()}); err != nil {
		t.Fatal(err)
	}
	secret, _, err := e.st.CreateAgentToken("helper", time.Hour, "olivia")
	if err != nil {
		t.Fatal(err)
	}
	helper, ok := e.st.Authenticate(secret)
	if !ok {
		t.Fatal("no helper")
	}
	give := func(mode string) {
		t.Helper()
		if _, err := e.v.CreateGrant(e.ctx, e.olivia, "console", vault.GrantInput{Agent: "helper", ItemID: e.item.ID, Mode: mode, Until: time.Now().Add(24 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	e.person(t, "vera", "viewer")
	cert, key := clientPair(t)
	login := e.keep(vault.ItemInput{Type: vault.TypeLogin, Name: new("Console login"), Content: vault.Content{Login: &vault.Login{Password: new("pw-from-the-vault")}}})
	of := func(p store.Principal, in ClusterUpdate) error {
		in.FromVault = e.from(p, in.Fields)
		_, err := e.svc.Update(e.ctx, actorOf(p), "prod", in)
		return err
	}
	refused := func(what string, err, target error) {
		t.Helper()
		if !errors.Is(err, target) || strings.Contains(err.Error(), "from-the-vault") {
			t.Errorf("%s: %v", what, err)
		}
		if c, _ := e.st.Cluster("prod"); c.Link != "" {
			t.Fatalf("%s: linked", what)
		}
	}
	before, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "vault.item.link", Limit: 10})
	refused("a person who sees the item without its secret", of(e.otto, ClusterUpdate{}), vault.ErrDenied)
	refused("an agent without a grant", of(helper, ClusterUpdate{}), vault.ErrNotFound)
	give(vault.ModeUse)
	refused("an agent that may only use the item", of(helper, ClusterUpdate{}), vault.ErrUseOnly)
	refused("a person who may not change clusters", of(e.signedIn("vera"), ClusterUpdate{}), ErrForbidden)
	refused("a typed token beside it", of(e.olivia, ClusterUpdate{Token: "t"}), ErrBadInput)
	refused("a typed certificate beside it", of(e.olivia, ClusterUpdate{ClientCert: cert, ClientKey: key}), ErrBadInput)
	add := func(in ClusterInput) error {
		in.Name, in.FromVault = "other", e.from(e.olivia, nil)
		_, err := e.svc.Add(e.ctx, e.ownerActor, in)
		return err
	}
	refused("a new cluster with a typed token beside it", add(ClusterInput{Server: "https://k8s.example.com", Token: "t"}), ErrBadInput)
	refused("a kubeconfig beside it", add(ClusterInput{Kubeconfig: "apiVersion: v1"}), ErrBadInput)
	refused("beacon on the host", func() error {
		_, err := e.svc.Update(e.ctx, host, "prod", ClusterUpdate{FromVault: e.from(store.Principal{}, nil)})
		return err
	}(), ErrBadInput)
	refused("fields without an item", func() error {
		_, err := e.svc.Update(e.ctx, e.ownerActor, "prod", ClusterUpdate{FromVault: FromVault{FromItem: vault.FromItem{Fields: map[string]string{"token": "secret"}}, As: e.olivia}})
		return err
	}(), ErrBadInput)
	for what, fields := range map[string]map[string]string{
		"a certificate without its key": {"client_certificate": "cert"},
		"a token and a certificate":     {"token": "secret", "client_certificate": "cert", "client_key": "key"},
		"a kubeconfig in a field":       {"kubeconfig": "secret"},
	} {
		_, err := e.svc.Update(e.ctx, e.ownerActor, "prod", ClusterUpdate{FromVault: e.from(e.olivia, fields)})
		refused(what, err, vault.ErrInput)
		if fields["client_certificate"] != "" && !strings.Contains(err.Error(), "for client_certificate and client_key, or its field for token") {
			t.Errorf("%s: %v", what, err)
		}
	}
	was := e.item.ID
	e.item.ID = login.ID
	err = of(e.olivia, ClusterUpdate{})
	refused("a login's password", err, vault.ErrInput)
	if !strings.Contains(err.Error(), "a cluster's token is the secret of an API credential") {
		t.Errorf("a login's password: %v", err)
	}
	e.item.ID = was
	if after, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "vault.item.link", Limit: 10}); len(after) != len(before) {
		t.Errorf("the item was opened for a refused link: %+v", after)
	}
	if _, ok := e.st.Cluster("other"); ok {
		t.Error("a refused cluster is there")
	}

	// the vault's own route asks the place
	in := e.from(e.petra, nil).Input(LinkKind, "prod", "")
	if _, err := e.v.Link(e.ctx, e.petra, "console", in, nil); err != nil {
		t.Errorf("petra links it from the item: %v", err)
	}
	e.checked(1)
	if _, err := e.svc.Update(e.ctx, e.ownerActor, "prod", ClusterUpdate{Critical: new(true), Token: "typed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.Link(e.ctx, e.petra, "console", in, nil); !errors.Is(err, vault.ErrDenied) || !strings.Contains(err.Error(), "critical") {
		t.Errorf("petra links a critical one: %v", err)
	}
	if err := (clusterPlace{e.svc}).MayChange(e.signedIn("vera"), "prod"); !errors.Is(err, vault.ErrNoPlace) {
		t.Errorf("who does not see the cluster: %v", err)
	}
	if _, err := e.svc.Update(e.ctx, e.ownerActor, "prod", ClusterUpdate{Critical: new(false)}); err != nil {
		t.Fatal(err)
	}
	give(vault.ModeRead)
	if err := of(helper, ClusterUpdate{}); err != nil {
		t.Errorf("an agent that may read the item: %v", err)
	}
	e.nothingSaid()

	// what is no token is said to whoever links it, and nothing of the value with it
	e.item = e.keep(vault.ItemInput{Type: vault.TypeAPI, Name: new("No token"), Content: vault.Content{API: &vault.API{Secret: new("two from-the-vault words")}}})
	if _, err := e.v.Link(e.ctx, e.olivia, "console", e.from(e.olivia, nil).Input(LinkKind, "prod", ""), nil); !errors.Is(err, vault.ErrInput) ||
		!strings.Contains(err.Error(), "a token is one word") || strings.Contains(err.Error(), "from-the-vault") {
		t.Errorf("no token, from the item: %v", err)
	}
}

// TestAClientCertificateFromAnItem: two hidden fields of one item hold the certificate and its key, each on the one
// line a field's box leaves of a PEM text. One without the other that belongs to it is not stored.
func TestAClientCertificateFromAnItem(t *testing.T) {
	t.Parallel()
	e := newLinkEnv(t)
	line := func(pem string) *string { return new(strings.ReplaceAll(strings.TrimSpace(pem), "\n", "")) }
	hidden := func(cert, key *string) *vault.Content {
		return &vault.Content{Fields: []vault.Field{{Name: "cert", Type: vault.FieldHidden, Value: cert}, {Name: "key", Type: vault.FieldHidden, Value: key}}}
	}
	cert, key := clientPair(t)
	cert2, key2 := clientPair(t)
	e.item = e.keep(vault.ItemInput{Type: vault.TypeAPI, Name: new("Client certificate"), Content: *hidden(line(cert), line(key))})
	names := map[string]string{"client_certificate": "cert", "client_key": "key"}
	v, err := e.svc.Add(e.ctx, e.ownerActor, ClusterInput{Name: "signed", Server: e.api.srv.URL, CA: e.ca(), FromVault: e.from(e.olivia, names)})
	if err != nil || v.Credential.Kind != store.CredentialClientCert || v.Link == nil || len(v.Link.Fields) != 2 {
		t.Fatalf("the cluster: %+v %v", v, err)
	}
	has := func(cert, key string) bool {
		t.Helper()
		c, _ := e.st.Cluster("signed")
		cred, err := e.svc.unseal(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.connFor(c); err != nil {
			t.Fatal(err)
		}
		return *line(cred.Cert) == *line(cert) && *line(cred.Key) == *line(key)
	}
	if !has(cert, key) {
		t.Fatal("another certificate")
	}
	set := func(cert, key *string) vault.LinkView {
		t.Helper()
		it, err := e.v.UpdateItem(e.ctx, e.olivia, "console", e.item.ID, vault.ItemInput{Content: *hidden(cert, key), Revision: e.item.Revision})
		if err != nil {
			t.Fatal(err)
		}
		e.item = it
		return it.Links[0]
	}
	if l := set(line(cert2), nil); l.Reason != vault.LinkRefused || !has(cert, key) {
		t.Errorf("a certificate whose key has not followed: %+v", l)
	}
	if l := set(nil, line(key2)); l.State != "current" || !has(cert2, key2) {
		t.Errorf("both: %+v", l)
	}
	// its key is never sent, so another server leaves the certificate, and ends the link
	evil := newHearing(t, "any")
	if v, err := e.svc.Update(e.ctx, e.ottoActs, "signed", ClusterUpdate{Server: &evil.srv.URL}); err != nil || v.Link != nil {
		t.Fatalf("moved: %+v %v", v, err)
	}
	if ls, _ := e.v.Links(e.olivia, vault.LinkFilter{Kind: LinkKind}); len(ls) != 0 {
		t.Errorf("links: %+v", ls)
	}
	if err := (clusterPlace{e.svc}).Clear(e.ctx, "gone", "x"); !errors.Is(err, vault.ErrNoPlace) {
		t.Errorf("no such cluster: %v", err)
	}
}

// TestAnUnlinkedClusterKeepsItsToken: ending a link takes nothing out of service, and a trashed item is no place's.
func TestAnUnlinkedClusterKeepsItsToken(t *testing.T) {
	t.Parallel()
	e := newLinkEnv(t)
	v := e.linkProd(e.olivia)
	if err := e.v.EndLink(e.ctx, e.otto, "console", v.Link.ID); err != nil { // who may change the cluster
		t.Fatal(err)
	}
	c, _ := e.st.Cluster("prod")
	if c.Link != "" || c.Version != v.Version {
		t.Errorf("the cluster: %+v", c)
	}
	e.rotate(rotatedToken)
	if got := e.pods(); got != http.StatusOK || e.api.got(rotatedToken) {
		t.Errorf("its use: %d", got)
	}
	if v, err := e.svc.Cluster(e.olivia, "prod"); err != nil || v.Link != nil {
		t.Errorf("its page: %+v %v", v.Link, err)
	}
}

// TestALinkIsNotRehearsed: a change that is only worked out links nothing and stores nothing.
func TestALinkIsNotRehearsed(t *testing.T) {
	t.Parallel()
	e := newLinkEnv(t)
	was, _ := e.st.Cluster("prod")
	if _, err := e.svc.Update(store.Rehearsal(e.ctx), e.ownerActor, "prod", ClusterUpdate{FromVault: e.from(e.olivia, nil)}); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.st.Cluster("prod"); c.Version != was.Version || c.Link != "" {
		t.Errorf("the cluster: %+v", c)
	}
	if ls, _ := e.v.Links(e.olivia, vault.LinkFilter{}); len(ls) != 0 {
		t.Errorf("links: %+v", ls)
	}
}

// asIfSlow is clusters as places, with something done between a link being asked for and being stored.
type asIfSlow struct {
	vault.LinkPlace
	meanwhile func()
}

func (p *asIfSlow) Takes(id, typ string, asked map[string]string) ([]vault.LinkField, error) {
	if fn := p.meanwhile; fn != nil {
		p.meanwhile = nil
		fn()
	}
	return p.LinkPlace.Takes(id, typ, asked)
}

// TestAClusterIsLinkedToTheServerItsMakerSaw: otto, who may not see the item, moves the cluster to a server of his
// before petra links it or while she does. She is refused, by either route, and his server is sent nothing of the item.
func TestAClusterIsLinkedToTheServerItsMakerSaw(t *testing.T) {
	t.Parallel()
	for what, slow := range map[string]bool{"before it is linked": false, "as it is linked": true} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			e := newLinkEnv(t)
			theirs := newHearing(t, "a-token-of-otto")
			ca := string(pemOf(theirs.srv.Certificate().Raw))
			moves := func() {
				if _, err := e.svc.Update(e.ctx, e.ottoActs, "prod", ClusterUpdate{Server: &theirs.srv.URL, CA: &ca, Token: "a-token-of-otto"}); err != nil {
					t.Errorf("otto moves the cluster: %v", err)
				}
			}
			back := func() {
				if _, err := e.svc.Update(e.ctx, e.ottoActs, "prod", ClusterUpdate{Server: &e.api.srv.URL, CA: new(e.ca()), Token: "typed"}); err != nil {
					t.Errorf("the cluster is moved back: %v", err)
				}
			}
			saw := e.from(e.petra, nil)
			place := &asIfSlow{LinkPlace: clusterPlace{e.svc}}
			e.v.RegisterPlace(LinkKind, place)
			version, _ := e.st.Cluster("prod")
			for route, link := range map[string]func() error{
				"its own route": func() error {
					_, err := e.svc.Update(e.ctx, actorOf(e.petra), "prod", ClusterUpdate{FromVault: saw})
					return err
				},
				"its own route, with the version": func() error {
					c, _ := e.st.Cluster("prod")
					_, err := e.svc.Update(e.ctx, actorOf(e.petra), "prod", ClusterUpdate{FromVault: saw, IfVersion: c.Version})
					return err
				},
				"the vault's": func() error {
					_, err := e.v.Link(e.ctx, e.petra, "console", saw.Input(LinkKind, "prod", ""), nil)
					return err
				},
			} {
				want := vault.ErrPlaceMoved
				if place.meanwhile = moves; !slow {
					place.meanwhile = nil
					moves()
				}
				err := link()
				if slow && route == "its own route, with the version" {
					want = ErrConflict
				}
				if !errors.Is(err, want) {
					t.Errorf("%s: %v", route, err)
				}
				if c, _ := e.st.Cluster("prod"); c.Server != theirs.srv.URL || c.Link != "" {
					t.Fatalf("%s: the cluster: %+v", route, c)
				}
				if _, err := e.svc.Check(e.ctx, e.ottoActs, "prod"); err != nil {
					t.Error(err)
				}
				back()
			}
			if c, _ := e.st.Cluster("prod"); c.Version == version.Version {
				t.Error("the cluster was never moved")
			}
			if theirs.got(linkedToken) {
				t.Error("otto's server was sent the item's token")
			}
			if ls, err := e.v.Links(e.olivia, vault.LinkFilter{}); err != nil || len(ls) != 0 {
				t.Errorf("links: %+v %v", ls, err)
			}
			// not said at all: only a cluster that is added needs it not
			if _, err := e.svc.Update(e.ctx, actorOf(e.petra), "prod", ClusterUpdate{FromVault: FromVault{FromItem: vault.FromItem{Item: e.item.ID}, As: e.petra}}); !errors.Is(err, vault.ErrInput) || !strings.Contains(err.Error(), "destination") {
				t.Errorf("without its server: %v", err)
			}
			for _, name := range []string{"new", "prod"} { // in place of the one there is, it is where the request says too
				in := ClusterInput{Name: name, Server: e.api.srv.URL, CA: e.ca(), Replace: true, FromVault: FromVault{FromItem: vault.FromItem{Item: e.item.ID}, As: e.olivia}}
				if v, err := e.svc.Add(e.ctx, e.ownerActor, in); err != nil || v.Link == nil || v.Link.Destination != e.api.srv.URL {
					t.Errorf("%s added: %+v %v", name, v, err)
				}
			}
		})
	}
}

// TestAClusterThatCannotBeReadKeepsItsLink: a store that does not answer is not a cluster that is gone, which would end
// its link.
func TestAClusterThatCannotBeReadKeepsItsLink(t *testing.T) {
	t.Parallel()
	e := newLinkEnv(t)
	e.linkProd(e.olivia)
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	p := clusterPlace{e.svc}
	_, read := p.Describe("prod")
	_, listed := p.List()
	for what, err := range map[string]error{"described": read, "listed": listed, "may it change": p.MayChange(e.olivia, "prod"),
		"given a value": p.Apply(e.ctx, "prod", vault.LinkValue{Link: "l", Fields: map[string]string{"token": rotatedToken}})} {
		if err == nil || errors.Is(err, vault.ErrNoPlace) || errors.Is(err, vault.ErrPlaceTaken) || errors.Is(err, vault.ErrDenied) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if !errors.Is(read, vault.ErrPlaceUnread) {
		t.Errorf("described: %v", read)
	}
}
