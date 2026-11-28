package secrets

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/signedhead"
	"github.com/openlinkos/beacon/internal/store"
)

func credentialClient(roots *x509.CertPool) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:         (&net.Dialer{Timeout: 4 * time.Second}).DialContext,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			TLSHandshakeTimeout: 4 * time.Second,
			IdleConnTimeout:     30 * time.Second,
			MaxIdleConns:        8,
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       8 * time.Second,
	}
}

type Result struct {
	Status int `json:"status"`
}

// Use sends one fixed HTTPS request using an API credential. An audit record is committed before
// the value is unsealed, and no upstream headers, body or secret value are returned to the caller.
func (s *Service) Use(ctx context.Context, p store.Principal, via, id string) (Result, error) {
	if !idRE.MatchString(id) {
		return Result{}, ErrInput
	}
	r, err := s.recordUse(p, via, id)
	if err != nil {
		return Result{}, err
	}
	s.tell(ctx, p, via, "credential.use", "", id)

	plain, err := unseal(s.aead, r.Ciphertext, rowContext(r.Credential))
	if err != nil {
		return Result{}, ErrState
	}
	defer clear(plain)
	method := r.Method
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, r.Endpoint, nil)
	if err != nil {
		return Result{}, ErrState
	}
	hdr := r.HeaderName
	if hdr == "" || strings.EqualFold(hdr, "Authorization") {
		req.Header.Set("Authorization", "Bearer "+string(plain))
	} else {
		req.Header.Set(hdr, string(plain))
	}
	res, err := s.http.Do(req)
	if err != nil {
		return Result{}, ErrUpstream
	}
	_ = res.Body.Close()
	return Result{Status: res.StatusCode}, nil
}

func (s *Service) recordUse(p store.Principal, via, id string) (row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.repairAnchor(); err != nil {
		return row{}, err
	}
	var r row
	err := s.d.Store.Storage().UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		current, a, ok := s.d.Store.TeamPrincipal(tx, p)
		owner := CanManage(p) && CanManage(current)
		if !ok || (!owner && (current.Agent == "" || !current.Has(UseScope) || !p.Has(UseScope))) {
			return ErrAccess
		}
		h := s.loadHead(tx)
		if h.Status == signedhead.StatusFailsafe {
			return ErrState
		}
		data := tx.Get(bucket, []byte(id))
		if !signedhead.Accept(h, id, data) || json.Unmarshal(data, &r) != nil || r.ID != id {
			return ErrAccess
		}
		if r.Endpoint == "" {
			return ErrInput
		}
		if _, ok := s.target(r.Endpoint); !ok {
			return ErrAccess
		}
		if !owner {
			pol := r.EffectivePolicy()
			if pol != PolicyUse && pol != PolicyRead {
				return ErrAccess
			}
			if _, ok := s.accessible(r, a); !ok || a.Owner != current.User {
				return ErrAccess
			}
		}
		e := events.Event{Actor: current.Name(), Via: via, Action: "credential.use", Object: id, Detail: "authorised an HTTPS request"}
		if current.Agent != "" {
			e.OnBehalf = current.User
		}
		if err := s.d.Store.AppendAuditTx(raw, e); err != nil {
			return err
		}
		return s.d.Store.UsesLog().AppendTx(raw, &e)
	})
	return r, err
}

// Reveal unseals a credential for a signed-in human owner after durably committing an audit event.
func (s *Service) Reveal(ctx context.Context, p store.Principal, via, id string) (RevealedCredential, error) {
	if !idRE.MatchString(id) {
		return RevealedCredential{}, ErrInput
	}
	if !CanManage(p) {
		return RevealedCredential{}, ErrAccess
	}
	r, err := s.recordAccess(p, via, id, "credential.reveal", "revealed secret in console", true)
	if err != nil {
		return RevealedCredential{}, err
	}
	s.tell(ctx, p, via, "credential.reveal", r.Name, id)
	return s.unsealRow(r)
}

// ReadSecret unseals a credential for an owner or an agent holding a live "read" grant on a "read"-policy item.
// Agents must provide an explicit audit reason; the audit event is committed before unsealing.
func (s *Service) ReadSecret(ctx context.Context, p store.Principal, via, id, reason string) (RevealedCredential, error) {
	if !idRE.MatchString(id) {
		return RevealedCredential{}, ErrInput
	}
	reason = strings.TrimSpace(reason)
	owner := CanManage(p)
	if !owner {
		if reason == "" || len(reason) > 240 || strings.ContainsFunc(reason, unicode.IsControl) {
			return RevealedCredential{}, ErrInput
		}
	} else if reason == "" {
		reason = "owner read"
	}
	r, err := s.recordAccess(p, via, id, "credential.read", reason, false)
	if err != nil {
		return RevealedCredential{}, err
	}
	s.tell(ctx, p, via, "credential.read", reason, id)
	return s.unsealRow(r)
}

func (s *Service) recordAccess(p store.Principal, via, id, action, detail string, humanOnly bool) (row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.repairAnchor(); err != nil {
		return row{}, err
	}
	var r row
	err := s.d.Store.Storage().UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		current, a, ok := s.d.Store.TeamPrincipal(tx, p)
		owner := CanManage(p) && CanManage(current)
		if !ok {
			return ErrAccess
		}
		if humanOnly && !owner {
			return ErrAccess
		}
		if !owner && (current.Agent == "" || !current.Has(UseScope) || !p.Has(UseScope)) {
			return ErrAccess
		}
		h := s.loadHead(tx)
		if h.Status == signedhead.StatusFailsafe {
			return ErrState
		}
		data := tx.Get(bucket, []byte(id))
		if !signedhead.Accept(h, id, data) || json.Unmarshal(data, &r) != nil || r.ID != id {
			return ErrAccess
		}
		if !owner {
			if r.EffectivePolicy() != PolicyRead {
				return ErrAccess
			}
			g, ok := s.accessible(r, a)
			if !ok || a.Owner != current.User || g.EffectiveMode() != GrantModeRead {
				return ErrAccess
			}
		}
		e := events.Event{Actor: current.Name(), Via: via, Action: action, Object: id, Detail: detail}
		if current.Agent != "" {
			e.OnBehalf = current.User
		}
		if err := s.d.Store.AppendAuditTx(raw, e); err != nil {
			return err
		}
		return s.d.Store.UsesLog().AppendTx(raw, &e)
	})
	return r, err
}

func (s *Service) unsealRow(r row) (RevealedCredential, error) {
	plain, err := unseal(s.aead, r.Ciphertext, rowContext(r.Credential))
	if err != nil {
		return RevealedCredential{}, ErrState
	}
	val := string(plain)
	clear(plain)
	return RevealedCredential{
		ID:       r.ID,
		Name:     r.Name,
		Kind:     r.EffectiveKind(),
		Vault:    r.Vault,
		Username: r.Username,
		URL:      r.URL,
		Endpoint: r.Endpoint,
		Note:     r.Note,
		Value:    val,
	}, nil
}
