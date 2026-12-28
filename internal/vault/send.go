package vault

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// A Send shares a text or a file by link. The browser, or the agent that makes it for its person, encrypts it with AES-256-GCM under a random key
// that goes only in the link's fragment (#...), which browsers never send to a server: Beacon stores
// the ciphertext, its IV and the Send's settings, and cannot read the text or the file.
//
// A file Send is made in two steps, as Bitwarden's: the Send, whose ciphertext is the file's name, type
// and size, with the length of the encrypted file (file_size); then the encrypted file itself, which
// Beacon keeps in SendDir, written as it arrives. The encrypted file is the 12-byte IV followed by the
// AES-256-GCM ciphertext and its tag, under the same key. Opening the link shows the name and the size
// without counting a view; downloading the file counts one.
//
// The link again: Bitwarden keeps a Send's key encrypted under the person's own key, which its server
// never sees. Beacon's vault has no such key (the server seals items itself, so that agents can use
// secrets), and a key made from the person's password would not do either, as the password reaches
// Beacon at every sign-in. So the browser that makes a Send wraps its key under a key of that browser's
// own, an AES-256-GCM key kept non-extractable in its IndexedDB, which never leaves it, and Beacon keeps
// the wrapped key with the Send (link_key) as text it cannot open. Only that browser, signed in as the
// Send's owner, rebuilds the link; Beacon, its database and its master key never can.

var (
	ErrSendGone          = errors.New("this Send does not exist or is no longer available")
	ErrSendPassword      = errors.New("this Send is protected by a password")
	ErrSendWrongPassword = errors.New("the Send's password is not right")

	sendsBucket = []byte("vault_sends")
	linkKeyRE   = regexp.MustCompile(`^[A-Za-z0-9_.-]*$`)
)

const (
	maxSendCipher   = 48 << 10
	maxSendNotes    = 1000 // characters of a Send's private note, as Bitwarden's
	maxSendLifetime = 31 * 24 * time.Hour
	maxSends        = 200

	// SendText and SendFile are the kinds of Send.
	SendText = "text"
	SendFile = "file"
	// DefaultSendFileMax is the largest file a Send may share unless the settings say otherwise.
	DefaultSendFileMax = 100 << 20
	// sendFileOverhead is what encryption adds to a file: its IV before, and the tag after.
	sendFileOverhead = 12 + 16
	// unfinishedSend is how long a file Send may wait for its file before the sweep deletes it.
	unfinishedSend = 24 * time.Hour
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
	Type         string    `json:"type,omitempty"`      // SendFile, or a text
	FileSize     int64     `json:"file_size,omitempty"` // the encrypted file's length
	FileDone     bool      `json:"file_done,omitempty"` // the encrypted file arrived whole
	LinkKey      string    `json:"link_key,omitempty"`  // the Send's key wrapped by the browser that made it
	Notes        string    `json:"notes,omitempty"`     // the owner's private note, never the recipient's
	HideText     bool      `json:"hide_text,omitempty"` // a text Send's text is hidden until the recipient reveals it
	Version      int64     `json:"version"`
	Created      time.Time `json:"created"`
	Updated      time.Time `json:"updated"`
	Expires      time.Time `json:"expires,omitzero"`
	Deletion     time.Time `json:"deletion"`
}

