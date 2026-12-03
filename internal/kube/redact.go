package kube

import (
	"bytes"
	"encoding/json"
	"strings"
)

// The bodies of writes are kept in the record, so that whoever reads it later sees what was sent: the
// object created, the patch applied. The values a Secret holds are not: every Secret's data and
// stringData values (and the last-applied annotation kubectl apply writes, which repeats them), every
// value a JSON patch sends to a Secret, and every TokenReview's token are replaced by Redacted before the
// body is kept. A body that is not JSON (protobuf, YAML) or too large to read whole is not kept at all;
// the record says why (BodyOmitted). Answers are never kept.

// Redacted stands in the record for a value that is not kept.
const Redacted = "(redacted)"

// Why a write's body is not in the record.
const (
	OmittedTooLarge = "too_large" // over maxKeptBody, or more than Beacon reads to judge it
	OmittedNotJSON  = "not_json"  // protobuf, YAML or anything else that is not JSON
)

// maxKeptBody is the largest body, after redaction, the record keeps; maxReadBody the most Beacon reads
// of a write's body to judge it.
const (
	maxKeptBody = 128 << 10
	maxReadBody = 4 << 20
)

// lastApplied is the annotation kubectl apply keeps the object it applied in, Secret values and all.
const lastApplied = "kubectl.kubernetes.io/last-applied-configuration"

// keptBody is what the record keeps of a write's body to r: the body with its secrets redacted, or why
// none is kept. Whole says whether body is all of it.
func keptBody(r Request, body []byte, whole bool) (json.RawMessage, string) {
	if !whole {
		return nil, OmittedTooLarge
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, ""
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return nil, OmittedNotJSON
	}
	v = redact(v, r)
	out, err := json.Marshal(v)
	if err != nil {
		return nil, OmittedNotJSON
	}
	if len(out) > maxKeptBody {
		return nil, OmittedTooLarge
	}
	return out, ""
}

// redact takes the secrets out of a write's body to r: the object (or patch) it sends, at the top, is a
// Secret when r is to secrets, a TokenReview when to tokenreviews; and any object anywhere in it that
// says it is one (an item of a List) is redacted as one.
func redact(v any, r Request) any {
	top := ""
	if r.Resource {
		switch {
		case r.APIGroup == "" && r.Kind == "secrets" && r.Subresource == "":
			top = "Secret"
		case r.APIGroup == "authentication.k8s.io" && r.Kind == "tokenreviews":
			top = "TokenReview"
		}
	}
	if list, ok := v.([]any); ok && top == "Secret" { // a JSON patch to a Secret: none of its values is kept
		for _, op := range list {
			if m, ok := op.(map[string]any); ok {
				if _, has := m["value"]; has {
					m["value"] = Redacted
				}
			}
		}
		return list
	}
	return walk(v, top)
}

// walk redacts v, which is of kind (none: whatever it says it is), and what is in it.
func walk(v any, kind string) any {
	switch x := v.(type) {
	case map[string]any:
		if k, ok := x["kind"].(string); ok && kind == "" {
			kind = k
		}
		switch kind {
		case "Secret":
			redactSecret(x)
		case "TokenReview":
			if spec, ok := x["spec"].(map[string]any); ok {
				if _, has := spec["token"]; has {
					spec["token"] = Redacted
				}
			}
		}
		for key, item := range x {
			x[key] = walk(item, "")
		}
		return x
	case []any:
		for i, item := range x {
			x[i] = walk(item, "")
		}
		return x
	}
	return v
}

// redactSecret takes the values out of a Secret, or a patch to one: its data and stringData keep their
// keys, and the annotation of what kubectl last applied goes.
func redactSecret(m map[string]any) {
	for _, field := range []string{"data", "stringData"} {
		switch d := m[field].(type) {
		case map[string]any:
			for k := range d {
				d[k] = Redacted
			}
		case nil:
		default:
			m[field] = Redacted
		}
	}
	if meta, ok := m["metadata"].(map[string]any); ok {
		if ann, ok := meta["annotations"].(map[string]any); ok {
			for k := range ann {
				if strings.EqualFold(k, lastApplied) {
					ann[k] = Redacted
				}
			}
		}
	}
}
