package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// CheckResult is what checking a cluster found: whether its API server answered (Reachable), whether it
// took the credential Beacon keeps (Authenticated), its version, and the user it knows the credential
// as, when it says (a SelfSubjectReview). Problem says what went wrong, if anything.
type CheckResult struct {
	Cluster       string `json:"cluster"`
	Reachable     bool   `json:"reachable"`
	Authenticated bool   `json:"authenticated"`
	Version       string `json:"version,omitempty"`
	User          string `json:"user,omitempty"`
	Problem       string `json:"problem,omitempty"`
	Ms            int64  `json:"duration_ms"`
}

// mayUseOrManage checks that who may check cluster c or have a kubeconfig of it: beacon on the host, whoever
// may use it, or whoever may manage clusters.
func (s *Service) mayUseOrManage(who sshgate.Actor, c store.Cluster) (store.Principal, error) {
	if cli(who) {
		return store.Principal{}, nil
	}
	p, ok := s.principal(who)
	if !ok {
		return store.Principal{}, fmt.Errorf("%w: the credential is no longer valid", ErrForbidden)
	}
	if p.UsesCluster(c) || manager(p) || p.Owner() {
		return p, nil
	}
	return store.Principal{}, fmt.Errorf("%w called %q", ErrNoCluster, c.Name)
}

// Check asks cluster name for its version (/version) and whether it takes the credential Beacon keeps
// (/api, and who it is with a SelfSubjectReview), and reports what it found. The check is audited.
func (s *Service) Check(ctx context.Context, who sshgate.Actor, name string) (CheckResult, error) {
	c, ok := s.d.Store.Cluster(name)
	if !ok {
		return CheckResult{}, fmt.Errorf("%w called %q", ErrNoCluster, name)
	}
	if _, err := s.mayUseOrManage(who, c); err != nil {
		return CheckResult{}, err
	}
	return s.check(ctx, who, c), nil
}

// check is Check for whoever may have it.
func (s *Service) check(ctx context.Context, who sshgate.Actor, c store.Cluster) (res CheckResult) {
	start := s.now()
	res.Cluster = c.Name
	defer func() {
		res.Ms = s.now().Sub(start).Milliseconds()
		detail := fmt.Sprintf("reachable %t, authenticated %t", res.Reachable, res.Authenticated)
		if res.Version != "" {
			detail += ", " + res.Version
		}
		if res.Problem != "" {
			detail += ": " + res.Problem
		}
		_ = s.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "cluster_check", Target: store.ClusterTarget(c.Name), Detail: clip(detail, 500)})
	}()
	cc, err := s.connFor(c)
	if err != nil {
		res.Problem = err.Error()
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	call := func(method, path string, body []byte) (int, []byte, error) {
		var rd io.Reader = http.NoBody
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, cc.target(path, "").String(), rd)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if cc.token != "" {
			req.Header.Set("Authorization", "Bearer "+cc.token)
		}
		resp, err := cc.transport.RoundTrip(req)
		if err != nil {
			return 0, nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, b, nil
	}
	code, b, err := call(http.MethodGet, "/version", nil)
	if err != nil {
		res.Problem = clip(errorText(err), 300)
		return res
	}
	res.Reachable = true
	var v struct {
		GitVersion string `json:"gitVersion"`
	}
	if code == http.StatusOK && json.Unmarshal(b, &v) == nil {
		res.Version = v.GitVersion
	}
	code, _, err = call(http.MethodGet, "/api", nil)
	switch {
	case err != nil:
		res.Problem = clip(errorText(err), 300)
		return res
	case code == http.StatusUnauthorized:
		res.Problem = "the cluster does not take the credential Beacon keeps (401): give it a valid one"
		return res
	case code == http.StatusOK || code == http.StatusForbidden:
		res.Authenticated = true // 403: it knows the credential, which may not read discovery
	default:
		res.Problem = fmt.Sprintf("the cluster answered /api with %d", code)
		return res
	}
	review := []byte(`{"apiVersion":"authentication.k8s.io/v1","kind":"SelfSubjectReview"}`)
	if code, b, err := call(http.MethodPost, "/apis/authentication.k8s.io/v1/selfsubjectreviews", review); err == nil && code == http.StatusCreated {
		var r struct {
			Status struct {
				UserInfo struct {
					Username string `json:"username"`
				} `json:"userInfo"`
			} `json:"status"`
		}
		if json.Unmarshal(b, &r) == nil {
			res.User = r.Status.UserInfo.Username
		}
	}
	return res
}

