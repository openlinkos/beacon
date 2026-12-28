package kube

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// The proxy: https://BEACON/k8s/CLUSTER/... reaches cluster CLUSTER's API server at the same path, with
// the credential Beacon keeps for it, once Beacon has checked who sends it (a Beacon token in
// Authorization: Bearer, with kubernetes:access) and that an access rule lets them use the cluster.
// The caller's Authorization and any Impersonate-* header are never sent on. An agent run can be named
// for the record: in the path (/k8s/CLUSTER/run/ALERT/DELIVERY/...) or in the X-Beacon-Run header
// (ALERT/DELIVERY, or one id of the caller's own), with the reason in X-Beacon-Reason, as on the REST
// API and MCP (store.RunHeader). Neither goes on to the cluster.
//
// The console comes in by a door of its own to the same proxy (ServeConsole): the REST API serves it at
// /api/v1/kubernetes/clusters/CLUSTER/proxy/... for a person signed in to the console, once it has
// checked the session, that the request came from Beacon's own pages and the session's CSRF secret.
// From who is asking on, everything is what kubectl gets: kubernetes:access, an access rule that selects
// the cluster, the pause switch, the same request sent on with the same credential, the same audit entry
// and the same recorded session for an exec. Only the answers differ: Beacon's own refusals are the REST
// API's errors ({"error", "code"}), and of the cluster's answer the browser gets the body with the
// headers that describe it, under a policy that runs nothing in it and caches nothing of it.

// Prefix is where the proxy is served.
const Prefix = "/k8s/"

// RunHeader names the agent run a request is for: ALERT/DELIVERY, or one id.
const RunHeader = store.RunHeader

// Via is how the record names the way requests came: through the Kubernetes proxy.
const Via = "kube"

// ViaConsole is how the record names the requests the console sent through the proxy.
const ViaConsole = "console"

// clusterConn is how Beacon reaches a cluster, for one registration and version of it.
type clusterConn struct {
	registration string
	version      int64
	base         *url.URL
	tls          *tls.Config
	transport    *http.Transport
	token        string
	dial         func(ctx context.Context, network, addr string) (net.Conn, error)
}

// connFor is how Beacon reaches cluster c now, made once for each registration and version.
func (s *Service) connFor(c store.Cluster) (*clusterConn, error) {
	s.mu.Lock()
	cc := s.conns[c.Name]
	s.mu.Unlock()
	if cc != nil && cc.registration == c.Registration && cc.version == c.Version {
		return cc, nil
	}
	cred, err := s.unseal(c)
	if err != nil {
		return nil, err
	}
	base, err := store.CheckClusterServer(c.Server)
	if err != nil {
		return nil, err
	}
	conf := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.TLSServerName}
	switch {
	case c.Insecure:
		conf.InsecureSkipVerify = true // the cluster's owner chose to check no certificate, and it says so wherever it is shown
	case c.CA != "":
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(c.CA)) {
			return nil, fmt.Errorf("%w: the CA bundle of cluster %s holds no certificate", ErrUnavailable, c.Name)
		}
		conf.RootCAs = pool
	}
	cc = &clusterConn{registration: c.Registration, version: c.Version, base: base, tls: conf}
	switch cred.Kind {
	case store.CredentialToken:
		cc.token = cred.Token
	case store.CredentialClientCert:
		pair, err := tls.X509KeyPair([]byte(cred.Cert), []byte(cred.Key))
		if err != nil {
			return nil, fmt.Errorf("%w: the client certificate of cluster %s cannot be read", ErrUnavailable, c.Name)
		}
		conf.Certificates = []tls.Certificate{pair}
	}
	allowLocal := c.Local || s.d.LocalClusters
	dial := s.d.Dial
	if dial == nil {
		d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		dial = d.DialContext
	}
	cc.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		nc, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if !allowLocal && sshgate.ReachedLocal(nc) {
			_ = nc.Close()
			return nil, fmt.Errorf("%s reaches this host's own address or link; only a cluster beacon kube added on the host may", addr)
		}
		return nc, nil
	}
	cc.transport = &http.Transport{DialContext: cc.dial, TLSClientConfig: conf, ForceAttemptHTTP2: true, MaxIdleConnsPerHost: 16,
		IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 2 * time.Minute}
	s.mu.Lock()
	if old := s.conns[c.Name]; old != nil && old != cc {
		old.transport.CloseIdleConnections()
	}
	s.conns[c.Name] = cc
	s.mu.Unlock()
	return cc, nil
}

