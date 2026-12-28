package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// Input requests: an agent prepares a call of this API with blanks in its body, {"$input": "NAME"} where a
// value goes that it should not see, and a person fills them in. Beacon then makes the call as the agent
// (call.go), and the agent reads what became of it. A call that takes none of the values, as they are not what its
// fields need, can be corrected and made again; any other is made once. It is no approval: the person gives values, not
// leave, and lends no right of theirs, so the call does what the agent could do.
//
// The agent never reads a secret filled in, by how this is built and not by looking for it afterwards: one may
// stand only in a field that the API seals and never answers (inputs_fields.go), and of the answer the agent
// reads the status, a code, and what names the thing. The agent chooses where a value goes, so the person is
// shown every place of it, as Beacon read it from the body, and the object the call changes as it is now, and
// what they fill in goes to that object as they saw it or nowhere (inputs_target.go).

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
// answer, of the person who waits.
const (
	inputCallTime = 100 * time.Second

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

	// Raw is the body as it was sent, which has what a map of it has lost: a key given twice.
	Raw json.RawMessage `json:"-"`
}

// InputAskFor is one value asked for. It is a secret unless it says otherwise.
type InputAskFor struct {
	Name      string `json:"name" jsonschema:"letters, digits, dashes and underscores, as in the body"`
	Label     string `json:"label" jsonschema:"what it is, as the person reads it"`
	Hint      string `json:"hint,omitempty" jsonschema:"where to find it, or its format"`
	Secret    *bool  `json:"secret,omitempty" jsonschema:"false shows the value as it is typed; true by default"`
	Multiline bool   `json:"multiline,omitempty" jsonschema:"for a value of several lines, such as a private key"`
}

