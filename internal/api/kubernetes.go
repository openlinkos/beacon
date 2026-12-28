package api

import (
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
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
	"GET " + podFilesRoute, "GET " + podFilesRoute + "/content", "PUT " + podFilesRoute + "/content",
}

// podFilesRoute is a pod's file manager (podFiles).
const podFilesRoute = "/api/v1/kubernetes/clusters/{name}/pods/{namespace}/{pod}/files"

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
	mux.Handle("POST /api/v1/kubernetes/clusters", s.withPrincipal("machines:write", s.addCluster))
	mux.Handle("GET /api/v1/kubernetes/clusters/{name}", s.withPrincipal(kubeRead, s.getCluster))
	mux.Handle("PATCH /api/v1/kubernetes/clusters/{name}", s.withPrincipal("machines:write", s.updateCluster))
	mux.Handle("DELETE /api/v1/kubernetes/clusters/{name}", s.with("machines:write", s.removeCluster))
	mux.Handle("POST /api/v1/kubernetes/clusters/{name}/check", s.with(kubeUse, s.checkCluster))
	mux.Handle("GET /api/v1/kubernetes/clusters/{name}/kubeconfig", s.withPrincipal(kubeUse, s.clusterKubeconfig))
	mux.HandleFunc("/api/v1/kubernetes/clusters/{name}/proxy/{path...}", s.clusterProxy)
	mux.Handle("GET "+podFilesRoute, s.withPrincipal("kubernetes:access", s.podFiles))
	mux.Handle("GET "+podFilesRoute+"/content", s.withPrincipal("kubernetes:access", s.downloadPodFile))
	mux.Handle("PUT "+podFilesRoute+"/content", s.withPrincipal("kubernetes:access", s.uploadPodFile))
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
		s.noSession(w, r, "the console's way to a cluster takes a person's console session: sign in to Beacon. "+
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

// ---- a pod's files

// podTarget is the container a file manager's request names, and who asks, with the agent run it says it
// acts for; false when it answered already (the proxy off, a run that does not parse).
func (s *Server) podTarget(w http.ResponseWriter, r *http.Request, p store.Principal) (kube.Container, sshgate.Actor, bool) {
	if !s.kubeReady(w) {
		return kube.Container{}, sshgate.Actor{}, false
	}
	who := bridge.ActorOf(p, viaOf(r))
	run, reason, err := RunOf(r.Header)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return kube.Container{}, sshgate.Actor{}, false
	}
	who.Run, who.Reason, who.Address = run, reason, s.clientAddress(r)
	return kube.Container{Cluster: r.PathValue("name"), Namespace: r.PathValue("namespace"), Pod: r.PathValue("pod"),
		Container: r.URL.Query().Get("container")}, gateActor(who), true
}

// podFileError answers an error of a pod's file manager: Beacon's refusals as the proxy's, the cluster's,
// the container's, and the channel's own (file.not_found, ssh.evidence_unavailable…).
func (s *Server) podFileError(w http.ResponseWriter, err error) {
	if status, code, ok := kube.Problem(err); ok {
		writeError(w, status, code, err.Error())
		return
	}
	if status, code, ok := gateProblem(err); ok {
		writeError(w, status, code, err.Error())
		return
	}
	s.kubeError(w, err)
}

// podFiles lists a directory of a pod's container (?container=, ?path=: none for its working
// directory), by a command run in it through the proxy, recorded as kubectl's exec is.
func (s *Server) podFiles(w http.ResponseWriter, r *http.Request, p store.Principal) {
	t, who, ok := s.podTarget(w, r, p)
	if !ok {
		return
	}
	l, err := s.Kube.ListPodFiles(r.Context(), who, p, t, r.URL.Query().Get("path"))
	if err != nil {
		s.podFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

// downloadPodFile streams a file of a pod's container, for up to transferTime; an error before the first
// byte is answered as JSON, and one after it ends the connection, so that a client is not left with part
// of a file it takes for the whole.
func (s *Server) downloadPodFile(w http.ResponseWriter, r *http.Request, p store.Principal) {
	t, who, ok := s.podTarget(w, r, p)
	if !ok {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(transferTime))
	file := r.URL.Query().Get("path")
	started := false
	err := s.Kube.DownloadPodFile(r.Context(), who, p, t, file, func() {
		started = true
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", kube.ConsoleCSP)
		h.Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(path.Base(file), `"`, "")+`"`)
		w.WriteHeader(http.StatusOK)
	}, w)
	switch {
	case err != nil && !started:
		s.podFileError(w, err)
	case err != nil:
		panic(http.ErrAbortHandler)
	}
}

// uploadPodFile writes the request's body, of the length it gives and at most kube.MaxPodUpload, to a file
// of a pod's container, for up to transferTime.
func (s *Server) uploadPodFile(w http.ResponseWriter, r *http.Request, p store.Principal) {
	t, who, ok := s.podTarget(w, r, p)
	if !ok {
		return
	}
	if r.ContentLength < 0 {
		writeError(w, http.StatusLengthRequired, "bad_input", "an upload to a container gives its length (Content-Length)")
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(transferTime))
	file := r.URL.Query().Get("path")
	n, err := s.Kube.UploadPodFile(r.Context(), who, p, t, file, r.ContentLength, http.MaxBytesReader(w, r.Body, kube.MaxPodUpload))
	if err != nil {
		s.podFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": file, "bytes": n})
}

// kubeError maps the proxy's errors to HTTP answers.
func (s *Server) kubeError(w http.ResponseWriter, err error) {
	if personOnlyError(w, err) {
		return
	}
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
	if status, code, msg := VaultErrorOf(err); code != "vault.unavailable" || errors.Is(err, vault.ErrState) { // of the item a credential was to come from
		writeError(w, status, code, msg)
		return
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
	writeJSON(w, http.StatusOK, withNames(map[string]any{"clusters": s.Kube.Clusters(p)}, s.Auth.Store.Directory(p).Clusters))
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

func (s *Server) addCluster(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who, ok := s.actorFor(w, r, p)
	if !ok || !s.kubeReady(w) {
		return
	}
	var in kube.ClusterInput
	if !readJSON(w, r, &in) {
		return
	}
	in.As = p
	v, err := s.Kube.Add(r.Context(), gateActor(who), in)
	if err != nil {
		s.kubeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) updateCluster(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who, ok := s.actorFor(w, r, p)
	if !ok || !s.kubeReady(w) {
		return
	}
	var in kube.ClusterUpdate
	if !readJSON(w, r, &in) {
		return
	}
	in.As = p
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
