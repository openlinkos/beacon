package store

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// SessionAccess is a request's view of session metadata and detail permissions. For a principal whose
// machine access is limited (anything short of an owner's) it captures the current enrolments it covers
// once, so list filters do not need nested reads.
type SessionAccess struct {
	metadata  bool
	details   bool
	every     bool
	all       bool
	machines  map[string]sessionMachine // the enrolled machines the principal covers
	clusters  map[string]time.Time      // the clusters it covers (Principal.CoversCluster), and when each was added, for their sessions in pods
	databases map[string]time.Time      // the databases it covers (Principal.CoversDatabase), and when each was added, for their sessions
}

type sessionMachine struct {
	registration string
	added        time.Time
}

// SessionAccess evaluates session visibility for the principal resolved for this request.
func (s *Store) SessionAccess(p Principal) SessionAccess {
	access := SessionAccess{details: p.Has("sessions:read") || p.Has("machines:ssh") || p.Has(ClusterKubeScope) || p.Has(AuditScope)}
	access.metadata = access.details || p.Has("status:read")
	if !access.metadata {
		return access
	}
	if p.ReadsEveryRecord() {
		access.every = true
		return access
	}
	access.clusters, access.databases = s.ClustersCovered(p), s.DatabasesCovered(p)
	if p.NoMachines() {
		return access
	}
	access.all = p.IsAll()
	access.machines = map[string]sessionMachine{}
	err := s.db.View(func(tx kv.Tx) error {
		var decodeErr error
		tx.Range(bucketMachines, kv.Range{}, func(_, v []byte) bool {
			var m Machine
			if decodeErr = json.Unmarshal(v, &m); decodeErr != nil {
				return false
			}
			if p.MachineAccess.Covers(m.Name) {
				access.machines[m.Name] = sessionMachine{registration: m.Registration(), added: m.Added}
			}
			return true
		})
		return decodeErr
	})
	if err != nil { // nothing is visible when the enrolments cannot be read
		access.all = false
		clear(access.machines)
	}
	return access
}

// SessionReach is SessionAccess for doing something to a session, not reading it: an auditor's reading of
// every record (AuditScope) brings no session within reach.
func (s *Store) SessionReach(p Principal) SessionAccess {
	p.Scopes = slices.DeleteFunc(slices.Clone(p.Scopes), func(sc string) bool { return sc == AuditScope })
	return s.SessionAccess(p)
}

// Every reports whether the access sees every session.
func (a SessionAccess) Every() bool { return a.every }

// Visible reports whether the principal may see the record's session metadata. An owner and an auditor see
// every session. Anyone else sees the sessions of the current enrolments their access covers; with access to
// all machines also those of machines no longer enrolled, and of their earlier enrolments. Of a cluster or
// a database they cover they see the sessions since it was added: the name may have been another's before.
func (a SessionAccess) Visible(r SessionRecord) bool {
	switch {
	case !a.metadata:
		return false
	case a.every:
		return true
	}
	if cluster, ok := TargetCluster(r.Machine); ok { // a session in a pod: whoever covers its cluster now
		added, covered := a.clusters[cluster]
		return covered && !r.Started.Before(added)
	}
	if database, ok := TargetDatabase(r.Machine); ok { // a session on a database: whoever covers it now
		added, covered := a.databases[database]
		return covered && !r.Started.Before(added)
	}
	m, ok := a.machines[r.Machine]
	if !ok {
		return a.all // not enrolled now
	}
	if r.MachineRegistration != "" {
		if r.MachineRegistration == m.registration {
			return true
		}
		return a.all
	}
	// Legacy rows lack an enrolment ID. Their timestamps must place them on the current
	// registration; missing timestamps cannot establish that.
	if !r.Started.IsZero() && !m.added.IsZero() && !r.Started.Before(m.added) {
		return true
	}
	return a.all
}

// Details reports whether the principal may see commands, transcripts and recordings for records
// it can see. Check Visible even when Details is true.
func (a SessionAccess) Details() bool { return a.details }

// RecordScope is which command records and file transfers someone may see: those of the machines named,
// and of the clusters and databases (ClusterTarget, DatabaseTarget), of each from a time on when it has
// one. A nil RecordScope is an owner's, an auditor's, and Beacon's own: every record.
type RecordScope struct {
	Machines []string
	Since    map[string]time.Time
}

// Holds reports whether a record of machine at a time is in the scope.
func (r *RecordScope) Holds(machine string, at time.Time) bool {
	return r == nil || slices.Contains(r.Machines, machine) && !at.Before(r.Since[machine])
}

// none reports whether the scope holds no record at all.
func (r *RecordScope) none() bool { return r != nil && len(r.Machines) == 0 }

// narrow has f select the records of the scope only.
func (r *RecordScope) narrow(f *events.Filter) {
	if r != nil {
		f.Objects, f.Since = r.Machines, r.Since
	}
}

// RecordScope is what of the command records and file transfers p may see: nothing (ok false) without
// the scopes that read sessions; every record for an owner or an auditor (nil); anyone else the records of the machines
// enrolled now that it covers, and of the clusters and databases it covers, never nil, so that covering
// nothing sees nothing. As its sessions (SessionAccess.Visible), they are those since the machine, the
// cluster or the database was added: the name may have been another's before. With access to all machines
// a machine's earlier enrolments are among them.
func (s *Store) RecordScope(p Principal) (*RecordScope, bool) {
	access := s.SessionAccess(p)
	if !access.Details() {
		return nil, false
	}
	if p.ReadsEveryRecord() {
		return nil, true
	}
	out := &RecordScope{Machines: []string{}, Since: map[string]time.Time{}}
	add := func(name string, added time.Time) {
		out.Machines, out.Since[name] = append(out.Machines, name), added
	}
	for name, m := range access.machines {
		out.Machines = append(out.Machines, name)
		if !access.all {
			out.Since[name] = m.added
		}
	}
	for name, added := range access.clusters {
		add(ClusterTarget(name), added)
	}
	for name, added := range access.databases {
		add(DatabaseTarget(name), added)
	}
	slices.Sort(out.Machines)
	return out, true
}
