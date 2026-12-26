package api

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// A call is a request to the API made inside Beacon, for whoever sent another one: MCP's call_api, and a
// call an agent prepared whose values a person filled in (inputs.go). It goes through the routes' own guards
// and handlers, so that scopes, ceilings, the audit entry and the chat's echo are the route's, written once.

const prefix = "/api/v1/"

// CallMethods are the methods the API's operations have.
var CallMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// Call is one request. Whose it is: the bearer credential From came with or, where that is not at hand, As.
// Neither gives a console session, so that what is a person's alone stays theirs.
type Call struct {
	Method string
	Path   string // from /api/v1/, as a client would write it: its segments escaped, with a query or none
	Query  url.Values
	Body   []byte // JSON; nil: none

	From *http.Request // the request this one is made for: its credential, its client's address and language
	// As is an agent or a token to act as, in place of From's credential: as the store resolved it just now
	// from the exact credential that asked (store.FillInput). What checks a credential in its own transaction,
	// as the vault does, checks that one again, and refuses a principal that came without any.
	As *store.Principal

	Via         string // the way it came, as the audit log names it
	Run, Reason string // the agent run it is part of, and why
}

// Answer is what the route answered.
type Answer struct {
	Status int
	Header http.Header
	Body   []byte
}

// maxAnswer bounds what an answer may hold in memory: the lists the API answers stay far below it, and a
// file is not read this way.
const maxAnswer = 16 << 20

var (
	// ErrNoOperation says that a call names no operation of the API.
	ErrNoOperation = errors.New("no such operation")
	// ErrAnswerTooLarge says that the route answered more than a call holds. What it did is done, and the
	// answer has its status.
	ErrAnswerTooLarge = errors.New("the answer is larger than 16 MiB")
)

// calling is what a request made by Call carries beside its headers.
type calling struct {
	via string
	as  *store.Principal
}

type callingKey struct{}

func callOf(r *http.Request) (calling, bool) {
	c, ok := r.Context().Value(callingKey{}).(calling)
	return c, ok
}

// Call makes a request to the API and answers what its route did, whatever the status; an error is for a
// call that names no route (ErrNoOperation) or no one to act as, or an answer that is too large.
func (s *Server) Call(ctx context.Context, c Call) (Answer, error) {
	r, err := s.callRequest(ctx, c)
	if err != nil {
		return Answer{}, err
	}
	if _, err := s.pattern(r); err != nil {
		return Answer{}, err
	}
	w := &answerWriter{header: http.Header{}}
	s.serveCall(w, r)
	a := Answer{Status: cmp.Or(w.status, http.StatusOK)}
	if w.over {
		return a, ErrAnswerTooLarge
	}
	a.Header, a.Body = w.header, w.body.Bytes()
	return a, nil
}

// callRequest is the request a call makes. Of the one it is made for it takes the credential and what
// tells who the client is; a cookie, an origin or an upgrade never comes along.
func (s *Server) callRequest(ctx context.Context, c Call) (*http.Request, error) {
	u, err := callURL(c.Path, c.Query)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(CallMethods, c.Method) {
		return nil, fmt.Errorf("%w: a method is %s", ErrNoOperation, strings.Join(CallMethods, ", "))
	}
	if c.As != nil && (c.As.Person() || c.As.Agent == "" && c.As.Token == "") { // a person acts with their own session
		return nil, errors.New("a call is made as an agent or a token")
	}
	in := calling{via: c.Via, as: c.As}
	// What the context says of a console session or an extension is another request's.
	ctx = context.WithValue(context.WithValue(ctx, sessionKey{}, nil), deviceKey{}, nil)
	r, err := http.NewRequestWithContext(context.WithValue(ctx, callingKey{}, in), c.Method, "/", bytes.NewReader(c.Body))
	if err != nil {
		return nil, errors.New("the request cannot be made")
	}
	r.URL = u
	if c.From != nil {
		r.Host, r.RemoteAddr = c.From.Host, c.From.RemoteAddr
		for _, h := range []string{"X-Forwarded-For", "User-Agent", "Accept-Language"} {
			if v := c.From.Header.Values(h); len(v) > 0 {
				r.Header[h] = slices.Clone(v)
			}
		}
		if c.As == nil {
			r.Header.Set("Authorization", c.From.Header.Get("Authorization"))
		}
	}
	if c.Method != http.MethodGet {
		r.Header.Set("Content-Type", "application/json")
	}
	for h, v := range map[string]string{store.RunHeader: c.Run, store.ReasonHeader: c.Reason} {
		if v != "" {
			r.Header.Set(h, v)
		}
	}
	return r, nil
}

