package bridge

import (
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// FilterSessionAudit removes command previews when the reader has limited session access.
// The audit records name the machine but carry no enrolment identifier. A machine-bound
// reader can retrieve commands from the corresponding authorised session instead. A reader
// with access to all machines keeps the previews of every machine. What was done on a Kubernetes cluster (the kube_ actions: requests, their
// bodies, sessions in pods) keeps its detail, path and body for an owner and for whoever covers
// the cluster with the scopes that read sessions; anyone else sees who did what to which
// resource, without them. A session on a database keeps its statement for whoever covers the database
// with those scopes.
func (b *Bridge) FilterSessionAudit(p store.Principal, entries []store.AuditEntry) {
	full := p.Has("sessions:read") || p.Has("machines:ssh")
	kubeFull := full || p.Has(store.ClusterKubeScope)
	var covered map[string]bool   // the clusters p covers, read once
	var databases map[string]bool // the databases p covers, read once
	for i := range entries {
		e := &entries[i]
		if db, ok := store.TargetDatabase(e.Target); ok && strings.HasPrefix(e.Action, "database_session") {
			if p.IsEvery() {
				continue
			}
			if databases == nil {
				databases = map[string]bool{}
				for _, d := range b.d.Store.DatabasesCovered(p) {
					databases[d] = true
				}
			}
			if full && databases[db] {
				continue
			}
			e.Detail = "" // the statement a session ran
			continue
		}
		if cluster, ok := store.TargetCluster(e.Target); ok && strings.HasPrefix(e.Action, "kube_") {
			if p.IsEvery() {
				continue
			}
			if covered == nil {
				covered = map[string]bool{}
				for _, c := range b.d.Store.ClustersCovered(p) {
					covered[c] = true
				}
			}
			if kubeFull && covered[cluster] {
				continue
			}
			e.Detail = ""
			if e.Kube != nil {
				k := *e.Kube
				k.Body, k.Path = nil, ""
				e.Kube = &k
			}
			continue
		}
		if full && !p.MachinesLimited() {
			continue
		}
		switch strings.TrimSuffix(e.Action, "_refused") {
		case "ssh_exec", "ssh_shell", "ssh_file", "ssh_sftp", "ssh_subsystem", "ssh_forward", "telnet_shell", "telnet_exec":
			if full && p.IsAll() && p.Covers(e.Target) {
				continue
			}
			e.Detail = ""
		}
	}
}
