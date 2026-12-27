package store

import (
	"database/sql"
	"encoding/binary"
	"strings"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

var (
	bucketSettings     = []byte("settings")
	keySettingsVersion = []byte("version")
	keySettingsBody    = []byte("config")
	keySettingsSecrets = []byte("secrets")
	keySettingsSSH     = []byte("ssh_keys")
	keySettingsDefault = []byte("defaulted") // the settings a new install took Beacon's defaults for (TakeDefaulted)
)

// StoredSettings holds the serialized runtime settings, encrypted secrets and SSH keys from the database.
type StoredSettings struct {
	Version int64
	Config  []byte
	Secrets []byte
	SSHKeys []byte
}

// LoadSettings reads the stored runtime settings, encrypted secrets and SSH keys.
func (s *Store) LoadSettings() (StoredSettings, error) {
	var out StoredSettings
	err := s.view(func(tx kv.Tx) error {
		if raw := tx.Get(bucketSettings, keySettingsVersion); len(raw) == 8 {
			out.Version = int64(binary.BigEndian.Uint64(raw))
		}
		if b := tx.Get(bucketSettings, keySettingsBody); len(b) > 0 {
			out.Config = append([]byte(nil), b...)
		}
		if b := tx.Get(bucketSettings, keySettingsSecrets); len(b) > 0 {
			out.Secrets = append([]byte(nil), b...)
		}
		if b := tx.Get(bucketSettings, keySettingsSSH); len(b) > 0 {
			out.SSHKeys = append([]byte(nil), b...)
		}
		return nil
	})
	return out, err
}

// InitSettingsSeeds stores initial settings/secrets/SSH keys when absent without requiring a human actor.
// defaulted, with the first settings, names those of them that are Beacon's defaults rather than the
// seed's, for whoever chooses them first (TakeDefaulted).
func (s *Store) InitSettingsSeeds(cfgBytes, secretBytes, sshBytes []byte, defaulted []string) (int64, error) {
	var ver int64
	err := s.db.Update(func(tx kv.Tx) error {
		if raw := tx.Get(bucketSettings, keySettingsVersion); len(raw) == 8 {
			ver = int64(binary.BigEndian.Uint64(raw))
		}
		if ver == 0 && len(cfgBytes) > 0 {
			ver = 1
			var buf [8]byte
			binary.BigEndian.PutUint64(buf[:], uint64(ver))
			if err := tx.Put(bucketSettings, keySettingsVersion, buf[:]); err != nil {
				return err
			}
			if err := tx.Put(bucketSettings, keySettingsBody, cfgBytes); err != nil {
				return err
			}
			if len(defaulted) > 0 {
				if err := tx.Put(bucketSettings, keySettingsDefault, []byte(strings.Join(defaulted, ","))); err != nil {
					return err
				}
			}
		}
		if len(secretBytes) > 0 && len(tx.Get(bucketSettings, keySettingsSecrets)) == 0 {
			if err := tx.Put(bucketSettings, keySettingsSecrets, secretBytes); err != nil {
				return err
			}
		}
		if len(sshBytes) > 0 && len(tx.Get(bucketSettings, keySettingsSSH)) == 0 {
			if err := tx.Put(bucketSettings, keySettingsSSH, sshBytes); err != nil {
				return err
			}
		}
		return nil
	})
	return ver, err
}

// Defaulted names the settings TakeDefaulted would, and leaves them.
func (s *Store) Defaulted() ([]string, error) {
	var out []string
	err := s.db.View(func(tx kv.Tx) error {
		if v := tx.Get(bucketSettings, keySettingsDefault); len(v) > 0 {
			out = strings.Split(string(v), ",")
		}
		return nil
	})
	return out, err
}

// TakeDefaulted names the settings a new install took Beacon's defaults for, and forgets them: they are
// one person's to choose, the first owner's (config.Manager.FirstOwner).
func (s *Store) TakeDefaulted() ([]string, error) {
	var out []string
	err := s.db.Update(func(tx kv.Tx) error {
		if v := tx.Get(bucketSettings, keySettingsDefault); len(v) > 0 {
			out = strings.Split(string(v), ",")
			return tx.Delete(bucketSettings, keySettingsDefault)
		}
		return nil
	})
	return out, err
}

// CommitSettings atomically updates the runtime settings and encrypted secrets, checking expectVersion (>0)
// and recording an immutable audit event in the same SQL transaction.
func (s *Store) CommitSettings(actor, via, detail string, expectVersion int64, cfgBytes, secretBytes []byte, why ...Cause) (int64, error) {
	var next int64
	err := s.updateBoth(func(tx kv.Tx, raw *sql.Tx) (err error) {
		if next, err = putSettings(tx, expectVersion, cfgBytes, secretBytes); err != nil {
			return err
		}
		return s.AppendAuditTx(raw, events.Event{
			Actor:  actor,
			Via:    via,
			Action: "settings.update",
			Object: "system",
			Detail: detail, Context: causeContext(why),
		})
	})
	return next, err
}

// KeepSettings is CommitSettings for settings that alerts go by whether or not the database takes them: what
// it refuses is kept in memory (kept.go), as Unsaved then says.
func (s *Store) KeepSettings(expectVersion int64, cfgBytes, secretBytes []byte, entry AuditEntry) (int64, error) {
	var next int64
	err := s.keep(func(tx kv.Tx) (err error) {
		next, err = putSettings(tx, expectVersion, cfgBytes, secretBytes)
		return err
	}, entry)
	return next, err
}

func putSettings(tx kv.Tx, expectVersion int64, cfgBytes, secretBytes []byte) (int64, error) {
	var cur int64
	if b := tx.Get(bucketSettings, keySettingsVersion); len(b) == 8 {
		cur = int64(binary.BigEndian.Uint64(b))
	}
	if expectVersion > 0 && cur != expectVersion {
		return 0, ErrConflict
	}
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(cur+1))
	if err := tx.Put(bucketSettings, keySettingsVersion, buf[:]); err != nil {
		return 0, err
	}
	if err := tx.Put(bucketSettings, keySettingsBody, cfgBytes); err != nil {
		return 0, err
	}
	if secretBytes != nil {
		if err := tx.Put(bucketSettings, keySettingsSecrets, secretBytes); err != nil {
			return 0, err
		}
	}
	return cur + 1, nil
}
