package config

import (
	"strings"
	"testing"
	"time"
)

func TestAgents(t *testing.T) {
	cfg, sec := fullConfig()
	zero := Duration(0)
	cfg.Agents = []Agent{
		{
			Name:       "claude-oncall",
			Kind:       "webhook",
			URL:        "https://agents.example.com/hooks/beacon",
			Severities: []string{"critical", "warning"},
			Service:    "hub-.*|git-.*",
			Resolved:   true,
		},
		{
			Name:          "ops-workflow",
			Kind:          "github",
			Repository:    "example/ops",
			Workflow:      "oncall.yml",
			ResolvedAfter: &zero,
		},
	}
	cfg.Changes.Keep = Duration(240 * time.Hour)
	sec.AgentSecrets = map[string]AgentSecret{
		"claude-oncall": {Secret: "0123456789abcdef0123456789"},
		"ops-workflow":  {Secret: "github_pat_x"},
	}

	c, err := Compile(cfg, sec)
	if err != nil {
		t.Fatal(err)
	}
	w, g := c.Agents[0], c.Agents[1]
	if w.Secret != "0123456789abcdef0123456789" || w.ServiceRe == nil || !w.ServiceRe.MatchString("hub-example-com") || w.ServiceRe.MatchString("xhub-a") {
		t.Errorf("webhook: %+v", w)
	}
	if g.Secret != "github_pat_x" || g.Ref != "main" || g.API != "https://api.github.com" || len(g.Severities) != 1 || g.Severities[0] != "critical" {
		t.Errorf("github defaults: %+v", g)
	}
	if c.Changes.Keep.D() != 240*time.Hour {
		t.Errorf("changes.keep: %v", c.Changes.Keep)
	}
	if w.ResolvedWait() != time.Minute || g.ResolvedWait() != 0 {
		t.Errorf("resolved_after: %v %v", w.ResolvedWait(), g.ResolvedWait())
	}
}

func TestAgentsInvalid(t *testing.T) {
	cfg, sec := fullConfig()
	cfg.PublicURL = ""
	tenMin := Duration(10 * time.Minute)
	cfg.Changes.Keep = Duration(time.Hour)
	cfg.Agents = []Agent{
		{ID: "Bad ID", Name: "Bad Name", Kind: "webhook", URL: "ftp://x", Secret: "too-short"},
		{Name: "a", Kind: "webhook", URL: "https://x.example", Severities: []string{"urgent"}, Service: "("},
		{Name: "a", Kind: "github", Repository: "nope", Workflow: "a b", URL: "https://x"},
		{Name: "c", Kind: "pager", ResolvedAfter: &tenMin},
		{Name: " ", Kind: "job"},
		{ID: "long", Name: strings.Repeat("x", 151), Kind: "job"},
		{ID: "c", Name: "other", Kind: "job"},
	}
	_, err := Compile(cfg, sec)
	if err == nil {
		t.Fatal("invalid agents accepted")
	}
	for _, want := range []string{
		"agents need public_url", `agents.Bad Name: id "Bad ID": use lower case letters`, "agents[4]: name is required", "agents[5]: name: at most 150 characters", "agents.other: another rule has the id c", `url "ftp://x" is not an http(s) URL`,
		`"urgent" is not a severity`, "agents.a.service", "a signing secret or custom headers are required", "agents.a: another rule has this name",
		`repository "nope"`, `workflow "a b"`, "agents.a.secret is required", "url and headers are for kind webhook",
		`kind must be job, webhook or github, not "pager"`, "changes.keep is at least 24h",
		"agents.c.resolved_after is between 0 (at once) and 5m, not 10m",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

func TestAgentHeaders(t *testing.T) {
	hdrs, err := ParseHeaders("# comment\nAuthorization: Bearer abc123\n\nX-Webhook-Secret:  s3cret  \n")
	if err != nil {
		t.Fatal(err)
	}
	cfg, sec := fullConfig()
	cfg.Agents = []Agent{{Name: "a", Kind: "webhook", URL: "https://x.example"}}
	sec.AgentSecrets = map[string]AgentSecret{"a": {Headers: hdrs}}
	c, err := Compile(cfg, sec)
	if err != nil {
		t.Fatal(err)
	}
	if a := c.Agents[0]; a.Secret != "" || len(a.Headers) != 2 || a.Headers["Authorization"] != "Bearer abc123" || a.Headers["X-Webhook-Secret"] != "s3cret" {
		t.Errorf("headers: %+v", a)
	}
	for raw, want := range map[string]string{
		"X-Beacon-Event: firing\n":   "is set by Beacon itself",
		"Content-Type: text/plain\n": "is set by Beacon itself",
		"no colon here\n":            `is not "Name: value"`,
		"Bad Name: x\n":              `is not "Name: value"`,
		"X-Empty:\n":                 "has no value",
		"X-Ctl: a\x01b\n":            "control character",
		"# only a comment\n":         "no headers",
	} {
		if _, err := ParseHeaders(raw); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: want %q, got %v", raw, want, err)
		}
	}
}
