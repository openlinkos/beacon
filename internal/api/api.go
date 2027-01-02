// Package api is the REST API under /api/v1. Reads and writes need a bearer token with the right
// scope, or the console's signed-in session (session.go); the OpenAPI description is public. Errors are
// JSON {"error", "code"} with stable codes.
package api

import (
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/rules"
	"github.com/openlinkos/beacon/internal/secevents"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
	"github.com/openlinkos/beacon/internal/vm"
)

// openAPI is the API description served at /api/v1/openapi.yaml.
//
//go:embed openapi.yaml
var openAPI []byte

// Server serves the API. SSH is nil when the SSH channel is off; SSHAddress is where agents reach it.
// Config is the configuration Beacon holds (its routes are in config.go); nil leaves them out.
type Server struct {
	Bridge          *bridge.Bridge
	SSH             *sshgate.Gate
	SSHAddress      string
	Auth            *Auth
	Log             *slog.Logger
	Config          *configdb.Service
	Settings        *config.Manager
	Status          *status.Service // the public status pages (status.go); nil: none
	Vault           *vault.Service
	VaultConfigured bool               // configured but temporarily unavailable when Vault is nil
	Monitors        *monitors.Service  // the monitors (monitors.go); nil: none
	Channels        *channels.Service  // the notification channels (channels.go); nil: none
	Mail            *mail.Service      // the system mailer (mail.go); nil: none
	Console         Console            // the console's signed-in sessions (session.go); nil: bearer credentials only
	Kube            *kube.Service      // Kubernetes clusters (kubernetes.go); nil: the proxy is off
	Feishu          *feishu.Registrar  // where the Feishu app is created (feishu_app.go); nil: at Feishu and Lark
	Security        *secevents.Service // machines' security events (security_events.go); nil: none
	Rules           *rules.Evaluator   // how each alert rule stands (alert_rules.go); nil: nothing evaluates them here
	Metrics         func() *vm.Client  // the metrics store now, which a saved setting replaces (metrics.go); nil: none

	deviceCodes deviceCodes  // browser extensions' approvals waiting for their exchange (devices.go)
	shown       shownTargets // what people were shown of what input requests change (inputs_held.go)

	accessAnswer sync.Mutex // held while an access request is answered (access_requests.go)
	feishuApp    feishuFlow // the Feishu app being created (feishu_app.go)

	innerOnce sync.Once // the routes again, for calls made inside Beacon (call.go)
	innerMux  *http.ServeMux
	described sync.Once // the operations openapi.yaml describes (operations.go)
	opsByName map[string]*Operation
	codes     map[string]bool // the codes of its errors
}

// Register adds the API's routes to mux. It also gives the sign-in the server's mailer, for email codes
// (emailcodes.go).
func (s *Server) Register(mux *http.ServeMux) {
	if s.Auth != nil {
		s.Auth.Mail = s.Mail
	}
	s.routes(mux)
}

