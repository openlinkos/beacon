package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// checkBody says what of v, a JSON body, the operation's description does not take. A field it does not name is
// refused even where the description is silent about others, as the handlers read a body strictly.
func (o *Operation) checkBody(v any) error {
	s, _ := o.Body.(map[string]any)
	fields, _ := s["properties"].(map[string]any)
	if _, said := s["additionalProperties"]; !said && len(fields) > 0 && s["allOf"] == nil && s["oneOf"] == nil && s["anyOf"] == nil {
		s = maps.Clone(s)
		s["additionalProperties"] = false
	}
	return checkBody(s, v, "")
}

// checkBody says what of v, a JSON value with its numbers as float64 or json.Number, does not satisfy schema,
// an operation's (Operation.Body), by its place in the body; nil when it does. It knows the words openapi.yaml
// uses and passes over any other. A field that is null is one left out, as the handlers read it. A blank
// ({"$input": NAME}) stands for text given later: its place has to take text, and what else the schema says of
// that text is not asked.
func checkBody(schema, v any, at string) error {
	s, _ := schema.(map[string]any)
	if s == nil || v == nil {
		return nil
	}
	if m, ok := v.(map[string]any); ok {
		if _, blank, err := blankOf(m); err != nil {
			return err
		} else if blank {
			if types := schemaTypes(s); len(types) > 0 && !slices.Contains(types, "string") {
				return fmt.Errorf("%s is %s, and what a person fills in is text", placeName(at), typeWords(types))
			}
			return anyForm(s, v, at)
		}
	}
	if types := schemaTypes(s); len(types) > 0 && !slices.ContainsFunc(types, func(t string) bool { return isType(v, t) }) {
		return fmt.Errorf("%s is %s", placeName(at), typeWords(types))
	}
	if list := sequence(s["enum"]); len(list) > 0 && !slices.ContainsFunc(list, func(x any) bool { return fmt.Sprint(x) == fmt.Sprint(v) }) {
		words := make([]string, 0, len(list))
		for _, x := range list {
			words = append(words, fmt.Sprint(x))
		}
		return fmt.Errorf("%s is one of %s", placeName(at), strings.Join(words, ", "))
	}
	if err := checkForm(s, v, at); err != nil {
		return err
	}
	return anyForm(s, v, at)
}

// checkForm is what a schema says of an object, a list, a text or a number.
func checkForm(s map[string]any, v any, at string) error {
	switch v := v.(type) {
	case map[string]any:
		return checkFields(s, v, at)
	case []any:
		return checkItems(s, v, at)
	case string:
		return checkText(s, v, at)
	case float64, json.Number:
		return checkNumber(s, v, at)
	}
	return nil
}

// anyForm checks v against the schemas s is made of: all of allOf, one of oneOf or anyOf.
func anyForm(s map[string]any, v any, at string) error {
	for _, x := range sequence(s["allOf"]) {
		if err := checkBody(x, v, at); err != nil {
			return err
		}
	}
	for _, word := range []string{"oneOf", "anyOf"} {
		forms := sequence(s[word])
		var why []string
		for _, x := range forms {
			err := checkBody(x, v, at)
			if err == nil {
				why = nil
				break
			}
			if !slices.Contains(why, err.Error()) {
				why = append(why, err.Error())
			}
		}
		if len(why) > 0 {
			return errors.New(strings.Join(why, ", or "))
		}
	}
	return nil
}

func checkFields(s, v map[string]any, at string) error {
	for _, x := range sequence(s["required"]) {
		if name, _ := x.(string); v[name] == nil {
			return fmt.Errorf("%s is required", placeOf(at, name))
		}
	}
	fields, _ := s["properties"].(map[string]any)
	rest, others := s["additionalProperties"]
	for _, name := range slices.Sorted(maps.Keys(v)) {
		next := placeOf(at, name)
		if field, ok := fields[name]; ok {
			if err := checkBody(field, v[name], next); err != nil {
				return err
			}
			continue
		}
		if !others || rest == true {
			continue
		}
		if rest == false {
			return fmt.Errorf("there is no %s; %s has %s", next, placeName(at), strings.Join(slices.Sorted(maps.Keys(fields)), ", "))
		}
		if err := checkBody(rest, v[name], next); err != nil {
			return err
		}
	}
	if n, ok := bound(s, "minProperties"); ok && float64(len(v)) < n {
		return fmt.Errorf("%s has at least %v fields", placeName(at), n)
	}
	return nil
}

