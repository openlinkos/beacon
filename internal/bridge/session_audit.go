package bridge

import (
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/store"
)

// FilterSessionAudit removes command previews when the reader has limited session access.
// The audit records name the machine but carry no enrolment identifier. A machine-bound
// reader can retrieve commands from the corresponding authorised session instead. A reader
// with access to all machines keeps the previews of every machine. What was done on a Kubernetes cluster (the kube_ actions: requests, their
// bodies, sessions in pods) keeps its detail, path and body for an owner and for whoever covers
// the cluster with the scopes that read sessions; anyone else sees who did what to which
// resource, without them. A session on a database keeps its statement for whoever covers the database
// with those scopes. An auditor (store.AuditScope) reads them all.
//
// The details of the vault's entries (vault.*) are for whoever may see what they are about, as the
// vault says (SetVault); their reasons too. Those of jobs (job_*: the command, a file's name and place,
// what a saved job runs) are for whoever may read the job, as the bastion says (SetJobs).
//
// An action whose detail holds a command, a path or a statement is classed here, in askedActions or in
// hiddenDetails: TestAuditDetailsAreClassed fails for one that is in neither.
func (b *Bridge) FilterSessionAudit(p store.Principal, entries []store.AuditEntry) {
	hidden := b.hiddenDetails(p)
	unread := b.unread(p, entries)
	for i := range entries {
		if unread[i] {
			entries[i].Detail = ""
			if strings.HasPrefix(entries[i].Action, vaultActions) {
				entries[i].Reason = ""
			}
			continue
		}
		e := &entries[i]
		if !slices.ContainsFunc(hidden, func(h events.Hidden) bool { return h.Hides(e.Action, e.Target, e.Time) }) {
			continue
		}
		e.Detail = ""
		if e.Kube != nil {
			k := *e.Kube
			k.Body, k.Path = nil, ""
			e.Kube = &k
		}
	}
}

// mayRead says of each entry given whether p may read its detail.
type mayRead = func(p store.Principal, entries []store.AuditEntry) []bool

// SetVault gives the bridge the vault's word on who may read the details of its entries on the audit log.
// Until it is set nobody reads them.
func (b *Bridge) SetVault(may mayRead) { b.vaultMayRead.Store(&may) }

// itemNames are the names of the vault's items p sees, by their ids.
type itemNames = func(p store.Principal) map[string]string

// SetItemNames gives the bridge the names of the vault's items, for an agent whose activity callback tells of
// them.
func (b *Bridge) SetItemNames(names itemNames) { b.itemNames.Store(&names) }

// SetPersonal gives the bridge the vault's word on which agents open somebody's own vault, whose credentials
// their person alone gives (mayOpen). Until it is set there is no vault, and none does. It is asked in the
// transactions that give a credential, so it takes no lock of the vault's.
func (b *Bridge) SetPersonal(holds func(store.Agent) (bool, error)) { b.personal.Store(&holds) }

// SetJobs gives the bridge the bastion's word on who may read the details of the entries about jobs. Until
// it is set nobody reads them.
func (b *Bridge) SetJobs(may mayRead) { b.jobsMayRead.Store(&may) }

// unread says of each of entries whether its action is one of askedActions and its detail is not for p.
func (b *Bridge) unread(p store.Principal, entries []store.AuditEntry) []bool {
	out := make([]bool, len(entries))
	for _, prefix := range askedActions {
		var about []store.AuditEntry
		var at []int
		for i, e := range entries {
			if strings.HasPrefix(e.Action, prefix) {
				about, at, out[i] = append(about, e), append(at, i), prefix != vaultActions || e.Vault != store.VaultOpen
			}
		}
		asked := &b.vaultMayRead
		if prefix == jobActions {
			asked = &b.jobsMayRead
		}
		if may := asked.Load(); may != nil && len(about) > 0 {
			for i, ok := range (*may)(p, about) {
				out[at[i]] = !ok
			}
		}
	}
	return out
}

const (
	vaultActions = "vault."
	jobActions   = "job_"
)

