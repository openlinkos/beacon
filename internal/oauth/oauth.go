// Package oauth is Beacon's own authorization server for its MCP endpoint, as the MCP authorization
// specification asks: an agent's client (Claude Code, Codex) adds Beacon's /mcp, gets a 401 that names
// the protected resource metadata (RFC 9728), finds the authorization server's metadata (RFC 8414),
// registers itself (RFC 7591) or names its client ID metadata document, and sends the person to
// /oauth/authorize, where they sign in to the console and allow it (package web, which uses Parse and
// Code here). The client then exchanges the code (PKCE S256, one-time, valid 60 seconds) for an access
// token valid an hour and a refresh token valid as long as the person allowed, whether or not the client
// asked for offline_access (MCP clients refresh by themselves, and Claude Code does not ask for it);
// every refresh replaces the refresh token, and sending a replaced one revokes the grant. Revocation is
// RFC 7009's.
//
// Beacon is the only authorization server: people sign in with Beacon's own accounts and nothing else.
// Access tokens are opaque, stored as their SHA-256 (package store), and accepted wherever a bearer
// token is: the REST API and MCP. What one may do is its agent's: the preset allowed, within the
// person's role, read afresh on every request.
package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// Paths of the endpoints.
const (
	ResourcePath     = "/.well-known/oauth-protected-resource"
	MetadataPath     = "/.well-known/oauth-authorization-server"
	AuthorizePath    = "/oauth/authorize"
	TokenPath        = "/oauth/token" //nolint:gosec // G101: a path, not a credential
	RegisterPath     = "/oauth/register"
	RevokePath       = "/oauth/revoke"
	MCPPath          = "/mcp"
	OfflineAccess    = "offline_access"
	codeTTL          = 60 * time.Second
	spentTTL         = 10 * time.Minute
	maxRedirectURIs  = 10
	maxURL           = 2000
	registerLimit    = 10
	registerWindow   = 10 * time.Minute
	maxRegistrants   = 10000 // addresses whose registrations are counted at once
	maxPendingCodes  = 10000
	documentationURL = "https://beacon.openlinkos.com/guide/people"
)

// Durations are how long a person may allow a client, as the consent page offers them: the last without an end.
var Durations = []time.Duration{24 * time.Hour, 30 * 24 * time.Hour, 90 * 24 * time.Hour, store.NoEnd}

// Server speaks the protocol. PublicURL is the issuer (Beacon's public_url; empty: the request's own
// scheme and host). Auth counts failed token requests with the API's limits; Fetch fetches client ID
// metadata documents (nil: a client that refuses private addresses, see cimd.go), and NoDocuments turns
// them off (oauth.client_id_documents: false), for a Beacon that cannot reach the internet.
type Server struct {
	Store       *store.Store
	Bridge      *bridge.Bridge
	Auth        *api.Auth
	PublicURL   string
	Log         *slog.Logger
	Now         func() time.Time
	Fetch       *http.Client
	NoDocuments bool

	mu    sync.Mutex
	codes map[string]*pending // by the code's SHA-256
	spent map[string]time.Time
	regs  map[netip.Addr]*window
	docs  map[string]cached // client ID metadata documents, by URL
}

type window struct {
	n     int
	start time.Time
}

