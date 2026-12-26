package api

import (
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

// Operation is one operation of the API as openapi.yaml describes it, with what its route's guard asks
// for. Schemas have their references resolved.
type Operation struct {
	Method      string
	Path        string // with its parameters in braces
	Summary     string
	Description string
	Tags        []string
	Scopes      []string         // any one of these; none: any credential
	Person      bool             // a person's alone: another credential gets auth.person_required
	Public      bool             // takes no credential
	WebSocket   bool             // answers with a WebSocket only
	Sends       string           // the type of the file its body is, or of the JSON a file is in
	Answers     string           // the type of the file it answers, or of the JSON a file is in
	Parameters  []map[string]any // name, in, required, description, schema
	Body        any              // the JSON body's schema
	Required    bool             // the body must be there
	Responses   map[string]any   // per status: description, and the schema of a JSON answer

	guarded bool // its route takes a credential, and nothing serves it without one
}

// Name is the operation as a caller names it: its method and path.
func (o *Operation) Name() string { return o.Method + " " + o.Path }

// File reports whether the operation takes or answers a file, whose content its caller sends or keeps
// without reading it.
func (o *Operation) File() bool { return o.Sends != "" || o.Answers != "" }

// Operations are the operations this Beacon serves, in the order of their paths: what is off here has no
// route, and is left out.
func (s *Server) Operations() []*Operation {
	s.describe()
	out := make([]*Operation, 0, len(s.opsByName))
	for _, o := range s.opsByName {
		out = append(out, o)
	}
	slices.SortFunc(out, func(a, b *Operation) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return slices.Index(CallMethods, a.Method) - slices.Index(CallMethods, b.Method)
	})
	return out
}

// Operation finds the operation a request goes to, given its method and its path, with values or with the
// parameters' names in braces; ErrNoOperation when there is none.
func (s *Server) Operation(method, path string) (*Operation, error) {
	s.describe()
	u, err := callURL(path, nil)
	if err != nil {
		return nil, err
	}
	name, err := s.pattern(&http.Request{Method: method, URL: u})
	if err != nil {
		return nil, err
	}
	if o := s.opsByName[routeName(method, name)]; o != nil {
		return o, nil
	}
	return nil, ErrNoOperation
}

var anyPath = regexp.MustCompile(`\.\.\.}`)

// routeName is a route's pattern as openapi.yaml names it. One without a method takes any.
func routeName(method, pattern string) string {
	if !strings.Contains(pattern, " ") {
		pattern = method + " " + pattern
	}
	return anyPath.ReplaceAllString(pattern, "}")
}

// openAPIDoc is openapi.yaml as encoding/json would decode it, read once for every server there is and changed by none.
var openAPIDoc = sync.OnceValue(func() map[string]any {
	var root yaml.Node
	if yaml.Unmarshal(openAPI, &root) != nil { // TestOperationsAsDescribed: it parses
		return nil
	}
	doc, _ := yamlValue(&root).(map[string]any)
	return doc
})

// describe reads the operations of openapi.yaml, once.
func (s *Server) describe() {
	s.described.Do(func() {
		s.opsByName = map[string]*Operation{}
		doc := openAPIDoc()
		d := described{doc: doc}
		s.codes = map[string]bool{}
		for _, code := range sequence(d.at(doc, "components", "schemas", "Error", "properties", "code")["enum"]) {
			if text, ok := code.(string); ok {
				s.codes[text] = true
			}
		}
		for path, item := range d.at(doc, "paths") {
			for method, op := range d.at(item) {
				o := d.operation(strings.ToUpper(method), strings.TrimSuffix(prefix, "/")+path, d.at(op))
				if s.guard(o) {
					s.opsByName[o.Name()] = o
				}
			}
		}
	})
}

// guard adds what the operation's route asks of its caller, and reports whether it has a route here.
func (s *Server) guard(o *Operation) bool {
	u, err := callURL(o.Path, nil)
	if err != nil {
		return false
	}
	h, pattern := s.inner().Handler(&http.Request{Method: o.Method, URL: u})
	if pattern == "" || routeName(o.Method, pattern) != o.Name() {
		return false
	}
	if g, ok := h.(guarded); ok {
		o.Person, o.guarded = o.Person || g.person, true
		if g.scope != "" {
			o.Scopes = strings.Split(g.scope, "|")
		}
	}
	return true
}

