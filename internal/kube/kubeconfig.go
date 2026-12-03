package kube

import (
	"encoding/base64"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Kubeconfigs: Beacon reads one a person imports, to take one context's cluster and user, and writes one
// that points kubectl at Beacon.

// kubeconfig is the part of a kubeconfig file Beacon reads.
type kubeconfig struct {
	CurrentContext string `yaml:"current-context"`
	Clusters       []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server        string `yaml:"server"`
			CAData        string `yaml:"certificate-authority-data"`
			CAFile        string `yaml:"certificate-authority"`
			Insecure      bool   `yaml:"insecure-skip-tls-verify"`
			TLSServerName string `yaml:"tls-server-name"`
			ProxyURL      string `yaml:"proxy-url"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Token        string         `yaml:"token"`
			TokenFile    string         `yaml:"tokenFile"`
			CertData     string         `yaml:"client-certificate-data"`
			KeyData      string         `yaml:"client-key-data"`
			CertFile     string         `yaml:"client-certificate"`
			KeyFile      string         `yaml:"client-key"`
			Username     string         `yaml:"username"`
			Password     string         `yaml:"password"`
			As           string         `yaml:"as"`
			AsGroups     []string       `yaml:"as-groups"`
			Exec         map[string]any `yaml:"exec"`
			AuthProvider map[string]any `yaml:"auth-provider"`
		} `yaml:"user"`
	} `yaml:"users"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster   string `yaml:"cluster"`
			User      string `yaml:"user"`
			Namespace string `yaml:"namespace"`
		} `yaml:"context"`
	} `yaml:"contexts"`
}

// Imported is what Beacon takes from a kubeconfig: one context's cluster (its server and how to trust
// it) and its user's credential.
type Imported struct {
	Context       string
	Server        string
	CA            string
	Insecure      bool
	TLSServerName string
	cred          credential
}

// flatten is the command that writes a kubeconfig with its files embedded, which Beacon can import.
const flatten = "kubectl config view --raw --flatten --minify --context NAME"

// ImportKubeconfig reads a kubeconfig and takes the cluster and user of its context name (none: its
// current context). A user that gets its credential from a plugin (exec or auth-provider), or from a
// file, is refused with what to do instead: Beacon keeps a credential itself, runs nothing and reads
// no file.
func ImportKubeconfig(raw []byte, name string) (Imported, error) {
	if len(raw) > 1<<20 {
		return Imported{}, fmt.Errorf("%w: a kubeconfig is at most 1 MiB", ErrBadInput)
	}
	var kc kubeconfig
	if err := yaml.Unmarshal(raw, &kc); err != nil {
		return Imported{}, fmt.Errorf("%w: the kubeconfig is not YAML Beacon can read", ErrBadInput)
	}
	if name == "" {
		name = kc.CurrentContext
	}
	if name == "" {
		return Imported{}, fmt.Errorf("%w: the kubeconfig has no current context; name one", ErrBadInput)
	}
	var clusterName, userName string
	found := false
	for _, c := range kc.Contexts {
		if c.Name == name {
			clusterName, userName, found = c.Context.Cluster, c.Context.User, true
		}
	}
	if !found {
		return Imported{}, fmt.Errorf("%w: the kubeconfig has no context %q", ErrBadInput, name)
	}
	out := Imported{Context: name}
	found = false
	for _, c := range kc.Clusters {
		if c.Name != clusterName {
			continue
		}
		found = true
		cl := c.Cluster
		switch {
		case cl.CAFile != "":
			return Imported{}, fmt.Errorf("%w: cluster %q names its CA by a file (%s); embed it with %s", ErrBadInput, clusterName, cl.CAFile, flatten)
		case cl.ProxyURL != "":
			return Imported{}, fmt.Errorf("%w: cluster %q is reached through a proxy (%s), which Beacon does not use", ErrBadInput, clusterName, cl.ProxyURL)
		}
		out.Server, out.Insecure, out.TLSServerName = cl.Server, cl.Insecure, cl.TLSServerName
		if cl.CAData != "" {
			ca, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cl.CAData))
			if err != nil {
				return Imported{}, fmt.Errorf("%w: cluster %q: certificate-authority-data is not base64", ErrBadInput, clusterName)
			}
			out.CA = strings.TrimSpace(string(ca))
		}
	}
	if !found {
		return Imported{}, fmt.Errorf("%w: context %q names cluster %q, which the kubeconfig does not have", ErrBadInput, name, clusterName)
	}
	found = false
	for _, u := range kc.Users {
		if u.Name != userName {
			continue
		}
		found = true
		us := u.User
		switch {
		case len(us.Exec) > 0:
			cmd, _ := us.Exec["command"].(string)
			return Imported{}, fmt.Errorf("%w: user %q runs an exec plugin (%s) to get its credential; Beacon keeps a credential itself and runs nothing: give a token (a ServiceAccount's, say) or a client certificate and key instead", ErrPlugin, userName, cmd)
		case len(us.AuthProvider) > 0:
			provider, _ := us.AuthProvider["name"].(string)
			return Imported{}, fmt.Errorf("%w: user %q gets its credential from the auth-provider plugin %q; Beacon keeps a credential itself and runs nothing: give a token (a ServiceAccount's, say) or a client certificate and key instead", ErrPlugin, userName, provider)
		case us.TokenFile != "" || us.CertFile != "" || us.KeyFile != "":
			return Imported{}, fmt.Errorf("%w: user %q names its credential by a file; embed it with %s", ErrBadInput, userName, flatten)
		case us.Username != "" || us.Password != "":
			return Imported{}, fmt.Errorf("%w: user %q signs in with a password, which Beacon does not keep for a cluster; give a token or a client certificate and key", ErrBadInput, userName)
		case us.As != "" || len(us.AsGroups) > 0:
			return Imported{}, fmt.Errorf("%w: user %q impersonates another; Beacon impersonates who acts itself when the cluster's impersonate option is on", ErrBadInput, userName)
		}
		cert, key := "", ""
		if us.CertData != "" || us.KeyData != "" {
			c, err1 := base64.StdEncoding.DecodeString(strings.TrimSpace(us.CertData))
			k, err2 := base64.StdEncoding.DecodeString(strings.TrimSpace(us.KeyData))
			if err1 != nil || err2 != nil {
				return Imported{}, fmt.Errorf("%w: user %q: client-certificate-data and client-key-data are base64", ErrBadInput, userName)
			}
			cert, key = string(c), string(k)
		}
		cred, given, err := credentialOf(us.Token, cert, key)
		if err != nil {
			return Imported{}, err
		}
		if !given {
			return Imported{}, fmt.Errorf("%w: user %q has no token and no client certificate", ErrBadInput, userName)
		}
		out.cred = cred
	}
	if !found {
		return Imported{}, fmt.Errorf("%w: context %q names user %q, which the kubeconfig does not have", ErrBadInput, name, userName)
	}
	return out, nil
}

