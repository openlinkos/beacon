package api

import (
	"cmp"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// What this Beacon still needs before it is of use, read from what it holds and not from what somebody
// clicked: one list for the console's first steps and for an agent that sets Beacon up (MCP's get_setup).

func init() { Routes = append(Routes, "GET /api/v1/setup") }

func (s *Server) registerSetup(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/setup", s.withPrincipal("", s.getSetup))
}

// Setup is the steps the reader may take, in the order they come.
type Setup struct {
	Steps []SetupStep `json:"steps"`
	Left  int         `json:"left"` // how many are not done
	New   bool        `json:"new"`  // Beacon is still being set up (stillNew)
	// Lacks says that steps are left out, which the reader's role does not do, and how to ask for one that does.
	Lacks string `json:"lacks,omitempty"`
}

// SetupStep is one thing Beacon needs, and whether it has it.
type SetupStep struct {
	ID    string   `json:"id"`
	Done  bool     `json:"done"`
	Given bool     `json:"given,omitempty"` // done from the start: Beacon came with it, and nobody had to do it
	Title string   `json:"title"`
	How   SetupHow `json:"how"`
}

// SetupHow is how a step is done: the operations that do it, the console's page, and whether it takes a value
// that a person has to give, for which an agent makes an input request (POST /api/v1/inputs, request_input).
type SetupHow struct {
	Operations []SetupOperation `json:"operations"`
	Page       string           `json:"page"` // under /workspace, with the form that does it open
	Person     bool             `json:"person,omitempty"`
}

// SetupOperation is one of the API's operations, and the MCP tool an agent makes it with (setupTool).
type SetupOperation struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Tool   string `json:"tool"`
}

// setupTool is the MCP tool for an operation of a step: the one that does it, request_input for a call that takes
// a value only a person has, and call_api for the rest.
func setupTool(operation string, person bool) string {
	switch tool := ToolOf(operation); {
	case tool != "":
		return tool
	case person && !strings.HasSuffix(operation, "/test") && !strings.HasSuffix(operation, "/feishu-app"): // its person confirms at Feishu
		return "request_input"
	}
	return "call_api"
}

func (s *Server) getSetup(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	writeJSON(w, http.StatusOK, s.Setup(p))
}

// Setup is what Beacon still needs, as GET /api/v1/setup answers p: the steps p may take, whoever took those
// that are done. A step whose fact cannot be read now is left out.
func (s *Server) Setup(p store.Principal) Setup {
	cfg := &config.Config{}
	if s.Settings != nil {
		if now, _ := s.Settings.Current(); now != nil {
			cfg = now
		}
	}
	out := Setup{Steps: []SetupStep{}}
	step := func(id, title, page string, person, done bool, err error, operations ...string) {
		if err != nil {
			s.Log.Warn("a step of the setup cannot be read", "step", id, "err", err)
			return
		}
		st := SetupStep{ID: id, Title: title, Done: done, How: SetupHow{Page: page, Person: person}}
		for _, o := range operations {
			method, path, _ := strings.Cut(o, " ")
			st.How.Operations = append(st.How.Operations, SetupOperation{Method: method, Path: prefix + path, Tool: setupTool(method+" "+prefix+path, person)})
		}
		if !done {
			out.Left++
		}
		out.Steps = append(out.Steps, st)
	}
	given := func(id string, so bool) { // of the step just made
		if last := len(out.Steps) - 1; so && last >= 0 && out.Steps[last].ID == id && out.Steps[last].Done {
			out.Steps[last].Given = true
		}
	}
	configures, system := p.Has("config:write"), s.Settings != nil && maySettings(p, false)
	if p.ActsForPerson() && (!configures || s.Settings != nil && !system) {
		out.Lacks = "steps that your role does not do are left out; the owner role does them all" + p.RequestHint()
	}

	if s.Bridge != nil && (p.Person() || p.Has("accounts:write")) {
		done, err := s.agentConnected(p)
		step("agent", i18n.T(p.Lang, "Connect an agent"), "/agents?connect=1", false, done, err, "POST agents")
	}
	if system {
		step("address", i18n.T(p.Lang, "Set the public address"), "/settings/general", true, reachable(cfg.PublicURL), nil, "PATCH settings/general")
		given("address", s.Settings.AddressGiven())
	}
	if configures && s.Config != nil {
		cat := s.Config.Catalog()
		step("location", i18n.T(p.Lang, "Check from a probe location"), "/locations?add=1", false, len(cat.Locations) > 0, nil,
			"PUT config/locations/{id}", "POST enrolments", "PATCH settings/probe")
		given("location", len(cat.Locations) == 1 && cfg.BuiltinProbe.Enabled)
	}
	if configures && s.Monitors != nil {
		step("monitor", i18n.T(p.Lang, "Add a monitor"), "/monitors/new", false, len(s.Config.Monitors()) > 0, nil, "POST monitors")
	}
	if configures && s.Channels != nil {
		h, err := s.Channels.Heard(cfg)
		page := "/notifications/" + url.PathEscape(consoleChannel(cmp.Or(h.Proven, h.Kept), h.Rule))
		switch {
		case h.Kept == "":
			step("channel", i18n.T(p.Lang, "Add a notification channel"), "/notifications?add=1", true, false, err, "POST notification-channels", "POST notification-channels/{id}/test", "POST settings/alerting/feishu-app")
		case h.Takes != "":
			step("channel", i18n.T(p.Lang, "Critical alerts reach someone"), "/notifications", false, true, err, "POST notification-channels/{id}/test", "POST settings/alerting/test")
		case h.Proven == "":
			step("channel", i18n.T(p.Lang, "Test a notification channel"), page, false, false, err, "POST notification-channels/{id}/test", "POST settings/alerting/test")
		case h.Rule:
			step("channel", i18n.T(p.Lang, "Send critical alerts to a channel"), "/notification-rules", false, false, err, "PATCH settings/alerting")
		default:
			step("channel", i18n.T(p.Lang, "Send critical alerts to a channel"), page, false, false, err, "PUT notification-channels/{id}")
		}
	}
	if s.SSH != nil && p.Has("machines:write") {
		step("machine", i18n.T(p.Lang, "Add a machine"), "/machines?add=1", false, len(s.Auth.Store.Machines()) > 0, nil, "POST machines")
	}
	if s.Vault != nil && (p.Person() || s.Vault.Manages(p)) {
		done, err := s.Vault.Holds(p)
		step("secret", i18n.T(p.Lang, "Keep a secret in the vault"), "/vault?add=1", true, done, err, "POST vault/items")
	}
	if system && s.Mail != nil {
		step("email", i18n.T(p.Lang, "Set up email"), "/settings/email", true, s.Mail.Status().Configured, nil, "PATCH settings/email", "POST settings/email/test")
	}
	if configures && s.Status != nil {
		step("status-page", i18n.T(p.Lang, "Make a status page"), "/status-pages?add=1", false, len(s.Status.Pages()) > 0, nil, "PUT config/status_pages/{name}")
	}
	out.New = s.stillNew(s.Auth.now())
	return out
}

