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
}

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
