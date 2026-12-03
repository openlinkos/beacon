package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/kv"
)

// Remembered devices: a browser where a person finished the second step of a sign-in and asked to be
// remembered skips that step for RememberFor, with the password still asked every time. The browser
// holds a random token in a cookie; Beacon keeps only its SHA-256, bound to the account. They are listed
// and revoked on My account, and all of them go when the password changes or is reset, when two-factor
// sign-in is turned off or reset, when the last second factor goes, and with the account.

var bucketRemembered = []byte("remembered_devices")

const (
	// RememberFor is how long a remembered device skips the second step.
	RememberFor = 30 * 24 * time.Hour
	// maxRemembered is how many devices an account keeps remembered; a new one beyond it replaces the
	// oldest.
	maxRemembered = 20
)

// RememberedDevice is a browser that skips the second step of a sign-in for User until Expires. Address
// and UserAgent are where it was remembered from; LastUsed when it last skipped the step.
type RememberedDevice struct {
	Hash      string    `json:"hash"`
	User      string    `json:"user"`
	Address   string    `json:"address,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
	LastUsed  time.Time `json:"last_used,omitzero"`
}

// ID names a remembered device without its token: the start of its hash.
func (d RememberedDevice) ID() string { return d.Hash[:16] }

func hashRemembered(token string) string {
	sum := sha256.Sum256([]byte("remember:" + token))
	return hex.EncodeToString(sum[:])
}

// RememberedID is the ID of the remembered device whose token this is, to tell a browser its own.
func RememberedID(token string) string { return hashRemembered(token)[:16] }

// RememberDevice remembers a browser for username, which must have a second factor, and returns the
// token for its cookie, which is not stored. Devices that expired are forgotten on the way, and the
// account's oldest beyond maxRemembered. record gives the audit entries written with it.
func (s *Store) RememberDevice(username string, info SessionInfo, record func(RememberedDevice) []AuditEntry) (string, RememberedDevice, error) {
	token, err := randomID(32)
	if err != nil {
		return "", RememberedDevice{}, err
	}
	now := s.now().UTC()
	d := RememberedDevice{Hash: hashRemembered(token), User: username, Address: clip(info.Address, 64), UserAgent: clip(info.UserAgent, 256),
		Created: now, Expires: now.Add(RememberFor)}
	v, err := json.Marshal(d)
	if err != nil {
		return "", RememberedDevice{}, err
	}
	err = s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		a, ok := getAccount(tx, username)
		if !ok {
			return ErrNotFound
		}
		if !a.HasSecondFactor() {
			return ErrTwoFactorOff
		}
		var old [][]byte
		var mine []RememberedDevice
		tx.Range(bucketRemembered, kv.Range{}, func(k, v []byte) bool {
			var x RememberedDevice
			switch {
			case json.Unmarshal(v, &x) != nil || !now.Before(x.Expires):
				old = append(old, append([]byte(nil), k...))
			case x.User == username:
				mine = append(mine, x)
			}
			return true
		})
		slices.SortFunc(mine, func(a, b RememberedDevice) int { return a.Created.Compare(b.Created) })
		for len(mine) >= maxRemembered {
			old, mine = append(old, []byte(mine[0].Hash)), mine[1:]
		}
		for _, k := range old {
			if err := tx.Delete(bucketRemembered, k); err != nil {
				return err
			}
		}
		if err := tx.Put(bucketRemembered, []byte(d.Hash), v); err != nil {
			return err
		}
		if record != nil {
			return s.appendRecords(raw, record(d))
		}
		return nil
	})
	if err != nil {
		return "", RememberedDevice{}, err
	}
	return token, d, nil
}

// RememberedDeviceFor reports whether the browser with this token is remembered for username now, whose
// account still has a second factor, and notes its use.
func (s *Store) RememberedDeviceFor(token, username string) (RememberedDevice, bool) {
	if token == "" || username == "" {
		return RememberedDevice{}, false
	}
	var d RememberedDevice
	found := false
	now := s.now().UTC()
	key := []byte(hashRemembered(token))
	_ = s.db.Update(func(tx kv.Tx) error {
		v := tx.Get(bucketRemembered, key)
		if v == nil {
			return nil
		}
		if err := json.Unmarshal(v, &d); err != nil {
			return err
		}
		if d.User != username || !now.Before(d.Expires) {
			return nil
		}
		if a, ok := getAccount(tx, username); !ok || !a.HasSecondFactor() {
			return nil
		}
		d.LastUsed = now
		b, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if err := tx.Put(bucketRemembered, key, b); err != nil {
			return err
		}
		found = true
		return nil
	})
	if !found {
		return RememberedDevice{}, false
	}
	return d, true
}

// RememberedDevices lists the account's remembered devices that have not expired, the newest first.
func (s *Store) RememberedDevices(username string) []RememberedDevice {
	out := []RememberedDevice{}
	now := s.now()
	_ = s.db.View(func(tx kv.Tx) error {
		tx.Range(bucketRemembered, kv.Range{}, func(_, v []byte) bool {
			var d RememberedDevice
			if json.Unmarshal(v, &d) == nil && d.User == username && now.Before(d.Expires) {
				out = append(out, d)
			}
			return true
		})
		return nil
	})
	slices.SortFunc(out, func(a, b RememberedDevice) int { return b.Created.Compare(a.Created) })
	return out
}

// ForgetRememberedDevice stops one of the account's devices skipping the second step, by its ID. It
// takes access away, so it is made whether or not the audit log can be written; the caller records it.
func (s *Store) ForgetRememberedDevice(username, id string) (RememberedDevice, error) {
	var gone RememberedDevice
	err := s.db.Update(func(tx kv.Tx) error {
		if len(id) != 16 {
			return ErrNotFound
		}
		found := false
		tx.Range(bucketRemembered, kv.Range{}, func(_, v []byte) bool {
			var d RememberedDevice
			if json.Unmarshal(v, &d) == nil && d.User == username && d.ID() == id {
				gone, found = d, true
			}
			return !found
		})
		if !found {
			return ErrNotFound
		}
		return tx.Delete(bucketRemembered, []byte(gone.Hash))
	})
	return gone, err
}

// ForgetRememberedDevices stops every device of the account skipping the second step, and reports how
// many there were.
func (s *Store) ForgetRememberedDevices(username string) (int, error) {
	n := 0
	err := s.db.Update(func(tx kv.Tx) error {
		var err error
		n, err = forgetRemembered(tx, username)
		return err
	})
	return n, err
}

// forgetRemembered deletes the account's remembered devices in tx, and counts them.
func forgetRemembered(tx kv.Tx, username string) (int, error) {
	var keys [][]byte
	tx.Range(bucketRemembered, kv.Range{}, func(k, v []byte) bool {
		var d RememberedDevice
		if json.Unmarshal(v, &d) == nil && d.User == username {
			keys = append(keys, append([]byte(nil), k...))
		}
		return true
	})
	for _, k := range keys {
		if err := tx.Delete(bucketRemembered, k); err != nil {
			return 0, err
		}
	}
	return len(keys), nil
}
