package watch

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// What Beacon judges from its own accounts and records: that a person or an agent was given the owner role,
// that sign-ins fail in a burst, that an agent reads many secrets at once, and that a service gave a secret back
// to whoever used it. A person with the owner role who gives it to an agent of their own is not told of: they
// signed in again to do it, and the agent does nothing they do not. The thresholds are fixed and stated in the reference (docs/reference/metrics.md): what is
// unusual for one team is not learnt here, and an agent that supervises the others judges the rest and raises
// what it finds (alerts:raise).
//
// Every record written since the last look is read, however many there are, and counted for each account, address
// and agent apart: neither a change that is undone at once nor a flood of other records hides one. How far the
// operation log was read is in the state, and the records of the last minutes are read again after a restart.

const (
	AlertOwner     = "OwnerRoleGiven"
	AlertSignIns   = "SignInFailures"
	AlertSecrets   = "SecretReadsUnusual"
	AlertReflected = "SecretReflected"
	ownService     = "beacon"
	burst          = 10               // failures from one address or on one account, secrets read by one agent
	burstWithin    = 10 * time.Minute // within this
	burstLingers   = 30 * time.Minute // an alert stands this long after the last time there were as many
	ownerStands    = 24 * time.Hour   // since the role was given, while it is held
	stands         = time.Hour        // what is over at once stands this long, for people to be told of it whatever the routing waits for
	maxAddresses   = 50               // alerts of addresses at once; accounts and agents are the team's own, and all are told of
	maxNetworks    = 100_000          // addresses counted at once
	page           = 1000             // records read at once
	exported       = "\x00export"     // counts as more secrets than any threshold
)

// AboutAnnotation is the annotation of a SignInFailures alert that says which address or account it is about.
// The bridge shows it to whoever may read the sign-in log, and nothing else that tells of the alert has it: a
// person types a password for a name, and an address says where somebody is.
const AboutAnnotation = "beacon_about"

// secretReads are the actions by which the value of a secret goes to whoever does them, or where they say
// (vault.item.link), or to a program on a computer of theirs (vault.item.lend). A use that Beacon itself makes
// (vault.item.use) is none.
var secretReads = []string{"vault.item.read", "vault.item.reveal", "vault.item.copy", "vault.item.fill", "vault.item.totp", "vault.item.link", "vault.item.lend", "vault.attachment.download", "vault.export"}

const reflectedAction = "vault.item.use_reflected"

// badSignIns are the results of a sign-in that somebody without the account's credentials gets. What the SSH
// channel refuses is not among them: any port open to the internet is tried without end.
var badSignIns = []string{store.SignInWrongPassword, store.SignInWrongCode, store.SignInWrongKey, store.SignInLocked}

// roleChanges are the actions that give or take a role, or end who had it.
var roleChanges = []string{"user_role", "user_join", "user_delete", "agent_create", "agent_update", "agent_delete", "token_claim", "oauth_allow"}

// owner is somebody who holds the owner role.
type owner struct {
	Made time.Time `json:"made"`         // the account, or the agent: another of the name is another
	By   string    `json:"by,omitempty"` // who made it
	Kind string    `json:"kind"`         // person or agent
	Name string    `json:"name"`         // "alice", or "alice / builder"
}

// given is the owner role given to somebody, who may not hold it any more.
type given struct {
	At   time.Time `json:"at"` // when Beacon saw it
	By   string    `json:"by"`
	Kind string    `json:"kind"`
	Name string    `json:"name"`
}

// standing is a burst that is told of: when there were last as many, and the name its alert has instead of the
// address or the account.
type standing struct {
	Last  time.Time `json:"last"`
	Case  string    `json:"case,omitempty"`
	Ended bool      `json:"ended,omitempty"` // somebody ended the alert: this burst is told of no more, the next one is
}

// reflected is a use of a secret whose answer had it.
type reflected struct {
	At   time.Time `json:"at"`
	Name string    `json:"name"`
}

