package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// Input requests: an agent prepares a call of this API with blanks in its body, {"$input": "NAME"} where a
// value goes that it should not see, and a person fills them in. Beacon then makes the call as the agent
// (call.go), once, and the agent reads its answer without the values. It is no approval: the person
// gives values, not leave, and lends no right of theirs, so the call does what the agent could do.
//
// An agent chooses where the values go, and may choose a place it can read them from later. So the person is
// shown every place of each value, as Beacon read it from the body, beside the agent's own words.

func init() {
	Routes = append(Routes, "GET /api/v1/inputs", "POST /api/v1/inputs", "GET /api/v1/inputs/{id}",
		"POST /api/v1/inputs/{id}/fill", "POST /api/v1/inputs/{id}/decline")
}

func (s *Server) registerInputs(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/inputs", s.withPrincipal("", s.listInputs))
	mux.Handle("POST /api/v1/inputs", s.withPrincipal("", s.askInput))
	mux.Handle("GET /api/v1/inputs/{id}", s.withPrincipal("", s.getInput))
	mux.Handle("POST /api/v1/inputs/{id}/fill", s.withPrincipal("", s.fillInput))
	mux.Handle("POST /api/v1/inputs/{id}/decline", s.withPrincipal("", s.declineInput))
}

// The most of an input request, and of its call: how long that may take, within what the server gives an
// answer, of the person who waits, and how much of its answer is kept.
const (
	inputCallTime  = 100 * time.Second
	maxInputAnswer = 256 << 10

	maxInputs     = 10
	maxInputLabel = 80
	maxInputHint  = 200
	maxInputBody  = 48 << 10
	maxInputValue = 16 << 10
)

// InputAsk is a call that waits for values, as an agent or a token asks for it.
type InputAsk struct {
	Method string         `json:"method" jsonschema:"POST, PUT or PATCH"`
	Path   string         `json:"path" jsonschema:"the route's path under /api/v1/, percent-encoded"`
	Body   map[string]any `json:"body" jsonschema:"the JSON body, with {\"$input\": \"NAME\"} in place of each value to be filled in"`
	Inputs []InputAskFor  `json:"inputs" jsonschema:"the values to be filled in, at most 10"`
	Reason string         `json:"reason" jsonschema:"why, in one line the person reads"`
	To     string         `json:"to,omitempty" jsonschema:"the username of the person to ask; your owner by default"`
}

// InputAskFor is one value asked for. It is a secret unless it says otherwise.
type InputAskFor struct {
	Name      string `json:"name" jsonschema:"letters, digits, dashes and underscores, as the body names it"`
	Label     string `json:"label" jsonschema:"what it is, as the person reads it above the field"`
	Hint      string `json:"hint,omitempty" jsonschema:"where to find it, or its format"`
	Secret    *bool  `json:"secret,omitempty" jsonschema:"false shows the value as it is typed; true by default"`
	Multiline bool   `json:"multiline,omitempty" jsonschema:"true for a value of several lines, such as a private key"`
}

