package vault

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/store"
)

// ErrSendTooLarge is a file Send's file larger than the settings allow.
var ErrSendTooLarge = errors.New("the file is larger than a Send may share")

// SendFileMax is the largest file a Send may share, before encryption.
func (s *Service) SendFileMax() int64 {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.d.SendFileMax
}

// SetSendFileMax applies the limit saved at run time; n <= 0 is the default.
func (s *Service) SetSendFileMax(n int64) {
	if n <= 0 {
		n = DefaultSendFileMax
	}
	s.smu.Lock()
	s.d.SendFileMax = n
	s.smu.Unlock()
}

func (s *Service) sendPath(id string) string { return filepath.Join(s.d.SendDir, id) }

// sendUsage is how much the files of user's Sends hold, those still to arrive included.
func (st *state) sendUsage(user string) int64 {
	var n int64
	for _, r := range st.sendsOf(user) {
		if r.Type == SendFile {
			n += r.FileSize
		}
	}
	return n
}

// dropSendFile removes a file Send's file once the transaction has committed.
func (st *state) dropSendFile(r *sendRow) {
	if r.Type != SendFile || !idOK(r.ID) {
		return
	}
	path := st.s.sendPath(r.ID)
	st.after = append(st.after, func() { _ = os.Remove(path) })
}

const base64URL = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// idOK reports whether id is a Send's: 22 base64url characters, which a file may be named by.
func idOK(id string) bool {
	if len(id) != 22 {
		return false
	}
	return !strings.ContainsFunc(id, func(c rune) bool {
		return !strings.ContainsRune(base64URL, c)
	})
}

// UploadSendFile stores a file Send's encrypted file, as it arrives, once: size is the length the
// client announced (-1: none), and what arrives must be the file_size the Send was made with. Only its
// owner, or an agent of theirs that may (sendsFor), uploads it; its link opens when it is whole.
func (s *Service) UploadSendFile(ctx context.Context, p store.Principal, via, id string, size int64, body io.Reader) (Send, error) {
	if p.Device() {
		return Send{}, ErrDenied
	}
	var want int64
	check := func(st *state, w who) (*sendRow, error) {
		if err := st.sendsFor(w, true); err != nil {
			return nil, err
		}
		r, ok := getSend(st.tx, id)
		switch {
		case !ok || st.bearer(r.Owner, r.Created, r.Updated) != w.user || !idOK(r.ID):
			return nil, ErrNotFound
		case r.Type != SendFile:
			return nil, inputErr("this Send shares a text, not a file")
		case r.FileDone:
			return nil, inputErr("this Send's file has arrived already; make a new Send for another")
		case size >= 0 && size != r.FileSize:
			return nil, inputErr("the upload's length is not the file_size the Send was made with")
		}
		return r, nil
	}
	if err := s.read(p, func(st *state, w who) error {
		r, err := check(st, w)
		if r != nil {
			want = r.FileSize
		}
		return err
	}); err != nil {
		return Send{}, err
	}
	if err := os.MkdirAll(s.d.SendDir, 0o700); err != nil {
		s.d.Log.Error("cannot make the Sends' directory", "err", err)
		return Send{}, ErrState
	}
	final := s.sendPath(id)
	part := final + "." + newID() + partSuffix
	n, err := writeWhole(part, io.LimitReader(body, want+1))
	if err != nil {
		_ = os.Remove(part)
		if errors.Is(err, ErrState) {
			s.d.Log.Error("cannot write a Send's file", "err", err)
		}
		return Send{}, err
	}
	if n != want {
		_ = os.Remove(part)
		return Send{}, inputErr("the upload is not the file_size the Send was made with")
	}
	var out Send
	err = s.sendWrite(ctx, p, func(st *state, w who) error {
		r, err := check(st, w)
		if err != nil {
			return err
		}
		r.FileDone, r.Updated = true, st.now
		r.Version++
		if err := putSend(st.tx, r); err != nil {
			return err
		}
		st.record(w.event(via, "vault.send.upload", r.ID, strconv.FormatInt(n, 10)+" bytes, encrypted"))
		if err := os.Rename(part, final); err != nil {
			s.d.Log.Error("cannot keep a Send's file", "err", err)
			return ErrState
		}
		out = r.view(st.now)
		return nil
	})
	if err != nil && !errors.Is(err, ErrAnchorPending) {
		_ = os.Remove(part)
		return Send{}, err
	}
	syncDir(s.d.SendDir)
	return out, err
}

// writeWhole writes r into a new file at path and makes it durable, saying how many bytes it wrote.
func writeWhole(path string, r io.Reader) (int64, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // inside the Sends' directory, named by ids
	if err != nil {
		return 0, ErrState
	}
	n, err := io.Copy(f, r)
	if err != nil {
		_ = f.Close()
		return n, inputErr("the upload was cut off before it ended")
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return n, ErrState
	}
	if err := f.Close(); err != nil {
		return n, ErrState
	}
	return n, nil
}

// OpenSendFile gives a file Send's encrypted file to whoever has its link, with the password if it has
// one, counting a view, which is recorded before the file is read. from is the client's address.
func (s *Service) OpenSendFile(ctx context.Context, id, password, from string) (int64, io.ReadCloser, error) {
	if err := s.limits.take("send-ip:"+from, 60, time.Minute); err != nil {
		return 0, nil, err
	}
	if s.limits.over("send-password:"+id, 10, 10*time.Minute) {
		return 0, nil, ErrRateLimited
	}
	var size int64
	err := s.write(ctx, nil, func(st *state, _ who) error {
		r, ok := getSend(st.tx, id)
		if !ok || !r.available(st.now) || r.Type != SendFile || !idOK(r.ID) {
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
		size = r.FileSize
		st.record(events.Event{Actor: "anonymous", Via: "send", Action: "vault.send.access", Object: r.ID,
			Detail: "file download, view " + strconv.Itoa(r.Views), IP: from})
		return putSend(st.tx, r)
	})
	if err != nil {
		return 0, nil, err
	}
	f, err := os.Open(s.sendPath(id))
	if err != nil {
		s.d.Log.Error("a Send's file is missing", "send", id)
		return 0, nil, ErrState
	}
	if info, err := f.Stat(); err != nil || info.Size() != size {
		_ = f.Close()
		s.d.Log.Error("a Send's file is not the length it was made with", "send", id)
		return 0, nil, ErrState
	}
	return size, f, nil
}

// sweepSendFiles removes the files no Send names: those of Sends deleted while their removal failed,
// and uploads that never finished, once they are an hour old.
func (s *Service) sweepSendFiles() int {
	named := map[string]bool{}
	err := s.d.Store.Storage().View(func(tx kv.Tx) error {
		tx.Range(sendsBucket, kvRangeAll, func(k, _ []byte) bool {
			named[string(k)] = true
			return true
		})
		return nil
	})
	if err != nil {
		return 0
	}
	files, err := os.ReadDir(s.d.SendDir)
	if err != nil {
		return 0
	}
	cut := s.d.Now().Add(-orphanAge)
	removed := 0
	for _, f := range files {
		if f.IsDir() || named[f.Name()] {
			continue
		}
		info, err := f.Info()
		if err != nil || info.ModTime().After(cut) {
			continue
		}
		if os.Remove(filepath.Join(s.d.SendDir, f.Name())) == nil {
			removed++
		}
	}
	return removed
}