// InputView is an input request as whoever may read it does. Use, Target and TriesLeft are for the person who may fill
// it in; Error of values that were refused, and the input it is about, are for the one who gave them, as they did.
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
	Use        *InputUse       `json:"use,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
	Target     *InputTarget    `json:"target,omitempty"`
	Inputs     []InputFor      `json:"inputs"`
	Reason     string          `json:"reason"`
	Run        string          `json:"run,omitempty"`
	Created    time.Time       `json:"created"`
	Expires    time.Time       `json:"expires"`
	AnsweredBy string          `json:"answered_by,omitempty"`
	AnsweredAt time.Time       `json:"answered_at,omitzero"`
	Note       string          `json:"note,omitempty"`
	Status     int             `json:"status,omitempty"`
	Code       string          `json:"code,omitempty"`
	Error      string          `json:"error,omitempty"`
	ErrorInput string          `json:"error_input,omitempty"`
	TriesLeft  int             `json:"tries_left,omitempty"`
	Answer     *InputAnswer    `json:"answer,omitempty"`
}

// InputAnswer is what is kept of the answer of a filled call: what names the thing it made or changed.
type InputAnswer struct {
	ID      any `json:"id,omitempty"`
	Name    any `json:"name,omitempty"`
	Version any `json:"version,omitempty"`
}

// inputOutcome is what became of a filled call, as it is kept: nothing the call says in words, which may repeat what
// was filled in.
type inputOutcome struct {
	Code   string       `json:"code,omitempty"`
	Answer *InputAnswer `json:"answer,omitempty"`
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
	errCallInputs   = errors.New("an input request cannot ask for, fill in or decline another, nor ask for or give access")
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
	case o.Path == prefix+"inputs", strings.HasPrefix(o.Path, prefix+"inputs/"), strings.HasPrefix(o.Path, accessPath):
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
			if err := places(v[k], placeOf(at, k), found); err != nil {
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
	r := store.InputRequest{Method: in.Method, Path: in.Path, AskerName: p.Name(), Owner: p.User, Reason: store.CleanText(in.Reason, 200, false), Run: who.Run, To: in.To}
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
	if len(in.Raw) > 0 {
		if err := oneReading(in.Raw, route.Body); err != nil {
			return InputView{}, err
		}
		if in.Body, err = decodeBody(in.Raw); err != nil {
			return InputView{}, badInput("body is a JSON object with the call's fields")
		}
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
	if err := checkItemPlaces(found); err != nil {
		return InputView{}, err
	}
	body, err := json.Marshal(in.Body)
	if err != nil || len(body) > maxInputBody {
		return InputView{}, badInput("body has at most %d KB of JSON", maxInputBody>>10)
	}
	if len(in.Raw) == 0 { // a body of our own making, whose keys may still differ by their case
		if err := oneReading(body, route.Body); err != nil {
			return InputView{}, err
		}
	}
	if err := s.checkCall(ctx, p, who, route, in, found); err != nil { // first, as it knows only what p may see
		return InputView{}, err
	}
	r.Path = unpinned(route, in.Path, in.Body)
	if body, err = json.Marshal(in.Body); err != nil {
		return InputView{}, err
	}
	if err := checkSecretPlaces(route, in); err != nil {
		return InputView{}, err
	}
	if err := s.checkDestinations(route, newInputCall(route, r, in.Body, i18n.EN), in); err != nil {
		return InputView{}, err
	}
	r.Vault = s.personalOf(newInputCall(route, r, in.Body, i18n.EN))
	if r.To, err = s.inputPerson(p, in.To, r.Vault); err != nil {
		return InputView{}, err
	}
	if err := s.checkTarget(newInputCall(route, r, in.Body, i18n.EN), r); err != nil {
		return InputView{}, err
	}
	r, err = s.Auth.Store.AskInput(p, r, body, func(r store.InputRequest) []store.AuditEntry {
		detail, reason := route.Name()+": "+strings.Join(inputNames(r), ", "), who.Reason
		if r.Vault != "" { // what is asked for a personal vault, and why, is its person's to know
			detail, reason = route.Name(), ""
		}
		detail += "; asks " + r.To
		return []store.AuditEntry{{Run: who.Run, Reason: reason, Time: r.Created, Actor: who.Name, Via: who.Via, Action: "input_request", Target: r.ID, Detail: detail}}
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

// checkTarget refuses a request for a secret whose call changes something the person cannot be shown: what is not
// there, or what no description of its route says.
func (s *Server) checkTarget(c inputCall, r store.InputRequest) error {
	if !asksSecret(r) {
		return nil
	}
	switch t := s.inputTarget(c); {
	case t == nil && changesObject(c.route):
		return &InputProblem{http.StatusBadRequest, "input.not_secret_field", "nobody can be shown what " + c.route.Name() + " changes, so it takes no secret from a person"}
	case t != nil && t.Gone:
		return errNoTarget
	}
	return nil
}

var errNoTarget = &InputProblem{http.StatusNotFound, "input.no_target", "what this call changes, or keeps the value in, is not there"}

func asksSecret(r store.InputRequest) bool {
	return slices.ContainsFunc(r.Inputs, func(f store.InputField) bool { return f.Secret })
}

// inputPerson is whom a request asks, the one person who may fill it in: the person named, who has to be the
// asker's own or administer, else the asker's own. A token of its own has none and names one. What is about the
// personal vault of someone is asked of them alone.
func (s *Server) inputPerson(p store.Principal, to, personal string) (string, error) {
	to = cmp.Or(to, p.User)
	if to == "" {
		return "", badInput("to is the username of a person with the owner role: a token of its own has no person who is asked by default")
	}
	if personal != "" && to != personal {
		return "", badInput("this is about the personal vault of %s, who alone may be asked: leave to out", personal)
	}
	if to == p.User {
		return to, nil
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
	in.Raw = in.Body
	v, err := s.AskInput(r.Context(), p, who, in.InputAsk)
	if err != nil {
		s.inputError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

// ---- reading

// inputView is r as p reads it, with its body while it is open, and for the person who may fill it in what the call
// changes.
func (s *Server) inputView(r store.InputRequest, body []byte, p store.Principal) InputView {
	now := s.Auth.now()
	v := InputView{ID: r.ID, URL: "/workspace/inputs/" + r.ID, State: r.StateAt(now), Asker: r.AskerName, To: r.To, Method: r.Method, Path: r.Path,
		Reason: r.Reason, Run: r.Run, Created: r.Created, Expires: r.Expires, AnsweredBy: r.By, AnsweredAt: r.Answered, Note: r.Note, Code: r.Refused, Status: r.Status}
	if s.Bridge != nil {
		v.URL = s.Bridge.InputURL(r.ID)
	}
	v.Agent, _ = strings.CutPrefix(r.Asker, "agent:")
	if v.Agent == r.Asker {
		v.Agent = ""
	}
	route, routeErr := s.inputRoute(r.Method, r.Path)
	if routeErr == nil {
		v.Summary = summaryOf(route, p.Lang)
	}
	found := map[string][]string{}
	if doc, err := decodeBody(body); err == nil {
		_ = places(doc, "", found)
		v.Body = body
		if routeErr == nil && v.State == store.InputOpen && s.mayFill(r, p) {
			c := newInputCall(route, r, doc, p.Lang)
			v.Target = s.shown.show(r.ID, s.inputTarget(c), now)
			v.Use, v.TriesLeft = s.inputUse(c, v.Target, r), store.MaxInputTries-r.Tries
		}
	}
	for _, f := range r.Inputs {
		v.Inputs = append(v.Inputs, InputFor{f, found[f.Name]})
	}
	switch {
	case r.Interrupted(now):
		v.Code = "input.interrupted"
	case v.State == store.InputDone && r.Status == 0:
		v.State = store.InputOpen // it is being made
	case v.State == store.InputDone:
		var out inputOutcome
		if json.Unmarshal(s.Auth.Store.InputAnswer(r), &out) == nil {
			v.Code, v.Answer = out.Code, out.Answer
		}
	}
	return v
}

// mayFill reports whether p may read and fill in r now. An item of the vault may have gone into a personal vault
// since r was asked for: then it is for that vault's person alone.
func (s *Server) mayFill(r store.InputRequest, p store.Principal) bool {
	if !r.MayFill(p) {
		return false
	}
	if !strings.HasPrefix(r.Path, prefix+"vault/items/") {
		return true
	}
	o, err := s.inputRoute(r.Method, r.Path)
	if err != nil {
		return false
	}
	personal := s.personalOf(newInputCall(o, r, nil, p.Lang))
	return personal == "" || personal == p.User
}

// Input is the request id as p reads it: the credential that asked, and the person who may fill it in. Nobody else
// learns of it.
func (s *Server) Input(p store.Principal, id string) (InputView, error) {
	r, body, ok := s.Auth.Store.Input(id)
	if !ok || !r.AskedBy(p) && !s.mayFill(r, p) {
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

// openInputs are the open requests p may fill in.
func (s *Server) openInputs(p store.Principal) (out []store.InputRequest) {
	now := s.Auth.now()
	for _, r := range s.Auth.Store.Inputs() {
		if r.StateAt(now) == store.InputOpen && s.mayFill(r, p) {
			out = append(out, r)
		}
	}
	return out
}

// listInputs gives a person the open requests they may fill in, of one agent with agent=, and an agent or a
// token those it made with this credential, whatever became of them; the newest first, without their bodies and
// answers.
func (s *Server) listInputs(w http.ResponseWriter, r *http.Request, p store.Principal) {
	out := []InputView{}
	agent := r.URL.Query().Get("agent")
	list := s.openInputs(p)
	if !p.Person() {
		list = slices.DeleteFunc(s.Auth.Store.Inputs(), func(x store.InputRequest) bool { return !x.AskedBy(p) })
	}
	for _, x := range list {
		if agent != "" && x.Asker != "agent:"+agent {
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
	if !ok || !s.mayFill(r, p) {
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
		detail := route + " of " + r.AskerName
		if r.Tries > 0 && r.State == store.InputDone {
			detail += "; attempt " + strconv.Itoa(r.Tries+1)
		} else if note != "" && r.Vault == "" { // whose person's own words it would show
			detail += "; " + note
		}
		return []store.AuditEntry{{Run: r.Run, Time: r.Answered, Actor: who.Name, Via: who.Via, Action: action, Target: r.ID, Detail: detail}}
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
		Target string            `json:"target"`
	}
	if !readBig(w, r, &in, 2*maxInputs*maxInputValue) {
		return
	}
	if err := checkValues(asked, in.Values); err != nil {
		s.inputError(w, err)
		return
	}
	target, release, err := s.heldTarget(asked, in.Target)
	if err != nil {
		s.inputError(w, err)
		return
	}
	defer release()
	asked, body, asker, err := s.Auth.Store.FillInput(id, p, s.inputAudit(who, "input_fill", ""))
	if err != nil {
		s.inputError(w, err)
		return
	}
	// The request is answered from here on, whether or not the person's browser still waits: a call that takes the
	// values, or may have, is made once, whatever comes of it.
	asked, said, err := s.callFilled(asked, body, asker, in.Values, target)
	if err != nil {
		s.Log.Error("the outcome of an input request was not kept", "id", id, "err", err)
	}
	if asked.State == store.InputOpen { // none of the values was taken: they are the person's to correct
		v := s.inputView(asked, body, p)
		v.Status, v.Error, v.ErrorInput = said.status, said.text, said.input
		writeJSON(w, http.StatusOK, v)
		return
	}
	if s.Bridge != nil {
		s.Bridge.InputAnswered(r.Context(), who, asked)
	}
	v := s.inputView(asked, nil, p)
	v.Error = said.text // to the person alone, who gave the values it may repeat, and now alone: it is not kept
	writeJSON(w, http.StatusOK, v)
}

// heldTarget is what the call of r changes as the person was shown it, whose version seen is, once it is still so; and
// from then on it stays so until release. A call that changes nothing yet has none.
func (s *Server) heldTarget(r store.InputRequest, seen string) (t *InputTarget, release func(), err error) {
	release = func() {}
	_, body, ok := s.Auth.Store.Input(r.ID)
	o, routeErr := s.inputRoute(r.Method, r.Path)
	doc, bodyErr := decodeBody(body)
	if !ok || routeErr != nil || bodyErr != nil { // FillInput says why it is closed
		return nil, release, nil //nolint:nilerr // as above
	}
	c := newInputCall(o, r, doc, i18n.EN)
	if t = s.inputTarget(c); t == nil {
		if asksSecret(r) && changesObject(o) {
			return nil, release, errNoTarget
		}
		return nil, release, nil
	}
	if len(t.hold) > 0 && (t.pin != nil || heldWhole[o.Name()]) {
		if release, err = s.Auth.Store.Hold(t.hold...); err != nil {
			return nil, func() {}, err
		}
		t = s.inputTarget(c) // as it stays
	}
	shown := s.shown.seen(r.ID, seen)
	switch {
	case shown == nil || t.Version != shown.Version:
		err = &InputProblem{http.StatusConflict, "input.changed", "what this call changes is not as you were shown it: nothing was sent; look at it again"}
	case t.Gone && asksSecret(r):
		err = errNoTarget
	}
	if err != nil {
		release()
		return nil, func() {}, err
	}
	return shown, release, nil
}

// saidOf is what a call answered as the person who filled it in reads it: its status, its error, and the one input
// the error is about, if it can be told.
type saidOf struct {
	status      int
	text, input string
}

// takesNone reports whether a status says that a call refused what it was given and took none of it.
func takesNone(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusUnprocessableEntity
}

// recorded reports whether a filled call of asker's has changed something since the entry before of the operation log. Every
// change is recorded in its own transaction, so a call that made one is over whatever it answers: made again, it would
// store twice.
func (s *Server) recorded(asker store.Principal, before uint64) bool {
	es, err := s.Auth.Store.AuditWhere(events.Filter{Actor: asker.Name(), MinSeq: before + 1})
	return err != nil || slices.ContainsFunc(es, func(e store.AuditEntry) bool { return e.Via == store.ViaInput })
}

// callFilled makes the call of r as asker with the values, whatever the person's request came with, held to target
// as the person was shown it. It keeps of the answer what whoever asked may read, and returns the error it gave. When the
// call took none of the values, and changed nothing, r is open again for others.
func (s *Server) callFilled(r store.InputRequest, body []byte, asker store.Principal, values map[string]string, target *InputTarget) (store.InputRequest, saidOf, error) {
	var said saidOf
	doc, err := decodeBody(body)
	if err != nil {
		return r, said, err
	}
	o, err := s.inputRoute(r.Method, r.Path)
	if err != nil {
		return r, said, err
	}
	found := map[string][]string{}
	_ = places(doc, "", found)
	at := r.Path
	if target != nil {
		at = pinned(o, at, doc, target.pin)
	}
	full, err := json.Marshal(filled(doc, values))
	if err != nil {
		return r, said, err
	}
	defer clear(full)
	ctx, cancel := context.WithTimeout(context.Background(), inputCallTime)
	defer cancel()
	if target != nil {
		ctx = vault.Expecting(ctx, target.expects...)
	}
	before, _ := s.changeOf(events.Filter{})
	a, err := s.Call(ctx, Call{Method: r.Method, Path: at, Body: full, As: &asker, Via: store.ViaInput, Run: r.Run, Reason: r.Reason})
	var out inputOutcome
	switch {
	case errors.Is(err, ErrAnswerTooLarge): // it was made, and answered more than is read here
	case err != nil: // the route was there when the agent asked
		a.Status, out.Code = http.StatusNotFound, "input.failed"
		said = saidOf{status: a.Status, text: err.Error()}
	default:
		var words string
		out, words = s.outcomeOf(a)
		said = saidOf{a.Status, words, inputSaid(found, words)}
	}
	if takesNone(a.Status) && !s.recorded(asker, before.Seq) {
		reopened, ok, err := s.Auth.Store.ReopenInput(r, body, out.Code)
		switch {
		case err != nil:
			r.Status = a.Status
			return r, said, err
		case ok:
			return reopened, said, nil
		}
	}
	answer, err := json.Marshal(out)
	if err != nil {
		return r, said, err
	}
	kept, err := s.Auth.Store.KeepInputAnswer(r.ID, a.Status, answer)
	if err != nil {
		r.Status = a.Status
		return r, said, err
	}
	return kept, said, nil
}

// pinned gives the call to o the version of what it changes that the person was shown, in its body or its query, where
// o takes one, whatever whoever asked wrote there; the path answered is the call's.
func pinned(o *Operation, at string, body, pin map[string]any) string {
	for name, version := range pin {
		if len(fieldOf(formsOf(o.Body), name)) > 0 {
			body[name] = version
			continue
		}
		path, raw, _ := strings.Cut(at, "?")
		if query, err := url.ParseQuery(raw); err == nil && inQuery(o, name) {
			query.Set(name, fmt.Sprint(version))
			at = path + "?" + query.Encode()
		}
	}
	return at
}

// outcomeOf is what is kept of an answer, its code and what names the thing, and the error it gives, which is for the
// person alone: a server or a machine that had the values may repeat them in its own words, so whoever asked reads
// words of this API only. The rest it reads as anyone may, on the route of what the call made.
func (s *Server) outcomeOf(a Answer) (out inputOutcome, words string) {
	var said struct {
		OK      *bool       `json:"ok"`
		Code    string      `json:"code"`
		Error   string      `json:"error"`
		ID      any         `json:"id"`
		Name    any         `json:"name"`
		Version json.Number `json:"version"`
	}
	dec := json.NewDecoder(bytes.NewReader(a.Body))
	dec.UseNumber()
	readable := dec.Decode(&said) == nil
	words = said.Error
	if s.codes[said.Code] {
		out.Code = said.Code
	}
	if a.Status >= http.StatusBadRequest {
		if !readable || words == "" {
			_, words = refusalOf(a)
		}
		out.Code = cmp.Or(out.Code, "input.failed")
		return out, words
	}
	if said.OK != nil && !*said.OK { // a test, whose answer says how it went
		out.Code = "input.failed"
	}
	plain := func(v any) any {
		switch v := v.(type) {
		case string, json.Number:
			return v
		}
		return nil
	}
	x := InputAnswer{ID: plain(said.ID), Name: plain(said.Name)}
	if said.Version != "" {
		x.Version = said.Version
	}
	if x != (InputAnswer{}) {
		out.Answer = &x
	}
	return out, words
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
