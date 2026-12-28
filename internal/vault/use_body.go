package vault

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"maps"
	"math"
	"mime"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// A sign-in form and a sign-in route take the password in the request's body. So a body may be JSON in which
// {"$secret": "FIELD"} stands for a field of the item, as {"$input": "NAME"} stands in an input request for a value a
// person fills in; the fields have the names a command's secrets have (fieldOf). Beacon puts the values in as it
// sends the request: whoever wrote the body has the markers, and no record has more than the fields' names.

// secretKey is the one key of an object that stands for a field of the item.
const secretKey = "$secret"

const formType = "application/x-www-form-urlencoded"

// useBody is a request's body: a text sent as it is, or a value sent as JSON or as a form, with the fields it marks.
type useBody struct {
	text   string
	value  any // nil: text
	form   bool
	fields []string // each once, in the order of the body
}

func (b useBody) empty() bool { return b.value == nil && b.text == "" }

// marks reports whether the body has a place for a field.
func (b useBody) marks() bool { return len(b.fields) > 0 }

// bodyOf reads a body of the media type given. A client that has no place for an object sends one as text, so a text
// with a marker is read as the JSON it is.
func bodyOf(v any, contentType string) (useBody, error) {
	switch x := v.(type) {
	case nil:
		return useBody{}, nil
	case string:
		if !strings.Contains(x, `"`+secretKey+`"`) {
			return useBody{text: x}, nil
		}
		dec := json.NewDecoder(strings.NewReader(x))
		dec.UseNumber()
		v = nil
		if dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF {
			return useBody{}, inputErr(`a body that marks the place of a secret is JSON, also for a form: {"password": {"` + secretKey + `": "password"}}`)
		}
	}
	b := useBody{value: v}
	mt, _, _ := mime.ParseMediaType(contentType)
	switch v.(type) {
	case map[string]any:
		b.form = mt == formType
	case []any:
	default:
		return useBody{}, inputErr("body is a text, a JSON object or a list")
	}
	if !b.form && contentType != "" && mt != "application/json" && !strings.HasSuffix(mt, "+json") {
		return useBody{}, inputErr("a body given as JSON is sent as JSON, or as a form with content_type " + formType + "; for another type give it as text")
	}
	if err := b.read(v); err != nil {
		return useBody{}, err
	}
	if len(b.fields) > maxLent {
		return useBody{}, inputErr("a request takes at most 20 secrets")
	}
	return b, nil
}

// read notes the fields v marks.
func (b *useBody) read(v any) error {
	switch v := v.(type) {
	case float64:
		if math.Abs(v) >= 1<<53 {
			return inputErr("a number of the body is too large to be passed on as it is: give the body as text")
		}
	case []any:
		for _, x := range v {
			if err := b.read(x); err != nil {
				return err
			}
		}
	case map[string]any:
		field, marker, err := markerOf(v)
		if err != nil {
			return err
		}
		if marker {
			if !slices.Contains(b.fields, field) {
				b.fields = append(b.fields, field)
			}
			return nil
		}
		for _, name := range slices.Sorted(maps.Keys(v)) {
			if err := b.read(v[name]); err != nil {
				return err
			}
		}
	}
	return nil
}

// markerOf is the field v stands for when it is a marker. An object with the key and anything else is refused, so that
// nothing looks like a marker that is none.
func markerOf(v map[string]any) (field string, ok bool, err error) {
	x, has := v[secretKey]
	if !has {
		return "", false, nil
	}
	field, isText := x.(string)
	if !isText || len(v) != 1 {
		return "", false, inputErr(`the place of a secret is written {"` + secretKey + `": "FIELD"}, with nothing beside it`)
	}
	return field, true, nil
}

// with is the body as it is sent, with the fields' values by their names in the places marked.
func (b useBody) with(values map[string]string) (string, error) {
	if b.value == nil {
		return b.text, nil
	}
	var fill func(v any) any
	fill = func(v any) any {
		switch v := v.(type) {
		case []any:
			out := make([]any, len(v))
			for i, x := range v {
				out[i] = fill(x)
			}
			return out
		case map[string]any:
			if field, marker, _ := markerOf(v); marker {
				return values[field]
			}
			out := make(map[string]any, len(v))
			for name, x := range v {
				out[name] = fill(x)
			}
			return out
		}
		return v
	}
	full := fill(b.value)
	if b.form {
		return formOf(full.(map[string]any))
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(full); err != nil {
		return "", inputErr("the body cannot be sent as JSON")
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

// formOf is an object as a form sends it: a text, a number, true or false in each field, or a list of them for a field
// that is there more than once.
func formOf(object map[string]any) (string, error) {
	form := url.Values{}
	for name, v := range object {
		values, several := v.([]any)
		if !several {
			values = []any{v}
		}
		for _, v := range values {
			switch v := v.(type) {
			case nil:
				form.Add(name, "")
			case string:
				form.Add(name, v)
			case bool:
				form.Add(name, strconv.FormatBool(v))
			case float64:
				form.Add(name, strconv.FormatFloat(v, 'f', -1, 64))
			case json.Number:
				form.Add(name, v.String())
			default:
				return "", inputErr("a form's field is text, a number, true or false, or a list of them")
			}
		}
	}
	return form.Encode(), nil
}

// contentType is what the caller says the body is, in its own place or among the headers.
func (in UseInput) contentType() string {
	if in.ContentType != "" {
		return in.ContentType
	}
	for name, value := range in.Headers {
		if headerKey(name) == "content-type" {
			return value
		}
	}
	return ""
}

// typeOf is the media type the request has when the caller gives none.
func (b useBody) typeOf() string {
	if b.value == nil {
		return ""
	}
	return "application/json"
}

// carried is what a request takes of an item.
type carried struct {
	values  map[string]string // the fields the body marks, by their names there
	secrets []string          // what no answer may hold
	codes   []string          // TOTP codes, which are put out of an answer: one is worth nothing once it was used
}

// carry reads out of c what the request with body takes, once fit has nothing against the secrets among it. The item's
// own secret is looked for in every answer, also when this request does not have it: an earlier one may have brought it
// there.
func (s *Service) carry(row *itemRow, c *Content, body useBody, fit func(secret string) error) (carried, error) {
	out := carried{values: map[string]string{}}
	add := func(secret string) error {
		if secret == "" || slices.Contains(out.secrets, secret) {
			return nil
		}
		out.secrets = append(out.secrets, secret)
		return fit(secret)
	}
	var own string
	switch {
	case c.Login != nil:
		own = str(c.Login.Password)
	case c.API != nil:
		own = str(c.API.Secret)
	}
	if err := add(own); err != nil {
		return carried{}, err
	}
	for _, name := range body.fields {
		v, err := s.fieldNow(row.Type, c, name)
		if err != nil {
			return carried{}, err
		}
		out.values[name] = v.value
		switch {
		case v.name == "totp" && !v.custom:
			out.codes = append(out.codes, v.value)
		case v.secret:
			if err := add(v.value); err != nil {
				return carried{}, err
			}
		}
	}
	if c.Login != nil && own != "" { // a service that has the password can write HTTP Basic too
		out.secrets = append(out.secrets, basicOf(c.Login))
	}
	return out, nil
}

// placedNames are for the record the fields of the item a body has.
func placedNames(typ string, fields []string) string {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = cmp.Or(fieldName(typ, f), "secret")
	}
	slices.Sort(names)
	return strings.Join(slices.Compact(names), ", ")
}
