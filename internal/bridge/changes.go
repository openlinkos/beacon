package bridge

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// Change events are what changed around an alert: deployments, Flux reconciliations, configuration
// changes. Senders (CI, Flux, scripts) post them to the gateway with a changes:write token; the evidence
// and the timeline of an alert show those that concern it or may explain it (changesAround). They are data,
// like metrics: kept for changes.keep, not echoed to the chat; who posted each is kept with it.

var (
	sourceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,63}$`)
	kindRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,63}$`)
)

const (
	defaultKeepChanges = 30 * 24 * time.Hour
	changeAhead        = time.Hour // a change dated further ahead comes from a wrong clock
)

func (b *Bridge) keepChanges() time.Duration {
	if k := b.rt().Config.Changes.Keep.D(); k > 0 {
		return k
	}
	return defaultKeepChanges
}

// RecordChange stores a change event that the token called by posted. What its sender says is cleaned
// and cut, being untrusted; a change without a time happened now.
func (b *Bridge) RecordChange(_ context.Context, c store.Change, by string) (store.Change, error) {
	now := b.now()
	keep := b.keepChanges()
	c.Source, c.Kind, c.Machine, c.URL = strings.TrimSpace(c.Source), strings.TrimSpace(c.Kind), strings.TrimSpace(c.Machine), strings.TrimSpace(c.URL)
	if c.Kind == "" {
		c.Kind = "change"
	}
	if c.Time.IsZero() {
		c.Time = now
	}
	var why string
	switch {
	case !sourceRe.MatchString(c.Source):
		why = "source names the sender, such as flux or github-actions: letters, digits, dots, dashes, slashes and underscores, at most 64"
	case !kindRe.MatchString(c.Kind):
		why = "kind is a word such as deploy, config or rollback: letters, digits, dots, dashes, colons, slashes and underscores, at most 64"
	case strings.TrimSpace(c.Summary) == "":
		why = "summary is required: say what changed"
	case c.Machine != "" && !store.MachineName.MatchString(c.Machine):
		why = "machine is a machine's name: lower case letters, digits and dashes"
	case c.URL != "" && cleanURL(c.URL) == "":
		why = "url is an absolute http(s) URL"
	case c.Time.After(now.Add(changeAhead)):
		why = "time is more than an hour ahead of Beacon's clock"
	case c.Time.Before(now.Add(-keep)):
		why = "time is older than changes are kept (" + keep.String() + ")"
	}
	if why != "" {
		return store.Change{}, fmt.Errorf("%w: %s", ErrBadInput, why)
	}
	c.Time = c.Time.UTC()
	c.Summary = clean(c.Summary, maxLong, true)
	c.Service = clean(c.Service, maxShort, false)
	c.Revision = clean(c.Revision, maxShort, false)
	c.Object = cleanLine(c.Object)
	c.Severity = clean(c.Severity, 20, false)
	c.URL = cleanURL(c.URL)
	c.PostedBy, c.Received = by, now.UTC()
	return b.d.Store.PutChange(c, now.Add(-keep))
}

// ChangeQuery asks for change events. Since is how far back, as a duration (24h by default; 7d works
// too) or an RFC 3339 time.
type ChangeQuery struct {
	Service, Machine, Source, Since string
	From, To                        time.Time // instead of Since; zero: open
	Limit                           int
}

// ChangeList is change events as REST and MCP list them, with the fields that hold the senders' text.
type ChangeList struct {
	Changes   []store.Change `json:"changes"`
	Untrusted Untrusted      `json:"untrusted"`
}

// changeFields are the fields of a change event whose text comes from its sender.
var changeFields = []string{"source", "kind", "service", "machine", "summary", "url", "revision", "object", "severity"}

// untrustedChanges names the sender's fields of the change events under prefix (changes[]).
func untrustedChanges(prefix string) []string {
	out := make([]string, len(changeFields))
	for i, f := range changeFields {
		out[i] = prefix + "." + f
	}
	return out
}

// ListChanges lists change events as Changes does, marking the fields that hold the senders' text.
func (b *Bridge) ListChanges(q ChangeQuery) (ChangeList, error) {
	cs, err := b.Changes(q)
	if cs == nil {
		cs = []store.Change{}
	}
	return ChangeList{Changes: cs, Untrusted: untrusted(untrustedChanges("changes[]")...)}, err
}