// callURL is the address of a path of the API, refusing what is outside it. Its errors do not repeat the
// path, which may hold what its sender would not have in a log.
func callURL(path string, query url.Values) (*url.URL, error) {
	outside := fmt.Errorf("%w: a path starts with %s and is written without a server", ErrNoOperation, prefix)
	if !strings.HasPrefix(path, prefix) {
		return nil, outside
	}
	u, err := url.Parse(path)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil || u.Fragment != "" || !strings.HasPrefix(u.Path, prefix) {
		return nil, outside
	}
	for segment := range strings.SplitSeq(strings.TrimPrefix(u.EscapedPath(), prefix), "/") {
		plain, err := url.PathUnescape(segment)
		if err != nil || plain == "" || slices.ContainsFunc(strings.FieldsFunc(plain, func(r rune) bool { return r == '/' || r == '\\' }),
			func(part string) bool { return part == "." || part == ".." }) {
			return nil, fmt.Errorf("%w: a path has no empty, . or .. segments", ErrNoOperation)
		}
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, fmt.Errorf("%w: the path's query cannot be read", ErrNoOperation)
	}
	for k, v := range query {
		q[k] = v
	}
	return &url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: q.Encode()}, nil
}

// Address is where a client sends a request for a path of the API itself: at the public address, or as r
// reached Beacon where none is set.
func (s *Server) Address(r *http.Request, path string, query url.Values) (string, error) {
	u, err := callURL(path, query)
	if err != nil {
		return "", err
	}
	base := ""
	if s.Settings != nil {
		if cfg, _ := s.Settings.Current(); cfg != nil {
			base = strings.TrimSuffix(cfg.PublicURL, "/")
		}
	}
	if base == "" && r != nil {
		base = "http://" + r.Host
		if r.TLS != nil {
			base = "https://" + r.Host
		}
	}
	return base + u.String(), nil
}

// inner has the API's routes and nothing else, for calls: what other packages serve under /api/v1 (the
// gateway's machine routes) and the pages are not on it.
func (s *Server) inner() *http.ServeMux {
	s.innerOnce.Do(func() {
		s.innerMux = http.NewServeMux()
		s.routes(s.innerMux)
	})
	return s.innerMux
}

// pattern is the route a request goes to, as it was registered.
func (s *Server) pattern(r *http.Request) (string, error) {
	if _, p := s.inner().Handler(r); p != "" {
		return p, nil
	}
	var takes []string
	other := r.Clone(r.Context())
	for _, m := range CallMethods {
		other.Method = m
		if _, p := s.inner().Handler(other); p != "" {
			takes = append(takes, m)
		}
	}
	if len(takes) > 0 {
		return "", fmt.Errorf("%w: this path takes %s", ErrNoOperation, strings.Join(takes, ", "))
	}
	return "", fmt.Errorf("%w: the API has no such path here", ErrNoOperation)
}

// serveCall serves a call's request. A handler that panics ends the call, not the process: outside an
// HTTP server nothing else catches it.
func (s *Server) serveCall(w *answerWriter, r *http.Request) {
	defer func() {
		if v := recover(); v != nil {
			if s.Log != nil {
				s.Log.Error("api call panicked", "route", r.Pattern, "panic", v, "stack", string(debug.Stack()))
			}
			*w = answerWriter{header: http.Header{}}
			writeError(w, http.StatusInternalServerError, "upstream", "the operation failed; see Beacon's log")
		}
	}()
	s.inner().ServeHTTP(w, r)
}

// answerWriter keeps an answer in memory, up to maxAnswer.
type answerWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
	over   bool
}

func (w *answerWriter) Header() http.Header { return w.header }

func (w *answerWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *answerWriter) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.over = w.over || w.body.Len()+len(b) > maxAnswer; w.over {
		return 0, ErrAnswerTooLarge
	}
	return w.body.Write(b)
}
