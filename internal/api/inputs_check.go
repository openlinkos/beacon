package api

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/store"
)

// What of a call can be known before a person fills in its values is asked when the agent asks for them, so that
// nobody is sent for a value that a call then refuses for another reason: the body satisfies the operation's
// description, what the path names is there, and where the route's own checks can be run without making the
// change, they pass whatever the values.

// rehearsed are the routes whose handlers work a change out, check it and stop before they make it when the
// context says so (store.Rehearsing). TestRehearsalsChangeNothing holds each to it.
var rehearsed = map[string]bool{
	"POST /api/v1/notification-channels":     true,
	"PUT /api/v1/notification-channels/{id}": true,
	"POST /api/v1/monitors":                  true,
	"PUT /api/v1/monitors/{id}":              true,
	"PATCH /api/v1/monitors/{id}":            true,
	"PUT /api/v1/config/docker_hosts/{name}": true,
	"PATCH /api/v1/settings/{section}":       true,
}

// stands are texts a person might fill in, of the kinds a field asks for. A refusal that is the same for each of
// them does not come from the value, unless it says what the value has to look like (saysOf).
var stands = []string{"a-value-0", "https://value.example.com/a", "value.example.com:8443", "value@example.com", "+15550100000", "7"}

// checkCall refuses the call in for p when it cannot succeed, whatever a person fills in at the places found.
func (s *Server) checkCall(ctx context.Context, p store.Principal, who bridge.Actor, o *Operation, in InputAsk, found map[string][]string) error {
	if o.Body == nil {
		return badInput("%s takes no JSON body, so there is nothing to fill in", o.Name())
	}
	if err := o.checkBody(any(in.Body)); err != nil {
		return badInput("%s refuses this body whatever is filled in: %s", o.Name(), err)
	}
	if !rehearsed[o.Name()] {
		return s.checkThere(ctx, p, o, in.Path)
	}
	return s.rehearse(ctx, p, who, o, in, found)
}

// checkThere refuses a call about something that is not there for p, by reading what the path names: the machine
// of a machine's account, say. A route whose own object is missing may be one that adds it, so only PATCH asks
// for that.
func (s *Server) checkThere(ctx context.Context, p store.Principal, o *Operation, target string) error {
	path, _, _ := strings.Cut(target, "?")
	names, values := strings.Split(o.Path, "/"), strings.Split(path, "/")
	if len(names) != len(values) {
		return nil
	}
	end := len(names)
	if o.Method != http.MethodPatch {
		end--
	}
	for ; end > 0; end-- {
		if !strings.HasPrefix(names[end-1], "{") {
			continue
		}
		get := s.opsByName["GET "+strings.Join(names[:end], "/")]
		if get == nil || !get.guarded || get.Person || get.WebSocket || get.File() || !hasScope(p, strings.Join(get.Scopes, "|")) {
			continue
		}
		a, err := s.Call(ctx, Call{Method: http.MethodGet, Path: strings.Join(values[:end], "/"), As: &p, Via: store.ViaInput})
		if err != nil || a.Status != http.StatusNotFound {
			return nil //nolint:nilerr // it could not be asked: the call itself will tell
		}
		code, msg := refusalOf(a)
		return &InputProblem{a.Status, code, msg}
	}
	return nil
}

// rehearse has the route check the call with texts in place of the values, and refuses it when each is refused
// alike: with the same words, which neither repeat the text nor say what a field a person fills in has to be.
func (s *Server) rehearse(ctx context.Context, p store.Principal, who bridge.Actor, o *Operation, in InputAsk, found map[string][]string) error {
	raw, err := json.Marshal(in.Body)
	if err != nil {
		return nil //nolint:nilerr // AskInput says so
	}
	var refused *InputProblem
	for _, text := range stands {
		doc, err := decodeBody(raw)
		if err != nil {
			return nil //nolint:nilerr // as above
		}
		values := map[string]string{}
		for name := range found {
			values[name] = text
		}
		body, err := json.Marshal(filled(doc, values))
		if err != nil {
			return nil //nolint:nilerr // as above
		}
		a, err := s.Call(store.Rehearsal(ctx), Call{Method: o.Method, Path: in.Path, Body: body, As: &p, Via: store.ViaInput, Run: who.Run, Reason: who.Reason})
		if err != nil || a.Status < http.StatusBadRequest || a.Status >= http.StatusInternalServerError {
			return nil //nolint:nilerr // it may well succeed
		}
		code, msg := refusalOf(a)
		if refused != nil && *refused != (InputProblem{a.Status, code, msg}) || strings.Contains(msg, text) {
			return nil
		}
		refused = &InputProblem{a.Status, code, msg}
	}
	if refused.Status != http.StatusBadRequest && refused.Status != http.StatusUnprocessableEntity || refused.Code == "settings.not_in_section" {
		return refused // for what the call is about, and no value of it
	}
	for _, at := range found {
		if slices.ContainsFunc(at, func(place string) bool { return saysOf(refused.Msg, place) }) {
			return nil
		}
	}
	return refused
}

var fieldKey = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_-]*`)

// saysOf reports whether msg says what the field at a place of the body has to be, by its own name: "bot_token is
// a Slack bot token", "target: a host and a port".
func saysOf(msg, place string) bool {
	keys := fieldKey.FindAllString(place, -1)
	if len(keys) == 0 {
		return true
	}
	return regexp.MustCompile(`(^|[^A-Za-z0-9_-])` + regexp.QuoteMeta(keys[len(keys)-1]) + `( is | are | has | must | needs |: )`).MatchString(msg)
}

// refusalOf is the code and the message of an answer that refuses.
func refusalOf(a Answer) (code, msg string) {
	var said struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(a.Body, &said) != nil || said.Error == "" {
		return "bad_input", http.StatusText(a.Status)
	}
	return said.Code, said.Error
}