// pending is an authorization code waiting to be exchanged.
type pending struct {
	Request
	Agent   string
	Made    time.Time           // when the agent was made: its name may be given again
	Access  store.MachineAccess // the most the sign-in reaches (store.Grant)
	Until   time.Time           // when the grant ends; zero: it does not
	Expires time.Time           // when the code does
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// SetSettings updates PublicURL and client metadata document support without dropping active grants or codes.
func (s *Server) SetSettings(publicURL string, noDocuments bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.PublicURL = publicURL
	s.NoDocuments = noDocuments
	s.mu.Unlock()
}

func (s *Server) noDocuments() bool {
	s.mu.Lock()
	nd := s.NoDocuments
	s.mu.Unlock()
	return nd
}

// Issuer is Beacon's identifier as an authorization server, and the base of its endpoints.
func (s *Server) Issuer(r *http.Request) string {
	s.mu.Lock()
	pub := s.PublicURL
	s.mu.Unlock()
	if pub != "" {
		return strings.TrimSuffix(pub, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// ResourceMetadataURL is the protected resource metadata of /mcp, which a 401 from it names.
func (s *Server) ResourceMetadataURL(r *http.Request) string {
	return s.Issuer(r) + ResourcePath + MCPPath
}

// Register adds the metadata, registration, token and revocation endpoints to mux; /oauth/authorize is
// the console's (package web).
func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+ResourcePath, s.resourceMetadata(""))
	mux.HandleFunc("GET "+ResourcePath+MCPPath, s.resourceMetadata(MCPPath))
	mux.HandleFunc("GET "+MetadataPath, s.metadata)
	mux.HandleFunc("OPTIONS /.well-known/", preflight)
	mux.HandleFunc("POST "+RegisterPath, s.register)
	mux.HandleFunc("POST "+TokenPath, s.token)
	mux.HandleFunc("POST "+RevokePath, s.revoke)
	mux.HandleFunc("OPTIONS /oauth/", preflight)
}

// cors lets a browser-based client read the metadata and use the token endpoint: they hold nothing
// a page could not read anyway, and no cookie is ever used here.
func cors(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, MCP-Protocol-Version")
}

func preflight(w http.ResponseWriter, _ *http.Request) {
	cors(w)
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	cors(w)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// oauthError is an error as RFC 6749 section 5.2 writes it.
func oauthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

// ---- metadata

// Resources are the resource identifiers a token may be asked for: /mcp, and Beacon as a whole.
func (s *Server) Resources(r *http.Request) []string {
	iss := s.Issuer(r)
	return []string{iss + MCPPath, iss, iss + "/"}
}

func (s *Server) resourceMetadata(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		iss := s.Issuer(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"resource":                 iss + path,
			"authorization_servers":    []string{iss},
			"bearer_methods_supported": []string{"header"},
			"resource_name":            "Beacon",
			"resource_documentation":   documentationURL,
		})
	}
}

// Scopes are the scopes a client may ask for: an agent's presets but the owner's, and offline_access for a
// refresh token. No client asks to administer Beacon: a person who wants it so chooses it on the consent
// page.
func Scopes() []string {
	asked := slices.DeleteFunc(slices.Clone(store.Presets), func(p string) bool { return p == store.PresetOwner })
	return append(asked, OfflineAccess)
}

func (s *Server) metadata(w http.ResponseWriter, r *http.Request) {
	iss := s.Issuer(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                         iss,
		"authorization_endpoint":                         iss + AuthorizePath,
		"token_endpoint":                                 iss + TokenPath,
		"registration_endpoint":                          iss + RegisterPath,
		"revocation_endpoint":                            iss + RevokePath,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               Scopes(),
		"client_id_metadata_document_supported":          !s.noDocuments(),
		"authorization_response_iss_parameter_supported": true,
		"service_documentation":                          documentationURL,
	})
}

// ---- redirect URIs

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

// CheckRedirect says what is wrong with a redirect URI a client gives, or nil: an http URL on the
// loopback interface (127.0.0.1, localhost, [::1], any port), or an https URL; no fragment, no
// credentials.
func CheckRedirect(raw string) error {
	if len(raw) > maxURL {
		return errors.New("a redirect URI is at most 2000 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Host == "" {
		return fmt.Errorf("redirect URI %q is not an absolute URL", raw)
	}
	switch {
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return fmt.Errorf("redirect URI %q has a fragment", raw)
	case u.User != nil:
		return fmt.Errorf("redirect URI %q has credentials", raw)
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && loopback(u.Hostname()):
		return nil
	}
	return fmt.Errorf("redirect URI %q: only http://127.0.0.1, http://localhost and https URLs are allowed", raw)
}

// redirectMatches reports whether got is one of a client's redirect URIs: the same, or the same
// loopback URI on another port (RFC 8252 section 7.3: a native client listens on whatever port is free).
func redirectMatches(registered []string, got string) bool {
	if CheckRedirect(got) != nil {
		return false
	}
	g, _ := url.Parse(got)
	for _, r := range registered {
		if r == got {
			return true
		}
		p, err := url.Parse(r)
		if err == nil && p.Scheme == "http" && g.Scheme == "http" && loopback(p.Hostname()) && p.Hostname() == g.Hostname() &&
			p.EscapedPath() == g.EscapedPath() && p.RawQuery == g.RawQuery {
			return true
		}
	}
	return false
}

// cleanName makes a client's name safe to show: one line of at most 64 characters.
func cleanName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, name))
	if utf8.RuneCountInString(name) > 64 {
		name = string([]rune(name)[:64])
	}
	return name
}

