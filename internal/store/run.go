package store

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// An agent run, and why it acts: what a client says it is doing a piece of work for, so that everything
// one run did can be found again. A run is ALERT/DELIVERY when a hook woke the agent (the alert group's id
// and the hook's delivery, which the wake carries), or one id of the caller's own. The reason is one line
// in the caller's words. Beacon keeps both as given, on the sessions, command records, file transfers,
// Kubernetes requests and audit entries the call produced, and checks neither: it records, it does not
// judge.

// RunHeader names the agent run an HTTP request acts for, on the REST API, MCP and the Kubernetes proxy;
// ReasonHeader says why, in one line. Over SSH they are the environment variables RunEnv and ReasonEnv
// (ssh -o SetEnv=BEACON_RUN=…).
const (
	RunHeader    = "X-Beacon-Run"
	ReasonHeader = "X-Beacon-Reason"
	RunEnv       = "BEACON_RUN"
	ReasonEnv    = "BEACON_REASON"
)

// MaxReason is the most characters of a reason kept; a longer one is cut, ending in ….
const MaxReason = 500

// ValidRun reports whether run names an agent run: one id, or two joined by a slash (ALERT/DELIVERY),
// each of 1 to 64 letters, digits, dashes, underscores and dots, and neither "." nor "..".
func ValidRun(run string) bool {
	parts := strings.Split(run, "/")
	if len(parts) > 2 {
		return false
	}
	for _, id := range parts {
		if id == "" || id == "." || id == ".." || len(id) > 64 || strings.ContainsFunc(id, func(r rune) bool { return !plainID(r) }) {
			return false
		}
	}
	return true
}

func plainID(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.'
}

// CleanReason is a reason as Beacon keeps it: one line of at most MaxReason characters, cleaned as text
// from outside Beacon is (CleanText).
func CleanReason(s string) string { return CleanText(s, MaxReason, false) }

const (
	lineSeparator      = 0x2028
	paragraphSeparator = 0x2029
)

var termEscapes = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[@-Z\\^_=>]`)

// CleanText makes text from outside Beacon safe to show: valid UTF-8, without terminal escapes, control
// characters or invisible format characters (bidirectional controls, zero-width characters, Unicode
// tags), at most limit characters (the last one … when cut). Unless multiline, line breaks and tabs
// become spaces and runs of spaces one.
func CleanText(s string, limit int, multiline bool) string {
	s = strings.ToValidUTF8(s, string(utf8.RuneError))
	s = termEscapes.ReplaceAllString(s, "")
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == lineSeparator || r == paragraphSeparator:
			if multiline {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		case r == '\t':
			if multiline {
				b.WriteByte('\t')
			} else {
				b.WriteByte(' ')
			}
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			// dropped: carriage returns, escapes, bidirectional controls, zero-width characters, tags
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	if multiline {
		out = strings.TrimSpace(out)
	} else {
		out = strings.Join(strings.Fields(out), " ")
	}
	if utf8.RuneCountInString(out) > limit {
		out = string([]rune(out)[:limit-1]) + "…"
	}
	return out
}

// Cause is why a change is made, as whoever made it said: the agent run it was for and the reason. The
// writers that record a change with it take one at most.
type Cause struct{ Run, Reason string }

func causeOf(why []Cause) Cause {
	if len(why) == 0 {
		return Cause{}
	}
	return why[0]
}

// causeContext is the cause as an audit event's context keeps it.
func causeContext(why []Cause) string {
	c := causeOf(why)
	return contextOf(AuditEntry{Run: c.Run, Reason: c.Reason})
}

// OfRun reports whether a record of run is one a filter asks for: of the run wanted, exactly, and of one for
// alert, an alert group's id (ALERT/DELIVERY). Either may be empty: any.
func OfRun(run, wanted, alert string) bool {
	return (wanted == "" || run == wanted) && (alert == "" || strings.HasPrefix(run, alert+"/"))
}

// ofRun is OfRun for the records of the events logs: the fragments their context holds.
func ofRun(run, alert string) (holds []string) {
	if run != "" {
		holds = append(holds, contextField("run", run))
	}
	if alert != "" {
		holds = append(holds, strings.TrimSuffix(contextField("run", alert+"/"), `"`))
	}
	return holds
}

// RunContext is the JSON fragment a record's context holds for run, to find a run's records with
// ContextContains; "" for none.
func RunContext(run string) string {
	if run == "" {
		return ""
	}
	return `"run":"` + run + `"`
}
