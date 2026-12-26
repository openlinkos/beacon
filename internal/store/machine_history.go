package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

var (
	bucketMachineRevisions = []byte("machine_revisions")
	machineUser            = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	ErrMachineVersion      = errors.New("no such version in this machine's current registration")
	ErrMachineUser         = errors.New("invalid account name")
)

func ValidMachineUser(user string) bool { return machineUser.MatchString(user) }

// Registration identifies the machine enrolment independently of its editable settings.
func (m Machine) Registration() string {
	at := m.Added.UTC().Format(time.RFC3339Nano)
	if m.LegacyHistory {
		return "0-" + at
	}
	return strconv.FormatInt(m.HistoryStart, 10) + "-" + at
}

// MonitorMachine records the enrolment designated for a service when an incident opened.
type MonitorMachine struct {
	Service      string `json:"service"`
	Name         string `json:"name"`
	Registration string `json:"registration"`
}

// MachineMetadata is the restorable part of a registration.
type MachineMetadata struct {
	User     string            `json:"user"`
	Critical bool              `json:"critical"`
	Note     string            `json:"note"`
	Accounts []MachineAccount  `json:"accounts,omitempty"`
	Platform string            `json:"platform,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Groups   []string          `json:"groups,omitempty"`
	// Databases are its database ports; a version from before they were declared has none.
	Databases []MachineDatabase `json:"databases,omitempty"`
	// Gateway is the machine it was reached through (machine_gateway.go); none for a machine dialled at
	// its address or behind NAT.
	Gateway string `json:"gateway,omitempty"`
}

func (m Machine) metadata() MachineMetadata {
	normalAssets(&m)
	return MachineMetadata{User: m.User, Critical: m.Critical, Note: m.Note, Accounts: m.Accounts, Platform: m.Platform,
		Labels: m.Labels, Groups: m.Groups, Databases: m.Databases, Gateway: m.Gateway}
}

// apply sets the machine's restorable settings to md's. Groups that no longer exist are left out; a
// gateway that can no longer be one is refused when the machine is written (checkGateway).
func (md MachineMetadata) apply(tx kv.Tx, m *Machine) {
	m.User, m.Critical, m.Note, m.Accounts, m.Platform, m.Labels = md.User, md.Critical, md.Note, slices.Clone(md.Accounts), md.Platform, maps.Clone(md.Labels)
	m.Databases, m.Gateway = slices.Clone(md.Databases), md.Gateway
	m.Groups = slices.DeleteFunc(slices.Clone(md.Groups), func(id string) bool { return tx.Get(bucketMachineGroups, []byte(id)) == nil })
}

type MachineRevision struct {
	Version  int64           `json:"version"`
	At       time.Time       `json:"time"`
	Actor    string          `json:"actor"`
	Via      string          `json:"via"`
	Action   string          `json:"action"`
	Restored int64           `json:"restored_version,omitempty"`
	Metadata MachineMetadata `json:"metadata"`
}

type MachineHistory struct {
	Version   int64             `json:"version"`
	Revisions []MachineRevision `json:"revisions"`
}

type MachineMetadataUpdate struct {
	Note      *string            `json:"note,omitempty"`
	Critical  *bool              `json:"critical,omitempty"`
	User      *string            `json:"user,omitempty"` // the default account
	Accounts  *[]MachineAccount  `json:"accounts,omitempty"`
	Platform  *string            `json:"platform,omitempty"`
	Labels    *map[string]string `json:"labels,omitempty"`
	Groups    *[]string          `json:"groups,omitempty"`
	Databases *[]MachineDatabase `json:"databases,omitempty"` // every database port, replacing them
	// Gateway is the machine it is reached through, "" for none: a change of its route
	// (machine_gateway.go).
	Gateway   *string `json:"gateway,omitempty"`
	IfVersion *int64  `json:"if_version,omitempty"`
}

func machineIn(tx kv.Tx, name string) (Machine, error) {
	var m Machine
	raw := tx.Get(bucketMachines, []byte(name))
	if raw == nil {
		return m, ErrNotFound
	}
	err := json.Unmarshal(raw, &m)
	return m, err
}

func writeMachine(tx kv.Tx, m Machine) error {
	normalAssets(&m)
	if !MachineName.MatchString(m.Name) {
		return fmt.Errorf("machine name %q: use lower case letters, digits and dashes", m.Name)
	}
	if fp := m.ConnectorFingerprint; m.Connector() && fp != "" {
		if holder := keyHolder(tx, fp); holder != "" {
			return fmt.Errorf("%w: the key %s belongs to %s", ErrExists, fp, holder)
		}
		if other, ok := machineByConnectorKey(tx, fp); ok && other.Name != m.Name {
			return fmt.Errorf("%w: the key %s is machine %s's connector key", ErrExists, fp, other.Name)
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return tx.Put(bucketMachines, []byte(m.Name), b)
}

func machineHistoryPrefix(m Machine) []byte {
	return append(append([]byte(m.Name), 0), versionKey(m.HistoryStart)...)
}

func machineRevisionKey(m Machine, v int64) []byte {
	return append(machineHistoryPrefix(m), versionKey(v)...)
}

func (s *Store) startMachineHistory(tx kv.Tx, m *Machine, action, via string) error {
	m.HistoryStart, m.LegacyHistory = 0, false
	at := m.Added
	if at.IsZero() {
		at = s.now().UTC()
	}
	if err := recordMachineRevision(tx, m, MachineRevision{At: at, Actor: m.AddedBy, Via: via, Action: action}); err != nil {
		return err
	}
	return writeMachine(tx, *m)
}

// RegisterMachine atomically starts a new history when a machine is enrolled or explicitly replaced.
// previous is the registration as read before any host key discovery, or nil for a new machine. A machine
// that would be another's second record is refused (ErrMachineAlias, machine_alias.go).
func (s *Store) RegisterMachine(m Machine, previous *Machine, via string) (Machine, error) {
	return s.registerMachine(m, previous, via, nil, nil)
}

func (s *Store) registerMachine(m Machine, previous *Machine, via string, check func(before, after Machine) error, record Record[Machine]) (Machine, error) {
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		old, err := machineIn(tx, m.Name)
		switch {
		case err != nil && !errors.Is(err, ErrNotFound):
			return err
		case previous == nil && err == nil:
			return ErrExists
		case previous != nil && (err != nil || !MachineEqual(old, *previous)):
			return ErrConflict
		}
		if err := s.unheld(MachineHold(m.Name)); err != nil {
			return err
		}
		if err := checkAlias(tx, m); err != nil {
			return err
		}
		normalAssets(&m)
		if err := checkAssets(tx, m); err != nil {
			return err
		}
		if err := checkGateway(tx, m); err != nil {
			return err
		}
		if err := checkProtocol(tx, m); err != nil {
			return err
		}
		if check != nil {
			if err := check(old, m); err != nil {
				return err
			}
		}
		if err := s.startMachineHistory(tx, &m, "registered", via); err != nil {
			return err
		}
		if _, err := dropMachineLogins(tx, m.Name, nil); err != nil { // a device registered again keeps no login
			return err
		}
		if !sameMachine(old, m) { // nor does what Beacon reached through the machine that had the name
			if err := s.dropLoginsThrough(tx, raw, m, err == nil, via); err != nil {
				return err
			}
		}
		if record != nil {
			return s.appendRecords(raw, record(old, m))
		}
		return nil
	})
	return m, err
}

func recordMachineRevision(tx kv.Tx, m *Machine, rev MachineRevision) error {
	n, err := tx.NextSequence(bucketMachineRevisions)
	if err != nil {
		return err
	}
	m.MetadataVersion = int64(n)
	if m.HistoryStart == 0 {
		m.HistoryStart = m.MetadataVersion
	}
	rev.Version, rev.Metadata = m.MetadataVersion, m.metadata()
	b, err := json.Marshal(rev)
	if err != nil {
		return err
	}
	return tx.Put(bucketMachineRevisions, machineRevisionKey(*m, rev.Version), b)
}

// UpdateMachineIdentity mutates the current registration in a write transaction. A caller can
// install connector or host keys alongside metadata updates without writing a stale machine back. A
// change that makes the machine another's second record is refused (ErrMachineAlias).
func (s *Store) UpdateMachineIdentity(name string, same func(Machine) bool, change func(*Machine)) (Machine, error) {
	return s.updateMachineIdentity(name, same, change, nil)
}

func (s *Store) updateMachineIdentity(name string, same func(Machine) bool, change func(*Machine), record Record[Machine]) (Machine, error) {
	var m Machine
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		before, err := machineIn(tx, name)
		if err != nil {
			return err
		}
		if !same(before) {
			return ErrConflict
		}
		if err := s.unheld(MachineHold(name)); err != nil {
			return err
		}
		m = before
		change(&m)
		if err := checkAlias(tx, m); err != nil {
			return err
		}
		if err := writeMachine(tx, m); err != nil {
			return err
		}
		if record == nil {
			return nil
		}
		return s.appendRecords(raw, record(before, m))
	})
	return m, err
}

// MachineMetadataHistory returns the most recent snapshots of the current registration and its
// version in the same read transaction. Older enrolments and their keys are outside this history.
func (s *Store) MachineMetadataHistory(name string, before int64, limit int) (MachineHistory, error) {
	out := MachineHistory{Revisions: []MachineRevision{}}
	err := s.db.View(func(tx kv.Tx) error {
		m, err := machineIn(tx, name)
		if err != nil {
			return err
		}
		out.Version = m.MetadataVersion
		r := kv.Range{Reverse: true, Prefix: machineHistoryPrefix(m)}
		if before > 0 {
			r.Start = machineRevisionKey(m, before)
		}
		var decodeErr error
		tx.Range(bucketMachineRevisions, r, func(_ []byte, b []byte) bool {
			var item MachineRevision
			if decodeErr = json.Unmarshal(b, &item); decodeErr != nil {
				return false
			}
			out.Revisions = append(out.Revisions, item)
			return len(out.Revisions) < limit
		})
		return decodeErr
	})
	return out, err
}

// PatchMachineMetadata applies an edit or copies an older snapshot under the expected version. The
// returned before and after, and the new revision, describe the same atomic update. check, if given,
// decides in the same transaction whether the change from before to after may be made; its error is
// returned and nothing is written.
func (s *Store) PatchMachineMetadata(name string, patch MachineMetadataUpdate, restore int64, actor, via string, check func(before, after Machine) error, why ...Cause) (Machine, Machine, error) {
	var before, after Machine
	err := s.db.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		var err error
		before, err = machineIn(tx, name)
		if err != nil {
			return err
		}
		if restore > 0 && patch.IfVersion == nil || patch.IfVersion != nil && *patch.IfVersion != before.MetadataVersion {
			return ErrConflict
		}
		after = before
		rev := MachineRevision{At: s.now().UTC(), Actor: actor, Via: via, Action: "edited", Restored: restore}
		if restore > 0 {
			b := tx.Get(bucketMachineRevisions, machineRevisionKey(before, restore))
			if b == nil {
				return ErrMachineVersion
			}
			var prev MachineRevision
			if err := json.Unmarshal(b, &prev); err != nil {
				return err
			}
			prev.Metadata.apply(tx, &after)
			rev.Action = "restored"
		} else {
			patch.apply(&after)
		}
		normalAssets(&after)
		if (restore > 0 || patch.User != nil) && !ValidMachineUser(after.User) {
			return ErrMachineUser
		}
		if err := checkAssets(tx, after); err != nil {
			return err
		}
		if machineMetadataEqual(after.metadata(), before.metadata()) {
			return nil
		}
		if after.Gateway != before.Gateway { // a change of route: through a gateway that may be one, to no other machine's
			if err := s.unheldVersion(MachineHold(name)); err != nil {
				return err
			}
			if err := checkGateway(tx, after); err != nil {
				return err
			}
			if err := checkAlias(tx, after); err != nil {
				return err
			}
		}
		if check != nil {
			if err := check(before, after); err != nil {
				return err
			}
		}
		if after.HistoryStart == 0 { // installations that already had machines gain a baseline before the first edit
			base := before
			if err := recordMachineRevision(tx, &base, MachineRevision{At: rev.At, Action: "baseline"}); err != nil {
				return err
			}
			after.HistoryStart, after.LegacyHistory = base.HistoryStart, true
		}
		if err := recordMachineRevision(tx, &after, rev); err != nil {
			return err
		}
		if err := writeMachine(tx, after); err != nil {
			return err
		}
		keep := keptAccounts(after)
		if after.Gateway != before.Gateway { // another machine would see the login typed
			keep = nil
		}
		gone, err := dropMachineLogins(tx, name, keep) // an account gone takes its login with it
		if err != nil {
			return err
		}
		event := machineMetadataAudit(before, after, rev, gone)
		event.Context = causeContext(why)
		return s.audit.AppendTx(raw, &event)
	})
	return before, after, err
}

// machineMetadataAudit is the entry of a machine's change, with which gone logins Beacon kept for it went.
func machineMetadataAudit(before, after Machine, rev MachineRevision, gone int) events.Event {
	event := events.Event{Time: rev.At, Actor: rev.Actor, Via: rev.Via, Action: "machine_update", Object: after.Name}
	if rev.Restored > 0 {
		event.Action = "machine_restore"
		event.Detail = fmt.Sprintf("restored version %d as %d", rev.Restored, after.MetadataVersion)
	} else {
		event.Detail = fmt.Sprintf("version %d; note %q -> %q; critical %v -> %v; user %s -> %s", after.MetadataVersion,
			before.Note, after.Note, before.Critical, after.Critical, before.User, after.User)
		if a, b := strings.Join(before.AccountNames(), ","), strings.Join(after.AccountNames(), ","); a != b {
			event.Detail += "; accounts " + a + " -> " + b
		}
		if a, b := strings.Join(before.Groups, ","), strings.Join(after.Groups, ","); a != b {
			event.Detail += "; groups " + a + " -> " + b
		}
		if !maps.Equal(before.Labels, after.Labels) {
			event.Detail += "; labels " + labelText(before.Labels) + " -> " + labelText(after.Labels)
		}
		if before.PlatformName() != after.PlatformName() {
			event.Detail += "; platform " + before.PlatformName() + " -> " + after.PlatformName()
		}
		if a, b := DatabasesText(before.Databases), DatabasesText(after.Databases); a != b {
			event.Detail += "; databases " + a + " -> " + b
		}
		if before.Gateway != after.Gateway {
			event.Detail += "; gateway " + gatewayText(before.Gateway) + " -> " + gatewayText(after.Gateway)
			if gone > 0 {
				event.Detail += "; kept logins forgotten (the route changed)"
			}
		}
	}
	return event
}

func (p MachineMetadataUpdate) apply(m *Machine) {
	if p.Accounts != nil {
		m.Accounts = slices.Clone(*p.Accounts)
		if len(m.Accounts) > 0 && !slices.ContainsFunc(m.Accounts, func(a MachineAccount) bool { return a.Name == m.User }) {
			m.User = m.Accounts[0].Name // the default account went: the first listed is the default now
		}
	}
	if p.User != nil {
		m.Accounts = m.AccountList()
		if !slices.ContainsFunc(m.Accounts, func(a MachineAccount) bool { return a.Name == *p.User }) {
			m.Accounts[0] = MachineAccount{Name: *p.User} // a new default account takes the old default's place
		}
		m.User = *p.User
	}
	if p.Platform != nil {
		m.Platform = *p.Platform
	}
	if p.Labels != nil {
		m.Labels = maps.Clone(*p.Labels)
	}
	if p.Groups != nil {
		m.Groups = slices.Clone(*p.Groups)
	}
	if p.Databases != nil {
		m.Databases = slices.Clone(*p.Databases)
	}
	if p.Note != nil {
		m.Note = strings.TrimSpace(*p.Note)
	}
	if p.Gateway != nil {
		m.Gateway = strings.TrimSpace(*p.Gateway)
	}
	if p.Critical != nil {
		m.Critical = *p.Critical
	}
}