// recordState is what is kept of the records' alerts.
type recordState struct {
	Owners    map[string]owner     `json:"owners"` // who holds the role, by user:NAME or agent:NAME; nil: not looked at yet
	Given     map[string]given     `json:"given"`
	Standing  map[string]standing  `json:"standing"`  // of SignInFailures and SecretReadsUnusual, by what they are about
	Reflected map[string]reflected `json:"reflected"` // by the record's number
	Read      bool                 `json:"read"`      // the operation log was looked at before
	Audit     uint64               `json:"audit"`     // and read so far
}

// counts are the last times of what counts towards a threshold, by whom or from where. Only look touches them.
type counts struct {
	from, on map[string]*times               // failed sign-ins by network, and by account
	secrets  map[string]map[string]time.Time // when an agent last read each secret
	audit    uint64
	signIns  uint64
	primed   bool // the window before the first look was read
}

// times are the latest of them, as many as the threshold is: it is reached while the first of them is recent.
type times [burst]time.Time

func (t *times) add(at time.Time) { copy(t[:], t[1:]); t[burst-1] = at }

func (t *times) reached(since time.Time) bool { return !t[0].Before(since) }

func (t *times) over(since time.Time) bool { return t[burst-1].Before(since) }

// looked is one reading of the accounts and the records.
type looked struct {
	owners    map[string]owner
	agents    map[string]string // the agents there are, with whose they are
	roles     []store.AuditEntry
	reflected []store.AuditEntry
	bursts    []string // reached now
	audit     uint64
	quiet     bool // the records could not be read: nothing begins or ends
}

// look reads them. It takes the lock of the watch's only to read how far it was: the gateway waits for that one.
func (w *Watch) look(now time.Time) looked {
	out := looked{owners: map[string]owner{}, agents: map[string]string{}}
	accounts := map[string]bool{}
	for _, a := range w.d.Store.Accounts() {
		accounts[a.Username] = true
		if a.Role == "owner" {
			out.owners["user:"+a.Username] = owner{Made: a.Created, Kind: "person", Name: a.Username, By: a.CreatedBy}
		}
	}
	for _, a := range w.d.Store.Agents("") {
		out.agents[a.Name] = a.Owner
		if a.Preset == store.PresetOwner {
			out.owners["agent:"+a.Name] = owner{Made: a.Created, Kind: "agent", Name: a.Owner + " / " + a.Name, By: a.CreatedBy}
		}
	}
	w.mu.Lock()
	read, from := w.s.Records.Read, w.s.Records.Audit
	w.mu.Unlock()
	place, err := w.d.Store.Recorded()
	if err == nil {
		out.audit = place.Audit
		if read {
			err = w.audited(events.Filter{Actions: append([]string{reflectedAction}, roleChanges...), MinSeq: from + 1, MaxSeq: place.Audit}, func(e store.AuditEntry) {
				if e.Action == reflectedAction {
					out.reflected = append(out.reflected, e)
				} else {
					out.roles = append(out.roles, e)
				}
			})
		}
	}
	since := now.Add(-burstWithin)
	if err == nil {
		err = w.count(place, since, accounts)
	}
	if err != nil {
		w.d.Log.Warn("sign-ins and vault reads could not be judged", "err", err)
		out.quiet = true
		return out
	}
	out.bursts = w.counted.reached(since, accounts)
	return out
}

// audited reads the entries of the operation log that f selects, in the order they were written.
func (w *Watch) audited(f events.Filter, do func(store.AuditEntry)) error {
	f.Recorded, f.Uncounted, f.Limit = true, true, page
	for f.MinSeq <= f.MaxSeq {
		got, err := w.d.Store.AuditWhere(f)
		if err != nil {
			return err
		}
		for _, e := range got {
			do(e)
			f.MinSeq = e.Seq + 1
		}
		if len(got) < page {
			break
		}
	}
	return nil
}