// KubeconfigOptions shape a kubeconfig: Base is Beacon's URL (its public URL, else as the caller
// reached it); Namespace its context's namespace; TokenFile where kubectl reads the token from; Run the
// agent run its requests are for (ALERT/DELIVERY); CA the PEM bundle Beacon's own certificate chains to,
// when not a public one. Issue, for a person, issues them a credential for kubectl (with Info, where
// they asked from) and writes it in; Beacon writes no other credential in (an agent's token is never
// shown again once made), but a placeholder or TokenFile.
type KubeconfigOptions struct {
	Base, Namespace, TokenFile, Run, CA string
	Issue                               bool
	Info                                store.SessionInfo
}

// Kubeconfig writes a kubeconfig of cluster name for who, who must be able to use it (or manage
// clusters, or be beacon on the host); issuing a person's credential needs them to use it.
func (s *Service) Kubeconfig(who sshgate.Actor, name string, o KubeconfigOptions) ([]byte, error) {
	c, ok := s.d.Store.Cluster(name)
	if !ok {
		return nil, fmt.Errorf("%w called %q", ErrNoCluster, name)
	}
	p, err := s.mayUseOrManage(who, c)
	if err != nil {
		return nil, err
	}
	if o.Base == "" {
		return nil, fmt.Errorf("%w: Beacon's public URL is not set (System settings › General), so the kubeconfig cannot say where Beacon is", ErrUnavailable)
	}
	if o.Run != "" && !validRun(o.Run) {
		return nil, fmt.Errorf("%w: run is ALERT/DELIVERY, the ids of the agent run", ErrBadInput)
	}
	if o.Namespace != "" && !store.ClusterName.MatchString(o.Namespace) {
		return nil, fmt.Errorf("%w: %q is not a namespace's name", ErrBadInput, o.Namespace)
	}
	if strings.ContainsAny(o.TokenFile, "\r\n") {
		return nil, fmt.Errorf("%w: token_file is a path", ErrBadInput)
	}
	if err := checkCA(o.CA); err != nil {
		return nil, err
	}
	server := ProxyURL(o.Base, name)
	if o.Run != "" {
		server += "/run/" + o.Run
	}
	in := KubeconfigInput{Cluster: name, Server: server, Namespace: o.Namespace, TokenFile: o.TokenFile, CA: o.CA}
	if o.Issue {
		if err := p.PersonOnly(); err != nil { // an agent's kubectl has its own token
			return nil, fmt.Errorf("%w: %w", ErrForbidden, err)
		}
		if !p.UsesCluster(c) {
			return nil, fmt.Errorf("%w: a credential for kubectl is issued to a person who may use the cluster", ErrForbidden)
		}
		a, ok := s.d.Store.Account(p.User)
		if !ok {
			return nil, fmt.Errorf("%w: no account %s", ErrForbidden, p.User)
		}
		secret, cs, err := s.d.Store.CreateKubeCredential(a, name, store.KubeCredentialLifetime, o.Info)
		if err != nil {
			return nil, err
		}
		in.Token, in.TokenFile, in.Expires = secret, "", cs.Expires.Format(time.RFC3339)
		_ = s.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "kube_credential_issue", Target: store.ClusterTarget(name),
			Detail: "a credential for kubectl " + cs.ID() + ", until " + in.Expires})
	}
	return WriteKubeconfig(in)
}
