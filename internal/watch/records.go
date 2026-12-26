package watch

import (
	"cmp"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// What Beacon judges from its own accounts and records: that a person or an agent was given the owner role,
// that sign-ins fail in a burst, and that an agent reads many secrets at once. The thresholds are fixed and
// stated in the reference (docs/reference/metrics.md): what is unusual for one team is not learnt here, and
// an agent that supervises the others judges the rest and raises what it finds (alerts:raise).
//
// What counts is read from the records each time, so that nothing is lost over a restart; the state keeps
// who was an owner already, and until when an alert stands.

const (
	AlertOwner    = "OwnerRoleGiven"
	AlertSignIns  = "SignInFailures"
	AlertSecrets  = "SecretReadsUnusual"
	ownService    = "beacon"
	burst         = 10               // failures from one address or on one account, secrets read by one agent
	burstWithin   = 10 * time.Minute // within this
	burstLingers  = 30 * time.Minute // an alert stands this long after the last time there were as many
	ownerStands   = 24 * time.Hour   // since the role was given, while it is held
	maxBursts     = 50               // alerts of one kind at once
	burstsLimit   = 1000             // records of each log read at one look, the newest
	everythingFor = 1 << 20          // an export counts as more secrets than any threshold
)

// secretReads are the actions by which the value of a secret goes to whoever does them. Using one without
// seeing it (vault.item.use) is none.
var secretReads = []string{"vault.item.read", "vault.item.reveal", "vault.item.copy", "vault.item.fill", "vault.item.totp", "vault.attachment.download", "vault.export"}

// badSignIns are the results of a sign-in that somebody without the account's credentials gets. What the SSH
// channel refuses is not among them: any port open to the internet is tried without end.
var badSignIns = []string{store.SignInWrongPassword, store.SignInWrongCode, store.SignInWrongKey, store.SignInLocked}

// owner is somebody who holds the owner role.
type owner struct {
	Made time.Time `json:"made"`         // the account, or the agent: another of the name is another
	At   time.Time `json:"at,omitzero"`  // when Beacon saw that it was given; zero: it was held before, or nobody is to be told
	By   string    `json:"by,omitempty"` // who gave it
	Kind string    `json:"kind"`         // person or agent
	Name string    `json:"name"`         // "alice", or "alice / builder"
}

// recordState is what is kept of the records' alerts.
type recordState struct {
	Owners map[string]owner     `json:"owners"` // by user:NAME or agent:NAME; nil: not looked at yet
	Bursts map[string]time.Time `json:"bursts"` // the alerts of SignInFailures and SecretReadsUnusual, by what they are about: when there were last as many
}

// looked is one reading of the accounts and the records.
type looked struct {
	owners map[string]owner
	bursts map[string]bool // reached now
	quiet  bool            // the records could not be read: nothing begins or ends
}

// look reads them. It takes no lock of the watch's: the gateway waits for that one.
func (w *Watch) look(now time.Time) looked {
	out := looked{owners: map[string]owner{}, bursts: map[string]bool{}}
	for _, a := range w.d.Store.Accounts() {
		if a.Role == "owner" {
			out.owners["user:"+a.Username] = owner{Made: a.Created, Kind: "person", Name: a.Username, By: a.CreatedBy}
		}
	}
	for _, a := range w.d.Store.Agents("") {
		if a.Preset == store.PresetOwner {
			out.owners["agent:"+a.Name] = owner{Made: a.Created, Kind: "agent", Name: a.Owner + " / " + a.Name, By: a.CreatedBy}
		}
	}
	place, err := w.d.Store.Recorded()
	if err == nil && w.still != nil && place.Audit == w.still.Audit && place.SignIns == w.still.SignIns {
		return out
	}
	since := now.Add(-burstWithin)
	var failed []store.SignIn
	if err == nil {
		failed, err = w.d.Store.SignInsWhere(events.Filter{From: since, Actions: badSignIns, Limit: burstsLimit, Uncounted: true})
	}
	var read []store.AuditEntry
	if err == nil {
		read, err = w.d.Store.AuditWhere(events.Filter{From: since, Actions: secretReads, Limit: burstsLimit, Uncounted: true})
	}
	if err != nil {
		w.d.Log.Warn("sign-ins and vault reads could not be judged", "err", err)
		out.quiet = true
		return out
	}
	accounts := map[string]bool{}
	for _, a := range w.d.Store.Accounts() {
		accounts[a.Username] = true
	}
	out.bursts = bursts(failed, read, accounts)
	w.still = nil
	if len(failed) == 0 && len(read) == 0 {
		w.still = &place
	}
	return out
}

// bursts are the addresses, the accounts and the agents that reached a threshold. The failures of an address
// that did are that address's; an account's are counted from the others. A name nobody has is not repeated:
// people type passwords there.
func bursts(failed []store.SignIn, read []store.AuditEntry, accounts map[string]bool) map[string]bool {
	out := map[string]bool{}
	from, on := map[string]int{}, map[string]int{}
	for _, f := range failed {
		if a := network(f.Address); a != "" {
			from[a]++
		}
	}
	for _, f := range failed {
		if from[network(f.Address)] < burst && accounts[f.Username] {
			on[f.Username]++
		}
	}
	secrets, count := map[string]map[string]bool{}, map[string]int{}
	for _, r := range read {
		if !strings.Contains(r.Actor, " / ") { // a person
			continue
		}
		if r.Action == "vault.export" {
			count[r.Actor] += everythingFor
			continue
		}
		if secrets[r.Actor] == nil {
			secrets[r.Actor] = map[string]bool{}
		}
		if !secrets[r.Actor][r.Target] {
			secrets[r.Actor][r.Target] = true
			count[r.Actor]++
		}
	}
	for _, of := range []struct {
		label string
		n     map[string]int
	}{{"address", from}, {"account", on}, {"agent", count}} {
		names := slices.SortedFunc(maps.Keys(of.n), func(a, b string) int { return cmp.Or(cmp.Compare(of.n[b], of.n[a]), strings.Compare(a, b)) })
		for _, name := range names[:min(len(names), maxBursts)] {
			if of.n[name] >= burst {
				out[of.label+":"+name] = true
			}
		}
	}
	return out
}

// network is the address a sign-in came from, or, for IPv6, the network one subscriber has.
func network(address string) string {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return ""
	}
	if a = a.Unmap(); a.Is6() {
		if p, err := a.WithZone("").Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

// judgeRecords adds the alerts about accounts and records that fire now to want; w.mu is held.
func (w *Watch) judgeRecords(l looked, now time.Time, want map[string]router.Postable) {
	r := &w.s.Records
	off := map[string]bool{}
	if w.d.Off != nil {
		for _, name := range w.d.Off() {
			off[name] = true
		}
	}
	// Before the first owner there is nobody to tell, and at the first look everybody was one before.
	first := len(r.Owners) == 0
	was := r.Owners
	r.Owners = l.owners
	for k, o := range l.owners {
		had, held := was[k]
		switch {
		case held && had.Made.Equal(o.Made):
			o.At, o.By = had.At, had.By
		case first || off[AlertOwner]:
			o.By = ""
		default:
			o.At = now
			o.By = w.gave(k, o)
		}
		l.owners[k] = o
		if !o.At.IsZero() && now.Before(o.At.Add(ownerStands)) && !off[AlertOwner] {
			want[key(AlertOwner, k, "")] = w.ownerGiven(o)
		}
	}
	if r.Bursts == nil {
		r.Bursts = map[string]time.Time{}
	}
	for k := range l.bursts {
		r.Bursts[k] = now
	}
	for k, last := range r.Bursts {
		of, name, _ := strings.Cut(k, ":")
		alert := AlertSignIns
		if of == "agent" {
			alert = AlertSecrets
		}
		if off[alert] || !l.quiet && !now.Before(last.Add(burstLingers)) {
			delete(r.Bursts, k)
			continue
		}
		if alert == AlertSecrets {
			want[key(alert, k, "")] = w.secretsRead(name)
		} else {
			want[key(alert, k, "")] = w.signInsFail(of, name)
		}
	}
}

// gave is who gave o the role: whoever changed it last on the operation log, or made the account or agent.
func (w *Watch) gave(k string, o owner) string {
	kind, name, _ := strings.Cut(k, ":")
	actions := []string{"user_role"}
	if kind == "agent" {
		actions = []string{"agent_update", "agent_create", "token_claim", "oauth_allow"}
	}
	log, err := w.d.Store.AuditWhere(events.Filter{Actions: actions, Objects: []string{name}, From: o.Made.Add(-time.Second), Limit: 1, Uncounted: true})
	if err == nil && len(log) > 0 {
		return log[0].Actor
	}
	return cmp.Or(o.By, "beacon")
}

func (w *Watch) ownerGiven(o owner) router.Postable {
	return router.Postable{Labels: map[string]string{"alertname": AlertOwner, "severity": "warning", "service": ownService, "kind": o.Kind, "name": o.Name, "by": o.By},
		Annotations: map[string]string{
			"summary": o.Name + " was given the owner role",
			"description": o.By + " gave it. An owner reads and changes everything in Beacon. If that was not meant, take the role back and look at " +
				"what was done with it in the operation log.",
			"runbook": w.d.Runbooks + AlertOwner + ".md",
		}}
}

func (w *Watch) signInsFail(of, name string) router.Postable {
	summary, more := "Sign-ins from "+name+" keep failing", "The address is held back after too many failures, and tries again."
	if of == "account" {
		summary, more = "Sign-ins as "+name+" keep failing", "They come from several addresses."
	}
	return router.Postable{Labels: map[string]string{"alertname": AlertSignIns, "severity": "warning", "service": ownService, of: name},
		Annotations: map[string]string{
			"summary": summary,
			"description": "At least 10 sign-ins failed within 10 minutes. " + more + " The sign-in log has each of them; look there for one that " +
				"succeeded after them.",
			"runbook": w.d.Runbooks + AlertSignIns + ".md",
		}}
}

func (w *Watch) secretsRead(agent string) router.Postable {
	return router.Postable{Labels: map[string]string{"alertname": AlertSecrets, "severity": "warning", "service": ownService, "agent": agent},
		Annotations: map[string]string{
			"summary": agent + " reads many secrets",
			"description": "It read at least 10 different secrets within 10 minutes, or exported a vault. If that is not its work, disable the agent, " +
				"and change the secrets it read: the operation log names them.",
			"runbook": w.d.Runbooks + AlertSecrets + ".md",
		}}
}
