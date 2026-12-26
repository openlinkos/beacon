package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/secrets"
)

// maxRuleName is how long a rule's name may be, as a monitor's.
const maxRuleName = 150

// The kinds of a healing rule.
const (
	RuleJob     = "job"     // runs a saved job on machines
	RuleWebhook = "webhook" // calls an address with a signed payload
	RuleGitHub  = "github"  // dispatches a GitHub workflow
)

const githubAPI = "https://api.github.com"

// Where a rule of the kind job runs.
const (
	OnJobMachines  = "job"   // the job's own machines
	OnAlertMachine = "alert" // the machines the alert is about
)

// Agent is a healing rule: what Beacon does when a matching alert group fires (and, for a call, optionally
// when it resolves). It runs a saved job, sends a signed webhook payload or dispatches a GitHub workflow;
// credentials stay encrypted in the database and never appear in Config's JSON representation. The settings
// keep their first name, agents.
//
// ID is the rule's key: for its secrets, in the API's addresses and in what is recorded of it. Name is what
// people call it. A rule saved without an ID has its name for one when that can be a key, as every rule had
// before there were two, and is given one otherwise (Manager.Update).
type Agent struct {
	ID            string    `json:"id,omitempty"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`                     // job, webhook or github
	Enabled       *bool     `json:"enabled,omitempty"`        // nil: it is on
	Severities    []string  `json:"severities"`               // default [critical]
	Service       string    `json:"service,omitempty"`        // regular expression over whole service; empty matches any
	Resolved      bool      `json:"resolved,omitempty"`       // also call when the group resolves
	ResolvedAfter *Duration `json:"resolved_after,omitempty"` // default 1m, at most 5m; nil sends at once
	Reporter      string    `json:"reporter,omitempty"`       // optional agent:NAME or token:NAME allowed to report runs

	// Job is the saved job a rule of the kind job runs (store.JobSchedule's ID), and Machines where: job (the
	// default) or alert. SavedBy is whose rights it runs with, read afresh at each run: user:NAME or agent:NAME,
	// whoever last saved what the rule does, whose own the job must be, or an agent's person's. SavedCred is the
	// OAuth sign-in (grant:ID) an agent saved it through, which may allow less than the agent has; none for a
	// person's and a token's. They are to a rule what Creator and CreatorCred are to a saved job
	// (store.JobSchedule). A rule that calls out has them too, though its call takes no right of theirs: what an
	// agent saved stops when the agent, or that sign-in, has ended. The settings' manager sets both: what a
	// client sends is ignored, and it shows SavedBy alone.
	Job       string `json:"job,omitempty"`
	Machines  string `json:"machines,omitempty"`
	SavedBy   string `json:"saved_by,omitempty"`
	SavedCred string `json:"saved_cred,omitempty"`
	// External lets alerts start the job that a token with alerts:send posted (router.SenderLabel), such as a CI
	// pipeline's: whoever holds the token then chooses the machine, the service and the severity, and with them
	// when and where the job runs. Without it only the alerts of Beacon's own rules and monitors do.
	External bool `json:"external,omitempty"`

	URL string `json:"url,omitempty"` // webhook

	Repository string `json:"repository,omitempty"` // github: owner/name
	Workflow   string `json:"workflow,omitempty"`   // github: workflow file name (oncall.yml) or id
	Ref        string `json:"ref,omitempty"`        // github: default main
	API        string `json:"api,omitempty"`        // github: default https://api.github.com

	Secret    string            `json:"-"`
	Headers   map[string]string `json:"-"`
	ServiceRe *regexp.Regexp    `json:"-"`
}

// Key is the rule's ID, or its name when it has none of its own.
func (a Agent) Key() string {
	if a.ID != "" {
		return a.ID
	}
	return a.Name
}

// On reports whether the rule is switched on.
func (a Agent) On() bool { return a.Enabled == nil || *a.Enabled }

// sameWork reports whether two rules of the kind job do the same for the same alerts: all but what they are
// called, whether they are on and who saved them.
func (a Agent) sameWork(b Agent) bool {
	return a.Kind == b.Kind && a.Key() == b.Key() && a.Job == b.Job && a.Machines == b.Machines && a.External == b.External && a.Service == b.Service && slices.Equal(a.Severities, b.Severities)
}

// sameCall is sameWork for rules that call out: all but their secrets, which a change says of itself.
func (a Agent) sameCall(b Agent) bool {
	for _, r := range []*Agent{&a, &b} {
		r.Name, r.Enabled, r.SavedBy, r.SavedCred = "", nil, "", ""
		r.fill()
	}
	return bytes.Equal(mustJSON(a), mustJSON(b))
}

// DefaultResolvedAfter and MaxResolvedAfter bound how long a resolved call waits.
const (
	DefaultResolvedAfter = time.Minute
	MaxResolvedAfter     = 5 * time.Minute
)

// ResolvedWait returns how long the call for a resolved group waits before being sent.
func (a Agent) ResolvedWait() time.Duration {
	if a.ResolvedAfter == nil {
		return 0
	}
	return a.ResolvedAfter.D()
}

var headerNameRe = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")