// InputView is an input request as whoever may read it does. Answer is for who asked alone.
type InputView struct {
	ID         string          `json:"id"`
	URL        string          `json:"url"`
	State      string          `json:"state"`
	Asker      string          `json:"asker"`
	Agent      string          `json:"agent,omitempty"`
	To         string          `json:"to,omitempty"`
	Method     string          `json:"method"`
	Path       string          `json:"path"`
	Summary    string          `json:"summary,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
	Inputs     []InputFor      `json:"inputs"`
	Reason     string          `json:"reason"`
	Run        string          `json:"run,omitempty"`
	Created    time.Time       `json:"created"`
	Expires    time.Time       `json:"expires"`
	AnsweredBy string          `json:"answered_by,omitempty"`
	AnsweredAt time.Time       `json:"answered_at,omitzero"`
	Note       string          `json:"note,omitempty"`
	Status     int             `json:"status,omitempty"`
	Error      string          `json:"error,omitempty"`
	Answer     json.RawMessage `json:"answer,omitempty"`
}

// InputFor is one value of a request, with every place of the body it goes to.
type InputFor struct {
	store.InputField
	Places []string `json:"places,omitempty"`
}

// InputProblem is a request for input that is refused, with its status and code.
type InputProblem struct {
	Status    int
	Code, Msg string
}

func (e *InputProblem) Error() string { return e.Msg }

func badInput(format string, args ...any) error {
	return &InputProblem{http.StatusBadRequest, "bad_input", fmt.Sprintf(format, args...)}
}

var errNoInput = &InputProblem{http.StatusNotFound, "input.not_found", "no input request with this id that you may read"}

func (s *Server) inputError(w http.ResponseWriter, err error) {
	var p *InputProblem
	switch {
	case personOnlyError(w, err):
	case errors.As(err, &p):
		writeError(w, p.Status, p.Code, p.Msg)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, errNoInput.Status, errNoInput.Code, errNoInput.Msg)
	case errors.Is(err, store.ErrInputClosed):
		writeError(w, http.StatusConflict, "input.closed", err.Error())
	case errors.Is(err, store.ErrTooManyInputs):
		writeError(w, http.StatusTooManyRequests, "input.too_many", err.Error())
	case errors.Is(err, store.ErrUnrecorded):
		writeError(w, http.StatusServiceUnavailable, "audit.not_recorded", err.Error())
	default:
		s.Log.Error("an input request failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, "upstream", "the input request could not be kept or read")
	}
}

// ---- asking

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

// inputRoute is the operation a call with values to be filled in goes to, or why there can be none.
func (s *Server) inputRoute(method, target string) (*Operation, error) {
	if method != http.MethodPost && method != http.MethodPut && method != http.MethodPatch {
		return nil, errCallMethod
	}
	if !strings.HasPrefix(target, prefix) || len(target) > 1000 || strings.ContainsAny(target, `\#`) ||
		strings.ContainsFunc(target, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return nil, errCallPath
	}
	u, err := url.ParseRequestURI(target)
	if err != nil || u.Host != "" || u.Scheme != "" || u.RawPath != "" || path.Clean(u.Path) != u.Path || !plainText(u.Path) {
		return nil, errCallPath
	}
	if q, err := url.QueryUnescape(u.RawQuery); err != nil || !plainText(q) {
		return nil, errCallPath
	}
	o, err := s.Operation(method, target)
	switch {
	case err != nil:
		return nil, errCallRoute
	case o.Path == prefix+"inputs", strings.HasPrefix(o.Path, prefix+"inputs/"):
		return nil, errCallInputs
	case onMachines[o.Name()]:
		return nil, errCallMachines
	case !o.guarded, o.Person, o.Public, o.WebSocket:
		return nil, errCallRoute
	}
	return o, nil
}

// plainText reports whether s holds nothing a reader would not see.
func plainText(s string) bool { return store.CleanText(s, len(s)+1, true) == strings.TrimSpace(s) }

var inputName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// blankKey is the one key of an object that stands for a value.
const blankKey = "$input"

// blankOf is the name v asks for when it is a blank. An object with the key and anything else is refused, so
// that nothing looks like a blank that is none.
func blankOf(v map[string]any) (name string, ok bool, err error) {
	x, has := v[blankKey]
	if !has {
		return "", false, nil
	}
	name, isText := x.(string)
	if !isText || len(v) != 1 {
		return "", false, badInput(`a value to be filled in is written {"%s": "NAME"}, with nothing beside it`, blankKey)
	}
	return name, true, nil
}

var plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// places walks v, a body, and gives the places of each value to be filled in, in the body's order of keys.
func places(v any, at string, found map[string][]string) error {
	switch v := v.(type) {
	case []any:
		for i, x := range v {
			if err := places(x, at+"["+strconv.Itoa(i)+"]", found); err != nil {
				return err
			}
		}
	case map[string]any:
		name, blank, err := blankOf(v)
		if err != nil {
			return err
		}
		if blank {
			found[name] = append(found[name], at)
			return nil
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			next := k
			switch {
			case !plainKey.MatchString(k):
				next = at + "[" + strconv.QuoteToASCII(k) + "]"
			case at != "":
				next = at + "." + k
			}
			if err := places(v[k], next, found); err != nil {
				return err
			}
		}
	}
	return nil
}

// filled is v with each blank replaced by its value.
func filled(v any, values map[string]string) any {
	switch v := v.(type) {
	case []any:
		for i := range v {
			v[i] = filled(v[i], values)
		}
	case map[string]any:
		if name, blank, _ := blankOf(v); blank {
			return values[name]
		}
		for k := range v {
			v[k] = filled(v[k], values)
		}
	}
	return v
}

// decodeBody reads a kept body, its numbers as they are written.
func decodeBody(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one document")
	}
	return v, nil
}