// routes adds the API's routes to mux.
func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc(descriptionRoute, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(openAPI)
	})
	s.registerConfig(mux)
	s.registerMonitors(mux)
	s.registerAlertRules(mux) // alert_rules.go
	s.registerMetrics(mux)    // metrics.go
	s.registerChannels(mux)
	s.registerSettings(mux)
	s.registerMail(mux) // mail.go: the test email, people's addresses
	s.registerVault(mux)
	mux.Handle("GET /api/v1/alerts", s.withPrincipal("status:read", s.listAlerts))
	mux.Handle("GET /api/v1/alerts/{id}", s.withPrincipal("status:read", s.getAlert))
	mux.Handle("POST /api/v1/alerts/{id}/export", s.withPrincipal("status:read", s.exportAlert)) // bundle.go
	mux.Handle("GET /api/v1/alerts/{id}/notifications", s.with("status:read", s.alertNotifications))
	mux.Handle("POST /api/v1/alerts", s.with("alerts:write|alerts:raise", s.raiseAlert))
	mux.Handle("POST /api/v1/alerts/bulk", s.with("alerts:write", s.bulkAlerts))
	mux.Handle("POST /api/v1/alerts/{id}/silence", s.with("alerts:write", s.silenceAlert))
	mux.Handle("POST /api/v1/alerts/{id}/ack", s.with("alerts:write", s.ackAlert))
	mux.Handle("POST /api/v1/alerts/{id}/notes", s.with("alerts:write|alerts:raise", s.addNote))
	mux.Handle("PUT /api/v1/alerts/{id}/agent-runs/{delivery}", s.with(bridge.AgentRunScope, s.reportAgentRun))
	mux.Handle("GET /api/v1/agent-hooks/{name}/first-drill", s.with(bridge.AgentRunScope, s.checkDrillHook))
	mux.Handle("GET /api/v1/changes", s.with("status:read", s.listChanges))
	mux.Handle("GET /api/v1/silences", s.with("status:read", s.listSilences))
	mux.Handle("POST /api/v1/silences", s.with("alerts:write", s.createSilence))
	mux.Handle("DELETE /api/v1/silences/{id}", s.with("alerts:write", s.expireSilence))
	s.registerAlertHandling(mux) // alert_handling.go: the preview of a silence, inhibit rules, notification rules
	mux.Handle("GET /api/v1/audit", s.withPrincipal("status:read", s.audit))

	s.registerBastion(mux)       // bastion.go: machines, rules, sessions, records, jobs, the pause switch
	s.registerCollectors(mux)    // collectors.go: the machines' collectors and their collection configuration
	s.registerConnectTokens(mux) // connect_tokens.go: people's own SSH clients with a connection token
	s.registerOverview(mux)      // overview.go: the console's overview
	s.registerSetup(mux)         // setup.go: what this Beacon still needs
	s.registerOutputs(mux)       // outputs.go: a command's output, a file's diff
	s.registerKube(mux)          // kubernetes.go: clusters, their check and kubeconfigs
	s.registerDatabases(mux)     // databases.go: databases Beacon keeps the logins of, and SQL on them
	s.registerToken(mux)
	s.registerMe(mux)
	s.registerAccount(mux)
	s.registerWebAuthn(mux) // webauthn.go: passkeys, security keys and remembered devices
	s.registerEmailCodes(mux)
	s.registerDevices(mux)
	s.registerLinks(mux)
	s.registerGroups(mux)
	s.registerPeople(mux)
	s.registerAgents(mux)
	s.registerCallbacks(mux)
	s.registerShareLinks(mux)
	mux.Handle("POST /api/v1/probe-now", s.with("alerts:write", s.probeNow))
	s.registerStatus(mux)
	s.registerHealing(mux)
	s.registerInputs(mux) // inputs.go: values a person fills in for a call an agent prepared
	s.registerAccessRequests(mux)
	s.registerSecurityEvents(mux) // security_events.go: what machines' collectors report of logins, processes, ports and files
}

// Routes lists the authenticated routes, for the test that keeps the OpenAPI description in step.
var Routes = []string{
	"GET /api/v1/alerts", "POST /api/v1/alerts", "GET /api/v1/alerts/{id}", "GET /api/v1/alerts/{id}/notifications", "POST /api/v1/alerts/{id}/ack",
	"POST /api/v1/alerts/{id}/export",
	"POST /api/v1/alerts/bulk", "GET /api/v1/silences", "POST /api/v1/silences", "DELETE /api/v1/silences/{id}", "GET /api/v1/audit",
	"POST /api/v1/alerts/{id}/silence", "POST /api/v1/alerts/{id}/notes", "GET /api/v1/changes",
	"PUT /api/v1/alerts/{id}/agent-runs/{delivery}", "GET /api/v1/agent-hooks/{name}/first-drill",
	"POST /api/v1/probe-now",
	"POST /api/v1/share-links/{kind}/{id}", "POST /api/v1/share-links/{kind}/{id}/revoke",
}