// count adds what was recorded since the last look to the counts, up to place; at the first look, what was
// within the window.
func (w *Watch) count(place store.Place, since time.Time, accounts map[string]bool) error {
	c := &w.counted
	f := events.Filter{}
	if !c.primed {
		*c = counts{from: map[string]*times{}, on: map[string]*times{}, secrets: map[string]map[string]time.Time{}}
		f.From = since
	}
	f.Actions, f.MinSeq, f.MaxSeq = secretReads, c.audit+1, place.Audit
	if err := w.audited(f, func(e store.AuditEntry) {
		c.audit = e.Seq
		if !strings.Contains(e.Actor, " / ") { // a person
			return
		}
		if c.secrets[e.Actor] == nil {
			c.secrets[e.Actor] = map[string]time.Time{}
		}
		if e.Action == "vault.export" {
			e.Target = exported
		}
		c.secrets[e.Actor][e.Target] = e.Time
	}); err != nil {
		return err
	}
	c.audit = place.Audit
	f.Actions, f.MinSeq, f.MaxSeq, f.Recorded, f.Uncounted, f.Limit = badSignIns, c.signIns+1, place.SignIns, true, true, page
	for f.MinSeq <= f.MaxSeq {
		got, err := w.d.Store.SignInsWhere(f)
		if err != nil {
			return err
		}
		for _, s := range got {
			c.signIns = s.Seq
			f.MinSeq = s.Seq + 1
			if a := network(s.Address); a != "" {
				add(c.from, a, s.Time)
			}
			if accounts[s.Username] { // a name nobody has is not kept: people type passwords there
				add(c.on, s.Username, s.Time)
			}
		}
		if len(got) < page {
			break
		}
		c.forget(since)
	}
	c.signIns, c.primed = place.SignIns, true
	c.forget(since)
	return nil
}

func add(to map[string]*times, name string, at time.Time) {
	if to[name] == nil {
		to[name] = &times{}
	}
	to[name].add(at)
}

// forget drops what is out of the window and, of more addresses than are counted at once, those with the
// fewest failures.
func (c *counts) forget(since time.Time) {
	for _, of := range []map[string]*times{c.from, c.on} {
		for name, t := range of {
			if t.over(since) {
				delete(of, name)
			}
		}
	}
	for n := 1; n < burst && len(c.from) > maxNetworks; n++ {
		for a, t := range c.from {
			if len(c.from) > maxNetworks && t[burst-1-n].Before(since) {
				delete(c.from, a)
			}
		}
	}
	for agent, read := range c.secrets {
		for id, at := range read {
			if at.Before(since) {
				delete(read, id)
			}
		}
		if len(read) == 0 {
			delete(c.secrets, agent)
		}
	}
}

// reached are the addresses, the accounts and the agents that reached a threshold.
func (c *counts) reached(since time.Time, accounts map[string]bool) []string {
	var out []string
	for a, t := range c.from {
		if t.reached(since) {
			out = append(out, "address:"+a)
		}
	}
	for name, t := range c.on {
		if t.reached(since) && accounts[name] {
			out = append(out, "account:"+name)
		}
	}
	for agent, read := range c.secrets {
		if _, all := read[exported]; all || len(read) >= burst {
			out = append(out, "agent:"+agent)
		}
	}
	slices.Sort(out)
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
	off := map[string]bool{}
	if w.d.Off != nil {
		for _, name := range w.d.Off() {
			off[name] = true
		}
	}
	w.judgeOwners(l, now, off[AlertOwner], want)
	w.judgeBursts(l, now, off, want)

	r := &w.s.Records
	if r.Reflected == nil {
		r.Reflected = map[string]reflected{}
	}
	for _, e := range l.reflected {
		r.Reflected[strconv.FormatUint(e.Seq, 10)] = reflected{At: now, Name: e.Actor}
	}
	for k, x := range r.Reflected {
		if off[AlertReflected] || !now.Before(x.At.Add(stands)) {
			delete(r.Reflected, k)
			continue
		}
		want[key(AlertReflected, k, "")] = w.secretReflected(k, x)
	}
	if !l.quiet {
		r.Read, r.Audit = true, l.audit
	}
}

