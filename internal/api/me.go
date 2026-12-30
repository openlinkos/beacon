package api

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/store"
	buildinfo "github.com/openlinkos/beacon/internal/version"
)

// The caller itself: GET /api/v1/me says who it is, what it may do and what Beacon offers it, which is
// what the console starts from; PUT /api/v1/me/preferences keeps a person's language. GET /api/v1/i18n
// is the catalogue the console looks its own text up in, public like the pages it translates.

func init() {
	Routes = append(Routes, "GET /api/v1/me", "PUT /api/v1/me/preferences", "GET /api/v1/i18n")
}

func (s *Server) registerMe(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/me", s.withPrincipal("", s.me))
	mux.Handle("PUT /api/v1/me/preferences", s.withPrincipal("", s.setPreferences))
	mux.HandleFunc("GET /api/v1/i18n", s.catalogue)
}

// siteURL is Beacon's documentation.
const siteURL = "https://beacon.openlinkos.com/"

// Me is the caller as GET /api/v1/me shows it.
type Me struct {
	Kind        string `json:"kind"`                   // person, agent or token
	Name        string `json:"name"`                   // as the audit log names the caller
	Summary     string `json:"summary"`                // the rest in one line of English (summaryOf)
	Username    string `json:"username,omitempty"`     // the person; for an agent, the person it acts for
	DisplayName string `json:"display_name,omitempty"` // the person's; for an agent, its own
	Agent       string `json:"agent,omitempty"`
	Preset      string `json:"preset,omitempty"`    // an agent's preset
	Directory   bool   `json:"directory,omitempty"` // the agent is shown the names of what it may ask for (store.Directory)
	Token       string `json:"token,omitempty"`     // the token the caller came with
	Subject     string `json:"subject,omitempty"`   // what a machine's or service's token writes as
	// Credential is what the caller came with: a token, an OAuth sign-in (with its Client), or the
	// console's session.
	Credential   string   `json:"credential"`
	Client       string   `json:"client,omitempty"`
	Role         string   `json:"role,omitempty"` // the person's role; for an agent, its owner's
	Admin        bool     `json:"admin"`          // manages people and everyone's agents
	Scopes       []string `json:"scopes"`
	MachineScope string   `json:"machine_scope"` // all, listed or none
	bridge.MachineAccessView
	Language string    `json:"language"` // en or zh: the console's language for the caller
	Features Features  `json:"features"`
	Version  string    `json:"version"`
	Links    MeLinks   `json:"links"`
	Expires  time.Time `json:"expires,omitzero"` // when the credential, or the console's session, ends
	CSRF     string    `json:"csrf,omitempty"`   // the console session's CSRF secret, for its writes
	Groups   []string  `json:"groups"`           // the person's user groups; for an agent, its owner's

	// Terminal is how the console's terminal looks for a person (PUT /api/v1/me/preferences); none for
	// an agent or a token.
	Terminal *store.TerminalPrefs `json:"terminal,omitempty"`

	// Email is a person's address for Beacon's own email, and EmailVerified whether they confirmed it.
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"email_verified,omitempty"`

	// Timezone is the time zone of Beacon's settings, which its messages and status pages use, for a person:
	// the console, in the browser's, says so where the two differ.
	Timezone string `json:"timezone,omitempty"`

	// AgentNames are the display names of the agents a person reads of, by the name records have ("person /
	// agent"), for the console to show in its place.
	AgentNames map[string]string `json:"agent_names,omitempty"`

	// GettingStartedHidden is set once a person hid the overview's list of first steps.
	GettingStartedHidden bool `json:"getting_started_hidden,omitempty"`
}

// MeLinks are where the console points people for more.
type MeLinks struct {
	Docs    string `json:"docs"`    // the documentation, in the caller's language
	API     string `json:"api"`     // the API's reference
	OpenAPI string `json:"openapi"` // this API's description
	MCP     string `json:"mcp"`     // the MCP endpoint
	Repo    string `json:"repo"`    // the source
	Home    string `json:"home"`    // the public site: the default status page, the first one, or Beacon's home page
}

// Features are the parts of Beacon this instance runs.
type Features struct {
	SSH        bool `json:"ssh"`
	SSHPaused  bool `json:"ssh_paused"`
	Config     bool `json:"config"`
	Settings   bool `json:"settings"`
	Status     bool `json:"status"`
	ProbeNow   bool `json:"probe_now"`
	Vault      bool `json:"vault"`
	ShareLinks bool `json:"share_links"`
	Mail       bool `json:"mail"` // a mail server is set: Beacon sends email
}

func (s *Server) features() Features {
	return Features{
		SSH:        s.SSH != nil,
		SSHPaused:  s.SSH != nil && s.SSH.Paused(),
		Config:     s.Config != nil,
		Settings:   s.Settings != nil,
		Status:     s.Status != nil,
		ProbeNow:   s.Bridge != nil && s.Bridge.CanProbeNow(),
		Vault:      s.Vault != nil || s.VaultConfigured,
		ShareLinks: s.Bridge != nil && s.Bridge.AlertPage("probe") != "",
		Mail:       s.Mail.Enabled(),
	}
}

// home is the public site's address on this host: the default status page, else the first one, else
// Beacon's home page.
func (s *Server) home() string {
	if s.Status != nil {
		if def, ok := s.Status.Def(""); ok {
			return s.Status.URL(def, "")
		}
		if pages := s.Status.Pages(); len(pages) > 0 {
			return s.Status.URL(pages[0], "")
		}
	}
	return "/"
}

func (s *Server) me(w http.ResponseWriter, r *http.Request, p store.Principal) {
	acc, _ := s.Bridge.OwnAccount(p)
	out := s.MeOf(p, s.callerLanguage(r, acc))
	if cs, ok := sessionOf(r); ok {
		out.CSRF, out.Expires = cs.CSRF, cs.Expires
	}
	if p.Person() {
		out.AgentNames = s.Bridge.AgentNames(p)
	}
	writeJSON(w, http.StatusOK, out)
}

// MeOf is who p is, as GET /api/v1/me shows it, in lang; MCP's whoami gives the same view.
func (s *Server) MeOf(p store.Principal, lang i18n.Lang) Me {
	scopes := slices.Clone(p.Scopes)
	if scopes == nil {
		scopes = []string{}
	}
	out := Me{Kind: "token", Name: p.Name(), Username: p.User, Agent: p.Agent, Preset: p.Preset, Token: p.Token, Subject: p.Subject, Scopes: scopes, Client: p.Client,
		Admin: p.Has("accounts:write"), MachineScope: bridge.MachineScope(p.MachineAccess),
		MachineAccessView: bridge.AccessView(p.MachineAccess), Features: s.features(), Version: buildinfo.Version, Expires: p.Expires}
	switch {
	case p.Token != "":
		out.Credential = "token"
	case p.Grant != "":
		out.Credential = "oauth"
	default:
		out.Credential = "console"
	}
	switch {
	case p.Agent != "":
		out.Kind = "agent"
		if s.Auth != nil {
			a, _ := s.Auth.Store.Agent(p.Agent)
			out.Directory, out.DisplayName = a.Directory, a.DisplayName
		}
	case p.User != "":
		out.Kind = "person"
	}
	out.Groups = []string{}
	acc, hasAccount := s.Bridge.OwnAccount(p)
	if hasAccount {
		out.Role = acc.Role
		out.Groups = append(out.Groups, s.Bridge.UserGroupsOf(acc.Username)...)
		if p.Person() {
			out.DisplayName = acc.DisplayName
			out.Email, out.EmailVerified = acc.Email, mail.Confirmed(acc)
			t := terminalOf(acc)
			out.Terminal = &t
			out.GettingStartedHidden = acc.GettingStartedHidden
			if s.Settings != nil {
				if cfg, _ := s.Settings.Current(); cfg != nil {
					out.Timezone = cfg.Timezone
				}
			}
		}
	}
	if lang == "" {
		lang = i18n.EN
		if l, ok := i18n.Parse(acc.Language); ok {
			lang = l
		}
	}
	out.Summary = s.summaryOf(p, out.Role)
	if out.Directory {
		out.Summary += "; list_secrets with directory and list_machines name what else " + p.User + " has, to ask for with request_access"
	}
	out.Language = string(lang)
	out.Links = MeLinks{Docs: siteURL, API: DocsURL, OpenAPI: "/api/v1/openapi.yaml", MCP: s.mcpURL(), Repo: buildinfo.Repo, Home: s.home()}
	if lang == i18n.ZH {
		out.Links.Docs, out.Links.API = siteURL+"zh/", strings.Replace(DocsURL, siteURL, siteURL+"zh/", 1)
	}
	return out
}

// summaryOf says in one line, in English, what the caller is and may do now, for an agent that does not know
// Beacon's words for it: "operator role, for alice (owner); all machines, clusters and databases, including those
// added later; this sign-in works until 2027-01-31T00:00:00Z".
func (s *Server) summaryOf(p store.Principal, role string) string {
	var parts []string
	switch {
	case p.Agent != "":
		what := p.Preset + " role"
		if p.Preset == store.PresetCustom {
			what += " (" + cmp.Or(strings.Join(p.Scopes, ", "), "no scope") + ")"
		}
		parts = append(parts, what+", for "+p.User+" ("+role+")")
	case p.Person():
		parts = append(parts, role+" role")
	default:
		parts = append(parts, "a token of its own ("+cmp.Or(strings.Join(p.Scopes, ", "), "no scope")+")")
	}
	if p.Has(store.AuditScope) && !p.IsEvery() {
		parts = append(parts, "reads every record")
	}
	if p.Subject != "" {
		parts = append(parts, "writes as "+p.Subject)
	} else {
		parts = append(parts, s.reachOf(p))
	}
	if s.SSH != nil && s.SSH.Paused() {
		parts = append(parts, "access is paused for everyone")
	}
	switch {
	case p.Token != "" && p.Expires.IsZero():
		parts = append(parts, "this token has no end")
	case !p.Expires.IsZero():
		with := "this token works"
		if p.Grant != "" && p.Token == "" {
			with = "this sign-in works"
		}
		parts = append(parts, with+" until "+p.Expires.UTC().Format(time.RFC3339))
	}
	return strings.Join(parts, "; ")
}

// reachOf names what p may use now, or counts it where the names would be many.
func (s *Server) reachOf(p store.Principal) string {
	if p.IsEverything() && p.Has("machines:ssh") {
		return "all machines, clusters and databases, including those added later"
	}
	var kinds []string
	add := func(one, many string, names []string) {
		switch n := len(names); {
		case n == 1:
			kinds = append(kinds, one+" "+names[0])
		case n > 1 && n <= 5:
			kinds = append(kinds, many+" "+strings.Join(names, ", "))
		case n > 5:
			kinds = append(kinds, strconv.Itoa(n)+" "+many)
		}
	}
	if p.Has("machines:ssh") {
		if p.IsAll() {
			kinds = append(kinds, "all machines")
		} else {
			add("machine", "machines", p.Machines)
		}
	}
	if s.Auth != nil {
		var clusters, databases []string
		for _, c := range s.Auth.Store.Clusters() {
			if p.UsesCluster(c) {
				clusters = append(clusters, c.Name)
			}
		}
		for _, d := range s.Auth.Store.Databases() {
			if p.Has("machines:ssh") && p.CoversDatabase(d) {
				databases = append(databases, d.Name)
			}
		}
		add("cluster", "clusters", clusters)
		add("database", "databases", databases)
	}
	if len(kinds) == 0 {
		return "no machine, cluster or database"
	}
	return strings.Join(kinds, " and ")
}

// mcpURL is the MCP endpoint at Beacon's public address, or on this site when none is configured.
func (s *Server) mcpURL() string {
	if s.Settings != nil {
		if cfg, _ := s.Settings.Current(); cfg != nil && cfg.PublicURL != "" {
			return strings.TrimSuffix(cfg.PublicURL, "/") + "/mcp"
		}
	}
	return "/mcp"
}

// callerLanguage is the language for the caller: the console's for its session; else the person's
// own choice, then what the client asks for, then English.
func (s *Server) callerLanguage(r *http.Request, acc store.Account) i18n.Lang {
	if _, ok := sessionOf(r); ok && s.Console != nil {
		return s.Console.Language(r)
	}
	if l, ok := i18n.Parse(acc.Language); ok {
		return l
	}
	if prefs := i18n.Preferred(r.Header.Get("Accept-Language")); len(prefs) > 0 {
		return prefs[0]
	}
	return i18n.EN
}

// setPreferences keeps what the body names of a person's preferences: the console's language, how the
// console's terminal looks, whether the overview hides its first steps; what it leaves out stays as it was.
func (s *Server) setPreferences(w http.ResponseWriter, r *http.Request, p store.Principal) {
	var in struct {
		Language             *string              `json:"language"`
		Terminal             *store.TerminalPrefs `json:"terminal"`
		GettingStartedHidden *bool                `json:"getting_started_hidden"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Language == nil && in.Terminal == nil && in.GettingStartedHidden == nil {
		writeError(w, http.StatusBadRequest, "bad_input", "give language, terminal, getting_started_hidden or more of them")
		return
	}
	var lang i18n.Lang
	if in.Language != nil {
		l, ok := i18n.Parse(*in.Language)
		if !ok || strings.ContainsRune(*in.Language, '-') {
			writeError(w, http.StatusBadRequest, "bad_input", "language is en or zh")
			return
		}
		lang = l
	}
	if in.Terminal != nil {
		if err := in.Terminal.Check(); err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
	}
	_, console := sessionOf(r)
	if !p.Person() && (!console || in.Terminal != nil || in.GettingStartedHidden != nil) {
		personOnlyError(w, store.ErrPersonOnly)
		return
	}
	if p.Person() {
		err := s.Bridge.SetPreferences(p, viaOf(r), lang, in.Terminal, in.GettingStartedHidden)
		switch {
		case errors.Is(err, bridge.ErrUnrecorded):
			writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
			return
		case err != nil:
			s.Log.Error("saving preferences failed", "err", err)
			writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
			return
		}
	}
	if console && s.Console != nil && lang != "" {
		s.Console.SetLanguage(w, lang)
	}
	out := map[string]any{}
	acc, hasAccount := s.Bridge.OwnAccount(p)
	switch {
	case lang != "":
		out["language"] = string(lang)
	case p.Person() && acc.Language != "":
		out["language"] = acc.Language
	}
	if p.Person() && hasAccount {
		out["terminal"] = terminalOf(acc)
		out["getting_started_hidden"] = acc.GettingStartedHidden
	}
	writeJSON(w, http.StatusOK, out)
}

