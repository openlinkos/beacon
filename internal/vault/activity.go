package vault

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Activity is one recorded action on an item.
type Activity struct {
	Time   time.Time `json:"time"`
	Actor  string    `json:"actor"`
	Via    string    `json:"via"`
	Action string    `json:"action"`
	Detail string    `json:"detail,omitempty"`
	// Run is the agent run it was done for, and Reason why, as the caller said (store.RunHeader).
	Run    string `json:"run,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Machine and Session are where a command or a file used the item's secret.
	Machine string `json:"machine,omitempty"`
	Session string `json:"session,omitempty"`
}

// History is what was done with an item, newest first: changes, reveals, copies, uses and agents'
// reads with their reasons.
func (s *Service) History(p store.Principal, id string, limit int) ([]Activity, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	err := s.read(p, func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return w.notFound()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	es, _, err := s.d.Store.AuditQuery(store.AuditFilter{Target: id, Limit: limit})
	if err != nil {
		return nil, ErrState
	}
	out := make([]Activity, 0, len(es))
	for _, e := range s.withoutUnread(p, es) {
		out = append(out, Activity{Time: e.Time, Actor: e.Actor, Via: e.Via, Action: e.Action, Detail: e.Detail, Run: e.Run, Reason: e.Reason, Machine: e.Machine, Session: e.Session})
	}
	return out, nil
}

// ItemTOTP is an item's current TOTP code. A person needs view, and what gate asks: their password again
// for a reprompt item; an agent a read grant or a stronger one. A person's looks at one item, whose code
// their page asks for as it changes, are recorded at most every ten minutes; each of an agent's is.
func (s *Service) ItemTOTP(ctx context.Context, p store.Principal, via, id, password string) (TOTPCode, error) {
	if err := s.limits.take("totp:"+p.Key(), 240, 10*time.Minute); err != nil {
		return TOTPCode{}, err
	}
	if err := s.gate(p, id, password); err != nil {
		return TOTPCode{}, err
	}
	var row itemRow
	look := func(st *state, w who) error {
		it := st.item(id)
		if it == nil || !st.visible(w, it) {
			return w.notFound()
		}
		if !st.itemAccess(w, it).canSecrets() {
			return st.unreadable(w, it)
		}
		if !it.Summary.HasTOTP {
			return inputErr("the item has no TOTP")
		}
		row = *it
		return nil
	}
	key := p.Key() + "\x00" + id
	last, seen := s.totpSeen.Load(key)
	var err error
	if seen && p.Person() && s.d.Now().Sub(last.(time.Time)) < 10*time.Minute {
		err = s.read(p, look)
	} else {
		err = s.write(ctx, &p, func(st *state, w who) error {
			if err := look(st, w); err != nil {
				return err
			}
			st.uses = true
			st.record(w.innerEvent(via, "vault.item.totp", &row, strings.TrimPrefix(st.borrowedNote(w, &row), " ")))
			if w.agent != nil {
				st.echo(w, "vault.item.totp", &row, via)
			}
			return nil
		})
		if err == nil {
			s.totpSeen.Store(key, s.d.Now())
		}
	}
	if err != nil {
		return TOTPCode{}, err
	}
	c, err := s.unseal(&row)
	if err != nil {
		return TOTPCode{}, err
	}
	if c.Login == nil || c.Login.TOTP == nil {
		return TOTPCode{}, inputErr("the item has no TOTP")
	}
	return s.totpNow(*c.Login.TOTP)
}

// Sweep deletes for good what has been in the trash for 30 days, grants that ended 30 days ago and
// Sends past their deletion date. It runs every hour and on `beacon vault purge`.
func (s *Service) Sweep(ctx context.Context) (SweepResult, error) {
	var out SweepResult
	err := s.write(ctx, nil, func(st *state, _ who) error {
		st.eachItem(func(it *itemRow) {
			if !it.Deleted.IsZero() && st.now.Sub(it.Deleted) >= TrashKeep {
				st.purgeItem(it)
				out.Items++
			}
		})
		for id, g := range st.grants {
			if st.now.Sub(g.Until) >= TrashKeep {
				st.drop(grantKey + id)
				delete(st.grants, id)
				out.Grants++
			}
		}
		n, err := st.sweepSends()
		if err != nil {
			return err
		}
		out.Sends = n
		st.settleEmergencies()
		if out.Items+out.Grants > 0 {
			st.record(systemEvent("vault.purge", out.String()))
		}
		return nil
	})
	if err == nil || errors.Is(err, ErrAnchorPending) {
		out.Files = s.sweepFiles() + s.sweepSendFiles()
	}
	return out, err
}

// SweepResult counts what a sweep deleted.
type SweepResult struct {
	Items  int `json:"items"`
	Grants int `json:"grants"`
	Sends  int `json:"sends"`
	Files  int `json:"files,omitempty"` // attachments' and Sends' files nothing names any more
}

func (r SweepResult) String() string {
	return itoa(r.Items) + " items, " + itoa(r.Grants) + " grants, " + itoa(r.Sends) + " sends"
}

// Run sweeps every hour until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if _, err := s.Sweep(ctx); err != nil {
			s.d.Log.WarnContext(ctx, "the vault sweep failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