// judgeOwners tells of the owner role given: by the record of each change, and, whatever the record says, by who
// holds it now and did not at the last look.
func (w *Watch) judgeOwners(l looked, now time.Time, off bool, want map[string]router.Postable) {
	r := &w.s.Records
	// Before the first owner there is nobody to tell, and at the first look everybody was one before.
	silent := len(r.Owners) == 0 || off
	was := r.Owners
	r.Owners = l.owners
	if r.Given == nil || off {
		r.Given = map[string]given{}
	}
	if !silent {
		for k, o := range l.owners {
			if had, held := was[k]; !held || !had.Made.Equal(o.Made) {
				by, recorded := w.gave(k, o, l.agents)
				g := given{At: now, By: by, Kind: o.Kind, Name: o.Name}
				if _, owns := was["user:"+by]; !recorded || !owns || !g.toOwnAgent() {
					r.Given[k] = g
				}
			}
		}
		held := map[string]string{} // who had it as each change was made, by what they are called
		for k, o := range was {
			held[k] = o.Name
		}
		for _, e := range l.roles {
			k, g, change := roleChange(e, l.agents)
			_, had := held[k]
			switch {
			case change == roleGiven, change == roleHeld && !had:
				held[k] = g.Name
				if _, owns := held["user:"+g.By]; owns && g.toOwnAgent() {
					continue
				}
				g.At = now
				r.Given[k] = g
			case change == roleTaken:
				delete(held, k)
				if e.Action == "user_delete" {
					for a, name := range held {
						if strings.HasPrefix(name, e.Target+" / ") {
							delete(held, a)
						}
					}
				}
			}
		}
	}
	for k, g := range r.Given {
		_, holds := l.owners[k]
		if !now.Before(g.At.Add(ownerStands)) || !holds && !now.Before(g.At.Add(stands)) {
			delete(r.Given, k)
			continue
		}
		want[key(AlertOwner, k, "")] = w.ownerGiven(g)
	}
}

// What a record says of the owner role.
const (
	roleOther = iota
	roleGiven
	roleHeld // somebody has it, by a record that does not say whether they had it before
	roleTaken
)

// allowedRe reads what the record of an OAuth sign-in ends with: the agent's role, what it reaches and until
// when, or that it has no end. The client's name before it is whatever the client says.
var allowedRe = regexp.MustCompile(`^.* ([a-z]+) (?:every machine|everything|all|none|named .*) (?:until [0-9]{4}-[0-9]{2}-[0-9]{2}|without an end)$`)

// roleChange reads one of roleChanges as the bridge writes them (people.go, account_security.go): whom it is about,
// what it says of the owner role and, when it gives it, to whom and by whom. Agents are those there are, with whose
// they are.
func roleChange(e store.AuditEntry, agents map[string]string) (k string, g given, change int) {
	first := func(s string) string { word, _, _ := strings.Cut(s, " "); return word }
	of := func(holds bool, change int) int {
		if holds {
			return change
		}
		return roleTaken
	}
	person, agent := "user:"+e.Target, "agent:"+e.Target
	g = given{By: e.Actor, Kind: "person", Name: e.Target}
	switch e.Action {
	case "user_role": // FROM -> TO
		return person, g, of(strings.HasSuffix(e.Detail, " -> owner"), roleGiven)
	case "user_join": // ROLE
		return person, g, of(e.Detail == "owner", roleGiven)
	case "user_delete":
		return person, g, roleTaken
	}
	g.Kind = "agent"
	if whose := agents[e.Target]; whose != "" {
		g.Name = whose + " / " + e.Target
	}
	switch e.Action {
	case "agent_create": // OWNER ROLE REACH
		whose, rest, _ := strings.Cut(e.Detail, " ")
		g.Name = whose + " / " + e.Target
		return agent, g, of(first(rest) == store.PresetOwner, roleGiven)
	case "agent_update": // ROLE REACH -> ROLE REACH
		before, after, _ := strings.Cut(e.Detail, " -> ")
		if first(before) == first(after) {
			return agent, g, roleOther
		}
		return agent, g, of(first(after) == store.PresetOwner, roleGiven)
	case "agent_delete":
		return agent, g, roleTaken
	case "token_claim": // OWNER / AGENT ROLE, of the token
		name, role, _ := strings.Cut(strings.ReplaceAll(e.Detail, " / ", "\x00"), " ")
		whose, called, _ := strings.Cut(name, "\x00")
		g.Name = whose + " / " + called
		return "agent:" + called, g, of(role == store.PresetOwner, roleHeld)
	case "oauth_allow": // CLIENT ROLE REACH until DATE, or without an end
		m := allowedRe.FindStringSubmatch(e.Detail)
		if m == nil {
			return agent, g, roleOther
		}
		if g.Name == e.Target { // gone again: a person allows a client to act as an agent of their own
			g.Name = e.Actor + " / " + e.Target
		}
		return agent, g, of(m[1] == store.PresetOwner, roleHeld)
	}
	return agent, g, roleOther
}

