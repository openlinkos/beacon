package sshgate

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// Collectors on machines: Beacon installs, upgrades and removes beacon-probe on the machines it reaches
// over SSH, as Nightingale's and BlueKing's centres install their agents. It is a job of its own kind
// (store.Job.Collector), followed like any other: each machine's outcome, its sessions, why one was refused.
// Every step on a machine is a command or a file transfer of the person or agent who started it, as the
// account the access rules give them, recorded as everything done on a machine is.
//
// It needs root on the machine: the account is root, or runs sudo without a password. That is found out
// first, and a machine where it does not hold is left as it was. Who may start it: whoever may run a command
// on the machine as such an account (machines:ssh and the access rules) and may change machines
// (machines:write).
//
// On each machine: a look that changes nothing (collectorPreflight); the binary sent over SFTP to a
// directory of the account's own; then one script as root (collectorInstall) that checks the binary, asks
// Beacon's address from the machine, and only then puts the files in place and starts the service, putting
// back what was there should a step fail.
//
// The collector writes with a host token whose subject is the machine's name. A machine that has one
// already, which still works, keeps it: an upgrade makes no token. Otherwise a new one is made, sent on the
// script's standard input (never a word of a command), masked in all that is kept of the session, and
// revoked again when the installation fails; the token the machine had before is revoked once the new one
// is in place. Removing revokes it.

// Errors of a collector's installation, each with its code (ErrorCode).
var (
	// ErrNoPublicURL is an installation while Beacon's own address, which the collector sends to, is not set.
	ErrNoPublicURL = errors.New("the address machines reach Beacon at is not set")
	// ErrCollectorNoRoot is a machine whose account is not root and has no sudo without a password.
	ErrCollectorNoRoot = errors.New("the account cannot act as root")
	// ErrCollectorUnsupported is a machine a collector is not installed on: not Linux on amd64 or arm64,
	// without systemd, or a Telnet device.
	ErrCollectorUnsupported = errors.New("the machine cannot take a collector")
	// ErrCollectorProbe is a machine whose beacon-probe is a probe location's.
	ErrCollectorProbe = errors.New("the machine runs a probe location")
	// ErrCollectorBusy is a machine whose collector is being installed or removed now.
	ErrCollectorBusy = errors.New("the machine's collector is being installed or removed")
	// ErrCollectorFailed is an installation or a removal the machine did not finish.
	ErrCollectorFailed = errors.New("the collector was not installed")
)

// The actions of a collector job.
const (
	CollectorInstall = "install" // also upgrades
	CollectorRemove  = "remove"
)

const (
	collectorTokenTTL   = 2 * 365 * 24 * time.Hour // as beacon enroll gives a machine's token
	collectorTokenRenew = 90 * 24 * time.Hour      // a token that ends sooner is replaced by an upgrade
	collectorLookWait   = time.Minute
	collectorRunWait    = 5 * time.Minute
	collectorTokenLabel = "[secret:collector token]"
)

// CollectorSource gets beacon-probe for an architecture; *CollectorBinaries is one.
type CollectorSource interface {
	Get(ctx context.Context, arch string) (*CollectorBinary, error)
}

// CollectorDeps are what the channel needs for the machines' collectors (SetCollectors). PublicURL is Beacon's
// own address (public_url), which a collector sends to. Said is what a machine's collector last said, and
// Forget drops it; both may be nil.
type CollectorDeps struct {
	PublicURL func() string
	Binaries  CollectorSource
	Said      func(machine string) (collectors.Said, bool)
	Forget    func(machine string)
}

// SetCollectors gives the channel what it needs for the machines' collectors.
func (g *Gate) SetCollectors(d CollectorDeps) {
	if g != nil {
		g.coll.Store(&d)
	}
}