// target is the cluster's URL for path (escaped, as it came) and query.
func (cc *clusterConn) target(path, rawQuery string) *url.URL {
	u := *cc.base
	unescaped, err := url.PathUnescape(path)
	if err != nil {
		unescaped = path
	}
	u.Path = strings.TrimSuffix(cc.base.Path, "/") + unescaped
	u.RawPath = strings.TrimSuffix(cc.base.EscapedPath(), "/") + path
	u.RawQuery = rawQuery
	return &u
}

// ---- answers kubectl prints well

// writeStatus answers as the Kubernetes API does, with a Status kubectl prints ("Error from server
// (Forbidden): beacon: ..."), Beacon's stable code among its causes and in the X-Beacon-Code header.
func writeStatus(w http.ResponseWriter, code int, reason, beaconCode, msg string) {
	body := map[string]any{"kind": "Status", "apiVersion": "v1", "metadata": map[string]any{}, "status": "Failure",
		"message": "beacon: " + msg, "reason": reason, "code": code,
		"details": map[string]any{"causes": []any{map[string]any{"reason": beaconCode, "message": msg}}}}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Beacon-Code", beaconCode)
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="beacon"`)
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// refusal is a request Beacon answers itself: its HTTP status, Kubernetes' reason, Beacon's code and
// what to say.
type refusal struct {
	status       int
	reason, code string
	msg          string
}

func (f *refusal) Error() string { return f.msg }

func forbidden(code, msg string) *refusal {
	return &refusal{http.StatusForbidden, "Forbidden", code, msg}
}

// door is the way a request came: kubectl's (a bearer credential, answered as the Kubernetes API
// answers) or the console's (a person's console session, answered as the REST API answers).
type door struct{ console bool }

// answer writes Beacon's own answer to a request it does not send on, as the door's clients read one.
func (d door) answer(w http.ResponseWriter, status int, reason, code, msg string) {
	if !d.console {
		writeStatus(w, status, reason, code, msg)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Beacon-Code", code)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "code": code})
}

func (d door) refuse(w http.ResponseWriter, f *refusal) {
	d.answer(w, f.status, f.reason, f.code, f.msg)
}

// authenticator says who sends a request: the actor as the record names it, the principal, the cluster
// the credential is for (none: any), or why Beacon refuses it.
type authenticator func(r *http.Request) (sshgate.Actor, store.Principal, string, *refusal)

// ---- the request

// call is one request through the proxy, as it goes.
type call struct {
	s       *Service
	door    door
	who     sshgate.Actor
	p       store.Principal
	cluster store.Cluster
	cc      *clusterConn
	req     Request
	rec     store.KubeRequest
	start   time.Time
	ctx     context.Context
	cancel  context.CancelFunc
	untrack func()
}

// ServeHTTP serves the proxy: requests under Prefix.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, path, run, ok := splitProxyPath(r.URL.EscapedPath())
	if !ok {
		writeStatus(w, http.StatusNotFound, "NotFound", "kube.no_cluster",
			"name the cluster in the path: kubectl's server is https://BEACON/k8s/CLUSTER")
		return
	}
	s.serve(w, r, door{}, name, path, run, s.authenticate)
}

// client is the IP a request came from, through trusted proxies; none where it is not known.
func (s *Service) client(r *http.Request) string {
	if ip := s.d.Auth.ClientAddr(r); ip.IsValid() {
		return ip.String()
	}
	return ""
}

// ServeConsole serves a request from the console to cluster name, at path under it (from its first
// slash, escaped as it came), for p: the person signed in to the console, as the REST API resolved
// their session after checking it came from Beacon's own pages with the session's CSRF secret. It goes
// the way kubectl's requests go, recorded as the console's (ViaConsole).
func (s *Service) ServeConsole(w http.ResponseWriter, r *http.Request, p store.Principal, name, path string) {
	d := door{console: true}
	if !store.ClusterName.MatchString(name) || !strings.HasPrefix(path, "/") {
		d.answer(w, http.StatusNotFound, "NotFound", "kube.no_cluster", "no cluster called "+name)
		return
	}
	s.serve(w, r, d, name, path, "", func(*http.Request) (sshgate.Actor, store.Principal, string, *refusal) {
		if err := p.PersonOnly(); err != nil { // agents and tokens use kubectl at /k8s/CLUSTER
			return sshgate.Actor{}, store.Principal{}, "", forbidden("auth.person_required", err.Error())
		}
		return sshgate.Actor{Name: p.Name(), Via: ViaConsole, Key: p.Key(), Cred: p.Cred(), Address: s.client(r)}, p, "", nil
	})
}

// serve serves a request to cluster name at path under it, whichever door it came by, once authenticate
// says who sends it; run is the agent run its path named, if any.
func (s *Service) serve(w http.ResponseWriter, r *http.Request, d door, name, path, run string, authenticate authenticator) {
	if h := strings.TrimSpace(r.Header.Get(RunHeader)); h != "" && run == "" {
		if !store.ValidRun(h) {
			d.answer(w, http.StatusBadRequest, "BadRequest", "bad_input", RunHeader+" is ALERT/DELIVERY, the ids of the agent run, or one id of letters, digits, dashes, underscores and dots")
			return
		}
		run = h
	}
	reason := store.CleanReason(r.Header.Get(store.ReasonHeader))
	if s == nil || s.d.Gate == nil {
		d.answer(w, http.StatusServiceUnavailable, "ServiceUnavailable", "kube.unavailable",
			"the Kubernetes proxy records through the SSH channel, which is off on this Beacon")
		return
	}
	who, p, credCluster, f := authenticate(r)
	if f != nil {
		d.refuse(w, f)
		return
	}
	unescaped, err := url.PathUnescape(path)
	if err != nil {
		unescaped = path
	}
	who.Run, who.Reason = run, reason // its sessions in pods keep them too
	c := &call{s: s, door: d, who: who, p: p, req: ParseRequest(r.Method, unescaped, r.URL.Query()), start: s.now()}
	c.rec = store.KubeRequest{Cluster: name, Method: r.Method, Path: path, Run: run, Reason: reason, UserAgent: clip(r.UserAgent(), 200)}
	if r.URL.RawQuery != "" {
		c.rec.Path += "?" + r.URL.RawQuery
	}
	c.fill()
	if f := c.admit(name, credCluster); f != nil {
		c.refuse(w, f)
		return
	}
	c.ctx, c.cancel = context.WithCancel(r.Context())
	defer c.cancel()
	registration := c.cluster.Registration
	c.untrack = s.d.Gate.TrackKube(c.cancel, who, func() bool { return s.still(who, name, registration, credCluster) })
	defer c.untrack()
	if isUpgrade(r) {
		c.upgrade(w, r, path)
		return
	}
	c.forward(w, r, path)
}

// splitProxyPath reads /k8s/CLUSTER[/run/ALERT/DELIVERY]/PATH: the cluster, the path under it (from its
// slash, escaped as it came) and the agent run, if named.
func splitProxyPath(p string) (cluster, path, run string, ok bool) {
	rest, found := strings.CutPrefix(p, Prefix)
	if !found {
		return "", "", "", false
	}
	cluster, path, _ = strings.Cut(rest, "/")
	if !store.ClusterName.MatchString(cluster) {
		return "", "", "", false
	}
	path = "/" + path
	if after, isRun := strings.CutPrefix(path, "/run/"); isRun {
		parts := strings.SplitN(after, "/", 3)
		if len(parts) < 2 || !validRun(parts[0]+"/"+parts[1]) {
			return "", "", "", false
		}
		run, path = parts[0]+"/"+parts[1], "/"
		if len(parts) == 3 {
			path += parts[2]
		}
	}
	return cluster, path, run, true
}

// validRun reports whether run is ALERT/DELIVERY, two ids of plain characters.
func validRun(run string) bool {
	alert, delivery, ok := strings.Cut(run, "/")
	plain := func(id string) bool {
		return id != "" && id != "." && id != ".." && len(id) <= 64 && !strings.ContainsFunc(id, func(c rune) bool { return !plainRune(c, "-_.") })
	}
	return ok && plain(alert) && plain(delivery)
}

// authenticate checks the request's bearer credential: an agent's or a token's static token, or a
// person's credential for kubectl (store.KubePrefix), whose cluster it returns. OAuth sign-ins and
// browser extensions' credentials are refused.
func (s *Service) authenticate(r *http.Request) (sshgate.Actor, store.Principal, string, *refusal) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	secret = strings.TrimSpace(secret)
	unauthorised := func(code, msg string) *refusal {
		return &refusal{http.StatusUnauthorized, "Unauthorized", code, msg}
	}
	switch {
	case !ok || secret == "":
		return sshgate.Actor{}, store.Principal{}, "", unauthorised("auth.required",
			"a Beacon token is required (Authorization: Bearer), which kubectl sends over HTTPS only; get a kubeconfig from Beacon: GET /api/v1/kubernetes/clusters/CLUSTER/kubeconfig")
	case secret == TokenPlaceholder:
		return sshgate.Actor{}, store.Principal{}, "", unauthorised("auth.required",
			"the kubeconfig still holds the placeholder for your token; put your Beacon token in its place")
	case strings.HasPrefix(secret, store.AccessPrefix):
		return sshgate.Actor{}, store.Principal{}, "", unauthorised("kube.credential",
			"an OAuth sign-in reaches Beacon's REST API and MCP, not clusters; kubectl takes an agent's token (lbt_...)")
	case store.IsDeviceSecret(secret):
		return sshgate.Actor{}, store.Principal{}, "", unauthorised("kube.credential", "a browser extension's credential does not reach clusters")
	}
	var p store.Principal
	var cs store.ConsoleSession
	person := store.IsKubeSecret(secret)
	wait, err := s.d.Auth.Attempt(r, secret, func() (bool, bool) {
		var ok bool
		if person {
			p, cs, ok = s.d.Store.AuthenticateKube(secret)
			return ok, false
		}
		p, ok = s.d.Store.Authenticate(secret)
		return ok, !ok && s.d.Store.Issued(secret)
	})
	if err != nil {
		if wait > 0 {
			return sshgate.Actor{}, store.Principal{}, "", &refusal{http.StatusTooManyRequests, "TooManyRequests", "auth.too_many_failures",
				"too many failed attempts from this address; try again later"}
		}
		if _, off := s.d.Store.DisabledAgent(secret); off {
			return sshgate.Actor{}, store.Principal{}, "", forbidden("agent.disabled", store.ErrAgentDisabled.Error())
		}
		return sshgate.Actor{}, store.Principal{}, "", unauthorised("auth.invalid", "the token is unknown or has expired")
	}
	who := sshgate.Actor{Name: p.Name(), Via: Via, Key: p.Key(), Cred: p.Cred(), Address: s.client(r)}
	cluster := ""
	if person {
		who.Cred, cluster = "kube:"+cs.ID(), cs.Name
	}
	return who, p, cluster, nil
}

// admit checks that the request may go to cluster name: the proxy may take work, the principal holds
// kubernetes:access, the cluster exists and the principal may use it.
func (c *call) admit(name, credCluster string) *refusal {
	s := c.s
	if err := s.d.Gate.KubeReady(); err != nil {
		switch {
		case errors.Is(err, sshgate.ErrPaused):
			return forbidden("kube.paused", "access through Beacon is paused: "+err.Error())
		case errors.Is(err, sshgate.ErrStandby):
			return &refusal{http.StatusServiceUnavailable, "ServiceUnavailable", "ssh.standby", err.Error()}
		}
		return &refusal{http.StatusServiceUnavailable, "ServiceUnavailable", "kube.unavailable", err.Error()}
	}
	if !c.p.Has(store.ClusterKubeScope) {
		return forbidden("auth.scope", "using a cluster requires the kubernetes:access scope, which this credential does not have"+c.p.RequestHint())
	}
	if credCluster != "" && credCluster != name {
		return forbidden("kube.credential", "this credential is for cluster "+credCluster+", not "+name)
	}
	cl, ok := s.d.Store.Cluster(name)
	if !ok {
		return &refusal{http.StatusNotFound, "NotFound", "kube.no_cluster", "no cluster called " + name + "; clusters you may use: " + c.usable()}
	}
	if !c.p.UsesCluster(cl) && c.p.CoversCluster(cl) { // its access rules let it, and its sign-in does not go with clusters
		return forbidden("kube.forbidden", "your OAuth sign-in goes with no cluster, though "+c.p.Name()+" may use "+name+": use kubectl with a token of the agent, which its person makes on the console's Agents page")
	}
	if !c.p.UsesCluster(cl) {
		return forbidden("kube.forbidden", "no access rule lets "+c.p.Name()+" use cluster "+name+" (a rule that selects the cluster); clusters you may use: "+c.usable()+c.p.RequestHint())
	}
	cc, err := s.connFor(cl)
	if err != nil {
		s.d.Log.Error("kubernetes cluster cannot be reached", "cluster", name, "err", err)
		return &refusal{http.StatusServiceUnavailable, "ServiceUnavailable", "kube.unavailable", err.Error()}
	}
	c.cluster, c.cc = cl, cc
	if cl.Impersonate {
		c.rec.Impersonated = impersonateUser(c.p)
	}
	return nil
}

// usable lists the clusters the caller may use, for a refusal.
func (c *call) usable() string {
	var names []string
	for _, cl := range c.s.d.Store.Clusters() {
		if c.p.UsesCluster(cl) {
			names = append(names, cl.Name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// still reports whether what who has open on cluster name, as it was registered, may stay open: who
// still resolves with the credential it came with, holds kubernetes:access and may use the cluster.
func (s *Service) still(who sshgate.Actor, name, registration, credCluster string) bool {
	p, ok := s.principal(who)
	if !ok || credCluster != "" && credCluster != name {
		return false
	}
	c, ok := s.d.Store.Cluster(name)
	return ok && c.Registration == registration && p.UsesCluster(c)
}

// fill puts what the request asks in its record.
func (c *call) fill() {
	r := c.req
	c.rec.Verb, c.rec.APIGroup, c.rec.APIVersion = r.Verb, r.APIGroup, r.APIVersion
	c.rec.Resource, c.rec.Subresource, c.rec.Namespace, c.rec.Name = r.Kind, r.Subresource, r.Namespace, r.Name
}

// refuse answers a request Beacon does not send on, and records it.
func (c *call) refuse(w http.ResponseWriter, f *refusal) {
	c.rec.Status, c.rec.Refused = f.status, f.code
	c.audit(store.KubeRequestAction)
	c.door.refuse(w, f)
}

// audit writes the request's record as an entry of action.
func (c *call) audit(action string) {
	c.rec.Ms = c.s.now().Sub(c.start).Milliseconds()
	detail := c.req.Words()
	switch {
	case action == store.KubeStreamAction:
		detail += " (streaming)"
	case c.rec.Refused != "":
		detail += fmt.Sprintf(" refused: %s", c.rec.Refused)
	case c.rec.Error != "":
		detail += " failed: " + c.rec.Error
	default:
		detail += fmt.Sprintf(" -> %d in %d ms", c.rec.Status, c.rec.Ms)
	}
	rec := c.rec
	err := c.s.d.Store.Audit(store.AuditEntry{Actor: c.who.Name, Via: c.who.Via, Action: action, Target: store.ClusterTarget(c.rec.Cluster),
		Detail: clip(detail, 500), Kube: &rec, Run: rec.Run, Reason: rec.Reason})
	if err != nil {
		c.s.d.Log.Error("kubernetes request was not recorded", "cluster", c.rec.Cluster, "err", err)
	}
}

// impersonateUser is the user Beacon names to the cluster for p: beacon:NAME for a person,
// beacon:agent:NAME for an agent, beacon:token:NAME for a token.
func impersonateUser(p store.Principal) string {
	switch {
	case p.Agent != "":
		return "beacon:agent:" + p.Agent
	case p.User != "":
		return "beacon:" + p.User
	}
	return "beacon:token:" + p.Token
}

// impersonateGroups are the groups Beacon names to the cluster for p: beacon:people and beacon:group:G
// for each of a person's groups; beacon:agents and beacon:agents-of:OWNER for an agent; beacon:tokens.
func (s *Service) impersonateGroups(p store.Principal) []string {
	switch {
	case p.Agent != "":
		return []string{"beacon:agents", "beacon:agents-of:" + p.User}
	case p.User != "":
		out := []string{"beacon:people"}
		for _, g := range s.groupNames(p.User) {
			out = append(out, "beacon:group:"+g)
		}
		return out
	}
	return []string{"beacon:tokens"}
}

// dropped are the request headers never sent on: the caller's credentials (a console session's cookie
// and CSRF secret among them), impersonation, what proxies on the way added, Beacon's own, what a
// browser says of Beacon's pages, and those of the connection (hop-by-hop).
func dropped(key string) bool {
	k := http.CanonicalHeaderKey(key)
	switch k {
	case "Authorization", "Proxy-Authorization", "Cookie", "X-Csrf-Token", "Forwarded", "X-Real-Ip", "Connection", "Keep-Alive",
		"Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Sec-Websocket-Extensions", "Origin", "Referer":
		return true
	}
	for _, prefix := range []string{"Impersonate-", "X-Remote-", "X-Forwarded-", "X-Beacon-", "Sec-Fetch-"} {
		if strings.HasPrefix(k, prefix) {
			return true
		}
	}
	return false
}

// header is what is sent on to the cluster: the caller's headers but those dropped, with the custodied
// token and, for a cluster that impersonates, who acts.
func (c *call) header(in http.Header) http.Header {
	out := http.Header{}
	hop := map[string]bool{}
	for _, v := range in.Values("Connection") {
		for f := range strings.SplitSeq(v, ",") {
			hop[http.CanonicalHeaderKey(strings.TrimSpace(f))] = true
		}
	}
	for k, vs := range in {
		if dropped(k) || hop[http.CanonicalHeaderKey(k)] {
			continue
		}
		out[k] = append([]string(nil), vs...)
	}
	if c.cc.token != "" {
		out.Set("Authorization", "Bearer "+c.cc.token)
	}
	if c.cluster.Impersonate {
		out.Set("Impersonate-User", impersonateUser(c.p))
		for _, g := range c.s.impersonateGroups(c.p) {
			out.Add("Impersonate-Group", g)
		}
	}
	return out
}

// responseDropped are the answer's headers not passed back: those of the connection.
func responseDropped(key string) bool {
	switch http.CanonicalHeaderKey(key) {
	case "Connection", "Keep-Alive", "Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Set-Cookie":
		return true
	}
	return false
}

// consoleHeader reports whether the console gets a header of the cluster's answer: only those that
// describe the body. Beacon's origin is the console's, so nothing the cluster (or a service it proxies)
// says may set a policy, a cookie, a redirect or CORS there.
func consoleHeader(key string) bool {
	switch http.CanonicalHeaderKey(key) {
	case "Content-Type", "Content-Encoding", "Content-Length", "Date", "Warning", "Audit-Id", "Retry-After":
		return true
	}
	return false
}

// ConsoleCSP is the policy of every cluster's answer the console gets: nothing in it runs, loads or
// shares Beacon's origin, should a browser ever show it as a page.
const ConsoleCSP = "sandbox; default-src 'none'; frame-ancestors 'none'"

// passHeader puts the headers of the cluster's answer in w as its door passes them: for kubectl all but
// those of the connection; for the console those that describe the body, under ConsoleCSP and kept out
// of caches (a Secret's values, say).
func (c *call) passHeader(w http.ResponseWriter, from http.Header) {
	h := w.Header()
	for k, vs := range from {
		if responseDropped(k) || c.door.console && !consoleHeader(k) {
			continue
		}
		h[k] = vs
	}
	if c.door.console {
		h.Set("Content-Security-Policy", ConsoleCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
	}
}

// readBody reads a write's body for the record, up to maxReadBody: the body to send on, and whether
// all of it was read.
func readBody(r *http.Request) (io.Reader, []byte, bool) {
	if r.Body == nil || r.Body == http.NoBody {
		return http.NoBody, nil, true
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, maxReadBody+1))
	if err != nil || len(buf) > maxReadBody {
		return io.MultiReader(bytes.NewReader(buf), r.Body), nil, false
	}
	return bytes.NewReader(buf), buf, true
}

// forward sends a request that does not upgrade to the cluster and passes the answer back as it comes,
// a watch's or followed logs' for as long as they stream.
func (c *call) forward(w http.ResponseWriter, r *http.Request, path string) {
	body := io.Reader(http.NoBody)
	length := r.ContentLength
	if r.Body != nil && r.Body != http.NoBody {
		body = r.Body
	}
	if c.req.Write() {
		var kept []byte
		var whole bool
		body, kept, whole = readBody(r)
		if whole {
			length = int64(len(kept))
		}
		c.rec.BodyBytes = max(length, int64(len(kept)))
		if c.rec.BodyBytes > 0 {
			c.rec.Body, c.rec.BodyOmitted = keptBody(c.req, kept, whole)
		}
	}
	out, err := http.NewRequestWithContext(c.ctx, r.Method, c.cc.target(path, r.URL.RawQuery).String(), body) //nolint:gosec // G704: the proxy sends to the API server a person with machines:write gave the cluster, at the path asked
	if err != nil {
		c.refuse(w, &refusal{http.StatusBadRequest, "BadRequest", "bad_input", "the request cannot be sent on: " + err.Error()})
		return
	}
	out.Header = c.header(r.Header)
	out.ContentLength = length
	if length == 0 {
		out.Body = http.NoBody
	}
	stream := c.req.Stream()
	if stream { // a watch lasts longer than the listener's deadlines
		rc := http.NewResponseController(w)
		_ = rc.SetReadDeadline(time.Time{})
		_ = rc.SetWriteDeadline(time.Time{})
	}
	resp, err := c.cc.transport.RoundTrip(out)
	if err != nil {
		c.rec.Error = clip(errorText(err), 300)
		c.rec.Status = http.StatusBadGateway
		c.audit(store.KubeRequestAction)
		msg := "cluster " + c.cluster.Name + " cannot be reached: " + c.rec.Error
		if c.ctx.Err() != nil && r.Context().Err() == nil {
			msg = "the request was closed: access through Beacon ended or was paused"
		}
		c.door.answer(w, http.StatusBadGateway, "ServiceUnavailable", "kube.unreachable", msg)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	c.passHeader(w, resp.Header)
	c.rec.Status = resp.StatusCode
	w.WriteHeader(resp.StatusCode)
	if stream && resp.StatusCode == http.StatusOK {
		c.audit(store.KubeStreamAction)
	}
	c.rec.BytesOut = copyFlushing(w, resp.Body, stream || resp.ContentLength < 0)
	c.audit(store.KubeRequestAction)
}

// copyFlushing copies an answer's body to w, flushing as it goes when flush says, and reports how many
// bytes went.
func copyFlushing(w http.ResponseWriter, body io.Reader, flush bool) int64 {
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	var n int64
	for {
		k, err := body.Read(buf)
		if k > 0 {
			if _, werr := w.Write(buf[:k]); werr != nil {
				return n
			}
			n += int64(k)
			if flush {
				_ = rc.Flush()
			}
		}
		if err != nil {
			return n
		}
	}
}

// errorText says why a cluster could not be reached, without the URL's query.
func errorText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

// clip cuts s to n runes, on one line.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// quoteWords joins a command's words as a shell would read them back.
func quoteWords(words []string) string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		if w != "" && !strings.ContainsFunc(w, func(r rune) bool { return !plainRune(r, "-_./=:,@%+") }) {
			out = append(out, w)
			continue
		}
		out = append(out, "'"+strings.ReplaceAll(w, "'", `'\''`)+"'")
	}
	return strings.Join(out, " ")
}

// plainRune reports whether r is an ASCII letter or digit, or one of also.
func plainRune(r rune, also string) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(also, r)
}

// atoi reads a number, 0 when it is none.
func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
