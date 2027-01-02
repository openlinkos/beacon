package rules

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// A rule's summary, description and labels are templates in the notation of Prometheus' rule files:
// {{ $labels.NAME }} is a label of the series the alert is about and {{ $value }} the value the expression
// gave for it. They are read here, not by text/template: a template reaches the labels and the value of
// its own series and nothing else, whoever wrote it. What is supported is what the rule sets in use
// write:
//
//	{{ $labels.instance }}  {{ .Labels.instance }}  {{ $value }}  {{ .Value }}
//	{{ $value | humanize }}  {{ humanize $value }}  {{ $value | printf "%.2f" }}  {{ printf "%.2f" $value }}
//
// with the functions humanize, humanize1024, humanizeDuration, humanizePercentage, humanizeTimestamp,
// printf (one verb), toUpper and toLower. Anything else is refused when the rule is saved.
//
// A label's value comes from whatever wrote the series: before it enters a text, control and invisible
// characters are removed and it is cut to one line.

// maxLabelValue is how much of a label's value a template takes, in characters.
const maxLabelValue = 300

type action struct {
	label string // the label it reads; "" reads the value
	fns   []call
}

type call struct {
	name   string
	format string // printf's
}

// piece is text as it is, or an action.
type piece struct {
	text string
	act  *action
}

var templateFuncs = []string{"humanize", "humanize1024", "humanizeDuration", "humanizePercentage", "humanizeTimestamp", "printf", "toUpper", "toLower"}

var (
	labelRef = regexp.MustCompile(`^(?:\$labels|\.Labels)\.([a-zA-Z_][a-zA-Z0-9_]*)$`)
	// one verb, which takes a number or a string
	printfRe = regexp.MustCompile(`^(?:[^%]|%%)*%[-+# 0]*[0-9]{0,2}(?:\.[0-9]{1,2})?([feEgGdsvq])(?:[^%]|%%)*$`)
)

// parseTemplate reads a template into its pieces.
func parseTemplate(t string) ([]piece, error) {
	var out []piece
	for t != "" {
		i := strings.Index(t, "{{")
		if i < 0 {
			out = append(out, piece{text: t})
			break
		}
		text := t[:i]
		rest := t[i+2:]
		j := closing(rest)
		if j < 0 {
			return nil, errors.New("a {{ does not close")
		}
		body := rest[:j]
		t = rest[j+2:]
		if strings.HasPrefix(body, "-") { // {{- trims the space before it
			text, body = strings.TrimRight(text, " \t\r\n"), body[1:]
		}
		if strings.HasSuffix(body, "-") { // and -}} the space after
			body, t = body[:len(body)-1], strings.TrimLeft(t, " \t\r\n")
		}
		if text != "" {
			out = append(out, piece{text: text})
		}
		act, err := parseAction(body)
		if err != nil {
			return nil, fmt.Errorf("{{%s}}: %w", body, err)
		}
		out = append(out, piece{act: act})
	}
	return out, nil
}

// closing is where the }} of an action is, past its quoted strings.
func closing(s string) int {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '}':
			if strings.HasPrefix(s[i:], "}}") {
				return i
			}
		}
	}
	return -1
}

// fields splits an action at spaces and bars, keeping quoted strings whole.
func fields(s string) ([]string, error) {
	var out []string
	for i := 0; i < len(s); {
		switch s[i] {
		case ' ', '\t', '\n', '\r':
			i++
		case '|':
			out = append(out, "|")
			i++
		case '"':
			j := i + 1
			for ; j < len(s) && s[j] != '"'; j++ {
				if s[j] == '\\' {
					j++
				}
			}
			if j >= len(s) {
				return nil, errors.New("a string does not close")
			}
			out = append(out, s[i:j+1])
			i = j + 1
		default:
			j := i
			for j < len(s) && !strings.ContainsRune(" \t\r\n|\"", rune(s[j])) {
				j++
			}
			out = append(out, s[i:j])
			i = j
		}
	}
	return out, nil
}

const templateHint = "a template reads {{ $labels.NAME }} and {{ $value }}, with humanize, humanize1024, humanizeDuration, " +
	"humanizePercentage, humanizeTimestamp, printf, toUpper or toLower"

