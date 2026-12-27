package kube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// A cluster's credential may come from an item of the vault in place of a typed one: its token from an API
// credential's secret, or its client certificate and key from two fields of one item. The cluster keeps a sealed copy
// with the link's mark (store.Cluster.Link), and the vault gives it the item's value again after each change
// (vault/links.go). The mark goes when a credential is typed, when the cluster is added again, and when the API server
// or what proves it changes (its CA, the name in its certificate, whether that is checked), each in the transaction
// that changes the cluster.

// LinkKind is what the vault's links call a cluster.
const LinkKind = "cluster"

// The parts of a cluster's credential, as its routes and vault_fields name them.
const (
	partToken = "token"
	partCert  = "client_certificate"
	partKey   = "client_key"
)

// FromVault is the item a cluster takes its credential from in place of a typed one, and who says so: the principal
// as they came, since the vault looks at the very session or token.
type FromVault struct {
	vault.FromItem
	As store.Principal `json:"-"`
}

// check refuses an item beside a credential that is typed.
func (f FromVault) check(who sshgate.Actor, typed bool) error {
	switch {
	case f.Item == "" && f.Set():
		return fmt.Errorf("%w: vault_fields and destination go with vault_item", ErrBadInput)
	case f.Item == "":
		return nil
	case typed:
		return fmt.Errorf("%w: give a credential or a vault item, not both", ErrBadInput)
	case cli(who):
		return fmt.Errorf("%w: a cluster is linked to a vault item in the console or over the API, by someone who may read the item", ErrBadInput)
	}
	return nil
}

// UseVault registers clusters with the vault, so that their credentials may come from its items. It is called before
// Beacon serves anyone, with a nil vault too.
func (s *Service) UseVault(v *vault.Service) {
	if s == nil {
		return
	}
	s.vault = v
	v.RegisterPlace(LinkKind, clusterPlace{s})
}

// link has save store cluster name with the credential the item holds, and the value v of the link that is made: its
// mark, and for a cluster that is there where its credential went as who was shown it. One that is added goes where the
// request itself says.
func (s *Service) link(ctx context.Context, who sshgate.Actor, name string, in FromVault, added bool, save func(cred credential, v vault.LinkValue) (store.Cluster, error)) error {
	link := in.Input(LinkKind, name, name)
	link.New = added
	_, err := s.vault.Link(ctx, in.As, who.Via, link, func(ctx context.Context, v vault.LinkValue) (vault.At, error) {
		cred, err := linkedCredential(v)
		if err != nil || store.Rehearsing(ctx) {
			return vault.At{}, err
		}
		c, err := save(cred, v)
		return placeOf(c), err
	})
	return err
}

// unlinked tells the vault that who changed cluster name, whose link may have ended with that.
func (s *Service) unlinked(ctx context.Context, who sshgate.Actor, name string) {
	p, ok := s.principal(who)
	if !ok { // beacon on the host
		p = store.Principal{User: who.Name}
	}
	s.vault.LinkEnded(ctx, p, who.Via, LinkKind, name)
}

// links answers the link a cluster's credential came by, as p sees it. The vault is asked once, and only for a
// cluster that has one.
func (s *Service) links(p store.Principal) func(store.Cluster) *vault.LinkView {
	all := sync.OnceValue(func() map[string]vault.LinkView { return s.vault.PlaceLinks(p, LinkKind) })
	return func(c store.Cluster) *vault.LinkView {
		if c.Link == "" {
			return nil
		}
		if l, ok := all()[c.Name]; ok && l.ID == c.Link {
			return &l
		}
		return nil
	}
}

// linkedCredential is the credential an item's values make.
func linkedCredential(v vault.LinkValue) (credential, error) {
	cred, given, err := credentialOf(v.Fields[partToken], onLines(v.Fields[partCert]), onLines(v.Fields[partKey]))
	switch {
	case err != nil:
		return credential{}, err
	case !given:
		return credential{}, fmt.Errorf("%w: the item's field is empty", ErrBadInput)
	}
	return cred, checkCredential(cred)
}

var pemBlock = regexp.MustCompile(`-----BEGIN ([A-Z0-9 ]+)-----([A-Za-z0-9+/=\s]+)-----END ([A-Z0-9 ]+)-----`)