// toOwnAgent reports whether a person gave the role to an agent of their own.
func (g given) toOwnAgent() bool {
	return g.Kind == "agent" && !strings.Contains(g.By, " / ") && strings.HasPrefix(g.Name, g.By+" / ")
}

// gave is who gave o the role: whoever did last on the operation log (recorded), or, where it has no record of
// that, whoever changed or made the account or agent. Agents are as roleChange takes them.
func (w *Watch) gave(k string, o owner, agents map[string]string) (by string, recorded bool) {
	kind, name, _ := strings.Cut(k, ":")
	actions := []string{"user_role"}
	if kind == "agent" {
		actions = []string{"agent_update", "agent_create", "token_claim", "oauth_allow"}
	}
	log, err := w.d.Store.AuditWhere(events.Filter{Actions: actions, Objects: []string{name}, From: o.Made.Add(-time.Second), Limit: 20, Uncounted: true})
	if err == nil {
		for _, e := range log {
			switch _, _, change := roleChange(e, agents); change {
			case roleGiven, roleHeld:
				return e.Actor, true
			case roleTaken:
				return log[0].Actor, false
			}
		}
		if len(log) > 0 {
			return log[0].Actor, false
		}
	}
	return cmp.Or(o.By, "beacon"), false
}

// judgeBursts tells of who reached a threshold; w.mu is held.
func (w *Watch) judgeBursts(l looked, now time.Time, off map[string]bool, want map[string]router.Postable) {
	r := &w.s.Records
	if r.Standing == nil {
		r.Standing = map[string]standing{}
	}
	addresses := 0
	for k := range r.Standing {
		if strings.HasPrefix(k, "address:") {
			addresses++
		}
	}
	for _, k := range l.bursts {
		s, stood := r.Standing[k]
		if !stood {
			if strings.HasPrefix(k, "address:") {
				if addresses >= maxAddresses {
					continue
				}
				addresses++
			}
			if !strings.HasPrefix(k, "agent:") {
				b := make([]byte, 4)
				_, _ = rand.Read(b)
				s.Case = hex.EncodeToString(b)
			}
		}
		s.Last = now
		r.Standing[k] = s
	}
	for k, s := range r.Standing {
		of, name, _ := strings.Cut(k, ":")
		alert := AlertSignIns
		if of == "agent" {
			alert = AlertSecrets
		}
		if off[alert] || !l.quiet && !now.Before(s.Last.Add(burstLingers)) {
			delete(r.Standing, k)
			continue
		}
		if s.Ended {
			continue
		}
		if alert == AlertSecrets {
			want[key(alert, k, "")] = w.secretsRead(name)
		} else {
			want[key(alert, k, "")] = w.signInsFail(of, name, s.Case)
		}
	}
}

