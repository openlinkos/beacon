package api

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"go.yaml.in/yaml/v3"
)

// describedBodies are the operations of openapi.yaml that take a JSON body, by what matches a request's method
// and path: the more a path says, the earlier.
var describedBodies = sync.OnceValue(func() []describedBody {
	var root yaml.Node
	if err := yaml.Unmarshal(openAPI, &root); err != nil {
		panic(err)
	}
	doc, _ := yamlValue(&root).(map[string]any)
	d := described{doc: doc}
	var out []describedBody
	for path, item := range d.at(doc, "paths") {
		for method, op := range d.at(item) {
			if o := d.operation(strings.ToUpper(method), strings.TrimSuffix(prefix, "/")+path, d.at(op)); o.Body != nil {
				out = append(out, describedBody{o, regexp.MustCompile("^" + inBraces.ReplaceAllString(o.Path, "[^/]+") + "$")})
			}
		}
	}
	slices.SortFunc(out, func(a, b describedBody) int {
		return strings.Count(a.op.Path, "{") - strings.Count(b.op.Path, "{")
	})
	return out
})

// bodiesHeld counts the bodies held to their description.
var bodiesHeld atomic.Int64

type describedBody struct {
	op   *Operation
	path *regexp.Regexp
}

// takenAsDescribed fails the test when the API took a body its description does not: whoever builds one from the
// description, and an input request, which is checked against it before a person is asked, relies on it.
func takenAsDescribed(t *testing.T, method, path, body string) {
	t.Helper()
	path, _, _ = strings.Cut(path, "?")
	var v any
	if json.Unmarshal([]byte(body), &v) != nil {
		return
	}
	bodiesHeld.Add(1)
	for _, d := range describedBodies() {
		if d.op.Method == method && d.path.MatchString(path) {
			if err := d.op.checkBody(v); err != nil {
				t.Errorf("%s took a body its description does not: %v: %.300s", d.op.Name(), err, body)
			}
			return
		}
	}
}