// onLines puts the lines back into a PEM text that was pasted into an item's field, which keeps one line.
func onLines(text string) string {
	return pemBlock.ReplaceAllStringFunc(text, func(block string) string {
		m := pemBlock.FindStringSubmatch(block)
		return "-----BEGIN " + m[1] + "-----\n" + strings.Join(strings.Fields(m[2]), "") + "\n-----END " + m[3] + "-----\n"
	})
}

// clusterPlace is clusters as the vault gives their credentials to them (vault.LinkPlace). A place's id is the
// cluster's name, whose registration differs once a cluster is added again.
type clusterPlace struct{ s *Service }

// placeOf is c as a place: its credential goes to its API server, which proves itself as c's settings say.
func placeOf(c store.Cluster) vault.At {
	proof, _ := json.Marshal([]any{c.CA, c.Insecure, c.TLSServerName})
	sum := sha256.Sum256(proof)
	return vault.At{ID: c.Name, Name: c.Name, Destination: c.Server, Registration: c.Registration + "/" + hex.EncodeToString(sum[:]),
		Version: c.Version, Link: c.Link, SetBy: c.CredentialBy, SetAt: c.CredentialAt}
}

// placeError is a store's error for the vault.
func placeError(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return vault.ErrNoPlace
	}
	return err
}

func (p clusterPlace) Describe(id string) (vault.At, error) {
	c, err := p.s.d.Store.FindCluster(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return vault.At{}, vault.ErrNoPlace
	case err != nil:
		return vault.At{}, vault.Unread(err)
	}
	return placeOf(c), nil
}

func (p clusterPlace) List() ([]vault.At, error) {
	all, err := p.s.d.Store.FindClusters()
	if err != nil {
		return nil, err
	}
	out := []vault.At{}
	for _, c := range all {
		if len(c.Sealed) > 0 {
			out = append(out, placeOf(c))
		}
	}
	return out, nil
}

func (clusterPlace) Takes(_, itemType string, asked map[string]string) ([]vault.LinkField, error) {
	_, token := asked[partToken]
	_, cert := asked[partCert]
	_, key := asked[partKey]
	switch {
	case (cert || key) && (token || !cert || !key):
		return nil, vault.InvalidLink("vault_fields names the item's fields for client_certificate and client_key, or its field for token")
	case cert:
		return vault.LinkFields(asked, vault.LinkField{To: partCert, Sealed: true}, vault.LinkField{To: partKey, Sealed: true})
	case !token && itemType != vault.TypeAPI:
		return nil, vault.InvalidLink("a cluster's token is the secret of an API credential; for another item, name its fields for client_certificate and client_key in vault_fields")
	}
	return vault.LinkFields(asked, vault.LinkField{To: partToken, From: "secret", Sealed: true})
}

func (p clusterPlace) MayChange(who store.Principal, id string) error {
	c, err := p.s.d.Store.FindCluster(id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return vault.ErrNoPlace
	case err != nil:
		return vault.Unread(err)
	case !sees(who, c):
		return vault.ErrNoPlace
	}
	if err := manages(who, c.Critical); err != nil {
		return vault.Refusal{Kind: vault.ErrDenied, Text: err.Error()}
	}
	return nil
}

// Apply stores the credential and lets go of the connection made with the one before. Whether the cluster takes it is
// for the check that then runs, as one made from its page does.
func (p clusterPlace) Apply(ctx context.Context, id string, v vault.LinkValue) error {
	cred, err := linkedCredential(v)
	if err != nil {
		return vault.InvalidLink(strings.TrimPrefix(err.Error(), ErrBadInput.Error()+": "))
	}
	_, after, err := p.s.d.Store.UpdateCluster(id, 0, v.By, beaconItself.Via, func(c *store.Cluster) error {
		if err := errors.Join(ctx.Err(), v.Fits(placeOf(*c))); err != nil {
			return err
		}
		return p.s.seal(c, cred, v.Link)
	}, nil)
	if err != nil {
		return placeError(err)
	}
	p.s.forget(id)
	go p.s.check(context.WithoutCancel(ctx), beaconItself, after)
	return nil
}

func (p clusterPlace) Clear(_ context.Context, id, link string) error {
	return placeError(p.s.d.Store.UnlinkCluster(id, link))
}

// beaconItself is who the records name for what nobody asked for.
var beaconItself = sshgate.Actor{Name: "beacon", Via: "system"}