type handler func(w http.ResponseWriter, r *http.Request, who bridge.Actor)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// DocsURL is the API's reference, where an answer to a request without a valid token points: whoever
// sends one may not know Beacon yet, and that page says how to get a token and what it may do.
const DocsURL = "https://beacon.openlinkos.com/reference/api"

// writeError answers with an error and its stable code; a 401 also carries docs, the reference's address.
func writeError(w http.ResponseWriter, status int, code, msg string) {
	body := map[string]string{"error": msg, "code": code}
	if status == http.StatusUnauthorized {
		body["docs"] = DocsURL
	}
	writeJSON(w, status, body)
}

// WriteError answers with an error as the REST API does: for the MCP endpoint, where the library has no
// answer of its own.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	writeError(w, status, code, msg)
}

// personOnlyError answers err when it says that only a person does this (store.ErrPersonOnly), with the
// code and the words every such refusal has, and reports whether it did. A handler asks it before it looks
// at other errors, since a package may wrap it in its own refusal.
func personOnlyError(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, store.ErrPersonOnly) {
		return false
	}
	writeError(w, http.StatusForbidden, "auth.person_required", store.ErrPersonOnly.Error())
	return true
}

// with guards h with a credential (a token or an OAuth access token) that may use scope now, or one of
// the scopes in "a|b"; h is given who it is, as the audit log names it.
func (s *Server) with(scope string, h handler) http.Handler {
	return s.withPrincipal(scope, func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		who, err := s.actor(r, p)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		h(w, r, who)
	})
}

// recently is with for what a person does only with a recent sign-in (bridge.ErrRecentSignIn): it says in
// Actor.Recent whether the console session has one.
func (s *Server) recently(scope string, h handler) http.Handler {
	return s.withPrincipal(scope, func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		who, err := s.actor(r, p)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", err.Error())
			return
		}
		who.Recent = s.Auth.Recent(p, 0)
		h(w, r, who)
	})
}

// recentError answers a person who has to enter their password again first, and reports whether it did.
func recentError(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, bridge.ErrRecentSignIn) {
		return false
	}
	writeError(w, http.StatusForbidden, "auth.recent_sign_in", err.Error())
	return true
}

// actor is p as it acts with this request: what it came through, its agent run and reason, its address.
func (s *Server) actor(r *http.Request, p store.Principal) (bridge.Actor, error) {
	who := bridge.ActorOf(p, viaOf(r))
	run, reason, err := RunOf(r.Header)
	if err != nil {
		return bridge.Actor{}, err
	}
	who.Run, who.Reason, who.Address = run, reason, s.clientAddress(r)
	return who, nil
}

// actorFor is actor for a handler that answers a request which names no run a record can keep (false).
func (s *Server) actorFor(w http.ResponseWriter, r *http.Request, p store.Principal) (bridge.Actor, bool) {
	who, err := s.actor(r, p)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	}
	return who, err == nil
}

// RunOf reads the agent run a request says it acts for (X-Beacon-Run: ALERT/DELIVERY, or one id of its
// own) and why (X-Beacon-Reason, one line), as Beacon keeps them on what the request does (store.RunHeader).
func RunOf(h http.Header) (run, reason string, err error) {
	run = strings.TrimSpace(h.Get(store.RunHeader))
	if run != "" && !store.ValidRun(run) {
		return "", "", errors.New(store.RunHeader + " is ALERT/DELIVERY, the ids of the agent run, or one id of letters, digits, dashes, underscores and dots")
	}
	return run, store.CleanReason(h.Get(store.ReasonHeader)), nil
}