// CollectorInput installs (or upgrades) the collector on machines, or removes it: the machines named and
// every machine the caller reaches in the groups, as Account (none: the default account the access rules
// give). With Forget a removal does not touch the machines: Beacon revokes each collector's token and drops
// its record, for a machine that is gone.
type CollectorInput struct {
	Action   string   `json:"action"`
	Machines []string `json:"machines,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Account  string   `json:"account,omitempty"`
	Forget   bool     `json:"forget,omitempty"`
}

var collectorGatewayRe = regexp.MustCompile(`^https?://[A-Za-z0-9._~:/\[\]-]+$`)

// collectorGateway is the address a collector is given from public_url: without a path's last slash, and
// only of characters that are themselves in a unit's environment file.
func collectorGateway(public string) (string, error) {
	public = strings.TrimRight(strings.TrimSpace(public), "/")
	if public == "" {
		return "", fmt.Errorf("%w: set Beacon's address (public_url in the system settings) first: a collector sends to it", ErrNoPublicURL)
	}
	u, err := url.Parse(public)
	if err != nil || u.Host == "" || !collectorGatewayRe.MatchString(public) {
		return "", fmt.Errorf("%w: public_url (%s) is not an http or https address a collector can be given", ErrNoPublicURL, short(public, 100))
	}
	return public, nil
}

// StartCollectorJob starts the installation or the removal and returns its job as it starts.
func (g *Gate) StartCollectorJob(ctx context.Context, who Actor, in CollectorInput) (store.Job, error) {
	if g == nil {
		return store.Job{}, ErrDisabled
	}
	if err := g.requireLeader(); err != nil {
		return store.Job{}, err
	}
	deps := g.coll.Load()
	if deps == nil || deps.Binaries == nil || deps.PublicURL == nil {
		return store.Job{}, ErrDisabled
	}
	if in.Action != CollectorInstall && in.Action != CollectorRemove {
		return store.Job{}, fmt.Errorf("%w: action is install or remove", ErrBadInput)
	}
	if in.Forget && in.Action != CollectorRemove {
		return store.Job{}, fmt.Errorf("%w: forget goes with a removal", ErrBadInput)
	}
	p, ok := g.principal(who)
	if !ok || !p.Has("machines:ssh") || !p.Has("machines:write") {
		return store.Job{}, fmt.Errorf("%w: a collector is installed and removed with the machines:ssh and machines:write scopes%s", ErrForbidden, p.RequestHint())
	}
	if who.Cred != "" && !g.d.Store.CredentialLive(who.Cred, p) {
		return store.Job{}, fmt.Errorf("%w: the credential is no longer valid", ErrForbidden)
	}
	gateway := ""
	if in.Action == CollectorInstall {
		var err error
		if gateway, err = collectorGateway(deps.PublicURL()); err != nil {
			return store.Job{}, err
		}
	}
	machines, err := g.jobMachines(p, JobInput{Machines: in.Machines, Groups: in.Groups, files: true})
	if err != nil {
		return store.Job{}, err
	}
	now := g.now().UTC()
	command := "install collector"
	if in.Action == CollectorRemove {
		command = "remove collector"
		if in.Forget {
			command = "forget collector"
		}
	}
	j := store.Job{ID: newID(now), Command: command, Timeout: int(collectorRunWait / time.Second), Actor: who.Name, Principal: who.Key, Via: who.Via,
		State: store.JobRunning, Created: now, Collector: &store.JobCollector{Action: in.Action, Gateway: gateway, Forget: in.Forget}}
	for _, m := range machines {
		j.Results = append(j.Results, store.JobResult{Machine: m, State: "pending"})
	}
	if err := g.d.Store.PutJob(j); err != nil {
		return store.Job{}, ErrEvidenceUnavailable
	}
	on := fmt.Sprintf("%d machines: %s", len(machines), short(strings.Join(machines, ", "), 200)) // names, no command
	if in.Action == CollectorRemove {
		_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "collector_remove", Target: j.ID, Detail: on})
	} else {
		_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "collector_install", Target: j.ID, Detail: on})
	}
	jctx, cancel := context.WithCancel(context.Background())
	rj := &runningJob{job: j, cancel: cancel, done: make(chan struct{})}
	g.jobs.mu.Lock()
	g.jobs.by[j.ID] = rj
	g.jobs.mu.Unlock()
	filed := g.working()
	go func() {
		defer filed()
		g.runCollectorJob(jctx, who, in, gateway, deps, rj)
	}()
	return g.jobView(rj), nil
}