// Send is a Send as its owner sees it. Its link is /send/{id}#{key}; the key never reaches Beacon.
type Send struct {
	ID           string    `json:"id"`
	Type         string    `json:"type"`
	FileSize     int64     `json:"file_size,omitempty"`     // a file Send's encrypted file, in bytes
	FileUploaded bool      `json:"file_uploaded,omitempty"` // a file Send's file arrived whole
	Name         string    `json:"name,omitempty"`
	Notes        string    `json:"notes,omitempty"` // the owner's private note: never given to the recipient
	HasPassword  bool      `json:"has_password"`
	HideSender   bool      `json:"hide_sender"`
	HideText     bool      `json:"hide_text,omitempty"` // the recipient's page hides the text until asked
	Disabled     bool      `json:"disabled"`
	MaxViews     int       `json:"max_views,omitempty"`
	Views        int       `json:"views"`
	Available    bool      `json:"available"`
	Revision     int64     `json:"revision"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	DeletionAt   time.Time `json:"deletion_at"`
	// LinkKey is the Send's key as the browser that made it wrapped it, for that browser to rebuild the
	// link; given to the Send's owner only.
	LinkKey string `json:"link_key,omitempty"`
}

// SendInput creates or changes a Send. Ciphertext and IV are base64url (no padding); on a change they
// may be left out. A password of "" removes it. A file Send says so in Type, with the length of its
// encrypted file; neither changes afterwards, nor does a file Send's ciphertext. LinkKey is the Send's
// key wrapped by the browser, which Beacon keeps without reading; "" removes it. Notes, as Bitwarden's, is
// the owner's private note, kept with the Send's settings and never given to the recipient; HideText
// hides a text Send's text on the recipient's page until they reveal it.
type SendInput struct {
	LinkKey    *string    `json:"link_key,omitempty"`
	Type       string     `json:"type,omitempty"`
	FileSize   *int64     `json:"file_size,omitempty"`
	Name       *string    `json:"name,omitempty"`
	Notes      *string    `json:"notes,omitempty"`
	HideText   *bool      `json:"hide_text,omitempty"`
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

// SendAccess is what the recipient's browser gets to decrypt: a text, or a file's name and size, with
// the length of the encrypted file to download.
type SendAccess struct {
	Type       string    `json:"type"`
	HideText   bool      `json:"hide_text,omitempty"` // show the text only when the recipient asks
	FileSize   int64     `json:"file_size,omitempty"`
	Ciphertext string    `json:"ciphertext"`
	IV         string    `json:"iv"`
	Sender     string    `json:"sender,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitzero"`
	DeletionAt time.Time `json:"deletion_at"`
	ViewsLeft  *int      `json:"views_left,omitempty"`
}

func (r *sendRow) available(now time.Time) bool {
	return !r.Disabled && now.Before(r.Deletion) && (r.Expires.IsZero() || now.Before(r.Expires)) &&
		(r.MaxViews == 0 || r.Views < r.MaxViews) && (r.Type != SendFile || r.FileDone)
}

func (r *sendRow) kind() string {
	if r.Type == SendFile {
		return SendFile
	}
	return SendText
}

func (r *sendRow) view(now time.Time) Send {
	return Send{ID: r.ID, Type: r.kind(), FileSize: r.FileSize, FileUploaded: r.FileDone, Name: r.Name, Notes: r.Notes, HasPassword: r.PasswordHash != "",
		HideSender: r.HideSender, HideText: r.HideText, Disabled: r.Disabled,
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
	if in.Type != "" && in.Type != r.kind() || in.FileSize != nil && *in.FileSize != r.FileSize {
		return inputErr("a Send's type and file stay as they were made; make a new Send for another")
	}
	if r.Type == SendFile && r.Version > 0 && in.Ciphertext != nil {
		return inputErr("a file Send's file stays as it was made; make a new Send for another")
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if !lineOK(n, 200) {
			return inputErr("a Send's name is at most 200 characters")
		}
		r.Name = n
	}
	if in.Notes != nil {
		n := strings.TrimSpace(*in.Notes)
		if !textOK(n, maxSendNotes*4) || utf8.RuneCountInString(n) > maxSendNotes {
			return inputErr("a Send's private note is at most 1000 characters")
		}
		r.Notes = n
	}
	if in.HideText != nil {
		if *in.HideText && r.kind() == SendFile {
			return inputErr("hide_text is for a text Send; a file Send shows its file's name and size alone")
		}
		r.HideText = *in.HideText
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
	if in.LinkKey != nil {
		if len(*in.LinkKey) > 256 || !linkKeyRE.MatchString(*in.LinkKey) {
			return inputErr("link_key is at most 256 characters of base64url and dots")
		}
		r.LinkKey = *in.LinkKey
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

// sendsFor reports whether w has the Sends of its person, who owns them: a person their own, and their agent as far
// as its grant on their personal vault goes, as for what else is only theirs. An agent encrypts what it sends itself,
// as the browser does, so that Beacon reads no more of it.
func (st *state) sendsFor(w who, change bool) error {
	perm, may := PermView, st.vaultAccess(w).canSecrets() // their private notes are among them
	if change {
		perm, may = PermEdit, st.vaultAccess(w).canEdit()
	}
	if !may {
		return w.lacksVault(perm)
	}
	return nil
}

func (s *Service) sendWrite(ctx context.Context, p store.Principal, fn func(*state, who) error) error {
	return s.write(ctx, &p, func(st *state, w who) error {
		if err := st.sendsFor(w, true); err != nil {
			return err
		}
		return fn(st, w)
	})
}

// Sends lists p's Sends, newest first, each with its wrapped key.
func (s *Service) Sends(p store.Principal) ([]Send, error) {
	out := []Send{}
	err := s.read(p, func(st *state, w who) error {
		if err := st.sendsFor(w, false); err != nil {
			return err
		}
		for _, r := range st.sendsOf(w.user) {
			v := r.view(st.now)
			v.LinkKey = r.LinkKey
			out = append(out, v)
		}
		return nil
	})
	return out, err
}

func (st *state) sendsOf(user string) []*sendRow {
	var out []*sendRow
	st.tx.Range(sendsBucket, kvRangeAll, func(_, v []byte) bool {
		var r sendRow
		if json.Unmarshal(v, &r) == nil && st.bearer(r.Owner, r.Created, r.Updated) == user {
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

// CreateSend stores a Send that p's browser, or p itself when it is an agent, encrypted. A file Send waits for its file (UploadSendFile)
// before its link opens.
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
		r := &sendRow{ID: base64.RawURLEncoding.EncodeToString(b), Owner: w.user, Created: st.now, Updated: st.now,
			Deletion: st.now.Add(7 * 24 * time.Hour)}
		switch in.Type {
		case "", SendText:
		case SendFile:
			limit := s.SendFileMax()
			if in.FileSize == nil || *in.FileSize < sendFileOverhead || *in.FileSize > limit+sendFileOverhead {
				return ErrSendTooLarge
			}
			if _, room := s.AttachmentLimits(); room > 0 && st.usage(w.user)+*in.FileSize > room {
				return ErrStorageFull
			}
			r.Type, r.FileSize = SendFile, *in.FileSize
		default:
			return inputErr("type is text or file")
		}
		if in.Type != SendFile && in.FileSize != nil {
			return inputErr("file_size is for a file Send")
		}
		in.Type, in.FileSize = "", nil
		if err := in.apply(r, st.now); err != nil {
			return err
		}
		r.Version = 1
		detail := ""
		if r.Type == SendFile {
			detail = "a file of " + strconv.FormatInt(r.FileSize, 10) + " bytes, encrypted"
		}
		st.record(marked(w.event(via, "vault.send.create", r.ID, detail), store.VaultOpen))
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
		if !ok || st.bearer(r.Owner, r.Created, r.Updated) != w.user {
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
		st.record(marked(w.event(via, "vault.send.update", r.ID, ""), store.VaultOpen))
		out = r.view(st.now)
		return putSend(st.tx, r)
	})
	return out, err
}

// DeleteSend deletes one of p's Sends, with its file; its link stops working at once.
func (s *Service) DeleteSend(ctx context.Context, p store.Principal, via, id string) error {
	return s.sendWrite(ctx, p, func(st *state, w who) error {
		r, ok := getSend(st.tx, id)
		if !ok || st.bearer(r.Owner, r.Created, r.Updated) != w.user {
			return ErrNotFound
		}
		st.record(marked(w.event(via, "vault.send.delete", r.ID, ""), store.VaultOpen))
		st.dropSendFile(r)
		return st.tx.Delete(sendsBucket, sendKey(id))
	})
}

// AccessSend gives a Send's ciphertext to whoever has its link, counting a view of a text. Of a file
// Send it gives the file's name and size to decrypt, without counting: downloading the file
// (OpenSendFile) counts. from is the client's address, for the rate limits and the audit log.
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
		if r.Type != SendFile {
			r.Views++
		}
		out = SendAccess{Type: r.kind(), HideText: r.HideText, FileSize: r.FileSize, Ciphertext: base64.RawURLEncoding.EncodeToString(r.Ciphertext),
			IV: base64.RawURLEncoding.EncodeToString(r.IV), ExpiresAt: r.Expires, DeletionAt: r.Deletion}
		if !r.HideSender {
			out.Sender = r.Owner
		}
		if r.MaxViews > 0 {
			left := r.MaxViews - r.Views
			out.ViewsLeft = &left
		}
		if r.Type == SendFile {
			return nil
		}
		st.record(events.Event{Actor: "anonymous", Via: "send", Action: "vault.send.access", Object: r.ID,
			Detail: "view " + strconv.Itoa(r.Views), IP: from})
		return putSend(st.tx, r)
	})
	return out, err
}

// sweepSends deletes the Sends past their deletion date, and file Sends whose file never came, with
// their files.
func (st *state) sweepSends() (int, error) {
	var gone [][]byte
	var files []sendRow
	st.tx.Range(sendsBucket, kvRangeAll, func(k, v []byte) bool {
		var r sendRow
		bad := json.Unmarshal(v, &r) != nil
		if bad || !st.now.Before(r.Deletion) || r.Type == SendFile && !r.FileDone && st.now.Sub(r.Created) >= unfinishedSend {
			gone = append(gone, append([]byte(nil), k...))
			if !bad && r.Type == SendFile {
				files = append(files, r)
			}
		}
		return true
	})
	for _, k := range gone {
		if err := st.tx.Delete(sendsBucket, k); err != nil {
			return 0, err
		}
	}
	for i := range files {
		st.dropSendFile(&files[i])
	}
	return len(gone), nil
}

func systemEvent(action, detail string) events.Event {
	return events.Event{Actor: "beacon", Via: "system", Action: action, Detail: detail}
}

func itoa(n int) string { return strconv.Itoa(n) }