// yamlValue is a node as encoding/json would decode it. A description written without quotes ends at its
// first comma where YAML's flow style reads the rest as keys without values: they are put back.
func yamlValue(n *yaml.Node) any {
	switch n.Kind {
	case yaml.DocumentNode:
		return yamlValue(n.Content[0])
	case yaml.AliasNode:
		return yamlValue(n.Alias)
	case yaml.SequenceNode:
		out := make([]any, len(n.Content))
		for i, c := range n.Content {
			out[i] = yamlValue(c)
		}
		return out
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, v := n.Content[i].Value, yamlValue(n.Content[i+1])
			if text, ok := out["description"].(string); ok && v == nil {
				out["description"] = text + ", " + key
				continue
			}
			out[key] = v
		}
		return out
	}
	var v any
	_ = n.Decode(&v)
	return v
}

// described reads operations out of the description.
type described struct{ doc map[string]any }

// at is the object under keys, empty when there is none.
func (d described) at(v any, keys ...string) map[string]any {
	m, _ := v.(map[string]any)
	for _, k := range keys {
		m, _ = m[k].(map[string]any)
	}
	return m
}

// resolve is v with every reference in it replaced by what it names, and what stands beside the reference
// kept. A type inside itself is named and not opened again.
func (d described) resolve(v any, inside ...string) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i, c := range v {
			out[i] = d.resolve(c, inside...)
		}
		return out
	case map[string]any:
		ref, isRef := v["$ref"].(string)
		if !isRef {
			out := make(map[string]any, len(v))
			for k, c := range v {
				out[k] = d.resolve(c, inside...)
			}
			return out
		}
		name := ref[strings.LastIndex(ref, "/")+1:]
		if slices.Contains(inside, ref) {
			return map[string]any{"type": "object", "description": "another " + name}
		}
		to := d.at(d.doc, strings.Split(strings.TrimPrefix(ref, "#/"), "/")...)
		out, _ := d.resolve(to, append(slices.Clone(inside), ref)...).(map[string]any)
		for k, c := range v {
			if k != "$ref" {
				out[k] = d.resolve(c, inside...)
			}
		}
		return out
	}
	return v
}

// file is the media type of a file among the types a body or an answer may have: anything but JSON and
// text, which a caller reads.
func file(content map[string]any) string {
	for _, t := range slices.Sorted(maps.Keys(content)) {
		if t != "application/json" && t != "application/yaml" && !strings.HasPrefix(t, "text/") {
			return t
		}
	}
	return ""
}

func (d described) operation(method, path string, op map[string]any) *Operation {
	o := &Operation{Method: method, Path: path, Responses: map[string]any{}}
	o.Summary, _ = op["summary"].(string)
	o.Description, _ = op["description"].(string)
	o.Description = strings.TrimSpace(o.Description)
	for _, t := range sequence(op["tags"]) {
		if t, ok := t.(string); ok {
			o.Tags = append(o.Tags, t)
		}
	}
	if security, ok := op["security"].([]any); ok { // instead of a token or the console's session
		o.Public = len(security) == 0
		o.Person = !o.Public && !slices.ContainsFunc(security, func(v any) bool { return d.at(v)["token"] != nil })
	}
	if only, _ := op["x-person-only"].(bool); only {
		o.Person = true
	}
	for _, p := range sequence(op["parameters"]) {
		if p, ok := d.resolve(p).(map[string]any); ok {
			o.Parameters = append(o.Parameters, p)
		}
	}
	body := d.at(d.resolve(op["requestBody"]))
	o.Required, _ = body["required"].(bool)
	o.Sends = file(d.at(body, "content"))
	o.Body = d.at(body, "content", "application/json")["schema"]
	switches, others := false, false
	for status, r := range d.at(op, "responses") {
		if status == "default" {
			continue
		}
		switches, others = switches || status == "101", others || status != "101"
		answer := d.at(d.resolve(r))
		if t := file(d.at(answer, "content")); t != "" {
			o.Answers = t
		}
		out := map[string]any{}
		if text, ok := answer["description"].(string); ok {
			out["description"] = text
		}
		for t, c := range d.at(answer, "content") {
			if schema := d.at(c)["schema"]; t == "application/json" && schema != nil {
				out["schema"] = schema
			} else {
				out["type"] = t
			}
		}
		o.Responses[status] = out
	}
	o.WebSocket = switches && !others
	if in, _ := op["x-file"].(string); in != "" { // a file inside JSON
		if in == "request" {
			o.Sends = "application/json"
		} else {
			o.Answers = "application/json"
		}
	}
	return o
}

func sequence(v any) []any {
	l, _ := v.([]any)
	return l
}
