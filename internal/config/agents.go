package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Agent is a wake trigger called when a matching alert group fires (and optionally when it resolves).
// Beacon sends a signed webhook payload or dispatches a GitHub workflow; credentials stay encrypted in
// the database and never appear in Config's JSON representation.
type Agent struct {
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`                     // webhook or github
	Severities    []string  `json:"severities"`               // default [critical]
	Service       string    `json:"service,omitempty"`        // regular expression over whole service; empty matches any
	Resolved      bool      `json:"resolved,omitempty"`       // also call when the group resolves
	ResolvedAfter *Duration `json:"resolved_after,omitempty"` // default 1m, at most 5m; nil sends at once
	Reporter      string    `json:"reporter,omitempty"`       // optional agent:NAME or token:NAME allowed to report runs

	URL string `json:"url,omitempty"` // webhook

	Repository string `json:"repository,omitempty"` // github: owner/name
	Workflow   string `json:"workflow,omitempty"`   // github: workflow file name (oncall.yml) or id
	Ref        string `json:"ref,omitempty"`        // github: default main
	API        string `json:"api,omitempty"`        // github: default https://api.github.com

	Secret    string            `json:"-"`
	Headers   map[string]string `json:"-"`
	ServiceRe *regexp.Regexp    `json:"-"`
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
	agentNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	repositoryRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	workflowRe   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,200}$`)
)

func (c *Config) bindAgentSecrets() {
	for i := range c.Agents {
		a := &c.Agents[i]
		if as, ok := c.Secrets.AgentSecrets[a.Name]; ok {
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
		a := &c.Agents[i]
		if len(a.Severities) == 0 {
			a.Severities = []string{"critical"}
		}
		if a.ResolvedAfter == nil {
			d := Duration(DefaultResolvedAfter)
			a.ResolvedAfter = &d
		}
		if a.Kind == "github" {
			if a.Ref == "" {
				a.Ref = "main"
			}
			if a.API == "" {
				a.API = "https://api.github.com"
			}
		}
	}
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
	if len(c.Agents) > 0 && c.PublicURL == "" {
		bad("agents need public_url: hooks tell agents where to fetch the evidence")
	}
	seen := map[string]bool{}
	for i := range c.Agents {
		a := &c.Agents[i]
		what := fmt.Sprintf("agents[%d]", i)
		if !agentNameRe.MatchString(a.Name) {
			bad("%s: name %q: use lower case letters, digits, dots, dashes and underscores", what, a.Name)
		} else {
			what = "agents." + a.Name
		}
		if seen[a.Name] {
			bad("%s is listed twice", what)
		}
		seen[a.Name] = true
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
		switch a.Kind {
		case "webhook":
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
		case "github":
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
			bad("%s.kind must be webhook or github, not %q", what, a.Kind)
		}
	}
	return errs
}