// ---- dynamic client registration

func (s *Server) client(r *http.Request) netip.Addr {
	if s.Auth != nil {
		return s.Auth.Client(r)
	}
	return netip.Addr{}
}

// registrant is what registrations are counted by: an IPv4 address, or the /64 an IPv6 address is in,
// the block one host usually holds.
func registrant(ip netip.Addr) netip.Addr {
	ip = ip.Unmap()
	if ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.Addr()
		}
	}
	return ip
}

// allowRegister counts a registration from the request's address (registrant): registerLimit in
// registerWindow. The table of counts holds at most maxRegistrants; a new address makes room as the
// API's lockouts do (makeRoom), so that a flood of addresses cannot wipe out the counts that are holding
// others back.
func (s *Server) allowRegister(r *http.Request) bool {
	ip := registrant(s.client(r))
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.regs == nil {
		s.regs = map[netip.Addr]*window{}
	}
	w := s.regs[ip]
	if w == nil || now.Sub(w.start) >= registerWindow {
		if w == nil && len(s.regs) >= maxRegistrants {
			s.makeRoom(now)
		}
		w = &window{start: now}
		s.regs[ip] = w
	}
	w.n++
	return w.n <= registerLimit
}

// makeRoom forgets the windows that are over and, if that frees nothing, the oldest one that has not
// reached the limit, or failing that the oldest of all. The caller holds mu.
func (s *Server) makeRoom(now time.Time) {
	var open, full netip.Addr
	var openAt, fullAt time.Time
	hasOpen, hasFull := false, false
	for k, w := range s.regs {
		switch {
		case now.Sub(w.start) >= registerWindow:
			delete(s.regs, k)
		case w.n < registerLimit:
			if !hasOpen || w.start.Before(openAt) {
				open, openAt, hasOpen = k, w.start, true
			}
		default:
			if !hasFull || w.start.Before(fullAt) {
				full, fullAt, hasFull = k, w.start, true
			}
		}
	}
	switch {
	case len(s.regs) < maxRegistrants:
	case hasOpen:
		delete(s.regs, open)
	case hasFull:
		delete(s.regs, full)
	}
}

// register is RFC 7591 for public clients: redirect URIs on the loopback interface or https, the
// authorization code grant with refresh tokens, no client secret.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.allowRegister(r) {
		oauthError(w, http.StatusTooManyRequests, "too_many_requests", "too many registrations from here; try again in a few minutes")
		return
	}
	var in struct {
		RedirectURIs            []string `json:"redirect_uris"`
		ClientName              string   `json:"client_name"`
		ClientURI               string   `json:"client_uri"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		Scope                   string   `json:"scope"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := dec.Decode(&in); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "the body is not a JSON client registration")
		return
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > maxRedirectURIs {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "give 1 to 10 redirect_uris")
		return
	}
	for _, u := range in.RedirectURIs {
		if err := CheckRedirect(u); err != nil {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
			return
		}
	}
	if m := in.TokenEndpointAuthMethod; m != "" && m != "none" {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "Beacon registers public clients only: token_endpoint_auth_method none, with PKCE")
		return
	}
	for _, g := range in.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "grant_types are authorization_code and refresh_token")
			return
		}
	}
	for _, t := range in.ResponseTypes {
		if t != "code" {
			oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "response_types is code")
			return
		}
	}
	name := cleanName(in.ClientName)
	if name == "" {
		name = "MCP client"
	}
	clientURI := ""
	if u, err := url.Parse(in.ClientURI); err == nil && u.Scheme == "https" && len(in.ClientURI) <= maxURL {
		clientURI = in.ClientURI
	}
	c, err := s.Store.RegisterClient(store.OAuthClient{Name: name, RedirectURIs: in.RedirectURIs, URI: clientURI})
	if errors.Is(err, store.ErrTooMany) {
		oauthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", err.Error())
		return
	}
	if err != nil {
		s.log().Error("oauth registration failed", "err", err)
		oauthError(w, http.StatusInternalServerError, "server_error", "the registration could not be stored")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  c.ID,
		"client_id_issued_at":        c.Created.Unix(),
		"client_name":                c.Name,
		"redirect_uris":              c.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
}

