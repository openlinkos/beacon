package vault

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// A Send shares a text by link. The browser encrypts the text with AES-256-GCM under a random key
// that goes only in the link's fragment (#...), which browsers never send to a server: Beacon stores
// the ciphertext, its IV and the Send's settings, and cannot read the text.

var (
	ErrSendGone          = errors.New("this Send does not exist or is no longer available")
	ErrSendPassword      = errors.New("this Send is protected by a password")
	ErrSendWrongPassword = errors.New("the Send's password is not right")

	sendsBucket = []byte("vault_sends")
)

const (
	maxSendCipher   = 48 << 10
	maxSendLifetime = 31 * 24 * time.Hour
	maxSends        = 200
)

type sendRow struct {
	ID           string    `json:"id"`
	Owner        string    `json:"owner"`
	Name         string    `json:"name,omitempty"`
	Ciphertext   []byte    `json:"ciphertext"`
	IV           []byte    `json:"iv"`
	PasswordHash string    `json:"password_hash,omitempty"`
	HideSender   bool      `json:"hide_sender,omitempty"`
	Disabled     bool      `json:"disabled,omitempty"`
	MaxViews     int       `json:"max_views,omitempty"`
	Views        int       `json:"views"`
	Version      int64     `json:"version"`
	Created      time.Time `json:"created"`
	Updated      time.Time `json:"updated"`
	Expires      time.Time `json:"expires,omitzero"`
	Deletion     time.Time `json:"deletion"`
}

// Send is a Send as its owner sees it. Its link is /send/{id}#{key}; the key never reaches Beacon.
type Send struct {
	ID          string    `json:"id"`
	Name        string    `json:"name,omitempty"`
	HasPassword bool      `json:"has_password"`
	HideSender  bool      `json:"hide_sender"`
	Disabled    bool      `json:"disabled"`
	MaxViews    int       `json:"max_views,omitempty"`
	Views       int       `json:"views"`
	Available   bool      `json:"available"`
	Revision    int64     `json:"revision"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	ExpiresAt   time.Time `json:"expires_at,omitzero"`
	DeletionAt  time.Time `json:"deletion_at"`
}

// SendInput creates or changes a Send. Ciphertext and IV are base64url (no padding); on a change they
// may be left out. A password of "" removes it.
type SendInput struct {
	Name       *string    `json:"name,omitempty"`
	Ciphertext *string    `json:"ciphertext,omitempty"`
	IV         *string    `json:"iv,omitempty"`
	Password   *string    `json:"password,omitempty"`
	HideSender *bool      `json:"hide_sender,omitempty"`
	Disabled   *bool      `json:"disabled,omitempty"`
	MaxViews   *int       `json:"max_views,omitempty"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	DeletionAt *time.Time `json:"deletion_at,omitempty"`
	Revision   int64      `json:"revision,omitempty"`
}

// SendAccess is what the recipient's browser gets to decrypt.
type SendAccess struct {
	Ciphertext string    `json:"ciphertext"`
	IV         string    `json:"iv"`
	Sender     string    `json:"sender,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitzero"`
	DeletionAt time.Time `json:"deletion_at"`
	ViewsLeft  *int      `json:"views_left,omitempty"`
}

func (r *sendRow) available(now time.Time) bool {
	return !r.Disabled && now.Before(r.Deletion) && (r.Expires.IsZero() || now.Before(r.Expires)) &&
		(r.MaxViews == 0 || r.Views < r.MaxViews)
}

func (r *sendRow) view(now time.Time) Send {
	return Send{ID: r.ID, Name: r.Name, HasPassword: r.PasswordHash != "", HideSender: r.HideSender, Disabled: r.Disabled,
		MaxViews: r.MaxViews, Views: r.Views, Available: r.available(now), Revision: r.Version, CreatedAt: r.Created,
		UpdatedAt: r.Updated, ExpiresAt: r.Expires, DeletionAt: r.Deletion}
}

func sendKey(id string) []byte { return []byte(id) }