// withPrincipal is with for a handler that needs the principal itself (token.go); an empty scope admits
// any credential. A request without a bearer credential may come with the console's session instead
// (session.go), and one made inside Beacon for a principal comes without any (call.go).
func (s *Server) withPrincipal(scope string, next func(w http.ResponseWriter, r *http.Request, p store.Principal)) http.Handler {
	h := func(w http.ResponseWriter, r *http.Request, p store.Principal) {
		if _, console := sessionOf(r); console && s.Console != nil {
			p.Lang = s.Console.Language(r)
		} else if s.Bridge != nil {
			p.Lang = s.Bridge.ReaderLang(p, r.Header.Get("Accept-Language"))
		}
		next(w, s.withClient(r), p)
	}
	return guarded{scope: scope, HandlerFunc: func(w http.ResponseWriter, r *http.Request) {
		lockedOut := func(d time.Duration) {
			w.Header().Set("Retry-After", RetryAfter(d))
			writeError(w, http.StatusTooManyRequests, "auth.too_many_failures", "too many failed attempts from this address; try again in "+WaitWords(d))
		}
		if c, ok := callOf(r); ok && c.as != nil {
			if !hasScope(*c.as, scope) {
				writeError(w, http.StatusForbidden, "auth.scope", ScopeProblem(*c.as, scope))
				return
			}
			h(w, r, *c.as)
			return
		}
		secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || secret == "" {
			if cs, signedIn := s.consoleSession(r); signedIn {
				s.serveSession(w, r, cs, scope, h)
				return
			}
			if d, blocked := s.Auth.BlockedFor(r); blocked {
				lockedOut(d)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="beacon"`)
			writeError(w, http.StatusUnauthorized, "auth.required", "a bearer token is required")
			return
		}
		if secret = strings.TrimSpace(secret); store.IsDeviceSecret(secret) {
			s.serveDevice(w, r, secret, scope, h) // a browser extension's credential: the vault's logins only (devices.go)
			return
		}
		t, d, err := s.Auth.Check(r, secret)
		if errors.Is(err, ErrBlocked) {
			lockedOut(d)
			return
		}
		if errors.Is(err, store.ErrAgentDisabled) { // no 401: its client would drop the credential, and sign in again
			writeError(w, http.StatusForbidden, "agent.disabled", err.Error())
			return
		}
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="beacon", error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "auth.invalid", "the token is unknown or has expired")
			return
		}
		if !hasScope(t, scope) {
			writeError(w, http.StatusForbidden, "auth.scope", ScopeProblem(t, scope))
			return
		}
		h(w, r, t)
	}}
}

// guarded is a handler behind a credential, with the scope its guard asks for ("a|b": one of them, "":
// any credential) or that it takes a person's console session, for what tells callers so (operations.go).
type guarded struct {
	http.HandlerFunc
	scope  string
	person bool
}

// hasScope reports whether p has the scope a guard asks for.
func hasScope(p store.Principal, scope string) bool {
	return scope == "" || slices.ContainsFunc(strings.Split(scope, "|"), p.Has)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "bad_input", "send JSON (Content-Type: application/json)")
		return false
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", "the body is not valid JSON for this request: "+err.Error())
		return false
	}
	return true
}

// goodVersion checks the if_version of a change, if it gives one; it answers a bad one itself. 0 is the
// version of a record that has not been saved since it has versions.
func goodVersion(w http.ResponseWriter, ifVersion *int64) bool {
	if ifVersion != nil && *ifVersion < 0 {
		writeError(w, http.StatusBadRequest, "bad_input", "if_version must be non-negative")
		return false
	}
	return true
}

// opError maps bridge errors to HTTP answers.
func (s *Server) opError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bridge.ErrNotFound):
		writeError(w, http.StatusNotFound, "alert.not_found", "no alert group with this id")
	case errors.Is(err, bridge.ErrNotRaised):
		writeError(w, http.StatusNotFound, "alert.not_raised", err.Error())
	case errors.Is(err, bridge.ErrRaisedFull):
		writeError(w, http.StatusConflict, "alert.sender_full", err.Error())
	case errors.Is(err, bridge.ErrRaisedOften):
		writeError(w, http.StatusTooManyRequests, "alerts.rate_limited", err.Error())
	case errors.Is(err, bridge.ErrPublicNote):
		writeError(w, http.StatusForbidden, "auth.scope", err.Error())
	case errors.Is(err, bridge.ErrNotFiring):
		writeError(w, http.StatusConflict, "alert.not_firing", "the alert group is not firing")
	case errors.Is(err, bridge.ErrTakeOverDenied):
		writeError(w, http.StatusForbidden, "alert.takeover_denied", "a token of its own cannot take over an alert, only a person or an agent. "+
			"Acknowledge without takeover to record its acknowledgement beside the current one")
	case errors.Is(err, bridge.ErrAckChanged):
		writeError(w, http.StatusConflict, "alert.ack_changed", "the alert's acknowledgement changed since expected_ack was read. Read the alert again before retrying")
	case errors.Is(err, bridge.ErrBadInput):
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
	default:
		s.Log.Error("api operation failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "upstream", err.Error())
	}
}

func (s *Server) ackAlert(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in struct {
		Note        string `json:"note"`
		TakeOver    bool   `json:"takeover"`
		ExpectedAck string `json:"expected_ack"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	g, err := s.Bridge.AckWith(r.Context(), r.PathValue("id"), who, in.Note, bridge.AckOptions{TakeOver: in.TakeOver, Expected: in.ExpectedAck})
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (s *Server) listSilences(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
	ss, err := s.Bridge.Silences(r.Context())
	if err != nil {
		s.opError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"silences": ss})
}

func (s *Server) expireSilence(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.Bridge.ExpireSilence(r.Context(), r.PathValue("id"), who); err != nil {
		s.opError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// audit reads the audit log: actor, action, exclude (actions to leave out), target (the object touched),
// machine, run, alert, from and to (RFC 3339), limit (1 to 1000, 100 by default) and offset; newest first,
// with the total that match. As CSV, the entries those filters select, up to an export's cap.
func (s *Server) audit(w http.ResponseWriter, r *http.Request, p store.Principal) {
	q := r.URL.Query()
	asCSV, ok := wantsCSV(w, r)
	if !ok {
		return
	}
	if asCSV && noAfter(w, q) {
		return
	}
	f := store.AuditFilter{Limit: 100, Actor: q.Get("actor"), Action: q.Get("action"), Target: q.Get("target"), Person: q.Get("person"), Text: strings.TrimSpace(q.Get("q")),
		Machine: q.Get("machine")}
	if !excludeParam(w, q, &f.Exclude) || !runParams(w, q, &f.Run, &f.Alert) {
		return
	}
	if asCSV {
		if !exportParams(w, q, &f.Limit, &f.Offset) || !timeParams(w, q, &f.From, &f.To) {
			return
		}
		s.exportAudit(w, r, p, f)
		return
	}
	if !pageParams(w, q, &f.Limit, &f.Offset) || !timeParams(w, q, &f.From, &f.To) {
		return
	}
	if q.Has("after") {
		st := s.Auth.Store
		if !afterParam(w, q, st.AuditHead, st.AuditBefore, &f.After, &f.MaxSeq) {
			return
		}
		if f.Resume = true; f.After == f.MaxSeq { // nothing since
			writeJSON(w, http.StatusOK, map[string]any{"entries": []store.AuditEntry{}, "total": 0, "resume": f.MaxSeq})
			return
		}
	}
	names, err := s.auditNames(r.Context(), p, &f)
	var search *bridge.AuditSearch
	if err == nil {
		search, err = s.Bridge.SearchAudit(p, f)
	}
	var entries []store.AuditEntry
	total := 0
	if err == nil {
		entries, total, err = search.Page(f.Offset, f.Limit)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "audit.unavailable", "the audit log cannot be read")
		return
	}
	s.Bridge.FilterSessionAudit(p, entries)
	names.fill(entries)
	if entries == nil {
		entries = []store.AuditEntry{}
	}
	out := map[string]any{"entries": entries, "total": total}
	if search.Cut {
		out["truncated"] = true
	}
	if f.Resume {
		out["resume"] = f.MaxSeq
		if total > len(entries) && len(entries) > 0 {
			out["resume"], out["more"] = entries[len(entries)-1].Seq, true
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// runParams reads run, an agent run exactly as its records have it (ALERT/DELIVERY, or an id of the agent's
// own), and alert, an alert group's id: the records of every run for it.
func runParams(w http.ResponseWriter, q url.Values, run, alert *string) bool {
	*run, *alert = q.Get("run"), q.Get("alert")
	if err := CheckRun(*run, *alert); err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return false
	}
	return true
}

// CheckRun checks an agent run and an alert group's id that a list is asked for by, either of which may be
// empty: what is neither is refused, not found nowhere.
func CheckRun(run, alert string) error {
	switch {
	case run != "" && !store.ValidRun(run):
		return errors.New("run is ALERT/DELIVERY, or one id of letters, digits, dashes, underscores and dots")
	case alert != "" && (!store.ValidRun(alert) || strings.Contains(alert, "/")):
		return errors.New("alert is an alert group's id")
	}
	return nil
}

// noAfter refuses after for a CSV, which is of a window, and reports whether it did.
func noAfter(w http.ResponseWriter, q url.Values) bool {
	if q.Has("after") {
		writeError(w, http.StatusBadRequest, "bad_input", "after goes without format=csv")
		return true
	}
	return false
}

// afterParam reads after, for a reader that comes back for what a log has had since: the sequence number the
// last answer gave as resume, or an RFC 3339 time to begin at. head is the log's last number, before what is
// read, and before the number before a time. It answers what is wrong with it.
func afterParam(w http.ResponseWriter, q url.Values, head func() (uint64, error), before func(time.Time) (uint64, error), after, max *uint64) bool {
	bad := func(text string) bool {
		writeError(w, http.StatusBadRequest, "bad_input", text)
		return false
	}
	if q.Has("offset") {
		return bad("after goes without offset")
	}
	v := q.Get("after")
	last, err := head()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the records cannot be read")
		return false
	}
	*max = last
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		if *after, err = before(t); err != nil {
			writeError(w, http.StatusServiceUnavailable, "records.unavailable", "the records cannot be read")
			return false
		}
		*after = min(*after, last)
		return true
	}
	n, err := strconv.ParseUint(v, 10, 63)
	switch {
	case err != nil:
		return bad("after is the resume of the last answer, or an RFC 3339 time to begin at")
	case n > last: // a database put back from a backup: what is recorded now would be skipped
		return bad("after is beyond what is recorded; begin again with a time")
	}
	*after = n
	return true
}

// exportAudit answers with the audit entries f selects as CSV, as p may read them.
func (s *Server) exportAudit(w http.ResponseWriter, r *http.Request, p store.Principal, f store.AuditFilter) {
	start := f.Offset
	if f.To.IsZero() { // what comes in while the export reads its pages does not move them
		f.To = time.Now()
	}
	names, err := s.auditNames(r.Context(), p, &f)
	var search *bridge.AuditSearch
	if err == nil {
		search, err = s.Bridge.SearchAudit(p, f)
	}
	var entries []store.AuditEntry
	total := 0
	if err == nil {
		entries, total, err = exportPages(start, f.Limit, search.Page)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "audit.unavailable", "the audit log cannot be read")
		return
	}
	s.Bridge.FilterSessionAudit(p, entries)
	names.fill(entries)
	rows := make([][]string, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, []string{csvTime(e.Time), e.Actor, e.Via, e.Action, e.Target, e.Detail, e.TargetName})
	}
	writeCSV(w, "audit", []string{"time", "actor", "via", "action", "target", "detail", "target_name"}, rows, total, search.Cut || start+len(entries) < total)
}
