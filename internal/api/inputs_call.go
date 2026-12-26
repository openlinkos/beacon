package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// A call of this API made inside Beacon as a principal, through the same route, guard and handler as a
// request with that principal's credential. Input requests alone use it (inputs.go).

// guarded is a route behind withPrincipal: the one kind such a call may go to. A route of a person's console
// session, a public one and a WebSocket are none.
type guarded struct {
	scope string // as withPrincipal takes it
	http.HandlerFunc
}

type calledKey struct{}

// calledAs is the principal a call inside Beacon is made as; false for a request from outside, which cannot
// set it.
func calledAs(r *http.Request) (store.Principal, bool) {
	p, ok := r.Context().Value(calledKey{}).(store.Principal)
	return p, ok
}

// holds reports whether p may use scope, or one of the scopes in "a|b"; anyone may use "".
func holds(p store.Principal, scope string) bool {
	return scope == "" || slices.ContainsFunc(strings.Split(scope, "|"), p.Has)
}

// onMachines are the routes that run something on a machine, a cluster or a database, or put a file there.
// What was run and written is on record, with the values: such a call takes none from a person.
var onMachines = map[string]bool{
	"POST /api/v1/machines/{name}/run":                                            true,
	"POST /api/v1/machines/{name}/search":                                         true,
	"POST /api/v1/machines/{name}/files":                                          true,
	"PUT /api/v1/machines/{name}/files/content":                                   true,
	"PUT /api/v1/machines/{name}/files/text":                                      true,
	"PATCH /api/v1/machines/{name}/files/text":                                    true,
	"POST /api/v1/jobs":                                                           true,
	"POST /api/v1/jobs/files":                                                     true,
	"POST /api/v1/job-schedules":                                                  true,
	"PATCH /api/v1/job-schedules/{id}":                                            true,
	"POST /api/v1/job-schedules/{id}/run":                                         true,
	"POST /api/v1/alerts/{id}/jobs":                                               true,
	"POST /api/v1/databases/{name}/run":                                           true,
	"PUT /api/v1/kubernetes/clusters/{name}/pods/{namespace}/{pod}/files/content": true,
}

// Why a call cannot be prepared; the messages are the answer.
var (
	errCallMethod   = errors.New("method is POST, PUT or PATCH: a value goes into a JSON body")
	errCallPath     = errors.New("path is a path of this API under /api/v1/, percent-encoded, without a host, a fragment or dot segments")
	errCallRoute    = errors.New("this API has no such route that an agent or a token calls with JSON; GET /api/v1/openapi.yaml lists them")
	errCallInputs   = errors.New("an input request cannot ask for, fill in or decline another")
	errCallMachines = errors.New("a command, a statement or a file cannot take a value this way: what is run or written on a machine is recorded with it")
)

// callRoute is the route method and target reach, with its pattern.
func (s *Server) callRoute(method, target string) (guarded, string, error) {
	if method != http.MethodPost && method != http.MethodPut && method != http.MethodPatch {
		return guarded{}, "", errCallMethod
	}
	if !strings.HasPrefix(target, "/api/v1/") || len(target) > 1000 || strings.ContainsAny(target, `\#`) ||
		strings.ContainsFunc(target, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return guarded{}, "", errCallPath
	}
	u, err := url.ParseRequestURI(target)
	if err != nil || u.Host != "" || u.Scheme != "" || u.RawPath != "" || path.Clean(u.Path) != u.Path || !plainText(u.Path) {
		return guarded{}, "", errCallPath
	}
	if q, err := url.QueryUnescape(u.RawQuery); err != nil || !plainText(q) {
		return guarded{}, "", errCallPath
	}
	if s.mux == nil {
		return guarded{}, "", errCallRoute
	}
	h, pattern := s.mux.Handler(&http.Request{Method: method, URL: u, Header: http.Header{}})
	g, ok := h.(guarded)
	_, route, _ := strings.Cut(pattern, " ")
	switch {
	case route == "/api/v1/inputs", strings.HasPrefix(route, "/api/v1/inputs/"):
		return guarded{}, "", errCallInputs
	case !ok, !strings.HasPrefix(route, "/api/v1/"):
		return guarded{}, "", errCallRoute
	case onMachines[pattern]:
		return guarded{}, "", errCallMachines
	}
	return g, pattern, nil
}

// plainText reports whether s holds nothing a reader would not see.
func plainText(s string) bool { return store.CleanText(s, len(s)+1, true) == strings.TrimSpace(s) }

// callTime is how long a call may take: within what the server gives an answer, of the person who waits.
const callTime = 100 * time.Second

// callAnswer is the most of an answer that is read.
const callAnswer = 256 << 10

// callAs makes the call as p, whatever the request it is made for came with: neither its session, its
// headers nor its context goes along. An answer that is too long is dropped whole (cut).
func (s *Server) callAs(p store.Principal, method, target string, body []byte, run, reason string, m secrets.Mask) (status int, answer []byte, cut bool) {
	ctx, cancel := context.WithTimeout(secrets.WithMask(context.Background(), m), callTime)
	defer cancel()
	r, err := http.NewRequestWithContext(context.WithValue(ctx, calledKey{}, p), method, target, bytes.NewReader(body))
	if err != nil {
		return http.StatusBadRequest, nil, false
	}
	r.RequestURI = target
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	if run != "" {
		r.Header.Set(store.RunHeader, run)
	}
	if reason != "" {
		r.Header.Set(store.ReasonHeader, reason)
	}
	w := &heldAnswer{header: http.Header{}}
	s.mux.ServeHTTP(w, r)
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.cut {
		return w.status, nil, true
	}
	return w.status, w.body.Bytes(), false
}

// heldAnswer keeps an answer instead of sending it.
type heldAnswer struct {
	header http.Header
	status int
	body   bytes.Buffer
	cut    bool
}

func (w *heldAnswer) Header() http.Header { return w.header }

func (w *heldAnswer) WriteHeader(status int) {
	if w.status == 0 && status >= 200 {
		w.status = status
	}
}

func (w *heldAnswer) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.body.Len()+len(b) > callAnswer {
		w.cut = true
	}
	if !w.cut {
		w.body.Write(b)
	}
	return len(b), nil
}

// operations are the summaries of the API's description, by method and path.
var operations = sync.OnceValue(func() map[string]string {
	var doc struct {
		Paths map[string]map[string]struct {
			Summary string `yaml:"summary"`
		} `yaml:"paths"`
	}
	out := map[string]string{}
	if yaml.Unmarshal(openAPI, &doc) != nil {
		return out
	}
	for p, ops := range doc.Paths {
		for method, op := range ops {
			out[strings.ToUpper(method)+" /api/v1"+p] = op.Summary
		}
	}
	return out
})