func getSend(tx kv.Tx, id string) (*sendRow, bool) {
	var r sendRow
	if len(id) != 22 {
		return nil, false
	}
	b := tx.Get(sendsBucket, sendKey(id))
	if b == nil || json.Unmarshal(b, &r) != nil || r.ID != id {
		return nil, false
	}
	return &r, true
}

func putSend(tx kv.Tx, r *sendRow) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return tx.Put(sendsBucket, sendKey(r.ID), b)
}

func decodeB64(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	return b, err == nil
}

// apply checks in and writes it into r.
func (in SendInput) apply(r *sendRow, now time.Time) error {
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if !lineOK(n, 200) {
			return inputErr("a Send's name is at most 200 characters")
		}
		r.Name = n
	}
	if (in.Ciphertext == nil) != (in.IV == nil) {
		return inputErr("send the ciphertext and its iv together")
	}
	if in.Ciphertext != nil {
		ct, ok1 := decodeB64(*in.Ciphertext)
		iv, ok2 := decodeB64(*in.IV)
		if !ok1 || !ok2 || len(iv) != 12 || len(ct) < 17 || len(ct) > maxSendCipher {
			return inputErr("ciphertext is AES-256-GCM output (with its tag) of at most 48 KiB and iv 12 bytes, both base64url")
		}
		r.Ciphertext, r.IV = ct, iv
	}
	if in.Password != nil {
		switch {
		case *in.Password == "":
			r.PasswordHash = ""
		case len(*in.Password) > 256:
			return inputErr("a Send's password is at most 256 bytes")
		default:
			h, err := store.HashPassword(*in.Password)
			if err != nil {
				return err
			}
			r.PasswordHash = h
		}
	}
	if in.HideSender != nil {
		r.HideSender = *in.HideSender
	}
	if in.Disabled != nil {
		r.Disabled = *in.Disabled
	}
	if in.MaxViews != nil {
		if *in.MaxViews < 0 || *in.MaxViews > 10000 {
			return inputErr("max_views is 0 (no limit) to 10000")
		}
		r.MaxViews = *in.MaxViews
	}
	if in.DeletionAt != nil {
		r.Deletion = in.DeletionAt.UTC()
	}
	if in.ExpiresAt != nil {
		r.Expires = in.ExpiresAt.UTC()
	}
	switch {
	case len(r.Ciphertext) == 0:
		return inputErr("a Send needs its ciphertext and iv")
	case !r.Deletion.After(now) || r.Deletion.After(now.Add(maxSendLifetime)):
		return inputErr("deletion_at is in the future, within 31 days")
	case !r.Expires.IsZero() && (!r.Expires.After(now) || r.Expires.After(r.Deletion)):
		return inputErr("expires_at is in the future and not after deletion_at")
	}
	return nil
}

func (s *Service) sendWrite(ctx context.Context, p store.Principal, fn func(*state, who) error) error {
	if !p.Person() {
		return ErrDenied
	}
	return s.write(ctx, &p, fn)
}

// Sends lists p's Sends, newest first.
func (s *Service) Sends(p store.Principal) ([]Send, error) {
	out := []Send{}
	if !p.Person() {
		return nil, ErrDenied
	}
	err := s.read(p, func(st *state, w who) error {
		for _, r := range st.sendsOf(w.user) {
			out = append(out, r.view(st.now))
		}
		return nil
	})
	return out, err
}

