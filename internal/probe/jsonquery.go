package probe

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// pathStep is one step of a JSON path: a key of an object, or an index of an array.
type pathStep struct {
	key   string
	index int
	isIdx bool
}

// parseJSONPath reads a path such as data.items[0].status, $.data, or "" and $ for the whole document.
func parseJSONPath(path string) ([]pathStep, error) {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "$")
	p = strings.TrimPrefix(p, ".")
	var steps []pathStep
	for p != "" {
		switch p[0] {
		case '.':
			p = p[1:]
			if p == "" || p[0] == '.' || p[0] == '[' {
				return nil, errors.New("a dot must be followed by a key")
			}
		case '[':
			end := strings.IndexByte(p, ']')
			if end < 0 {
				return nil, errors.New("an index has no closing bracket")
			}
			inner := p[1:end]
			if n, err := strconv.Atoi(inner); err == nil && n >= 0 {
				steps = append(steps, pathStep{index: n, isIdx: true})
			} else if k, err := strconv.Unquote(inner); err == nil && len(inner) > 1 && (inner[0] == '"' || inner[0] == '\'') {
				steps = append(steps, pathStep{key: k})
			} else if len(inner) > 1 && inner[0] == '\'' && inner[len(inner)-1] == '\'' {
				steps = append(steps, pathStep{key: inner[1 : len(inner)-1]})
			} else {
				return nil, fmt.Errorf("%q is neither an index nor a quoted key", inner)
			}
			p = p[end+1:]
		default:
			end := strings.IndexAny(p, ".[")
			if end < 0 {
				end = len(p)
			}
			steps = append(steps, pathStep{key: p[:end]})
			p = p[end:]
		}
	}
	return steps, nil
}

// check reads the body as JSON, follows the path and compares what it finds with the value.
func (q *JSONQuery) check(body []byte) error {
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return errors.New("the body is not JSON")
	}
	steps, err := parseJSONPath(q.Path)
	if err != nil {
		return err
	}
	cur := doc
	for _, s := range steps {
		switch v := cur.(type) {
		case map[string]any:
			next, ok := v[s.key]
			if s.isIdx || !ok {
				return fmt.Errorf("%s: not found", q.Path)
			}
			cur = next
		case []any:
			if !s.isIdx || s.index >= len(v) {
				return fmt.Errorf("%s: not found", q.Path)
			}
			cur = v[s.index]
		default:
			return fmt.Errorf("%s: not found", q.Path)
		}
	}
	got := jsonText(cur)
	if compare(got, q.Operator, q.Value) {
		return nil
	}
	shown := got
	if len(shown) > 100 {
		shown = shown[:100] + "…"
	}
	return &seenError{got, fmt.Errorf("%s is %s, expected %s %s", q.Path, shown, q.Operator, q.Value)}
}

// jsonText is a value as a person would write it: a string without quotes, a number as it is, other
// values as JSON.
func jsonText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return "null"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// compare compares got with want: as numbers when both are, otherwise as text.
func compare(got, op, want string) bool {
	if op == "" {
		op = "=="
	}
	if op == "contains" {
		return strings.Contains(got, want)
	}
	g, gerr := strconv.ParseFloat(strings.TrimSpace(got), 64)
	w, werr := strconv.ParseFloat(strings.TrimSpace(want), 64)
	if gerr == nil && werr == nil {
		switch op {
		case "==":
			return g == w
		case "!=":
			return g != w
		case "<":
			return g < w
		case "<=":
			return g <= w
		case ">":
			return g > w
		case ">=":
			return g >= w
		}
		return false
	}
	switch op {
	case "==":
		return got == want
	case "!=":
		return got != want
	case "<":
		return got < want
	case "<=":
		return got <= want
	case ">":
		return got > want
	case ">=":
		return got >= want
	}
	return false
}
