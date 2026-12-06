package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/store"
)

// Kubernetes clusters (package kube): those Beacon keeps the credentials of, which people and agents use
// with kubectl through Beacon's proxy at /k8s/CLUSTER. What they did there is in the routes of the
// record that are there already: the audit log (each request, action kube_request), sessions (exec,
// attach and port-forward) and command records.

func init() { Routes = append(Routes, kubeRoutes...) }

var kubeRoutes = []string{
	"GET /api/v1/kubernetes/clusters", "POST /api/v1/kubernetes/clusters", "GET /api/v1/kubernetes/clusters/{name}",
	"PATCH /api/v1/kubernetes/clusters/{name}", "DELETE /api/v1/kubernetes/clusters/{name}",
	"POST /api/v1/kubernetes/clusters/{name}/check", "GET /api/v1/kubernetes/clusters/{name}/kubeconfig",
	"GET " + clusterProxyRoute, "POST " + clusterProxyRoute, "PUT " + clusterProxyRoute, "PATCH " + clusterProxyRoute, "DELETE " + clusterProxyRoute,
}

// clusterProxyRoute is the console's way to the proxy (clusterProxy), as the API's description names it.
const clusterProxyRoute = "/api/v1/kubernetes/clusters/{name}/proxy/{path}"

// clusterProxyMethods are the methods the console's way to the proxy takes: the Kubernetes API's.
var clusterProxyMethods = map[string]bool{http.MethodGet: true, http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true, http.MethodDelete: true}

const (
	kubeRead = "status:read|kubernetes:access|machines:write"
	kubeUse  = "kubernetes:access|machines:write"
)

func (s *Server) registerKube(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/kubernetes/clusters", s.withPrincipal(kubeRead, s.listClusters))
	mux.Handle("POST /api/v1/kubernetes/clusters", s.with("machines:write", s.addCluster))
	mux.Handle("GET /api/v1/kubernetes/clusters/{name}", s.withPrincipal(kubeRead, s.getCluster))
	mux.Handle("PATCH /api/v1/kubernetes/clusters/{name}", s.with("machines:write", s.updateCluster))
	mux.Handle("DELETE /api/v1/kubernetes/clusters/{name}", s.with("machines:write", s.removeCluster))
	mux.Handle("POST /api/v1/kubernetes/clusters/{name}/check", s.with(kubeUse, s.checkCluster))
	mux.Handle("GET /api/v1/kubernetes/clusters/{name}/kubeconfig", s.withPrincipal(kubeUse, s.clusterKubeconfig))
	mux.HandleFunc("/api/v1/kubernetes/clusters/{name}/proxy/{path...}", s.clusterProxy)
}

// clusterProxy is the console's way to a cluster: the Kubernetes API's own paths and methods under
// /api/v1/kubernetes/clusters/NAME/proxy/, served by the Kubernetes proxy itself (kube.ServeConsole) for
// the person signed in to the console, so that each request takes the way kubectl's take through Beacon:
// kubernetes:access and an access rule that selects the cluster, the pause switch, the credential Beacon
// keeps, the same audit entry (via console) and, for an exec, the same recorded session.
//
// It takes the console's session only, never a bearer credential (kubectl and agents use /k8s/NAME, which
// takes no cookie). Every request must come from Beacon's own pages with the session's CSRF secret, reads
// as well as writes: in the X-CSRF-Token header, or for an exec's WebSocket, which a browser cannot give
// headers, in the csrf parameter, which is taken out of the query before the proxy reads it. So a page
// elsewhere, or a link followed to the route, gets nothing of a cluster.
func (s *Server) clusterProxy(w http.ResponseWriter, r *http.Request) {
	c, ok := s.ConsoleSessionOf(r)
	if !ok || r.Header.Get("Authorization") != "" {
		writeError(w, http.StatusUnauthorized, "auth.required", "the console's way to a cluster takes a person's console session: sign in to Beacon. "+
			"With a Beacon token, use kubectl at /k8s/"+r.PathValue("name"))
		return
	}
	if !clusterProxyMethods[r.Method] {
		w.Header().Set("Allow", "GET, POST, PUT, PATCH, DELETE")
		writeError(w, http.StatusMethodNotAllowed, "bad_input", "the console's way to a cluster takes the Kubernetes API's methods: GET, POST, PUT, PATCH and DELETE")
		return
	}
	if !s.kubeReady(w) {
		return
	}
	q := r.URL.Query()
	upgrade := r.Header.Get("Upgrade") != ""
	secret := r.Header.Get(CSRFHeader)
	if upgrade {
		secret = q.Get("csrf")
	}
	switch {
	case !sameOrigin(r):
		writeError(w, http.StatusForbidden, "auth.cross_origin", "the console's way to a cluster is open only to Beacon's own pages")
		return
	case !equalSecret(secret, c.Session.CSRF):
		writeError(w, http.StatusForbidden, "auth.csrf", "every request to a cluster from the console carries the session's CSRF secret (X-CSRF-Token, or csrf for an exec's WebSocket); reload the console")
		return
	}
	name := r.PathValue("name")
	rest, found := strings.CutPrefix(r.URL.EscapedPath(), "/api/v1/kubernetes/clusters/"+name+"/proxy")
	if !found || !strings.HasPrefix(rest, "/") {
		writeError(w, http.StatusNotFound, "kube.no_cluster", "no cluster called "+name)
		return
	}
	s.Auth.Store.TouchConsoleSession(c.Session)
	if q.Has("csrf") { // the session's secret goes neither to the cluster nor into the record
		q.Del("csrf")
		u := *r.URL
		u.RawQuery = q.Encode()
		r = r.Clone(r.Context())
		r.URL = &u
	}
	s.Kube.ServeConsole(w, r, c.Principal, name, rest)
}