// Changes lists change events, the newest first.
func (b *Bridge) Changes(q ChangeQuery) ([]store.Change, error) {
	if q.Since != "" && !q.From.IsZero() {
		return nil, fmt.Errorf("%w: give since or from, not both", ErrBadInput)
	}
	from, err := b.since(q.Since, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	if !q.From.IsZero() {
		from = q.From
	}
	if q.Limit == 0 {
		q.Limit = 100
	}
	if q.Limit < 1 || q.Limit > 1000 {
		return nil, fmt.Errorf("%w: limit is 1 to 1000", ErrBadInput)
	}
	if cut := b.now().Add(-b.keepChanges()); from.Before(cut) {
		from = cut // older ones are about to go
	}
	out := b.d.Store.Changes(store.ChangeFilter{From: from, To: q.To, Service: q.Service, Machine: q.Machine, Source: q.Source, Limit: q.Limit})
	if out == nil {
		out = []store.Change{}
	}
	return out, nil
}

// Deployment reports whether c says that something was put into place: a deployment, a release or a
// rollback, or an upgrade, installation or reconciliation that Flux says succeeded.
func Deployment(c store.Change) bool {
	switch strings.ToLower(c.Kind) {
	case "deploy", "deployment", "release", "rollback":
		return true
	}
	return c.Source == "flux" && strings.HasSuffix(c.Kind, "Succeeded")
}

// DeploymentBefore is the last deployment at most within before at, if there was one.
func (b *Bridge) DeploymentBefore(at time.Time, within time.Duration) (store.Change, bool) {
	cs := b.d.Store.Changes(store.ChangeFilter{From: at.Add(-within), To: at, Limit: 1, Keep: Deployment})
	if len(cs) == 0 {
		return store.Change{}, false
	}
	return cs[0], true
}

// Kept is how long the records of what people and agents do on machines are kept, and the sign-in log.
func (b *Bridge) Kept() (records, signIns time.Duration) {
	c := b.rt().Config
	return c.SSH.Keep.D(), c.Storage.Audit.Retention.D()
}

// since reads how far back to look: a duration (with d for days) or an RFC 3339 time; empty is def.
func (b *Bridge) since(s string, def time.Duration) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return b.now().Add(-def), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if n, ok := strings.CutSuffix(s, "d"); ok {
		if days, err := strconv.Atoi(n); err == nil && days >= 0 && days <= 3660 {
			return b.now().Add(-time.Duration(days) * 24 * time.Hour), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d >= 0 {
		return b.now().Add(-d), nil
	}
	return time.Time{}, fmt.Errorf("%w: since is a duration such as 2h or 7d, or a time such as 2026-11-02T10:00:00Z", ErrBadInput)
}

// Beacon's own changes, a drill and Beacon itself starting on another version, go in as change events
// too, so that the evidence of an alert they cause says so; OwnSource is the source they carry, which no
// sender may use (the gateway refuses it).
const OwnSource = "beacon"

// RecordDrill records a drill that by started, failing the drill service until until, or ended (until is
// zero). The summary says when a drill ends by itself, since an agent working the alert cannot end it.
func (b *Bridge) RecordDrill(ctx context.Context, until time.Time, by string) error {
	c := store.Change{Source: OwnSource, Kind: "drill", Service: "drill", Object: "/drill/healthz",
		Summary: "Drill ended: /drill/healthz answers 200 again."}
	if !until.IsZero() {
		c.Summary = "Drill: /drill/healthz answers 503 on purpose until " + until.UTC().Format(time.RFC3339) +
			", when it ends by itself."
	}
	_, err := b.RecordChange(ctx, c, by)
	return err
}

// RecordStart records Beacon starting on a version other than the one it last ran; the first start
// with a version recorded counts as such.
func (b *Bridge) RecordStart(ctx context.Context, version string) error {
	prev, err := b.d.Store.SwapString("version", version)
	if err != nil || prev == version {
		return err
	}
	c := store.Change{Source: OwnSource, Kind: "deploy", Revision: version, Summary: "Beacon " + version + " started."}
	if prev != "" {
		c.Summary = "Beacon " + version + " started, after " + prev + "."
	}
	_, err = b.RecordChange(ctx, c, OwnSource)
	return err
}