func checkItems(s map[string]any, v []any, at string) error {
	if n, ok := bound(s, "minItems"); ok && float64(len(v)) < n {
		return fmt.Errorf("%s lists at least %v", placeName(at), n)
	}
	if n, ok := bound(s, "maxItems"); ok && float64(len(v)) > n {
		return fmt.Errorf("%s lists at most %v", placeName(at), n)
	}
	for i, x := range v {
		if err := checkBody(s["items"], x, at+"["+strconv.Itoa(i)+"]"); err != nil {
			return err
		}
	}
	return nil
}

func checkText(s map[string]any, v, at string) error {
	if n, ok := bound(s, "minLength"); ok && float64(utf8.RuneCountInString(v)) < n {
		return fmt.Errorf("%s has at least %v characters", placeName(at), n)
	}
	if n, ok := bound(s, "maxLength"); ok && float64(utf8.RuneCountInString(v)) > n {
		return fmt.Errorf("%s has at most %v characters", placeName(at), n)
	}
	if p, _ := s["pattern"].(string); p != "" {
		if re, err := regexp.Compile(p); err == nil && !re.MatchString(v) {
			return fmt.Errorf("%s matches %s", placeName(at), p)
		}
	}
	return nil
}

func checkNumber(s map[string]any, v any, at string) error {
	x := number(v)
	if n, ok := bound(s, "minimum"); ok && x < n {
		return fmt.Errorf("%s is at least %v", placeName(at), n)
	}
	if n, ok := bound(s, "maximum"); ok && x > n {
		return fmt.Errorf("%s is at most %v", placeName(at), n)
	}
	return nil
}

// schemaTypes are the types s takes; none: it does not say.
func schemaTypes(s map[string]any) []string {
	if t, ok := s["type"].(string); ok {
		return []string{t}
	}
	var out []string
	for _, x := range sequence(s["type"]) {
		if t, ok := x.(string); ok {
			out = append(out, t)
		}
	}
	return out
}

var typeName = map[string]string{"object": "an object", "array": "a list", "string": "text", "integer": "a whole number", "number": "a number", "boolean": "true or false"}

func typeWords(types []string) string {
	var out []string
	for _, t := range types {
		if w := typeName[t]; w != "" {
			out = append(out, w)
		}
	}
	return strings.Join(out, " or ")
}

func isType(v any, t string) bool {
	switch v := v.(type) {
	case map[string]any:
		return t == "object"
	case []any:
		return t == "array"
	case string:
		return t == "string"
	case bool:
		return t == "boolean"
	case float64, json.Number:
		x := number(v)
		return t == "number" || t == "integer" && x == math.Trunc(x)
	}
	return false
}

func number(v any) float64 {
	switch v := v.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case json.Number:
		x, _ := v.Float64()
		return x
	}
	return 0
}

// bound is the number s gives for word, as openapi.yaml or JSON has it.
func bound(s map[string]any, word string) (float64, bool) {
	switch s[word].(type) {
	case int, float64, json.Number:
		return number(s[word]), true
	}
	return 0, false
}

// placeName names a place of the body in a sentence.
func placeName(at string) string {
	if at == "" {
		return "the body"
	}
	return at
}

var plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// placeOf is the place of the field key of the object at a place.
func placeOf(at, key string) string {
	switch {
	case !plainKey.MatchString(key):
		return at + "[" + strconv.QuoteToASCII(key) + "]"
	case at != "":
		return at + "." + key
	}
	return key
}