var reporterRe = regexp.MustCompile(`^(agent:[a-z0-9][a-z0-9._-]{1,39}|token:[a-z0-9][a-z0-9._-]{0,62})$`)

var reservedHeaders = []string{"content-type", "content-length", "host", "user-agent", "x-beacon-signature", "x-beacon-event", "x-beacon-delivery"}

// ParseHeaders parses multi-line "Name: value" custom headers, ignoring blank lines and # comments.
func ParseHeaders(raw string) (map[string]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	h := map[string]string{}
	for n, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		switch {
		case !ok || !headerNameRe.MatchString(name):
			return nil, fmt.Errorf("line %d is not \"Name: value\"", n+1)
		case value == "":
			return nil, fmt.Errorf("line %d: %s has no value", n+1, name)
		case strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }):
			return nil, fmt.Errorf("line %d: %s has a control character in its value", n+1, name)
		case slices.Contains(reservedHeaders, strings.ToLower(name)):
			return nil, fmt.Errorf("line %d: %s is set by Beacon itself", n+1, name)
		}
		h[name] = value
	}
	if len(h) == 0 {
		return nil, errors.New("no headers")
	}
	return h, nil
}

// ValidateHeadersMap checks a map of custom webhook headers without echoing secret values in errors.
func ValidateHeadersMap(in map[string]string) (map[string]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		name, value := strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case !headerNameRe.MatchString(name):
			return nil, fmt.Errorf("header %q is not a valid HTTP field name", name)
		case value == "":
			return nil, fmt.Errorf("header %s has no value", name)
		case strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }):
			return nil, fmt.Errorf("header %s has a control character in its value", name)
		case slices.Contains(reservedHeaders, strings.ToLower(name)):
			return nil, fmt.Errorf("header %s is set by Beacon itself", name)
		}
		out[name] = value
	}
	return out, nil
}

// Changes configures retention for deployment and Flux change events received by the gateway.
type Changes struct {
	Keep Duration `json:"keep"`
}