// runCollectorJob works on the job's machines, jobParallel at a time, and files it as each ends.
func (g *Gate) runCollectorJob(ctx context.Context, who Actor, in CollectorInput, gateway string, deps *CollectorDeps, rj *runningJob) {
	defer close(rj.done)
	sem := make(chan struct{}, jobParallel)
	var wg sync.WaitGroup
	for i := range rj.job.Results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
			}
			c := &collectorRun{g: g, who: who, in: in, gateway: gateway, deps: deps, rj: rj, i: i, machine: rj.job.Results[i].Machine}
			c.run(ctx)
		}(i)
	}
	wg.Wait()
	rj.mu.Lock()
	rj.job.State, rj.job.Ended = store.JobDone, g.now().UTC()
	if rj.stopped != "" {
		rj.job.State = rj.stopped
	}
	j := rj.job
	j.Results = slices.Clone(rj.job.Results)
	rj.mu.Unlock()
	if err := g.d.Store.PutJob(j); err != nil {
		g.d.Log.Error("job was not filed", "job", j.ID, "err", err)
	}
	g.jobs.mu.Lock()
	delete(g.jobs.by, j.ID)
	g.jobs.mu.Unlock()
	ok := 0
	for _, r := range j.Results {
		if r.State == "ok" {
			ok++
		}
	}
	text := i18n.T(g.lang(), "%s installed the collector on %d of %d machines", who.Name, ok, len(j.Results))
	if in.Action == CollectorRemove {
		text = i18n.T(g.lang(), "%s removed the collector from %d of %d machines", who.Name, ok, len(j.Results))
	}
	g.echo.queue(who.Name, fmt.Sprintf("%d machines", len(j.Results)), text)
}

// collectorCommand is the command of a step on a machine: the look that changes nothing, the removal of the
// directory a binary was to be sent to, the installation and the removal, the last two as root.
func (g *Gate) collectorCommand(step string, args ...string) string {
	if g.testCollector != nil {
		return g.testCollector(step, args)
	}
	switch step {
	case "look":
		return script(collectorPreflight, args...)
	case "drop":
		return script(collectorDrop, args...)
	case "install":
		return rootScript(collectorInstall, args...)
	}
	return rootScript(collectorRemove, args...)
}

// collectorRun is the job's work on one machine.
type collectorRun struct {
	g       *Gate
	who     Actor
	in      CollectorInput
	gateway string
	deps    *CollectorDeps
	rj      *runningJob
	i       int
	machine string

	out     strings.Builder // what the steps printed, and what Beacon says between them
	masks   *mask.Masker    // the token made for the machine, once there is one
	session string
	account string
}

func (c *collectorRun) update(f func(r *store.JobResult)) {
	c.rj.mu.Lock()
	f(&c.rj.job.Results[c.i])
	c.rj.mu.Unlock()
}

// say adds a line of Beacon's own to the machine's output.
func (c *collectorRun) say(format string, args ...any) {
	c.rj.mu.Lock()
	defer c.rj.mu.Unlock()
	fmt.Fprintf(&c.out, format+"\n", args...)
	c.show()
}

// show puts the output so far into the result; rj.mu is held.
func (c *collectorRun) show() {
	text, cut := c.out.String(), false
	if len(text) > store.MaxJobOutput {
		text, cut = text[len(text)-store.MaxJobOutput:], true
	}
	r := &c.rj.job.Results[c.i]
	r.Output, r.Truncated = c.masks.String(clean(text)), cut
}

