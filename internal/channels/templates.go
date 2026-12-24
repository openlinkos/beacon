package channels

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
)

// A channel may say firing, recovery and reminders in its own words: a title and a body, each a Go
// text/template. A placeholder in braces, {monitor}, is short for its field, {{.Monitor}}; with the
// template's own syntax a message can choose ({{if eq .Event "resolved"}}…{{end}}) and use a few
// functions (upper, lower, trim, default). Nothing else is allowed: no range, no other templates, no
// printf or call, so that a template is quick, small and says only what its data holds. A channel
// without templates says what it always has. The webhook's JSON keeps its fields (alert.url and the
// rest) whatever the templates say.

// Placeholders are the names a template may use in braces, each the field of TemplateData that is its
// title-cased name (url is .URL).
var Placeholders = []string{"monitor", "status", "reason", "locations", "url", "time", "severity", "title", "event"}

// TemplateData is what a template is executed with.
type TemplateData struct {
	Monitor   string // the monitor's name, or the alert's title when it has no monitor
	Status    string // Firing, Severity raised, Alert added, Still firing, Resolved or Test, in the channels' language
	Event     string // firing, severity_raised, alert_added, silence_ended, ack_ended, reminder, resolved or test
	Reason    string // why it fails, such as http_status
	Locations string // the probe locations failing it, comma-separated
	URL       string // the incident's page
	Time      string // when it fired or recovered, or when this is said, such as 2026-12-02 15:04 UTC
	Severity  string // Critical, Warning or Info, in the channels' language
	Title     string // Beacon's own title, such as [Firing] Shop is down
}

// Limits of a channel's templates and of what they make.
const (
	maxTitleTemplate = 300
	maxBodyTemplate  = 4000
	maxTitle         = 250
	maxBody          = 4000
)

// templateFuncs are the functions a template may call, with text/template's comparisons and logic.
var templateFuncs = template.FuncMap{
	"upper": strings.ToUpper,
	"lower": strings.ToLower,
	"trim":  strings.TrimSpace,
	"default": func(def, v string) string {
		if strings.TrimSpace(v) == "" {
			return def
		}
		return v
	},
}

var allowedFuncs = []string{"upper", "lower", "trim", "default", "eq", "ne", "lt", "le", "gt", "ge", "and", "or", "not", "len"}

var placeholderRe = regexp.MustCompile(`\{(` + strings.Join(Placeholders, "|") + `)\}`)

// expand turns the placeholders in braces into their fields, leaving {{…}} alone.
func expand(s string) string {
	var b strings.Builder
	last := 0
	for _, m := range placeholderRe.FindAllStringSubmatchIndex(s, -1) {
		start, end := m[0], m[1]
		if start > 0 && s[start-1] == '{' || end < len(s) && s[end] == '}' {
			continue
		}
		b.WriteString(s[last:start])
		name := s[m[2]:m[3]]
		if name == "url" {
			b.WriteString("{{.URL}}")
		} else {
			b.WriteString("{{." + strings.ToUpper(name[:1]) + name[1:] + "}}")
		}
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// fields are TemplateData's fields, which a template may read.
var fields = []string{"Monitor", "Status", "Event", "Reason", "Locations", "URL", "Time", "Severity", "Title"}

// parseTemplate reads a template of a channel (what names the title or body, for errors), refusing what
// it may not do.
func parseTemplate(what, src string, limit int) (*template.Template, error) {
	if utf8.RuneCountInString(src) > limit {
		return nil, fmt.Errorf("%s: at most %d characters", what, limit)
	}
	if strings.ContainsFunc(src, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' }) {
		return nil, fmt.Errorf("%s: text without control characters", what)
	}
	t, err := template.New(what).Funcs(templateFuncs).Option("missingkey=error").Parse(expand(src))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, cleanParseError(err))
	}
	if len(t.Templates()) > 1 {
		return nil, fmt.Errorf("%s: define and block are not allowed", what)
	}
	if err := checkNode(t.Root); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return t, nil
}

// cleanParseError drops the template's name and line from text/template's message.
func cleanParseError(err error) error {
	msg := err.Error()
	if i := strings.Index(msg, ": "); strings.HasPrefix(msg, "template: ") && i >= 0 {
		if j := strings.Index(msg[i+2:], ": "); j >= 0 {
			msg = msg[i+2+j+2:]
		}
	}
	return errors.New(msg)
}