// terminalOf is a person's terminal preferences, the zero value when they have none.
func terminalOf(acc store.Account) store.TerminalPrefs {
	if acc.Terminal == nil {
		return store.TerminalPrefs{}
	}
	return *acc.Terminal
}

// catalogues holds each language's answer to GET /api/v1/i18n and its ETag, made once: the catalogue is
// part of the build.
var catalogues sync.Map // i18n.Lang -> catalogueAnswer

type catalogueAnswer struct {
	body []byte
	etag string
}

// catalogue serves the translations for the caller's language (?lang=, else the console's for the
// browser, else what the client asks for), to anyone: the sign-in page needs them too, and they are
// part of Beacon's source.
func (s *Server) catalogue(w http.ResponseWriter, r *http.Request) {
	lang, ok := i18n.Parse(r.URL.Query().Get("lang"))
	switch {
	case ok:
	case s.Console != nil:
		lang = s.Console.Language(r)
	default:
		lang = i18n.EN
		if prefs := i18n.Preferred(r.Header.Get("Accept-Language")); len(prefs) > 0 {
			lang = prefs[0]
		}
	}
	answer, cached := catalogues.Load(lang)
	if !cached {
		type language struct {
			Code string `json:"code"`
			Name string `json:"name"` // in that language, as a menu of languages shows it
		}
		var languages []language
		for _, l := range i18n.Langs {
			languages = append(languages, language{Code: string(l), Name: l.Name()})
		}
		body, err := json.Marshal(map[string]any{"language": lang, "entries": i18n.Catalogue(lang), "languages": languages})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "upstream", "the catalogue cannot be encoded")
			return
		}
		sum := sha256.Sum256(body)
		answer, _ = catalogues.LoadOrStore(lang, catalogueAnswer{body: body, etag: `"` + hex.EncodeToString(sum[:12]) + `"`})
	}
	a := answer.(catalogueAnswer)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", a.etag)
	w.Header().Set("Vary", "Cookie, Accept-Language")
	if r.Header.Get("If-None-Match") == a.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(a.body)
}