// ---- authorization requests

// Request is an authorization request that passed its checks: the client, where to send the answer,
// the PKCE challenge, the scopes asked for and the resource.
type Request struct {
	ClientID    string
	ClientName  string
	ClientURI   string
	Registered  time.Time // when a client that registered itself did so; none for a metadata document's
	RedirectURI string
	State       string
	Challenge   string
	// RedirectGiven says the request named its redirect URI (one left out is the client's only one, and
	// may be left out of the token request too).
	RedirectGiven bool
	Scopes        []string
	Resource      string
	Offline       bool
	// Hint is the agent the client says it is (login_hint, as OpenID Connect names it), for the consent page to have
	// chosen: the person decides.
	Hint string
}

// Presets are the presets the request asks for (none: let the person choose).
func (q Request) Presets() []string {
	var out []string
	for _, sc := range q.Scopes {
		if store.ValidPreset(sc) {
			out = append(out, sc)
		}
	}
	return out
}

// Problem is an authorization request that failed its checks. Redirect is where to tell the client
// (with Code, Description and the request's State), once the client and its redirect URI are known
// good; otherwise the person is shown Description and nothing is sent anywhere.
type Problem struct {
	Code, Description, State, Redirect string
}

func (p *Problem) Error() string { return p.Code + ": " + p.Description }

// RedirectURL is the client's redirect URI with the error.
func (p *Problem) RedirectURL(issuer string) string {
	return withParams(p.Redirect, url.Values{"error": {p.Code}, "error_description": {p.Description}, "state": {p.State}, "iss": {issuer}})
}

