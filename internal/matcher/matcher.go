// Package matcher holds label matchers as Alertmanager writes and applies them: name="value", name!="value",
// name=~"regexp" and name!~"regexp", a regular expression matching the whole value and a missing label
// being the empty value. Silences, inhibit rules and notification rules all match alerts with it.
package matcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Op is how a matcher compares a label's value.
type Op string

// The four operators.
const (
	Equal     Op = "="
	NotEqual  Op = "!="
	Regexp    Op = "=~"
	NotRegexp Op = "!~"
)

// MaxValue is the longest value, or regular expression, a matcher has.
const MaxValue = 512

// Matcher matches one label.
type Matcher struct {
	Name  string
	Op    Op
	Value string
	re    *regexp.Regexp // of Regexp and NotRegexp, anchored
}

var (
	nameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	textRe = regexp.MustCompile(`^\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*(=~|!~|!=|=)\s*((?s:.*?))\s*$`)
)

// New makes a matcher, compiling its regular expression.
func New(name string, op Op, value string) (Matcher, error) {
	m := Matcher{Name: name, Op: op, Value: value}
	if !nameRe.MatchString(name) {
		return m, fmt.Errorf("%q is not a label name (letters, digits and _, not starting with a digit)", name)
	}
	if len(value) > MaxValue {
		return m, fmt.Errorf("the value of %s is longer than %d bytes", name, MaxValue)
	}
	switch op {
	case Equal, NotEqual:
	case Regexp, NotRegexp:
		re, err := regexp.Compile("^(?:" + value + ")$")
		if err != nil {
			return m, fmt.Errorf("%s: %q is not a regular expression: %w", name, value, err)
		}
		m.re = re
	default:
		return m, fmt.Errorf("%s: the operator is one of =, !=, =~ and !~, not %q", name, op)
	}
	return m, nil
}

// FromParts makes a matcher from Alertmanager's API form: a value, whether it is a regular expression, and
// whether it is to match (true) or not to.
func FromParts(name, value string, isRegex, isEqual bool) (Matcher, error) {
	op := Equal
	switch {
	case isRegex && isEqual:
		op = Regexp
	case isRegex:
		op = NotRegexp
	case !isEqual:
		op = NotEqual
	}
	return New(name, op, value)
}

// Parse reads one matcher as Alertmanager writes it: name, operator and a value that may stand in double
// quotes (with \" \\ and \n inside them).
func Parse(s string) (Matcher, error) {
	p := textRe.FindStringSubmatch(s)
	if p == nil {
		return Matcher{}, fmt.Errorf("%q is not a matcher such as service=\"example.com\" or env=~\"prod|stage\"", s)
	}
	value := p[3]
	if strings.HasPrefix(value, `"`) {
		if len(value) < 2 || !strings.HasSuffix(value, `"`) || strings.HasSuffix(value, `\"`) && !strings.HasSuffix(value, `\\"`) {
			return Matcher{}, fmt.Errorf("%q: the quoted value does not end", s)
		}
		var err error
		if value, err = unquote(value[1 : len(value)-1]); err != nil {
			return Matcher{}, fmt.Errorf("%q: %w", s, err)
		}
	} else if strings.ContainsAny(value, "\"\n") {
		return Matcher{}, fmt.Errorf("%q: put a value with quotes or line breaks in double quotes", s)
	}
	return New(p[1], Op(p[2]), value)
}

func unquote(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			return "", errors.New(`a " inside the value is written \"`)
		case c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\'):
			i++
			b.WriteByte(s[i])
		case c == '\\' && i+1 < len(s) && s[i+1] == 'n':
			i++
			b.WriteByte('\n')
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

// String writes the matcher as Parse reads it, its value in double quotes.
func (m Matcher) String() string {
	return m.Name + string(m.Op) + `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(m.Value) + `"`
}

// IsRegex and IsEqual are the matcher in Alertmanager's API form (FromParts).
func (m Matcher) IsRegex() bool { return m.Op == Regexp || m.Op == NotRegexp }

// IsEqual reports whether the matcher asks for a match (= and =~) rather than none.
func (m Matcher) IsEqual() bool { return m.Op == Equal || m.Op == Regexp }

// Matches reports whether a label's value matches; a label an alert does not have is "".
func (m Matcher) Matches(v string) bool {
	switch m.Op {
	case Equal:
		return v == m.Value
	case NotEqual:
		return v != m.Value
	}
	re := m.re
	if re == nil { // a matcher made as a literal, not by New
		var err error
		if re, err = regexp.Compile("^(?:" + m.Value + ")$"); err != nil {
			return false
		}
	}
	return re.MatchString(v) == (m.Op == Regexp)
}

// MarshalJSON writes the matcher as its text.
func (m Matcher) MarshalJSON() ([]byte, error) { return json.Marshal(m.String()) }

// UnmarshalJSON reads a matcher from its text, or from Alertmanager's API object (name, value, isRegex,
// isEqual, the last true when left out).
func (m *Matcher) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		x, err := Parse(s)
		*m = x
		return err
	}
	var o struct {
		Name    string `json:"name"`
		Value   string `json:"value"`
		IsRegex bool   `json:"isRegex"`
		IsEqual *bool  `json:"isEqual"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		return errors.New(`a matcher is text such as service="example.com", or {"name", "value", "isRegex", "isEqual"}`)
	}
	x, err := FromParts(o.Name, o.Value, o.IsRegex, o.IsEqual == nil || *o.IsEqual)
	*m = x
	return err
}

// Set is matchers that must all match.
type Set []Matcher

// ParseAll reads each text as one matcher.
func ParseAll(texts []string) (Set, error) {
	out := make(Set, 0, len(texts))
	for _, t := range texts {
		m, err := Parse(t)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// ParseList reads matchers separated by commas, as a command line gives them, with or without braces:
// alertname=ServiceDown,service=~"a|b". A comma inside double quotes belongs to the value.
func ParseList(s string) (Set, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
		s = s[1 : len(s)-1]
	}
	var parts []string
	quoted, start := false, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && quoted:
			i++
		case s[i] == '"':
			quoted = !quoted
		case s[i] == ',' && !quoted:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	if rest := s[start:]; strings.TrimSpace(rest) != "" || len(parts) > 0 {
		parts = append(parts, rest)
	}
	return ParseAll(parts)
}

// FromLabels is the set that asks for each label to equal its value, by name.
func FromLabels(labels map[string]string) (Set, error) {
	names := make([]string, 0, len(labels))
	for k := range labels {
		names = append(names, k)
	}
	sortStrings(names)
	out := make(Set, 0, len(names))
	for _, k := range names {
		m, err := New(k, Equal, labels[k])
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// Matches reports whether every matcher matches the labels; a set without matchers matches all.
func (s Set) Matches(labels map[string]string) bool {
	for _, m := range s {
		if !m.Matches(labels[m.Name]) {
			return false
		}
	}
	return true
}

// MatchesEmpty reports whether every matcher matches the empty value: such a set selects alerts by nothing
// they carry, so it covers alerts nobody thought of. Alertmanager refuses it for a silence.
func (s Set) MatchesEmpty() bool {
	for _, m := range s {
		if !m.Matches("") {
			return false
		}
	}
	return true
}

// Strings are the matchers as text.
func (s Set) Strings() []string {
	out := make([]string, 0, len(s))
	for _, m := range s {
		out = append(out, m.String())
	}
	return out
}

// String joins the matchers with commas.
func (s Set) String() string { return strings.Join(s.Strings(), ",") }