// askedActions are how the actions begin whose details only those may read who may read what they are
// about, which is asked of each entry.
var askedActions = []string{vaultActions, jobActions}

// How far one search looks among the entries of each of askedActions, from the newest: at most askedLook
// whose detail holds its text, and until it found askedFind that may be read.
const (
	askedLook = 20000
	askedFind = 5000
	askedPage = 1000
)

// AuditSearch reads the audit log as a filter selects it, as p may read it. What the search found is
// looked for once, for all of its pages.
type AuditSearch struct {
	b *Bridge
	f store.AuditFilter
	// Cut says that the search did not look at every entry it would have to ask about, so older ones may
	// be missing.
	Cut bool
}

// SearchAudit begins to read the audit log with a filter.
func (b *Bridge) SearchAudit(p store.Principal, f store.AuditFilter) (*AuditSearch, error) {
	f.Hides, f.Seqs = nil, nil
	s := &AuditSearch{b: b}
	if f.Text != "" {
		var err error
		if f.Seqs, s.Cut, err = b.askedFound(p, f); err != nil {
			return nil, err
		}
		f.Hides = b.hiddenDetails(p)
		for _, prefix := range askedActions {
			f.Hides = append(f.Hides, events.Hidden{ActionPrefix: prefix})
		}
	}
	s.f = f
	return s, nil
}

// Page is the entries from offset on, newest first, at most limit, and how many match in all.
func (s *AuditSearch) Page(offset, limit int) ([]store.AuditEntry, int, error) {
	f := s.f
	f.Offset, f.Limit = offset, limit
	return s.b.d.Store.AuditQuery(f)
}

// askedFound are the entries of askedActions that f selects, whose detail holds f.Text and that p may read,
// by their place in the log: each is asked about, since no filter says who may read what. cut says that
// there were more to ask about.
func (b *Bridge) askedFound(p store.Principal, f store.AuditFilter) (out []uint64, cut bool, err error) {
	for _, prefix := range askedActions {
		if f.Action != "" && !strings.HasPrefix(f.Action, prefix) {
			continue
		}
		found, before := 0, uint64(0)
		for looked := 0; ; {
			enough, limit := looked >= askedLook || found >= askedFind, askedPage
			if enough { // only whether there is another
				limit = 1
			}
			entries, err := b.d.Store.AuditDetails(f, prefix, before, limit)
			if err != nil {
				return nil, false, err
			}
			if enough {
				cut = cut || len(entries) > 0
				break
			}
			for i, unread := range b.unread(p, entries) {
				if !unread {
					out, found = append(out, entries[i].Seq), found+1
				}
			}
			if len(entries) < askedPage {
				break
			}
			looked += len(entries)
			before = entries[len(entries)-1].Seq
		}
	}
	return out, cut, nil
}

// hiddenDetails names the entries whose detail p may not read: none for whoever reads every record.
func (b *Bridge) hiddenDetails(p store.Principal) (out []events.Hidden) {
	if p.Has(store.AuditScope) {
		return nil
	}
	full := p.Has("sessions:read") || p.Has("machines:ssh")
	if !p.IsEvery() {
		databases := events.Hidden{ActionPrefix: "database_session", Except: map[string]time.Time{}}
		clusters := events.Hidden{ActionPrefix: "kube_", Except: map[string]time.Time{}}
		if full { // since it was added: the name may have been another's before
			for d, added := range b.d.Store.DatabasesCovered(p) {
				databases.Except[store.DatabaseTarget(d)] = added
			}
		}
		if full || p.Has(store.ClusterKubeScope) {
			for c, added := range b.d.Store.ClustersCovered(p) {
				clusters.Except[store.ClusterTarget(c)] = added
			}
		}
		out = append(out, databases, clusters)
	}
	if !full || p.MachinesLimited() {
		out = append(out, events.Hidden{Actions: withRefused([]string{"ssh_exec", "ssh_shell", "ssh_file", "ssh_sftp", "ssh_subsystem", "ssh_forward", "telnet_shell", "telnet_exec"})})
	}
	return out
}
