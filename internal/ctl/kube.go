package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/sshgate"
)

// Kubernetes clusters on the socket, for beacon kube: as beacon on the host, which may add a cluster
// anywhere (this host's own address included) and change a critical one.

// Kube is what the Kubernetes proxy offers the socket.
type Kube interface {
	AllClusters() []kube.ClusterView
	Add(ctx context.Context, who sshgate.Actor, in kube.ClusterInput) (kube.ClusterView, error)
	Remove(ctx context.Context, who sshgate.Actor, name string) error
	Check(ctx context.Context, who sshgate.Actor, name string) (kube.CheckResult, error)
	Kubeconfig(who sshgate.Actor, name string, o kube.KubeconfigOptions) ([]byte, error)
}

// KubeconfigRequest asks for a kubeconfig of a cluster: its context's namespace, where kubectl reads
// the token from (none: a placeholder for it), the agent run its requests are for, and the CA bundle
// Beacon's own certificate chains to, when not a public one.
type KubeconfigRequest struct {
	Namespace string `json:"namespace,omitempty"`
	TokenFile string `json:"token_file,omitempty"`
	Run       string `json:"run,omitempty"`
	CA        string `json:"ca,omitempty"`
}

// KubeconfigResponse is a kubeconfig, as YAML.
type KubeconfigResponse struct {
	Kubeconfig string `json:"kubeconfig"`
}

// KubeHandler serves the clusters' routes under /v1/kube/, beside Handler. publicURL is Beacon's URL,
// for the kubeconfigs it writes.
func KubeHandler(k Kube, publicURL func() string) http.Handler {
	mux := http.NewServeMux()
	who := func(r *http.Request) sshgate.Actor { return sshgate.Actor{Name: cliActor(r), Via: "cli"} }
	decode := func(w http.ResponseWriter, r *http.Request, v any) bool {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v); err != nil {
			fail(w, http.StatusBadRequest, err)
			return false
		}
		return true
	}
	answer := func(w http.ResponseWriter, status int, v any, err error) {
		if err == nil {
			writeJSON(w, status, v)
			return
		}
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, kube.ErrNoCluster):
			code = http.StatusNotFound
		case errors.Is(err, kube.ErrExists), errors.Is(err, kube.ErrConflict):
			code = http.StatusConflict
		case errors.Is(err, kube.ErrUnavailable):
			code = http.StatusServiceUnavailable
		}
		fail(w, code, err)
	}
	mux.HandleFunc("GET /v1/kube/clusters", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, k.AllClusters())
	})
	mux.HandleFunc("POST /v1/kube/clusters", func(w http.ResponseWriter, r *http.Request) {
		var in kube.ClusterInput
		if !decode(w, r, &in) {
			return
		}
		v, err := k.Add(r.Context(), who(r), in)
		answer(w, http.StatusCreated, v, err)
	})
	mux.HandleFunc("DELETE /v1/kube/clusters/{name}", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]string{}, k.Remove(r.Context(), who(r), r.PathValue("name")))
	})
	mux.HandleFunc("POST /v1/kube/clusters/{name}/check", func(w http.ResponseWriter, r *http.Request) {
		v, err := k.Check(r.Context(), who(r), r.PathValue("name"))
		answer(w, http.StatusOK, v, err)
	})
	mux.HandleFunc("POST /v1/kube/clusters/{name}/kubeconfig", func(w http.ResponseWriter, r *http.Request) {
		var in KubeconfigRequest
		if !decode(w, r, &in) {
			return
		}
		b, err := k.Kubeconfig(who(r), r.PathValue("name"), kube.KubeconfigOptions{Base: publicURL(), Namespace: in.Namespace, TokenFile: in.TokenFile, Run: in.Run, CA: in.CA})
		answer(w, http.StatusOK, KubeconfigResponse{Kubeconfig: string(b)}, err)
	})
	return mux
}

// Clusters lists the Kubernetes clusters.
func (c *Client) Clusters(ctx context.Context) ([]kube.ClusterView, error) {
	var out []kube.ClusterView
	err := c.do(ctx, http.MethodGet, "/v1/kube/clusters", nil, &out)
	return out, err
}

// AddCluster adds a Kubernetes cluster.
func (c *Client) AddCluster(ctx context.Context, in kube.ClusterInput) (kube.ClusterView, error) {
	var out kube.ClusterView
	err := c.do(ctx, http.MethodPost, "/v1/kube/clusters", in, &out)
	return out, err
}

// RemoveCluster removes a Kubernetes cluster.
func (c *Client) RemoveCluster(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/v1/kube/clusters/"+urlQuery(name), nil, nil)
}

// CheckCluster checks that Beacon reaches a cluster with its credential.
func (c *Client) CheckCluster(ctx context.Context, name string) (kube.CheckResult, error) {
	var out kube.CheckResult
	err := c.do(ctx, http.MethodPost, "/v1/kube/clusters/"+urlQuery(name)+"/check", nil, &out)
	return out, err
}

// ClusterKubeconfig writes a kubeconfig of a cluster.
func (c *Client) ClusterKubeconfig(ctx context.Context, name string, in KubeconfigRequest) (string, error) {
	var out KubeconfigResponse
	err := c.do(ctx, http.MethodPost, "/v1/kube/clusters/"+urlQuery(name)+"/kubeconfig", in, &out)
	return out.Kubeconfig, err
}