// step runs one command of the job on the machine, recorded as a job's command is. secret, when given, is
// the token for its standard input.
func (c *collectorRun) step(ctx context.Context, command string, wait time.Duration, secret string) (Transcript, bool, error) {
	x := run{job: c.rj.job.ID,
		tap: func(p []byte, _ bool) {
			c.rj.mu.Lock()
			defer c.rj.mu.Unlock()
			c.out.Write(p)
			c.show()
		},
		started: func(id string) { c.update(func(r *store.JobResult) { r.Session = id }) }}
	if secret != "" {
		x.secrets = ownSecret(command, secret)
	}
	t, timedOut, err := c.g.runCommand(ctx, c.who, c.machine, RunInput{Command: command, Timeout: int(wait / time.Second), Account: c.in.Account}, x)
	if t.ID != "" {
		c.session, c.account = t.ID, t.Account
	}
	return t, timedOut, err
}

// ownSecret gives a command a secret of Beacon's own on its standard input, as the vault's are given: the
// record has its label in its place, and what the machine sends back is masked.
func ownSecret(command, secret string) *lending {
	return &lending{source: fixedSecret(secret), what: "a command", place: func([]SecretValue, *mask.Masker) (placed, error) {
		return placed{command: command, stdin: []byte(secret + "\n"), kept: []byte(collectorTokenLabel + "\n")}, nil
	}}
}

// fixedSecret is a secret that is no vault item's: nothing is asked of the vault and no use is recorded there.
type fixedSecret string

func (fixedSecret) Check([]SecretField) error { return nil }

func (f fixedSecret) Lend(context.Context, SecretPlace, []SecretField) ([]SecretValue, *mask.Masker, error) {
	return nil, mask.New(mask.Secret{Value: string(f), Label: collectorTokenLabel}), nil
}

// end files the machine's outcome: ok, or err with its state (refused: nothing was changed; failed).
func (c *collectorRun) end(state string, err error) {
	c.rj.mu.Lock()
	stopped := c.rj.stopped
	c.rj.mu.Unlock()
	c.update(func(r *store.JobResult) {
		r.Ended = c.g.now().UTC()
		r.Ms = r.Ended.Sub(r.Started).Milliseconds()
		r.Session, r.Account = c.session, c.account
		r.State = state
		if err != nil {
			r.Error, r.Code = c.masks.String(err.Error()), ErrorCode(err)
			if stopped != "" {
				r.State = stopped
			}
		}
	})
	c.rj.mu.Lock()
	j := c.rj.job
	j.Results = slices.Clone(c.rj.job.Results)
	c.rj.mu.Unlock()
	if err := c.g.d.Store.PutJob(j); err != nil {
		c.g.d.Log.Warn("job progress was not filed", "job", j.ID, "err", err)
	}
}

// claim marks the machine's collector as being worked on by this job, or refuses while another job is.
func (c *collectorRun) claim() error {
	busy := false
	err := c.g.d.Store.UpdateMachineCollector(c.machine, func(rec *store.MachineCollector) bool {
		if rec.Pending != "" && rec.Job != c.rj.job.ID && c.g.jobs.get(rec.Job) != nil {
			busy = true
			return true
		}
		rec.Pending, rec.Job, rec.Since = c.in.Action, c.rj.job.ID, c.g.now().UTC()
		return true
	})
	switch {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w called %q", ErrNoMachine, c.machine)
	case err != nil:
		return err
	case busy:
		return fmt.Errorf("%w: wait for its job to end", ErrCollectorBusy)
	}
	return nil
}