func parseAction(body string) (*action, error) {
	fs, err := fields(body)
	if err != nil {
		return nil, err
	}
	var segs [][]string
	cur := []string{}
	for _, f := range fs {
		if f == "|" {
			segs = append(segs, cur)
			cur = []string{}
			continue
		}
		cur = append(cur, f)
	}
	segs = append(segs, cur)
	act := &action{}
	operand := func(s string) bool {
		switch {
		case s == "$value" || s == ".Value":
			return true
		case labelRef.MatchString(s):
			act.label = labelRef.FindStringSubmatch(s)[1]
			return true
		}
		return false
	}
	fn := func(fs []string) error { // a function with its arguments other than the operand
		if len(fs) == 0 {
			return errors.New(templateHint)
		}
		c := call{name: fs[0]}
		switch {
		case c.name == "printf":
			if len(fs) != 2 || !strings.HasPrefix(fs[1], `"`) {
				return errors.New(`printf takes one format, such as printf "%.2f"`)
			}
			format, err := strconv.Unquote(fs[1])
			if err != nil || !printfRe.MatchString(format) {
				return errors.New("printf takes a format with one verb of f, e, g, d, s, v and q")
			}
			c.format = format
		case !contains(templateFuncs, c.name):
			return fmt.Errorf("%s is not known here: %s", c.name, templateHint)
		case len(fs) != 1:
			return fmt.Errorf("%s takes no argument but the value", c.name)
		}
		act.fns = append(act.fns, c)
		return nil
	}
	first := segs[0]
	switch {
	case len(first) == 0:
		return nil, errors.New(templateHint)
	case len(first) == 1:
		if !operand(first[0]) {
			return nil, fmt.Errorf("%s is not known here: %s", first[0], templateHint)
		}
	default: // a function before its operand: humanize $value, printf "%.2f" $value
		if !operand(first[len(first)-1]) {
			return nil, fmt.Errorf("%s is not known here: %s", first[len(first)-1], templateHint)
		}
		if err := fn(first[:len(first)-1]); err != nil {
			return nil, err
		}
	}
	for _, seg := range segs[1:] {
		if err := fn(seg); err != nil {
			return nil, err
		}
	}
	return act, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// CheckTemplate refuses a template this package cannot expand, saying what it may hold.
func CheckTemplate(t string) error {
	_, err := parseTemplate(t)
	return err
}

// Expand fills a template with the labels and the value of one series. A label the series does not have
// is empty; a template that does not parse is returned as it is, which Check refuses before a rule is kept.
func Expand(t string, labels map[string]string, value float64) string {
	if !strings.Contains(t, "{{") {
		return t
	}
	pieces, err := parseTemplate(t)
	if err != nil {
		return t
	}
	var b strings.Builder
	for _, p := range pieces {
		if p.act == nil {
			b.WriteString(p.text)
			continue
		}
		b.WriteString(p.act.run(labels, value))
	}
	return b.String()
}

func (a *action) run(labels map[string]string, value float64) string {
	var v any = value
	if a.label != "" {
		v = store.CleanText(labels[a.label], maxLabelValue, false)
	}
	for _, c := range a.fns {
		switch c.name {
		case "toUpper":
			v = strings.ToUpper(text(v))
		case "toLower":
			v = strings.ToLower(text(v))
		case "printf":
			v = printf(c.format, v)
		default:
			f, ok := number(v)
			if !ok {
				continue // what is no number stays as it is
			}
			switch c.name {
			case "humanize":
				v = humanize(f)
			case "humanize1024":
				v = humanize1024(f)
			case "humanizeDuration":
				v = humanizeDuration(f)
			case "humanizePercentage":
				v = fmt.Sprintf("%.4g%%", f*100)
			case "humanizeTimestamp":
				v = humanizeTimestamp(f)
			}
		}
	}
	return text(v)
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return FormatValue(x)
	}
	return ""
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil
	}
	return 0, false
}

// printf formats v with a format of one verb: a number for the verbs of numbers, text for the others.
func printf(format string, v any) string {
	verb := printfRe.FindStringSubmatch(format)[1]
	switch verb {
	case "s", "q", "v":
		return fmt.Sprintf(format, text(v))
	case "d":
		f, ok := number(v)
		if !ok {
			return text(v)
		}
		return fmt.Sprintf(format, int64(f))
	}
	f, ok := number(v)
	if !ok {
		return text(v)
	}
	return fmt.Sprintf(format, f)
}

// FormatValue writes a value as an alert's annotation has it: the shortest text that reads back the same.
func FormatValue(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func humanize(v float64) string {
	if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Sprintf("%.4g", v)
	}
	if math.Abs(v) >= 1 {
		prefix := ""
		for _, p := range []string{"k", "M", "G", "T", "P", "E", "Z", "Y"} {
			if math.Abs(v) < 1000 {
				break
			}
			prefix = p
			v /= 1000
		}
		return fmt.Sprintf("%.4g%s", v, prefix)
	}
	prefix := ""
	for _, p := range []string{"m", "u", "n", "p", "f", "a", "z", "y"} {
		if math.Abs(v) >= 1 {
			break
		}
		prefix = p
		v *= 1000
	}
	return fmt.Sprintf("%.4g%s", v, prefix)
}

func humanize1024(v float64) string {
	if math.Abs(v) <= 1 || math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Sprintf("%.4g", v)
	}
	prefix := ""
	for _, p := range []string{"ki", "Mi", "Gi", "Ti", "Pi", "Ei", "Zi", "Yi"} {
		if math.Abs(v) < 1024 {
			break
		}
		prefix = p
		v /= 1024
	}
	return fmt.Sprintf("%.4g%s", v, prefix)
}

func humanizeDuration(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Sprintf("%.4g", v)
	}
	if v == 0 {
		return "0s"
	}
	if math.Abs(v) >= 1 {
		sign := ""
		if v < 0 {
			sign, v = "-", -v
		}
		if v > math.MaxInt64/2 {
			return sign + fmt.Sprintf("%.4gs", v)
		}
		n := int64(v)
		days, hours, minutes, seconds := n/86400, n/3600%24, n/60%60, n%60
		switch {
		case days != 0:
			return fmt.Sprintf("%s%dd %dh %dm %ds", sign, days, hours, minutes, seconds)
		case hours != 0:
			return fmt.Sprintf("%s%dh %dm %ds", sign, hours, minutes, seconds)
		case minutes != 0:
			return fmt.Sprintf("%s%dm %ds", sign, minutes, seconds)
		}
		return fmt.Sprintf("%s%.4gs", sign, v)
	}
	prefix := ""
	for _, p := range []string{"m", "u", "n", "p", "f", "a", "z", "y"} {
		if math.Abs(v) >= 1 {
			break
		}
		prefix = p
		v *= 1000
	}
	return fmt.Sprintf("%.4g%ss", v, prefix)
}

func humanizeTimestamp(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e11 {
		return fmt.Sprintf("%.4g", v)
	}
	sec, frac := math.Modf(v)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC().Format("2006-01-02 15:04:05.999 -0700 MST")
}