// AskInput keeps a request for values from p, an agent or a token, as REST's POST /inputs and MCP's
// request_input ask for it.
func (s *Server) AskInput(ctx context.Context, p store.Principal, who bridge.Actor, in InputAsk) (InputView, error) {
	if p.Person() {
		return InputView{}, badInput("you know the values: make the call itself; an input request is how an agent or a token asks a person")
	}
	r := store.InputRequest{Method: in.Method, Path: in.Path, Reason: store.CleanText(in.Reason, 200, false), Run: who.Run, To: in.To}
	route, err := s.inputRoute(in.Method, in.Path)
	if err != nil {
		return InputView{}, badInput("%s", err)
	}
	if scope := strings.Join(route.Scopes, "|"); !hasScope(p, scope) {
		return InputView{}, &InputProblem{http.StatusForbidden, "auth.scope", ScopeProblem(p, scope)}
	}
	if r.Reason == "" {
		return InputView{}, badInput("reason says in one line why a person should fill this in")
	}
	found := map[string][]string{}
	if err := places(in.Body, "", found); err != nil {
		return InputView{}, err
	}
	if _, whole := in.Body[blankKey]; whole || len(in.Body) == 0 {
		return InputView{}, badInput("body is a JSON object with the call's fields")
	}
	if r.Inputs, err = inputFields(in.Inputs, found); err != nil {
		return InputView{}, err
	}
	body, err := json.Marshal(in.Body)
	if err != nil || len(body) > maxInputBody {
		return InputView{}, badInput("body has at most %d KB of JSON", maxInputBody>>10)
	}
	if r.To, err = s.inputPerson(p, in.To); err != nil {
		return InputView{}, err
	}
	r, err = s.Auth.Store.AskInput(p, r, body, func(r store.InputRequest) []store.AuditEntry {
		detail := route.Name() + ": " + strings.Join(inputNames(r), ", ")
		if r.To != "" {
			detail += "; asks " + r.To
		}
		return []store.AuditEntry{{Run: who.Run, Reason: who.Reason, Time: r.Created, Actor: who.Name, Via: who.Via, Action: "input_request", Target: r.ID, Detail: detail}}
	})
	if errors.Is(err, store.ErrNotFound) {
		return InputView{}, &InputProblem{http.StatusUnauthorized, "auth.invalid", "the credential you ask with has ended"}
	}
	if err != nil {
		return InputView{}, err
	}
	if s.Bridge != nil {
		s.Bridge.InputAsked(ctx, who, r)
	}
	return s.inputView(r, body, p), nil
}

func inputNames(r store.InputRequest) []string {
	names := make([]string, 0, len(r.Inputs))
	for _, f := range r.Inputs {
		names = append(names, f.Name)
	}
	return names
}

// inputFields are the values asked for, each with a place in the body, and no place without one.
func inputFields(in []InputAskFor, found map[string][]string) ([]store.InputField, error) {
	if len(in) == 0 || len(in) > maxInputs {
		return nil, badInput("inputs names the values to be filled in, 1 to %d of them", maxInputs)
	}
	out := make([]store.InputField, 0, len(in))
	seen := map[string]bool{}
	for _, f := range in {
		label, hint := store.CleanText(f.Label, maxInputLabel, false), store.CleanText(f.Hint, maxInputHint, false)
		switch {
		case !inputName.MatchString(f.Name):
			return nil, badInput("an input's name has 1 to 40 letters, digits, dashes and underscores")
		case seen[f.Name]:
			return nil, badInput("two inputs are called %s", f.Name)
		case label == "":
			return nil, badInput("input %s needs a label: what the person is to fill in", f.Name)
		case len(found[f.Name]) == 0:
			return nil, badInput(`the body has no {"%s": "%s"}`, blankKey, f.Name)
		}
		seen[f.Name] = true
		out = append(out, store.InputField{Name: f.Name, Label: label, Hint: hint, Secret: f.Secret == nil || *f.Secret, Multiline: f.Multiline})
	}
	for name := range found {
		if !seen[name] {
			return nil, badInput("the body has a blank that inputs does not name: %s", strconv.QuoteToASCII(name))
		}
	}
	return out, nil
}

// inputPerson is whom a request asks: the person named, who has to be one who may fill it in, else the
// agent's own; "" for a token of its own, which every owner may answer.
func (s *Server) inputPerson(p store.Principal, to string) (string, error) {
	if to == "" || to == p.User {
		return p.User, nil
	}
	if a, ok := s.Auth.Store.Account(to); ok && !a.Disabled {
		if person, ok := s.Auth.Store.AccountPrincipal(to); ok && person.Administers() {
			return to, nil
		}
	}
	return "", badInput("to is the username of your owner, or of a person with the owner role")
}