func withParams(redirect string, v url.Values) string {
	u, _ := url.Parse(redirect)
	q := u.Query()
	for k, vals := range v {
		if len(vals) > 0 && vals[0] != "" {
			q.Set(k, vals[0])
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// resolveClient finds a client by its ID: a registration, or the client ID metadata document at an
// https URL.
func (s *Server) resolveClient(ctx context.Context, id string) (store.OAuthClient, error) {
	if strings.HasPrefix(id, "https://") {
		if s.noDocuments() {
			return store.OAuthClient{}, errors.New("this Beacon takes no client ID metadata documents (oauth.client_id_documents is false); the client registers itself")
		}
		return s.document(ctx, id)
	}
	c, ok := s.Store.OAuthClient(id)
	if !ok {
		return store.OAuthClient{}, errors.New("unknown client_id; register the client first")
	}
	return c, nil
}

// Parse checks an authorization request (its query, or the consent form's fields, which carry it on).
func (s *Server) Parse(r *http.Request, v url.Values) (Request, *Problem) {
	q := Request{ClientID: v.Get("client_id"), RedirectURI: v.Get("redirect_uri"), State: v.Get("state"),
		Challenge: v.Get("code_challenge"), Resource: v.Get("resource"), Hint: v.Get("login_hint")}
	if q.ClientID == "" || len(q.ClientID) > maxURL {
		return q, &Problem{Code: "invalid_request", Description: "client_id is missing"}
	}
	c, err := s.resolveClient(r.Context(), q.ClientID)
	if err != nil {
		return q, &Problem{Code: "invalid_client", Description: "The client is unknown to Beacon: " + err.Error()}
	}
	q.ClientName, q.ClientURI = c.Name, c.URI
	if !q.Document() {
		q.Registered = c.Created
	}
	q.RedirectGiven = q.RedirectURI != ""
	if q.RedirectURI == "" && len(c.RedirectURIs) == 1 {
		q.RedirectURI = c.RedirectURIs[0]
	}
	if !redirectMatches(c.RedirectURIs, q.RedirectURI) {
		return q, &Problem{Code: "invalid_request", Description: "redirect_uri is not one the client registered"}
	}
	bad := func(code, desc string) (Request, *Problem) {
		return q, &Problem{Code: code, Description: desc, State: q.State, Redirect: q.RedirectURI}
	}
	switch {
	case v.Get("response_type") != "code":
		return bad("unsupported_response_type", "response_type must be code")
	case q.Challenge == "":
		return bad("invalid_request", "PKCE is required: send code_challenge with code_challenge_method S256")
	case v.Get("code_challenge_method") != "S256":
		return bad("invalid_request", "code_challenge_method must be S256")
	case !api.PKCEChallengeOK(q.Challenge):
		return bad("invalid_request", "code_challenge is not a base64url SHA-256")
	case len(q.State) > 1000:
		return bad("invalid_request", "state is too long")
	}
	if q.Resource != "" && !slices.Contains(s.Resources(r), q.Resource) {
		return bad("invalid_target", "resource must be "+s.Issuer(r)+MCPPath)
	}
	for _, sc := range strings.Fields(v.Get("scope")) {
		if !slices.Contains(Scopes(), sc) {
			continue // a scope Beacon does not have asks for nothing more; the person chooses on the consent page
		}
		if !slices.Contains(q.Scopes, sc) {
			q.Scopes = append(q.Scopes, sc)
		}
	}
	q.Offline = slices.Contains(q.Scopes, OfflineAccess)
	return q, nil
}

// Document reports whether the client is known by a client ID metadata document (its client_id is an
// https URL) rather than by a registration.
func (q Request) Document() bool { return strings.HasPrefix(q.ClientID, "https://") }

// DocumentHost is the host that serves the client's metadata document, which says what the client is
// called; empty for a registered client.
func (q Request) DocumentHost() string {
	if !q.Document() {
		return ""
	}
	u, err := url.Parse(q.ClientID)
	if err != nil {
		return ""
	}
	return u.Host
}

// RedirectLocal reports whether the answer goes back to this computer (a loopback address, where a
// native client listens) rather than to a website.
func (q Request) RedirectLocal() bool {
	u, err := url.Parse(q.RedirectURI)
	return err == nil && loopback(u.Hostname())
}

// Fields are the request's parameters, for the consent form to carry on.
func (q Request) Fields() url.Values {
	v := url.Values{"response_type": {"code"}, "client_id": {q.ClientID},
		"code_challenge": {q.Challenge}, "code_challenge_method": {"S256"}, "scope": {strings.Join(q.Scopes, " ")}}
	if q.RedirectGiven {
		v.Set("redirect_uri", q.RedirectURI)
	}
	if q.State != "" {
		v.Set("state", q.State)
	}
	if q.Resource != "" {
		v.Set("resource", q.Resource)
	}
	if q.Hint != "" {
		v.Set("login_hint", q.Hint)
	}
	return v
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte("oauth-code:" + code))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Code issues the authorization code for an allowed request, to act as agent until the given time (zero: without an end), and returns
// where to send the person: the client's redirect URI with the code, the state and the issuer (RFC 9207).
func (s *Server) Code(r *http.Request, q Request, agent string, until time.Time) (string, error) {
	code, err := api.RandomCode()
	if err != nil {
		return "", err
	}
	now := s.now()
	a, _ := s.Store.Agent(agent)
	access := store.AllMachines()
	if a.IsEverything() {
		access = store.AllAccess()
	}
	s.mu.Lock()
	if s.codes == nil {
		s.codes = map[string]*pending{}
	}
	for h, p := range s.codes {
		if !now.Before(p.Expires) {
			delete(s.codes, h)
		}
	}
	if len(s.codes) >= maxPendingCodes {
		s.mu.Unlock()
		return "", errors.New("too many sign-ins waiting; try again in a minute")
	}
	s.codes[hashCode(code)] = &pending{Request: q, Agent: agent, Made: a.Created, Access: access, Until: until, Expires: now.Add(codeTTL)}
	s.mu.Unlock()
	if !q.Document() {
		s.Store.UseClient(q.ClientID)
	}
	return withParams(q.RedirectURI, url.Values{"code": {code}, "state": {q.State}, "iss": {s.Issuer(r)}}), nil
}

// Denied is where to send the person who said no.
func (s *Server) Denied(r *http.Request, q Request) string {
	p := &Problem{Code: "access_denied", Description: "the person did not allow it", State: q.State, Redirect: q.RedirectURI}
	return p.RedirectURL(s.Issuer(r))
}

// ---- the token endpoint

// clientID is the client a token or revocation request names: in the form, or as the user of HTTP
// Basic authentication (with an empty secret: Beacon's clients are public).
func clientID(r *http.Request) string {
	if id := r.PostForm.Get("client_id"); id != "" {
		return id
	}
	if u, _, ok := r.BasicAuth(); ok {
		if id, err := url.QueryUnescape(u); err == nil {
			return id
		}
	}
	return ""
}

func (s *Server) fail(r *http.Request) {
	if s.Auth != nil {
		s.Auth.Fail(r)
	}
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	formErr := r.ParseForm()
	// too_many_requests is the OAuth error code (RFC 6749). The description and Retry-After are the
	// REST lockout's, so a client reads one wait wherever it was refused. A refresh token Beacon issued
	// to a client at this address passes the lockout, as a token that worked from here does (api.Auth):
	// every refresh replaces it, so it is remembered when issued (Remember).
	if s.Auth != nil {
		presented := ""
		if formErr == nil && r.PostForm.Get("grant_type") == "refresh_token" {
			presented = r.PostForm.Get("refresh_token")
		}
		if d, blocked := s.Auth.BlockedForSecret(r, presented); blocked {
			w.Header().Set("Retry-After", api.RetryAfter(d))
			oauthError(w, http.StatusTooManyRequests, "too_many_requests", "too many failed attempts from this address; try again in "+api.WaitWords(d))
			return
		}
	}
	if formErr != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "send the request as application/x-www-form-urlencoded")
		return
	}
	id := clientID(r)
	if id == "" {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "client_id is missing")
		return
	}
	if res := r.PostForm.Get("resource"); res != "" && !slices.Contains(s.Resources(r), res) {
		oauthError(w, http.StatusBadRequest, "invalid_target", "resource must be "+s.Issuer(r)+MCPPath)
		return
	}
	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		s.exchange(w, r, id)
	case "refresh_token":
		s.refresh(w, r, id)
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "grant_type is authorization_code or refresh_token")
	}
}

