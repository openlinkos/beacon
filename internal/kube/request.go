package kube

import (
	"net/http"
	"net/url"
	"strings"
)

// Request is what one request to a cluster asks, as the Kubernetes API server's own request info reads
// it (k8s.io/apiserver's RequestInfoFactory): a resource request names its API group and version, the
// resource, perhaps a namespace, a name and a subresource, with the verb Kubernetes' authorisation would
// see (get, list, watch, create, update, patch, delete, deletecollection, proxy); any other path
// (/version, /api, /apis/apps/v1, /openapi/v3) is a non-resource request whose verb is the method's.
type Request struct {
	Path        string // under the cluster, from its first slash, without the query
	Verb        string
	Resource    bool // a resource request
	APIGroup    string
	APIVersion  string
	Kind        string // the resource, such as pods or deployments
	Subresource string
	Namespace   string
	Name        string
	Watch       bool // a watch: kubectl get -w, or a controller's
	Follow      bool // logs followed: kubectl logs -f
}

// Stream reports whether the answer streams for as long as the client keeps it open: a watch, or logs
// followed.
func (r Request) Stream() bool { return r.Watch || r.Follow }

// Pod reports whether the request is to a pod's exec, attach or portforward, which upgrade to a stream
// of their own.
func (r Request) Pod() bool {
	return r.Resource && r.APIGroup == "" && r.Kind == "pods" && r.Name != "" &&
		(r.Subresource == "exec" || r.Subresource == "attach" || r.Subresource == "portforward")
}

// Write reports whether the request changes something: create, update, patch, delete or
// deletecollection (on a resource), or a method that writes (on another path).
func (r Request) Write() bool {
	switch r.Verb {
	case "create", "update", "patch", "delete", "deletecollection":
		return true
	case "post", "put":
		return !r.Resource
	}
	return false
}

var (
	namespaceSubresources = map[string]bool{"status": true, "finalize": true}
	specialVerbs          = map[string]bool{"proxy": true, "watch": true}
)

// ParseRequest reads a request to a cluster: its method, its path under the cluster and its query.
func ParseRequest(method, path string, q url.Values) Request {
	r := Request{Path: path, Verb: strings.ToLower(method)}
	parts := splitPath(path)
	if len(parts) < 3 || (parts[0] != "api" && parts[0] != "apis") {
		return r // /version, /api/v1, /openapi/v2…: not a resource
	}
	prefix := parts[0]
	parts = parts[1:]
	if prefix == "apis" {
		if len(parts) < 3 {
			return r // /apis/apps/v1: discovery
		}
		r.APIGroup, parts = parts[0], parts[1:]
	}
	r.Resource = true
	r.APIVersion, parts = parts[0], parts[1:]
	if specialVerbs[parts[0]] {
		if len(parts) < 2 {
			r.Resource = false
			return r
		}
		r.Verb, parts = parts[0], parts[1:]
		r.Watch = r.Verb == "watch"
	} else {
		switch method {
		case http.MethodPost:
			r.Verb = "create"
		case http.MethodGet, http.MethodHead:
			r.Verb = "get"
		case http.MethodPut:
			r.Verb = "update"
		case http.MethodPatch:
			r.Verb = "patch"
		case http.MethodDelete:
			r.Verb = "delete"
		default:
			r.Verb = ""
		}
	}
	if parts[0] == "namespaces" {
		if len(parts) > 1 {
			r.Namespace = parts[1]
			if len(parts) > 2 && !namespaceSubresources[parts[2]] {
				parts = parts[2:]
			}
		}
	}
	switch {
	case len(parts) >= 3 && r.Verb != "proxy":
		r.Subresource = parts[2]
		fallthrough
	case len(parts) >= 2:
		r.Name = parts[1]
		fallthrough
	case len(parts) >= 1:
		r.Kind = parts[0]
	}
	watch := q.Get("watch") == "true" || q.Get("watch") == "1"
	if r.Name == "" && r.Verb == "get" {
		r.Verb = "list"
		if watch {
			r.Verb = "watch"
		}
	}
	if r.Name == "" && r.Verb == "delete" {
		r.Verb = "deletecollection"
	}
	r.Watch = r.Watch || watch && (r.Verb == "watch" || r.Verb == "get")
	r.Follow = r.Subresource == "log" && (q.Get("follow") == "true" || q.Get("follow") == "1")
	return r
}

// splitPath splits a path into its parts, without empty ones at either end.
func splitPath(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

// Words says the request in a line, for the audit log's detail: "list pods in default", "get
// deployments.apps web in shop", "create pods/exec web-1 in default", "get /version".
func (r Request) Words() string {
	if !r.Resource {
		return r.Verb + " " + r.Path
	}
	what := r.Kind
	if r.APIGroup != "" {
		what += "." + r.APIGroup
	}
	if r.Subresource != "" {
		what += "/" + r.Subresource
	}
	out := r.Verb + " " + what
	if r.Name != "" {
		out += " " + r.Name
	}
	if r.Namespace != "" && (r.Kind != "namespaces" || r.Name != r.Namespace) {
		out += " in " + r.Namespace
	}
	return out
}