func (s *Server) askInput(w http.ResponseWriter, r *http.Request, p store.Principal) {
	who, err := s.actor(r, p)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	var in struct {
		InputAsk
		Body json.RawMessage `json:"body"`
	}
	if !readBig(w, r, &in, 2*maxInputBody) {
		return
	}
	if len(in.Body) > 0 {
		if in.InputAsk.Body, err = decodeBody(in.Body); err != nil {
			writeError(w, http.StatusBadRequest, "bad_input", "body is a JSON object with the call's fields")
			return
		}
	}
	v, err := s.AskInput(r.Context(), p, who, in.InputAsk)
	if err != nil {
		s.inputError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

// ---- reading

// inputView is r as p reads it, with its body while it is open.
func (s *Server) inputView(r store.InputRequest, body []byte, p store.Principal) InputView {
	now := s.Auth.now()
	v := InputView{ID: r.ID, URL: "/workspace/inputs/" + r.ID, State: r.StateAt(now), Asker: r.AskerName, To: r.To, Method: r.Method, Path: r.Path,
		Reason: r.Reason, Run: r.Run, Created: r.Created, Expires: r.Expires, AnsweredBy: r.By, AnsweredAt: r.Answered, Note: r.Note, Status: r.Status}
	if s.Bridge != nil {
		v.URL = s.Bridge.InputURL(r.ID)
	}
	v.Agent, _ = strings.CutPrefix(r.Asker, "agent:")
	if v.Agent == r.Asker {
		v.Agent = ""
	}
	if route, err := s.inputRoute(r.Method, r.Path); err == nil {
		v.Summary = route.Summary
	}
	found := map[string][]string{}
	if doc, err := decodeBody(body); err == nil {
		_ = places(doc, "", found)
		v.Body = body
	}
	for _, f := range r.Inputs {
		v.Inputs = append(v.Inputs, InputFor{f, found[f.Name]})
	}
	switch {
	case r.Interrupted(now):
		v.Error = "the call was interrupted; check whether it took effect"
	case v.State == store.InputDone && r.Status == 0:
		v.State = store.InputOpen // it is being made
	case v.State == store.InputDone:
		answer := s.Auth.Store.InputAnswer(r)
		var said struct {
			Error string `json:"error"`
		}
		if r.Status >= http.StatusBadRequest && json.Unmarshal(answer, &said) == nil {
			v.Error = said.Error
		}
		if r.AskedBy(p) {
			v.Answer = answer
		}
	}
	return v
}

// Input is the request id as p reads it: who asked, and who may fill it in. Nobody else learns of it.
func (s *Server) Input(p store.Principal, id string) (InputView, error) {
	r, body, ok := s.Auth.Store.Input(id)
	if !ok || !r.AskedBy(p) && !r.MayFill(p) {
		return InputView{}, errNoInput
	}
	return s.inputView(r, body, p), nil
}

func (s *Server) getInput(w http.ResponseWriter, r *http.Request, p store.Principal) {
	v, err := s.Input(p, r.PathValue("id"))
	if err != nil {
		s.inputError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// listInputs gives a person the open requests they may fill in, of one agent with agent=, and an agent or a
// token those it made, whatever became of them; the newest first, without their bodies and answers.
func (s *Server) listInputs(w http.ResponseWriter, r *http.Request, p store.Principal) {
	out := []InputView{}
	now := s.Auth.now()
	agent := r.URL.Query().Get("agent")
	for _, x := range s.Auth.Store.Inputs() {
		if p.Person() && (!x.MayFill(p) || x.StateAt(now) != store.InputOpen) || !p.Person() && !x.AskedBy(p) || agent != "" && x.Asker != "agent:"+agent {
			continue
		}
		v := s.inputView(x, nil, p)
		v.Answer = nil
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"inputs": out})
}

// ---- answering

// checkValues says what is wrong with the values given for r, by the input's name and never by the value.
func checkValues(r store.InputRequest, values map[string]string) error {
	for _, f := range r.Inputs {
		v, ok := values[f.Name]
		switch {
		case !ok || strings.TrimSpace(v) == "":
			return badInput("input %s is empty", f.Name)
		case len(v) > maxInputValue:
			return badInput("input %s has at most %d KB", f.Name, maxInputValue>>10)
		case !utf8.ValidString(v) || strings.ContainsFunc(v, func(c rune) bool {
			return unicode.IsControl(c) && (!f.Multiline || c != '\n' && c != '\r' && c != '\t')
		}):
			return badInput("input %s has a line break or another character that cannot be typed", f.Name)
		}
	}
	if len(values) != len(r.Inputs) {
		return badInput("values names an input that was not asked for")
	}
	return nil
}

// answerer refuses everyone but a person who may answer the request: an agent and a token before anything is
// looked up, another person as if there were no such request.
func (s *Server) answerer(p store.Principal, id string) (store.InputRequest, error) {
	if err := p.PersonOnly(); err != nil {
		return store.InputRequest{}, err
	}
	r, _, ok := s.Auth.Store.Input(id)
	if !ok || !r.MayFill(p) {
		return store.InputRequest{}, errNoInput
	}
	return r, nil
}

// inputAudit records an answer with the route of the call, as the log is read by more people than the request:
// what the call was about is in the entry the call itself writes.
func (s *Server) inputAudit(who bridge.Actor, action, note string) func(store.InputRequest) []store.AuditEntry {
	return func(r store.InputRequest) []store.AuditEntry {
		route := r.Method // of a route of an earlier version
		if o, err := s.inputRoute(r.Method, r.Path); err == nil {
			route = o.Name()
		}
		return []store.AuditEntry{{Run: r.Run, Time: r.Answered, Actor: who.Name, Via: who.Via, Action: action, Target: r.ID,
			Detail: strings.TrimSuffix(route+" of "+r.AskerName+"; "+note, "; ")}}
	}
}

func (s *Server) fillInput(w http.ResponseWriter, r *http.Request, p store.Principal) {
	id := r.PathValue("id")
	asked, err := s.answerer(p, id)
	if err != nil {
		s.inputError(w, err)
		return
	}
	who, err := s.actor(r, p)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	var in struct {
		Values map[string]string `json:"values"`
	}
	if !readBig(w, r, &in, 2*maxInputs*maxInputValue) {
		return
	}
	if err := checkValues(asked, in.Values); err != nil {
		s.inputError(w, err)
		return
	}
	asked, body, asker, err := s.Auth.Store.FillInput(id, p, s.inputAudit(who, "input_fill", ""))
	if err != nil {
		s.inputError(w, err)
		return
	}
	// The request is answered from here on: the call is made once, whatever comes of it, and whether or not
	// the person's browser still waits.
	if asked, err = s.callFilled(asked, body, asker, in.Values); err != nil {
		s.Log.Error("the outcome of an input request was not kept", "id", id, "err", err)
	}
	if s.Bridge != nil {
		s.Bridge.InputAnswered(r.Context(), who, asked)
	}
	writeJSON(w, http.StatusOK, s.inputView(asked, nil, p))
}

// callFilled makes the call of r as asker with the values, whatever the person's request came with, and keeps
// its answer without them.
func (s *Server) callFilled(r store.InputRequest, body []byte, asker store.Principal, values map[string]string) (store.InputRequest, error) {
	doc, err := decodeBody(body)
	if err != nil {
		return r, err
	}
	full, err := json.Marshal(filled(doc, values))
	if err != nil {
		return r, err
	}
	defer clear(full)
	hidden := make([]mask.Secret, 0, len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		hidden = append(hidden, mask.Secret{Value: values[name], Label: "[" + name + "]", Own: true})
	}
	m := mask.New(hidden...)
	defer s.Auth.Store.Filling().Cover(asker.Name(), m)()
	ctx, cancel := context.WithTimeout(mask.NewContext(context.Background(), m), inputCallTime)
	defer cancel()
	a, err := s.Call(ctx, Call{Method: r.Method, Path: r.Path, Body: full, As: &asker, Via: store.ViaInput, Run: r.Run, Reason: r.Reason})
	answer := []byte(m.JSON(a.Body))
	switch {
	case errors.Is(err, ErrAnswerTooLarge), len(a.Body) > maxInputAnswer:
		answer = []byte(`"the answer was too long to keep"`)
	case err != nil: // the route was there when the agent asked
		a.Status = http.StatusNotFound
		answer, _ = json.Marshal(map[string]string{"code": "not_found", "error": m.String(err.Error())})
	case len(a.Body) == 0:
		answer = []byte("null")
	}
	kept, err := s.Auth.Store.KeepInputAnswer(r.ID, a.Status, answer)
	if err != nil {
		r.Status = a.Status
		return r, err
	}
	return kept, nil
}

func (s *Server) declineInput(w http.ResponseWriter, r *http.Request, p store.Principal) {
	id := r.PathValue("id")
	if _, err := s.answerer(p, id); err != nil {
		s.inputError(w, err)
		return
	}
	who, err := s.actor(r, p)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_input", err.Error())
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	note := store.CleanText(in.Note, store.MaxReason, false)
	asked, err := s.Auth.Store.DeclineInput(id, p, note, s.inputAudit(who, "input_decline", note))
	if err != nil {
		s.inputError(w, err)
		return
	}
	if s.Bridge != nil {
		s.Bridge.InputAnswered(r.Context(), who, asked)
	}
	writeJSON(w, http.StatusOK, s.inputView(asked, nil, p))
}
