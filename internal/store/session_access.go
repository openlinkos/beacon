package store

import (
	"encoding/json"
	"time"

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
	clusters  map[string]bool           // the clusters it covers (Principal.CoversCluster), for their sessions in pods
	databases map[string]bool           // the databases it covers (Principal.CoversDatabase), for their sessions
}

type sessionMachine struct {
	registration string
	added        time.Time
}

// SessionAccess evaluates session visibility for the principal resolved for this request.
func (s *Store) SessionAccess(p Principal) SessionAccess {
	access := SessionAccess{details: p.Has("sessions:read") || p.Has("machines:ssh") || p.Has(ClusterKubeScope)}
	access.metadata = access.details || p.Has("status:read")
	if !access.metadata {
		return access
	}
	if p.IsEvery() {
		access.every = true
		return access
	}
	access.clusters = map[string]bool{}
	for _, name := range s.ClustersCovered(p) {
		access.clusters[name] = true
	}
	access.databases = map[string]bool{}
	for _, name := range s.DatabasesCovered(p) {
		access.databases[name] = true
	}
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

// Visible reports whether the principal may see the record's session metadata. An owner sees every
// session. Anyone else sees the sessions of the current enrolments their access covers; with access to
// all machines also those of machines no longer enrolled, and of their earlier enrolments.
func (a SessionAccess) Visible(r SessionRecord) bool {
	switch {
	case !a.metadata:
		return false
	case a.every:
		return true
	}
	if cluster, ok := TargetCluster(r.Machine); ok { // a session in a pod: whoever covers its cluster now
		return a.clusters[cluster]
	}
	if database, ok := TargetDatabase(r.Machine); ok { // a session on a database: whoever covers it now
		return a.databases[database]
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

// ClusterTargets are the record's names (ClusterTarget) of the clusters whose sessions in pods the
// principal sees, for narrowing records to what it may see; nil for an owner, who sees all of them.
func (a SessionAccess) ClusterTargets() []string {
	if a.every || !a.metadata {
		return nil
	}
	out := make([]string, 0, len(a.clusters))
	for c := range a.clusters {
		out = append(out, ClusterTarget(c))
	}
	return out
}

// DatabaseTargets are the record's names (DatabaseTarget) of the databases whose sessions the principal
// sees, for narrowing records to what it may see; nil for an owner, who sees all of them.
func (a SessionAccess) DatabaseTargets() []string {
	if a.every || !a.metadata {
		return nil
	}
	out := make([]string, 0, len(a.databases))
	for d := range a.databases {
		out = append(out, DatabaseTarget(d))
	}
	return out
}