// kubeError maps the proxy's errors to HTTP answers.
func (s *Server) kubeError(w http.ResponseWriter, err error) {
	for _, e := range []struct {
		err    error
		status int
		code   string
	}{
		{kube.ErrNoCluster, http.StatusNotFound, "kube.no_cluster"},
		{kube.ErrForbidden, http.StatusForbidden, "kube.forbidden"},
		{kube.ErrPlugin, http.StatusBadRequest, "kube.plugin"},
		{kube.ErrBadInput, http.StatusBadRequest, "bad_input"},
		{kube.ErrExists, http.StatusConflict, "kube.exists"},
		{kube.ErrConflict, http.StatusConflict, "kube.changed"},
		{kube.ErrUnavailable, http.StatusServiceUnavailable, "kube.unavailable"},
	} {
		if errors.Is(err, e.err) {
			writeError(w, e.status, e.code, err.Error())
			return
		}
	}
	s.Log.Error("kubernetes operation failed", "err", err)
	writeError(w, http.StatusServiceUnavailable, "upstream", "the operation failed; see Beacon's log")
}

// kubeReady answers kube.unavailable when the proxy is off, and reports whether it is on.
func (s *Server) kubeReady(w http.ResponseWriter) bool {
	if s.Kube == nil {
		writeError(w, http.StatusServiceUnavailable, "kube.unavailable", "the Kubernetes proxy records through the SSH channel, which is off on this Beacon")
		return false
	}
	return true
}

func (s *Server) listClusters(w http.ResponseWriter, _ *http.Request, p store.Principal) {
	if !s.kubeReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"clusters": s.Kube.Clusters(p)})
}

func (s *Server) getCluster(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !s.kubeReady(w) {
		return
	}
	v, err := s.Kube.Cluster(p, r.PathValue("name"))
	if err != nil {
		s.kubeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) addCluster(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if !s.kubeReady(w) {
		return
	}
	var in kube.ClusterInput
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.Kube.Add(r.Context(), gateActor(who), in)
	if err != nil {
		s.kubeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) updateCluster(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if !s.kubeReady(w) {
		return
	}
	var in kube.ClusterUpdate
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.Kube.Update(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.kubeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) removeCluster(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if !s.kubeReady(w) {
		return
	}
	if err := s.Kube.Remove(r.Context(), gateActor(who), r.PathValue("name")); err != nil {
		s.kubeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) checkCluster(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if !s.kubeReady(w) {
		return
	}
	res, err := s.Kube.Check(r.Context(), gateActor(who), r.PathValue("name"))
	if err != nil {
		s.kubeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// clusterKubeconfig answers a kubeconfig of the cluster, as YAML: ?namespace= for its context,
// ?token_file= for where kubectl reads the token, ?run=ALERT/DELIVERY for the agent run its requests are
// for. A person in the console gets a credential of their own for kubectl in it, which takes a recent
// sign-in (auth.recent_sign_in); anyone else a placeholder for the Beacon token they have, or the
// token file.
func (s *Server) clusterKubeconfig(w http.ResponseWriter, r *http.Request, p store.Principal) {
	if !s.kubeReady(w) {
		return
	}
	q := r.URL.Query()
	o := kube.KubeconfigOptions{Base: s.publicBase(r), Namespace: q.Get("namespace"), TokenFile: q.Get("token_file"), Run: q.Get("run")}
	if _, console := sessionOf(r); console && p.Person() && o.TokenFile == "" {
		if !s.Auth.Recent(p, 0) {
			writeError(w, http.StatusForbidden, "auth.recent_sign_in", "a credential for kubectl needs a recent sign-in; enter your password again (POST /api/v1/sign-in/confirm)")
			return
		}
		o.Issue = true
		o.Info = store.SessionInfo{Address: s.Auth.ClientAddr(r).String(), UserAgent: r.UserAgent(), Method: "console"}
	}
	name := r.PathValue("name")
	b, err := s.Kube.Kubeconfig(gateActor(bridge.ActorOf(p, viaOf(r))), name, o)
	if err != nil {
		s.kubeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="beacon-`+name+`.kubeconfig"`)
	_, _ = w.Write(b) //nolint:gosec // G705: a kubeconfig as YAML, never HTML (nosniff), whose values Beacon checked
}

// publicBase is Beacon's URL for what it writes for clients: its public URL, else as the request
// reached it.
func (s *Server) publicBase(r *http.Request) string {
	for _, u := range []string{s.Kube.PublicURL(), s.Auth.policy().PublicURL} {
		if u != "" {
			return strings.TrimSuffix(u, "/")
		}
	}
	return "https://" + r.Host
}