// release ends the claim: with done, the record as done makes it (false: there is no collector any more);
// without, as it was before the job.
func (c *collectorRun) release(done func(rec *store.MachineCollector) bool) {
	err := c.g.d.Store.UpdateMachineCollector(c.machine, func(rec *store.MachineCollector) bool {
		if rec.Job != c.rj.job.ID {
			return true // another job has it since
		}
		rec.Pending, rec.Since = "", time.Time{}
		if done != nil {
			return done(rec)
		}
		return rec.Has()
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		c.g.d.Log.Warn("the record of a machine's collector was not written", "machine", c.machine, "err", err)
	}
}

func (c *collectorRun) run(ctx context.Context) {
	if ctx.Err() != nil {
		c.update(func(r *store.JobResult) { r.State = cmp.Or(c.rj.stopped, store.JobStopped) })
		return
	}
	c.update(func(r *store.JobResult) { r.State, r.Started = "running", c.g.now().UTC() })
	m, ok := c.g.d.Store.Machine(c.machine)
	switch {
	case !ok:
		c.end("refused", fmt.Errorf("%w called %q", ErrNoMachine, c.machine))
		return
	case m.Telnet() && !c.in.Forget:
		c.end("refused", fmt.Errorf("%w: %s is a Telnet device", ErrCollectorUnsupported, c.machine))
		return
	}
	if err := c.claim(); err != nil {
		c.end("refused", err)
		return
	}
	var state string
	var err error
	switch {
	case c.in.Forget:
		state, err = c.forget()
	case c.in.Action == CollectorRemove:
		state, err = c.remove(ctx)
	default:
		state, err = c.install(ctx)
	}
	c.end(state, err)
}

// look runs the preflight and reads what it says.
func (c *collectorRun) look(ctx context.Context) (map[string]string, []string, error) {
	t, timedOut, err := c.step(ctx, c.g.collectorCommand("look", c.in.Action), collectorLookWait, "")
	switch {
	case err != nil:
		return nil, nil, err
	case timedOut || t.Exit == nil || *t.Exit != 0:
		return nil, nil, fmt.Errorf("%w: the machine did not answer the first look; nothing was changed", ErrCollectorFailed)
	}
	said := map[string]string{}
	var missing []string
	for line := range strings.SplitSeq(t.Stdout, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		if k == "missing" {
			missing = append(missing, v)
			continue
		}
		said[k] = v
	}
	if said["root"] == "no" {
		return nil, nil, fmt.Errorf("%w: %s on %s is not root and sudo asks it for a password; nothing was changed. Use an account that is root or runs sudo without a password (account)",
			ErrCollectorNoRoot, cmp.Or(t.Account, "the account"), c.machine)
	}
	if said["root"] == "" {
		return nil, nil, fmt.Errorf("%w: the machine did not say who the account is; nothing was changed", ErrCollectorFailed)
	}
	return said, missing, nil
}

// collectorDir is the directory the preflight makes for the binary, as mktemp names it.
var collectorDir = regexp.MustCompile(`^/tmp/beacon-collector\.[A-Za-z0-9]{10}$`)

// heldToken is the token whose secret the machine has, by the SHA-256 the machine gave of it.
func (c *collectorRun) heldToken(hash string) (store.Token, bool) {
	if len(hash) != 64 {
		return store.Token{}, false
	}
	for _, t := range c.g.d.Store.Tokens() {
		if t.Hash == hash {
			return t, true
		}
	}
	return store.Token{}, false
}

// drop removes the directory the binary was to be sent to, on a machine the installation does not go on with.
func (c *collectorRun) drop(ctx context.Context, dir string) {
	if dir != "" {
		_, _, _ = c.step(context.WithoutCancel(ctx), c.g.collectorCommand("drop", dir), collectorLookWait, "")
	}
}

func (c *collectorRun) install(ctx context.Context) (string, error) {
	g, st := c.g, c.g.d.Store
	said, missing, err := c.look(ctx)
	if err != nil {
		c.release(nil)
		return "refused", err
	}
	dir := said["dir"]
	refuse := func(err error) (string, error) {
		if collectorDir.MatchString(dir) {
			c.drop(ctx, dir)
		}
		c.release(nil)
		return "refused", err
	}
	arch, known := collectorArch[said["arch"]]
	switch {
	case said["os"] != "Linux" || !known:
		return refuse(fmt.Errorf("%w: %s is %s on %s, and there is a collector for Linux on x86_64 and aarch64 only; nothing was changed",
			ErrCollectorUnsupported, c.machine, cmp.Or(said["os"], "an unknown system"), cmp.Or(said["arch"], "an unknown architecture")))
	case said["systemd"] != "yes":
		return refuse(fmt.Errorf("%w: %s does not run systemd, which starts the collector; nothing was changed", ErrCollectorUnsupported, c.machine))
	case len(missing) > 0:
		return refuse(fmt.Errorf("%w: %s lacks %s; nothing was changed", ErrCollectorUnsupported, c.machine, strings.Join(missing, ", ")))
	case !collectorDir.MatchString(dir): // the machine names it, and root removes it: as mktemp makes it, or not at all
		return refuse(fmt.Errorf("%w: the machine made no directory for the binary; nothing was changed", ErrCollectorFailed))
	}
	held, holds := c.heldToken(said["token"])
	if holds && held.Has("probe:write") {
		return refuse(fmt.Errorf("%w: beacon-probe on %s is the probe location %s, which reports the machine's metrics too; nothing was changed",
			ErrCollectorProbe, c.machine, held.Subject))
	}
	keep := holds && held.Has("host:write") && held.Subject == c.machine && !held.Expired(g.now().Add(collectorTokenRenew))
	bin, err := c.deps.Binaries.Get(ctx, arch)
	if err != nil {
		return refuse(err)
	}
	c.say("beacon: collector %s for linux/%s, sha256 %s (%s)", bin.Version, arch, bin.SHA256, bin.Source)

	n, rec, err := g.uploadFile(ctx, c.who, c.machine, c.in.Account, "", dir+"/beacon-probe", bytes.NewReader(bin.Data), false)
	if rec.ID != "" {
		c.session, c.account = rec.ID, rec.Account
	}
	if err == nil && n != int64(len(bin.Data)) {
		err = fmt.Errorf("%w: %d of %d bytes of the binary arrived", ErrCollectorFailed, n, len(bin.Data))
	}
	if err != nil {
		state, _ := refuse(err)
		return state, fmt.Errorf("%w; nothing was changed", err)
	}
	c.say("beacon: sent %d bytes to %s/beacon-probe", n, dir)

	// the token: the one the machine has, or a new one, which goes when the installation fails
	tokenName, mode, secret := held.Name, "keep", ""
	if !keep {
		name := "host-" + c.machine
		if _, taken := st.TokenNamed(name); taken { // it works until the new one is in place
			name += ".r" + strconv.FormatInt(g.now().Unix(), 36)
		}
		var tok store.Token
		secret, tok, err = st.CreateSubjectTokenRecorded(name, c.machine, []string{"host:write"}, collectorTokenTTL, c.who.Name, false,
			func(_ *store.Token, t store.Token) []store.AuditEntry {
				return []store.AuditEntry{{Actor: c.who.Name, Via: c.who.Via, Run: c.who.Run, Reason: c.who.Reason, Action: "enroll", Target: t.Name,
					Detail: "host:write; the collector of " + c.machine}}
			})
		if err != nil {
			state, _ := refuse(err)
			return state, fmt.Errorf("%w: a token for the collector could not be made: %v; nothing was changed", ErrCollectorFailed, err) //nolint:errorlint // one wrapped error is enough
		}
		tokenName, mode = tok.Name, "new"
		c.rj.mu.Lock()
		c.masks = mask.New(mask.Secret{Value: secret, Label: collectorTokenLabel})
		c.rj.mu.Unlock()
		c.say("beacon: made the token %s for the collector", tokenName)
	} else {
		c.say("beacon: the machine keeps its token %s", tokenName)
	}
	revokeNew := func() {
		if mode == "new" {
			c.revoke(tokenName, "the installation failed")
		}
	}

	t, timedOut, err := c.step(ctx, c.g.collectorCommand("install", dir, bin.SHA256, c.gateway, mode), collectorRunWait, secret)
	if err != nil || timedOut || t.Exit == nil || *t.Exit != 0 {
		revokeNew()
		c.release(nil)
		switch {
		case err != nil:
			return "failed", fmt.Errorf("%w; the script puts back what was there when it is cut short, and installing again is safe", err)
		case timedOut || t.Exit == nil:
			return "timed_out", fmt.Errorf("%w: the installation took longer than %s on %s; look at the machine (systemctl status beacon-probe) and install again",
				ErrCollectorFailed, collectorRunWait, c.machine)
		}
		return "failed", fmt.Errorf("%w on %s: %s", ErrCollectorFailed, c.machine, scriptSaid(t.Stderr))
	}
	now := g.now().UTC()
	var before store.MachineCollector
	c.release(func(rec *store.MachineCollector) bool {
		before = *rec
		rec.Token, rec.Version, rec.SHA256, rec.Arch, rec.Account, rec.Installed, rec.By = tokenName, bin.Version, bin.SHA256, arch, t.Account, now, c.who.Name
		return true
	})
	// the tokens the machine had: the one on record, and the one in its file, which the new one replaced
	for _, old := range []string{before.Token, held.Name} {
		if old != "" && old != tokenName && (old == before.Token || holds && held.Has("host:write") && held.Subject == c.machine) {
			c.revoke(old, "replaced by "+tokenName)
		}
	}
	what := "installed"
	if before.Has() {
		what = "upgraded"
	}
	_ = st.Audit(store.AuditEntry{Actor: c.who.Name, Via: c.who.Via, Run: c.who.Run, Reason: c.who.Reason, Action: "collector_installed", Target: c.machine,
		Detail: fmt.Sprintf("%s %s for linux/%s, sha256 %s, as %s, token %s (%s), job %s", what, bin.Version, arch, bin.SHA256[:12], t.Account, tokenName, mode, c.rj.job.ID)})
	return "ok", nil
}

func (c *collectorRun) remove(ctx context.Context) (string, error) {
	said, _, err := c.look(ctx)
	if err != nil {
		c.release(nil)
		if errors.Is(err, ErrUnreachable) || errors.Is(err, ErrAuthRefused) || errors.Is(err, ErrDisconnected) {
			err = fmt.Errorf("%w; for a machine that is gone, remove with forget: Beacon revokes the collector's token without the machine", err)
		}
		return "refused", err
	}
	held, holds := c.heldToken(said["token"])
	if holds && held.Has("probe:write") {
		c.release(nil)
		return "refused", fmt.Errorf("%w: beacon-probe on %s is the probe location %s; nothing was changed", ErrCollectorProbe, c.machine, held.Subject)
	}
	t, timedOut, err := c.step(ctx, c.g.collectorCommand("remove"), collectorRunWait, "")
	if err != nil || timedOut || t.Exit == nil || *t.Exit != 0 {
		c.release(nil)
		switch {
		case err != nil:
			return "failed", err
		case timedOut || t.Exit == nil:
			return "timed_out", fmt.Errorf("%w: the removal took longer than %s on %s", ErrCollectorFailed, collectorRunWait, c.machine)
		}
		return "failed", fmt.Errorf("%w on %s: %s", ErrCollectorFailed, c.machine, scriptSaid(t.Stderr))
	}
	c.gone(held, holds)
	return "ok", nil
}

// forget drops the collector's record and revokes its token without the machine.
func (c *collectorRun) forget() (string, error) {
	c.gone(store.Token{}, false)
	c.say("beacon: revoked the collector's token and dropped its record; the machine was not touched")
	return "ok", nil
}

// gone takes a removed collector off the record: its tokens revoked, what it last said dropped.
func (c *collectorRun) gone(held store.Token, holds bool) {
	var before store.MachineCollector
	c.release(func(rec *store.MachineCollector) bool {
		before = *rec
		return false
	})
	tokens := []string{before.Token}
	if holds && held.Has("host:write") && held.Subject == c.machine {
		tokens = append(tokens, held.Name)
	}
	slices.Sort(tokens)
	for _, name := range slices.Compact(tokens) {
		if name != "" {
			c.revoke(name, "the collector was removed")
		}
	}
	if c.deps.Forget != nil {
		c.deps.Forget(c.machine)
	}
	what := "removed"
	if c.in.Forget {
		what = "forgotten, the machine not touched"
	}
	_ = c.g.d.Store.Audit(store.AuditEntry{Actor: c.who.Name, Via: c.who.Via, Run: c.who.Run, Reason: c.who.Reason, Action: "collector_removed", Target: c.machine,
		Detail: what + ", job " + c.rj.job.ID})
}

// revoke revokes a collector's token and records it.
func (c *collectorRun) revoke(name, why string) {
	err := c.g.d.Store.RevokeToken(name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		c.g.d.Log.Error("a collector's token could not be revoked", "token", name, "machine", c.machine, "err", err)
		c.say("beacon: the token %s could not be revoked: revoke it by hand", name)
		return
	}
	if err == nil {
		_ = c.g.d.Store.Audit(store.AuditEntry{Actor: c.who.Name, Via: c.who.Via, Run: c.who.Run, Reason: c.who.Reason, Action: "revoke_token", Target: name,
			Detail: "the collector of " + c.machine + ": " + why})
		c.say("beacon: revoked the token %s (%s)", name, why)
	}
}

// scriptSaid is what a script said went wrong: its last line on stderr, without its name.
func scriptSaid(stderr string) string {
	line := strings.TrimSpace(lastLine(strings.TrimSpace(stderr)))
	if line == "" {
		return "the script ended without saying why; its session has what it printed"
	}
	return short(strings.TrimPrefix(line, "collector: "), 400)
}

// dropCollector revokes the token of a machine's collector as the machine is removed; rec is its record as
// it was.
func (g *Gate) dropCollector(who Actor, machine string, rec store.MachineCollector) {
	if rec.Token == "" {
		return
	}
	if err := g.d.Store.RevokeToken(rec.Token); err == nil {
		_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "revoke_token", Target: rec.Token,
			Detail: "the collector of " + machine + ": the machine was removed"})
	}
	if d := g.coll.Load(); d != nil && d.Forget != nil {
		d.Forget(machine)
	}
}