// checkNode refuses what a template may not do: loops, other templates, functions outside the set and
// fields TemplateData does not have.
func checkNode(n parse.Node) error {
	switch n := n.(type) {
	case nil:
		return nil
	case *parse.ListNode:
		if n == nil {
			return nil
		}
		for _, c := range n.Nodes {
			if err := checkNode(c); err != nil {
				return err
			}
		}
	case *parse.TextNode, *parse.CommentNode:
	case *parse.ActionNode:
		return checkNode(n.Pipe)
	case *parse.IfNode:
		return checkBranch(&n.BranchNode)
	case *parse.WithNode:
		return checkBranch(&n.BranchNode)
	case *parse.RangeNode, *parse.BreakNode, *parse.ContinueNode:
		return errors.New("range is not allowed")
	case *parse.TemplateNode:
		return errors.New("template is not allowed")
	case *parse.PipeNode:
		if n == nil {
			return nil
		}
		for _, c := range n.Cmds {
			if err := checkNode(c); err != nil {
				return err
			}
		}
	case *parse.CommandNode:
		for _, a := range n.Args {
			if err := checkNode(a); err != nil {
				return err
			}
		}
	case *parse.IdentifierNode:
		if !slices.Contains(allowedFuncs, n.Ident) {
			return fmt.Errorf("%s is not allowed; use upper, lower, trim, default, eq, ne, and, or, not or len", n.Ident)
		}
	case *parse.FieldNode:
		if len(n.Ident) != 1 || !slices.Contains(fields, n.Ident[0]) {
			return fmt.Errorf(".%s is not a field; use %s", strings.Join(n.Ident, "."), placeholderList())
		}
	case *parse.ChainNode:
		return errors.New("only plain fields such as .Monitor are allowed")
	case *parse.VariableNode:
		if len(n.Ident) > 1 {
			return errors.New("only plain fields such as .Monitor are allowed")
		}
	case *parse.StringNode, *parse.NumberNode, *parse.BoolNode, *parse.DotNode, *parse.NilNode:
	default:
		return fmt.Errorf("%s is not allowed", n)
	}
	return nil
}

func checkBranch(b *parse.BranchNode) error {
	for _, c := range []parse.Node{b.Pipe, b.List, b.ElseList} {
		if c == nil || c == (*parse.ListNode)(nil) || c == (*parse.PipeNode)(nil) {
			continue
		}
		if err := checkNode(c); err != nil {
			return err
		}
	}
	return nil
}

func placeholderList() string {
	out := make([]string, len(Placeholders))
	for i, p := range Placeholders {
		out[i] = "{" + p + "}"
	}
	return strings.Join(out, ", ")
}

// CheckTemplates says what is wrong with a channel's title and body templates, if anything; a template
// left empty is the channel's usual wording.
func CheckTemplates(title, body string) error {
	if strings.ContainsAny(title, "\r\n") {
		return fmt.Errorf("%w: title_template: one line", ErrBadInput)
	}
	for _, t := range []struct {
		what, src string
		limit     int
	}{{"title_template", title, maxTitleTemplate}, {"body_template", body, maxBodyTemplate}} {
		if strings.TrimSpace(t.src) == "" {
			continue
		}
		tmpl, err := parseTemplate(t.what, t.src, t.limit)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrBadInput, err)
		}
		if _, err := execute(tmpl, sampleData(i18n.EN, "firing", time.Now()), maxBody); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrBadInput, t.what, err)
		}
	}
	return nil
}

// limited is a writer that takes at most n bytes, and then fails, which stops the template.
type limited struct {
	b strings.Builder
	n int
}

var errTooLong = errors.New("the message it makes is too long")

func (l *limited) Write(p []byte) (int, error) {
	if l.b.Len()+len(p) > l.n {
		return 0, errTooLong
	}
	return l.b.Write(p)
}

func execute(t *template.Template, d TemplateData, limit int) (string, error) {
	w := &limited{n: limit}
	if err := t.Execute(w, d); err != nil {
		if errors.Is(err, errTooLong) {
			return "", errTooLong
		}
		return "", cleanParseError(err)
	}
	return w.b.String(), nil
}