// consoleChannel is a channel's id on the console, where the notification rules' own stand among the others.
func consoleChannel(id string, rule bool) string {
	if !rule {
		return id
	}
	return map[string]string{"feishu_app": "feishu_app", "feishu_group_bot": "feishu_bot", "pushover": "pushover_rule", "bark": "bark_rule"}[id]
}

// stillNew reports whether Beacon is still being set up: its first account is less than a week old, or it has
// neither a machine nor a monitor yet. After that it is in use, and what it lacks is left out by choice.
func (s *Server) stillNew(now time.Time) bool {
	if len(s.Auth.Store.Machines()) == 0 && (s.Config == nil || len(s.Config.Monitors()) == 0) {
		return true
	}
	accounts := s.Auth.Store.Accounts()
	if len(accounts) == 0 {
		return false
	}
	first := slices.MinFunc(accounts, func(a, b store.Account) int { return a.Created.Compare(b.Created) })
	return now.Sub(first.Created) < 7*24*time.Hour
}

// reachable reports whether an address may be where others reach Beacon: any but this host's own.
func reachable(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.Unmap().IsLoopback() && !ip.IsUnspecified()
	}
	return host != "localhost" && !strings.HasSuffix(host, ".localhost")
}

// agentConnected reports whether an agent that p sees can sign in now and has something to work with: a
// machine, a secret, or more than reading in Beacon.
func (s *Server) agentConnected(p store.Principal) (bool, error) {
	agents, err := s.Bridge.Agents(bridge.ActorOf(p, "api"), "")
	if err != nil {
		return false, err
	}
	now := s.Auth.now()
	for _, a := range agents {
		signsIn := len(a.SSHKeys) > 0 ||
			slices.ContainsFunc(a.Tokens, func(t bridge.AgentTokenView) bool { return t.Expires.IsZero() || t.Expires.After(now) }) ||
			slices.ContainsFunc(a.Grants, func(g bridge.GrantView) bool { return g.Expires.IsZero() || g.Expires.After(now) })
		if !signsIn {
			continue
		}
		if slices.ContainsFunc(a.Scopes, func(scope string) bool { return !slices.Contains(readsOnly, scope) }) {
			return true, nil
		}
		if s.Vault != nil && p.ActsForPerson() {
			granted, err := s.Vault.Grants(p, vault.GrantFilter{Agent: a.Name})
			if err != nil {
				return false, err
			}
			if slices.ContainsFunc(granted, func(g vault.GrantView) bool { return !g.Expired }) {
				return true, nil
			}
		}
	}
	return false, nil
}

// readsOnly are the scopes that let an agent look at Beacon, and at nothing beyond it. secrets:use is every
// preset's, and gives nothing until something in the vault is granted.
var readsOnly = []string{"status:read", "sessions:read", "secrets:use"}