var (
	agentIDRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	repositoryRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	workflowRe   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,200}$`)
)

func (c *Config) bindAgentSecrets() {
	for i := range c.Agents {
		a := &c.Agents[i]
		if as, ok := c.Secrets.AgentSecrets[a.Key()]; ok {
			if a.Secret == "" {
				a.Secret = as.Secret
			}
			if len(a.Headers) == 0 && len(as.Headers) > 0 {
				a.Headers = make(map[string]string, len(as.Headers))
				for k, v := range as.Headers {
					a.Headers[k] = v
				}
			}
		}
	}
}

func (c *Config) agentDefaults() {
	if c.Changes.Keep == 0 {
		c.Changes.Keep = Duration(30 * 24 * time.Hour)
	}
	for i := range c.Agents {
		c.Agents[i].fill()
	}
}

// fill gives a rule what it leaves out.
func (a *Agent) fill() {
	a.ID = a.Key()
	if len(a.Severities) == 0 {
		a.Severities = []string{"critical"}
	}
	if a.Kind == RuleJob {
		if a.Machines == "" {
			a.Machines = OnJobMachines
		}
		return
	}
	if a.ResolvedAfter == nil {
		d := Duration(DefaultResolvedAfter)
		a.ResolvedAfter = &d
	}
	if a.Kind == RuleGitHub {
		if a.Ref == "" {
			a.Ref = "main"
		}
		if a.API == "" {
			a.API = githubAPI
		}
	}
}

// sendsTo is where the rule's calls go, with its headers or its token.
func (a Agent) sendsTo() string {
	if a.Kind == RuleGitHub {
		return cmp.Or(a.API, githubAPI)
	}
	return a.URL
}

// carriedSecrets refuses rules that would send the secrets saved for them to another destination than the one
// they were saved for (secrets.SameDestination): a rule that calls another server, or becomes one of another
// kind, is given its headers or its token again. A callback's signing secret is never sent, and stays.
func carriedSecrets(next, old []Agent, saved map[string]AgentSecret, up *SecretUpdates) error {
	given := map[string]AgentSecretUpdate{}
	if up != nil {
		for name, u := range up.AgentSecrets {
			given[ruleKey(next, name)] = u
		}
	}
	var errs []error
	for _, a := range next {
		was := Agent{} // of no rule there was: they were saved to go nowhere
		if i := slices.IndexFunc(old, func(o Agent) bool { return o.Key() == a.Key() }); i >= 0 {
			was = old[i]
		}
		if a.Kind == RuleJob || a.Kind == was.Kind && secrets.SameDestination(was.sendsTo(), a.sendsTo()) {
			continue
		}
		has, g := saved[a.Key()], given[a.Key()]
		if len(has.Headers) > 0 && g.Headers == nil && g.Map == nil {
			errs = append(errs, fmt.Errorf("agents.%s.headers: "+secrets.GiveAgain, a.Name, "them"))
		}
		if has.Secret != "" && g.Secret == nil && (a.Kind == RuleGitHub || a.Kind != was.Kind) {
			errs = append(errs, fmt.Errorf("agents.%s.secret: "+secrets.GiveAgain, a.Name, "it"))
		}
	}
	return errors.Join(errs...)
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func (c *Config) validateAgents() []error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if c.Changes.Keep.D() < 24*time.Hour {
		bad("changes.keep is at least 24h")
	}
	if slices.ContainsFunc(c.Agents, func(a Agent) bool { return a.Kind != RuleJob }) && c.PublicURL == "" {
		bad("agents need public_url: hooks tell agents where to fetch the evidence")
	}
	seen, ids := map[string]bool{}, map[string]bool{}
	for i := range c.Agents {
		a := &c.Agents[i]
		what := fmt.Sprintf("agents[%d]", i)
		switch {
		case strings.TrimSpace(a.Name) == "":
			bad("%s: name is required", what)
		case utf8.RuneCountInString(a.Name) > maxRuleName || strings.ContainsFunc(a.Name, unicode.IsControl):
			bad("%s: name: at most %d characters, on one line", what, maxRuleName)
		default:
			what = "agents." + a.Name
		}
		if a.Name != "" && !agentIDRe.MatchString(a.ID) {
			bad("%s: id %q: use lower case letters, digits, dots, dashes and underscores", what, a.ID)
		}
		if seen[a.Name] {
			bad("%s: another rule has this name", what)
		} else if ids[a.ID] {
			bad("%s: another rule has the id %s", what, a.ID)
		}
		if slices.ContainsFunc(c.Agents, func(o Agent) bool { return o.ID == a.Name && o.Name != a.Name }) {
			bad("%s: another rule has the id %s", what, a.Name) // what takes either would not know which is meant
		}
		seen[a.Name], ids[a.ID] = true, true
		if a.Reporter != "" && !reporterRe.MatchString(a.Reporter) {
			bad("%s.reporter must be agent:NAME or token:NAME", what)
		}
		for _, s := range a.Severities {
			if !slices.Contains(Severities, s) {
				bad("%s: %q is not a severity (%s)", what, s, strings.Join(Severities, ", "))
			}
		}
		if d := a.ResolvedWait(); d < 0 || d > MaxResolvedAfter {
			bad("%s.resolved_after is between 0 (at once) and %s, not %s", what, Duration(MaxResolvedAfter), Duration(d))
		}
		if a.Service != "" {
			re, err := regexp.Compile("^(?:" + a.Service + ")$")
			if err != nil {
				bad("%s.service: %v", what, err)
			}
			a.ServiceRe = re
		}
		if a.Kind != RuleJob && (a.Job != "" || a.Machines != "") {
			bad("%s: job and machines are for kind job", what)
		}
		if a.Kind != RuleJob && a.External {
			bad("%s: external is for kind job", what)
		}
		switch a.Kind {
		case RuleJob:
			if strings.TrimSpace(a.Job) == "" {
				bad("%s.job is required: the ID of a saved job", what)
			}
			if a.Machines != OnJobMachines && a.Machines != OnAlertMachine {
				bad("%s.machines is job (the job's own machines) or alert (the machine the alert is about), not %q", what, a.Machines)
			}
			if a.Resolved || a.ResolvedAfter != nil || a.Reporter != "" {
				bad("%s: resolved, resolved_after and reporter are for the kinds webhook and github", what)
			}
			if a.URL != "" || a.Repository != "" || a.Workflow != "" || a.Ref != "" || a.API != "" || a.Secret != "" || len(a.Headers) > 0 {
				bad("%s: an address, a workflow and secrets are for the kinds webhook and github", what)
			}
		case RuleWebhook:
			if !httpURL(a.URL) {
				bad("%s.url %q is not an http(s) URL", what, a.URL)
			}
			if a.Secret == "" && len(a.Headers) == 0 {
				bad("%s: a signing secret or custom headers are required so the receiver can authenticate Beacon's calls", what)
			}
			if a.Secret != "" && len(a.Secret) < 24 {
				bad("%s.secret: the signing secret is too short; use at least 24 random characters", what)
			}
			if len(a.Headers) > 0 {
				if hdrs, err := ValidateHeadersMap(a.Headers); err != nil {
					bad("%s.headers: %v", what, err)
				} else {
					a.Headers = hdrs
				}
			}
			if a.Repository != "" || a.Workflow != "" {
				bad("%s: repository and workflow are for kind github", what)
			}
		case RuleGitHub:
			if !repositoryRe.MatchString(a.Repository) {
				bad("%s.repository %q is not owner/name", what, a.Repository)
			}
			if !workflowRe.MatchString(a.Workflow) {
				bad("%s.workflow %q is not a workflow file name (such as oncall.yml) or id", what, a.Workflow)
			}
			if strings.TrimSpace(a.Secret) == "" {
				bad("%s.secret is required: a GitHub token that may dispatch the workflow", what)
			}
			if !httpURL(a.API) {
				bad("%s.api %q is not an http(s) URL", what, a.API)
			}
			if a.URL != "" || len(a.Headers) > 0 {
				bad("%s: url and headers are for kind webhook", what)
			}
		default:
			bad("%s.kind must be job, webhook or github, not %q", what, a.Kind)
		}
	}
	return errs
}