// TokenPlaceholder stands in a kubeconfig Beacon writes where the caller's own Beacon token goes: an
// agent's token is never shown again once made, so Beacon cannot write it in.
const TokenPlaceholder = "REPLACE-WITH-YOUR-BEACON-TOKEN"

// KubeconfigInput is a kubeconfig for cluster Cluster through Beacon at Server (Beacon's URL for it,
// ProxyURL). Its user takes Token, or the token in TokenFile, or else TokenPlaceholder; Namespace is its
// context's namespace; CA is the PEM bundle Beacon's own certificate chains to, when not a public one.
type KubeconfigInput struct {
	Cluster, Server, Namespace string
	Token, TokenFile           string
	CA                         string
	Expires                    string // when Token expires, said in a comment
}

// WriteKubeconfig writes a kubeconfig for in, as YAML.
func WriteKubeconfig(in KubeconfigInput) ([]byte, error) {
	name := "beacon-" + in.Cluster
	cluster := map[string]any{"server": in.Server}
	if in.CA != "" {
		cluster["certificate-authority-data"] = base64.StdEncoding.EncodeToString([]byte(in.CA))
	}
	user := map[string]any{}
	var head []string
	switch {
	case in.Token != "":
		user["token"] = in.Token
		if in.Expires != "" {
			head = append(head, "# The token in it is yours, for this cluster only, until "+in.Expires+". Keep it as you keep a password.")
		}
	case in.TokenFile != "":
		user["tokenFile"] = in.TokenFile
		head = append(head, "# kubectl reads your Beacon token from "+in.TokenFile+".")
	default:
		user["token"] = TokenPlaceholder
		head = append(head, "# Put your Beacon token (lbt_...) in place of "+TokenPlaceholder+", or run:",
			"#   kubectl --kubeconfig THIS_FILE config set-credentials "+name+" --token=\"$BEACON_TOKEN\"")
	}
	context := map[string]any{"cluster": name, "user": name}
	if in.Namespace != "" {
		context["namespace"] = in.Namespace
	}
	doc := map[string]any{
		"apiVersion":      "v1",
		"kind":            "Config",
		"clusters":        []any{map[string]any{"name": name, "cluster": cluster}},
		"users":           []any{map[string]any{"name": name, "user": user}},
		"contexts":        []any{map[string]any{"name": name, "context": context}},
		"current-context": name,
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	out := "# kubectl reaches Kubernetes cluster " + in.Cluster + " through Beacon, which keeps the cluster's credential\n" +
		"# and records every request. Exec and attach need kubectl 1.30 or later.\n"
	for _, h := range head {
		out += h + "\n"
	}
	return append([]byte(out), b...), nil
}