func (st *state) sendsOf(user string) []*sendRow {
	var out []*sendRow
	st.tx.Range(sendsBucket, kvRangeAll, func(_, v []byte) bool {
		var r sendRow
		if json.Unmarshal(v, &r) == nil && r.Owner == user {
			out = append(out, &r)
		}
		return true
	})
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Created.After(out[j-1].Created); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// CreateSend stores a Send that p's browser encrypted.
func (s *Service) CreateSend(ctx context.Context, p store.Principal, via string, in SendInput) (Send, error) {
	var out Send
	err := s.sendWrite(ctx, p, func(st *state, w who) error {
		if len(st.sendsOf(w.user)) >= maxSends {
			return inputErr("a person has at most 200 Sends; delete some first")
		}
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		r := &sendRow{ID: base64.RawURLEncoding.EncodeToString(b), Owner: w.user, Version: 1, Created: st.now, Updated: st.now,
			Deletion: st.now.Add(7 * 24 * time.Hour)}
		if err := in.apply(r, st.now); err != nil {
			return err
		}
		st.record(w.event(via, "vault.send.create", r.ID, r.Name))
		out = r.view(st.now)
		return putSend(st.tx, r)
	})
	return out, err
}

// UpdateSend changes one of p's Sends at its current revision.
func (s *Service) UpdateSend(ctx context.Context, p store.Principal, via, id string, in SendInput) (Send, error) {
	var out Send
	err := s.sendWrite(ctx, p, func(st *state, w who) error {
		r, ok := getSend(st.tx, id)
		if !ok || r.Owner != w.user {
			return ErrNotFound
		}
		if in.Revision != r.Version {
			return ErrConflict
		}
		if err := in.apply(r, st.now); err != nil {
			return err
		}
		r.Version++
		r.Updated = st.now
		st.record(w.event(via, "vault.send.update", r.ID, r.Name))
		out = r.view(st.now)
		return putSend(st.tx, r)
	})
	return out, err
}

// DeleteSend deletes one of p's Sends; its link stops working at once.
func (s *Service) DeleteSend(ctx context.Context, p store.Principal, via, id string) error {
	return s.sendWrite(ctx, p, func(st *state, w who) error {
		r, ok := getSend(st.tx, id)
		if !ok || r.Owner != w.user {
			return ErrNotFound
		}
		st.record(w.event(via, "vault.send.delete", r.ID, r.Name))
		return st.tx.Delete(sendsBucket, sendKey(id))
	})
}

// AccessSend gives a Send's ciphertext to whoever has its link, counting a view. from is the
// client's address, for the rate limits and the audit log.
func (s *Service) AccessSend(ctx context.Context, id, password, from string) (SendAccess, error) {
	if err := s.limits.take("send-ip:"+from, 60, time.Minute); err != nil {
		return SendAccess{}, err
	}
	if s.limits.over("send-password:"+id, 10, 10*time.Minute) {
		return SendAccess{}, ErrRateLimited
	}
	var out SendAccess
	err := s.write(ctx, nil, func(st *state, _ who) error {
		r, ok := getSend(st.tx, id)
		if !ok || !r.available(st.now) {
			return ErrSendGone
		}
		if r.PasswordHash != "" {
			if password == "" {
				return ErrSendPassword
			}
			if good, _ := store.VerifyPassword(r.PasswordHash, password); !good {
				s.limits.add("send-password:" + id)
				return ErrSendWrongPassword
			}
		}
		r.Views++
		out = SendAccess{Ciphertext: base64.RawURLEncoding.EncodeToString(r.Ciphertext), IV: base64.RawURLEncoding.EncodeToString(r.IV),
			ExpiresAt: r.Expires, DeletionAt: r.Deletion}
		if !r.HideSender {
			out.Sender = r.Owner
		}
		if r.MaxViews > 0 {
			left := r.MaxViews - r.Views
			out.ViewsLeft = &left
		}
		st.record(events.Event{Actor: "anonymous", Via: "send", Action: "vault.send.access", Object: r.ID,
			Detail: "view " + strconv.Itoa(r.Views), IP: from})
		return putSend(st.tx, r)
	})
	return out, err
}

func (st *state) sweepSends() (int, error) {
	var gone [][]byte
	st.tx.Range(sendsBucket, kvRangeAll, func(k, v []byte) bool {
		var r sendRow
		if json.Unmarshal(v, &r) != nil || !st.now.Before(r.Deletion) {
			gone = append(gone, append([]byte(nil), k...))
		}
		return true
	})
	for _, k := range gone {
		if err := st.tx.Delete(sendsBucket, k); err != nil {
			return 0, err
		}
	}
	return len(gone), nil
}

func systemEvent(action, detail string) events.Event {
	return events.Event{Actor: "beacon", Via: "system", Action: action, Detail: detail}
}

func itoa(n int) string { return strconv.Itoa(n) }