// End ends the alert with these labels that Beacon raised from its accounts or its records, before its time: the
// bridge has it so when somebody who administers says that it is dealt with, once people were told of it. It
// reports whether there is one.
func (w *Watch) End(labels map[string]string) (bool, error) {
	now := w.now()
	var out []router.Postable
	w.mu.Lock()
	r := &w.s.Records
	for k, a := range w.s.Alerts {
		if !maps.Equal(a.Labels, labels) {
			continue
		}
		alert, rest, _ := strings.Cut(k, "\x00")
		of := strings.TrimSuffix(rest, "\x00")
		switch alert {
		case AlertOwner:
			delete(r.Given, of)
		case AlertReflected:
			delete(r.Reflected, of)
		case AlertSignIns, AlertSecrets:
			s := r.Standing[of]
			s.Ended = true
			r.Standing[of] = s
		default:
			continue
		}
		delete(w.s.Alerts, k)
		out = append(out, router.Postable{Labels: a.Labels, StartsAt: a.Starts, EndsAt: now, Own: true})
	}
	w.mu.Unlock()
	if len(out) == 0 {
		return false, nil
	}
	w.save()
	return true, w.d.Post("", out)
}

func (w *Watch) ownerGiven(g given) router.Postable {
	return router.Postable{Labels: map[string]string{"alertname": AlertOwner, "severity": "warning", "service": ownService, "kind": g.Kind, "name": g.Name, "by": g.By},
		Annotations: map[string]string{
			"summary": g.Name + " was given the owner role",
			"description": g.By + " gave it. An owner reads and changes everything in Beacon. If that was not meant, take the role back where it " +
				"is still held, and look at what was done with it in the audit log.",
			"runbook": w.d.Runbooks + AlertOwner + ".md",
		}}
}

// signInsFail is the alert of an address or an account, which it names by id alone: labels and words go to
// chats, phones and receivers, whose readers may not read the sign-in log.
func (w *Watch) signInsFail(of, name, id string) router.Postable {
	summary, more := "Sign-ins from one address keep failing", "The address is held back after too many failures, and tries again."
	if of == "account" {
		summary, more = "Sign-ins to one account keep failing", "They may come from several addresses."
	}
	return router.Postable{Labels: map[string]string{"alertname": AlertSignIns, "severity": "warning", "service": ownService, "kind": of, "case": id},
		Annotations: map[string]string{
			"summary": summary,
			"description": "At least 10 sign-ins failed within 10 minutes. " + more + " The sign-in log has each of them; look there for one that " +
				"succeeded after them.",
			"runbook":       w.d.Runbooks + AlertSignIns + ".md",
			AboutAnnotation: name,
		}}
}

func (w *Watch) secretsRead(agent string) router.Postable {
	return router.Postable{Labels: map[string]string{"alertname": AlertSecrets, "severity": "warning", "service": ownService, "agent": agent},
		Annotations: map[string]string{
			"summary": agent + " reads many secrets",
			"description": "It read at least 10 different secrets within 10 minutes, or exported a vault. If that is not its work, disable the agent, " +
				"and change the secrets it read: the audit log names them.",
			"runbook": w.d.Runbooks + AlertSecrets + ".md",
		}}
}

// secretReflected is the alert of one use, so that the next one rings again. The item is not named: it may be in
// somebody's own vault.
func (w *Watch) secretReflected(seq string, x reflected) router.Postable {
	return router.Postable{Labels: map[string]string{"alertname": AlertReflected, "severity": "warning", "service": ownService, "name": x.Name, "case": seq},
		Annotations: map[string]string{
			"summary": x.Name + " used a secret and the service gave it back",
			"description": "Beacon withheld the answer. A service that repeats what it is sent does this, and so does a request made to try guesses at the " +
				"secret. Whoever may use the item and not read it is refused until somebody who manages it resumes its use. The audit log names the item " +
				"and the address; if the request was not meant, disable the agent and change the secret.",
			"runbook": w.d.Runbooks + AlertReflected + ".md",
		}}
}