// settleCollectors ends the claims of jobs that no longer run (Beacon stopped while they did): a machine
// whose first installation was cut short has no collector on record.
func (g *Gate) settleCollectors() {
	for name, rec := range g.d.Store.MachineCollectors() {
		if rec.Pending == "" || g.jobs.get(rec.Job) != nil {
			continue
		}
		_ = g.d.Store.UpdateMachineCollector(name, func(c *store.MachineCollector) bool {
			if c.Job != rec.Job {
				return true
			}
			c.Pending, c.Since = "", time.Time{}
			return c.Has()
		})
	}
}

// collectorViews says of each machine what its collector is and last said (MachineView.Collector), read
// once for a list.
func (g *Gate) collectorViews() func(v *MachineView) {
	recs, inForce := g.d.Store.MachineCollectors(), g.d.Store.CollectionsInForce()
	deps := g.coll.Load()
	now := g.now()
	return func(v *MachineView) {
		if v.Protocol == store.ProtocolTelnet {
			return
		}
		rec, has := recs[v.Name]
		var said collectors.Said
		heard := false
		if deps != nil && deps.Said != nil {
			said, heard = deps.Said(v.Name)
		}
		view := collectors.ViewOf(rec, has, said, heard, inForce[v.Name].Collection, now)
		v.Collector = &view
	}
}