// statusWord is an event in the channels' language, for {status}.
func statusWord(l i18n.Lang, event string) string {
	switch event {
	case "resolved":
		return i18n.T(l, "Resolved")
	case bridge.EventReminder, bridge.EventSilenceEnded, bridge.EventAckEnded:
		return i18n.T(l, "Still firing")
	case bridge.EventSeverityRaised:
		return i18n.T(l, "Severity raised")
	case bridge.EventAlertAdded:
		return i18n.T(l, "Alert added")
	case "test":
		return i18n.T(l, "Test")
	}
	return i18n.T(l, "Firing")
}

// sampleData is what a preview shows, for the event given.
func sampleData(l i18n.Lang, event string, now time.Time) TemplateData {
	d := TemplateData{Monitor: "Shop", Status: statusWord(l, event), Event: event, Reason: "http_status", Locations: "Los Angeles, Frankfurt",
		URL: "https://status.example.com/alerts/a1b2c3", Time: now.UTC().Format("2006-01-02 15:04 UTC"), Severity: i18n.T(l, "Critical")}
	down := strings.Replace(i18n.T(l, "{name} is down"), "{name}", d.Monitor, 1) // as the alert's own title is
	d.Title = i18n.T(l, "[Firing] %s", down)
	if event == "resolved" {
		d.Title, d.Reason = i18n.T(l, "[Resolved] %s", down), ""
	}
	return d
}

// apply puts a channel's templates to a message, keeping the message's own words where a template is
// empty, fails or makes nothing.
func apply(m Message, titleSrc, bodySrc string, d TemplateData) (Message, error) {
	var firstErr error
	if strings.TrimSpace(titleSrc) != "" {
		t, err := parseTemplate("title_template", titleSrc, maxTitleTemplate)
		var out string
		if err == nil {
			out, err = execute(t, d, maxTitle*4)
		}
		out = oneLine(out, maxTitle)
		switch {
		case err != nil:
			firstErr = err
		case out != "":
			m.Title, m.Subject = out, out
		}
	}
	if strings.TrimSpace(bodySrc) != "" {
		t, err := parseTemplate("body_template", bodySrc, maxBodyTemplate)
		var out string
		if err == nil {
			out, err = execute(t, d, maxBody)
		}
		out = strings.TrimRightFunc(out, unicode.IsSpace)
		switch {
		case err != nil && firstErr == nil:
			firstErr = err
		case err == nil && strings.TrimSpace(out) != "":
			m.Text, m.Templated = out, true
		}
	}
	return m, firstErr
}

// oneLine makes a title of what a template made: one line of at most n characters.
func oneLine(s string, n int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' || r == '\t' }), " ")
	return clip(strings.TrimSpace(s), n)
}

// Preview is what a channel's templates make of a firing and a recovery, with sample values.
type Preview struct {
	Firing   PreviewMessage `json:"firing"`
	Resolved PreviewMessage `json:"resolved"`
}

// PreviewMessage is one message of a preview.
type PreviewMessage struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Preview shows what the templates make of a firing and a recovery of a sample monitor, in the
// channels' language; an error says what is wrong with them.
func (s *Service) Preview(title, body string) (Preview, error) {
	if err := CheckTemplates(title, body); err != nil {
		return Preview{}, err
	}
	now := s.d.Now()
	var out Preview
	for _, ev := range []string{"firing", "resolved"} {
		d := sampleData(s.lang(), ev, now)
		m := Message{Event: ev, Title: d.Title, Text: s.severity("critical") + " · " + monitor.Why(s.lang(), "http_status", monitor.Facts{Seen: "502", Expected: "2xx"}), URL: d.URL}
		if ev == "resolved" {
			m.Text = i18n.T(s.lang(), "Resolved after %s.", bridge.Roughly(s.lang(), 12*time.Minute))
		}
		m, err := apply(m, title, body, d)
		if err != nil {
			return Preview{}, fmt.Errorf("%w: %w", ErrBadInput, err)
		}
		pm := PreviewMessage{Title: m.Title, Text: m.Text}
		if !m.Templated && m.URL != "" {
			pm.Text += "\n" + m.URL
		}
		if ev == "firing" {
			out.Firing = pm
		} else {
			out.Resolved = pm
		}
	}
	return out, nil
}
