package api

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// SecretSource is the vault as the bastion asks it, for the secrets of p's commands and files: p as it came
// with the request, whose credential each use is checked against afresh. None without a vault.
func SecretSource(v *vault.Service, p store.Principal, via string) sshgate.SecretSource {
	if v == nil {
		return nil
	}
	return &secretSource{v: v, p: p, via: via}
}

type secretSource struct {
	v    *vault.Service
	p    store.Principal
	via  string
	told atomic.Bool // the chat hears once of what a job uses on many machines
}

func (s *secretSource) Check(want []sshgate.SecretField) error {
	return refusal(s.v.MayLend(s.p, fieldsOf(want)))
}

func (s *secretSource) Lend(ctx context.Context, at sshgate.SecretPlace, want []sshgate.SecretField) ([]sshgate.SecretValue, *mask.Masker, error) {
	got, hide, err := s.v.Lend(vault.WithRun(ctx, at.Run, at.Reason), s.p, s.via,
		vault.Place{Machine: at.Machine, Session: at.Session, For: at.For, Quiet: s.told.Swap(true)}, fieldsOf(want))
	if err != nil {
		return nil, nil, refusal(err)
	}
	out := make([]sshgate.SecretValue, 0, len(got))
	for _, l := range got {
		out = append(out, sshgate.SecretValue{Used: store.UsedSecret{Item: l.Item, Name: l.Name, Field: l.Field}, Value: l.Value})
	}
	return out, mask.New(hide...), nil
}

func fieldsOf(want []sshgate.SecretField) []vault.SecretField {
	out := make([]vault.SecretField, 0, len(want))
	for _, w := range want {
		out = append(out, vault.SecretField{Item: w.Item, Field: w.Field})
	}
	return out
}

// refusal is the vault's error with the answer the vault's own routes give it.
func refusal(err error) error {
	if err == nil {
		return nil
	}
	status, code, msg := VaultErrorOf(err)
	return &sshgate.SecretRefusal{Status: status, Code: code, Err: errors.New(msg)}
}

// withSecrets is with for what may use the vault's secrets: the handler has the vault for its caller too.
func (s *Server) withSecrets(scope string, h func(w http.ResponseWriter, r *http.Request, who bridge.Actor, secrets sshgate.SecretSource)) http.Handler {
	return s.withPrincipal(scope, func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		who, err := s.actor(r, p)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		h(w, r, who, SecretSource(s.Vault, p, who.Via))
	})
}