// issued answers a token request with what it got. The new access and refresh tokens count as having
// worked from the client's address, so that a lockout there does not stop it (token).
func (s *Server) issued(w http.ResponseWriter, r *http.Request, in store.Issued, now time.Time) {
	if s.Auth != nil {
		s.Auth.Remember(r, in.Access, in.Refresh)
	}
	out := map[string]any{"access_token": in.Access, "token_type": "Bearer", "expires_in": int(in.AccessExpires.Sub(now).Seconds()), "scope": in.Grant.Scope}
	if in.Refresh != "" {
		out["refresh_token"] = in.Refresh
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) exchange(w http.ResponseWriter, r *http.Request, id string) {
	code, verifier, redirect := r.PostForm.Get("code"), r.PostForm.Get("code_verifier"), r.PostForm.Get("redirect_uri")
	h := hashCode(code)
	now := s.now()
	s.mu.Lock()
	p := s.codes[h]
	delete(s.codes, h) // one-time, whatever comes next
	if s.spent == nil {
		s.spent = map[string]time.Time{}
	}
	_, replay := s.spent[h]
	if p != nil {
		s.spent[h] = now
	}
	for k, at := range s.spent {
		if now.Sub(at) > spentTTL {
			delete(s.spent, k)
		}
	}
	s.mu.Unlock()
	if replay {
		if g, ok := s.Store.RevokeCode(h); ok && s.Bridge != nil {
			s.Bridge.OAuthReplayed(r.Context(), g.Agent, g.ClientName, "code")
		}
		s.log().Warn("oauth: an authorization code was used again; its grant is revoked")
		s.fail(r)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the code was used already")
		return
	}
	switch {
	case p == nil || !now.Before(p.Expires):
		s.fail(r)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the code is unknown or expired; codes last 60 seconds and work once")
		return
	case p.ClientID != id:
		s.fail(r)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the code was issued to another client")
		return
	case redirect != p.RedirectURI && (redirect != "" || p.RedirectGiven):
		s.fail(r)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "redirect_uri differs from the authorization request's")
		return
	case !api.PKCEVerified(verifier, p.Challenge):
		s.fail(r)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "code_verifier does not match the code_challenge")
		return
	}
	a, ok := s.Store.Agent(p.Agent)
	if !ok || !a.Created.Equal(p.Made) {
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the agent this code was for is gone")
		return
	}
	scope := a.Preset
	if p.Offline {
		scope += " " + OfflineAccess
	}
	// Every grant gets a refresh token, valid as long as the person allowed on the consent page: MCP
	// clients refresh by themselves, and Claude Code does not ask for offline_access. What it may do is the
	// agent's, read on every request: the grant holds no copy of it (store.Grant).
	in, err := s.Store.CreateGrant(store.Grant{Agent: p.Agent, Client: p.ClientID, ClientName: p.ClientName, Scope: scope, MachineAccess: p.Access, Expires: p.Until, Endless: p.Until.IsZero(), Code: h}, true)
	if errors.Is(err, store.ErrAgentDisabled) {
		oauthError(w, http.StatusForbidden, "access_denied", err.Error())
		return
	}
	if err != nil {
		s.log().Error("oauth: issuing tokens failed", "err", err)
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the agent this code was for is gone")
		return
	}
	s.issued(w, r, in, now)
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request, id string) {
	presented := r.PostForm.Get("refresh_token")
	in, err := s.Store.RefreshGrant(presented, id)
	switch {
	case errors.Is(err, store.ErrReplayed):
		s.log().Warn("oauth: a replaced refresh token was used again; its grant is revoked", "client", id)
		if s.Bridge != nil {
			s.Bridge.OAuthReplayed(r.Context(), in.Grant.Agent, in.Grant.ClientName, "refresh_token")
		}
		s.fail(r)
		oauthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
		return
	case err != nil:
		if _, off := s.Store.DisabledAgent(presented); off { // not invalid_grant: its client would forget the sign-in, which works again once the agent is enabled
			oauthError(w, http.StatusForbidden, "access_denied", store.ErrAgentDisabled.Error())
			return
		}
		if !s.Store.Issued(presented) { // a refresh token of a sign-in that ended is no guess (store.Issued)
			s.fail(r)
		}
		oauthError(w, http.StatusBadRequest, "invalid_grant", "the refresh token is unknown, expired or revoked; sign in again")
		return
	}
	s.issued(w, r, in, s.now())
}

// revoke is RFC 7009: the answer is 200 whether or not the token was known, so that it tells nothing.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil || r.PostForm.Get("token") == "" {
		oauthError(w, http.StatusBadRequest, "invalid_request", "send the token to revoke as application/x-www-form-urlencoded")
		return
	}
	id := clientID(r)
	if id == "" {
		oauthError(w, http.StatusUnauthorized, "invalid_client", "client_id is missing")
		return
	}
	if g, ok := s.Store.RevokeOAuthToken(r.PostForm.Get("token"), id); ok {
		_ = s.Store.Audit(store.AuditEntry{Actor: g.ClientName, Via: "oauth", Action: "oauth_token_revoke", Target: g.Agent})
		if s.Bridge != nil {
			s.Bridge.Recheck() // a refresh token ends its grant, and the sessions made with it
		}
	}
	cors(w)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// hostOf is the host of a URL, for the consent page's Content-Security-Policy.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// FormAction is the source the consent page's form may lead to: the client's redirect URI's origin.
func (q Request) FormAction() string { return hostOf(q.RedirectURI) }
