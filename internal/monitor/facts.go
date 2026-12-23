package monitor

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Facts are what a failed check saw and what its monitor expects, where the reason alone hides them: an HTTP
// status and those accepted, a keyword, a DNS answer, the day a certificate expired. They are in no
// language; Why says them in words. Seen may be what a server said (cleanSeen).
type Facts struct {
	Seen     string `json:"seen,omitempty"`
	Expected string `json:"expected,omitempty"`
}

// annotate adds the facts to an alert's annotations, for whoever words its reason.
func (f Facts) annotate(annotations map[string]string) {
	if f.Seen != "" {
		annotations["seen"] = f.Seen
	}
	if f.Expected != "" {
		annotations["expected"] = f.Expected
	}
}

const (
	maxSeen     = 100 // characters of what was seen
	maxExpected = 60  // characters of what was expected
	maxListed   = 3   // values named of several
)

// fullWidth is how far a full-width character is from its ASCII one.
const fullWidth = 0xff01 - '!'

// cleanSeen makes what a server said safe to show and to send to people's chats: one short line without
// control or invisible characters, and with the characters that make mentions, links and markup in chats in
// their full-width forms, which read the same and make none.
func cleanSeen(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune("@<>&*`[]{}|\\#!", r) {
			return r + fullWidth
		}
		return r
	}, store.CleanText(s, maxSeen, false))
	return strings.ReplaceAll(s, "://", string(rune(':'+fullWidth))+"//")
}

// facts are those of the latest check from l, which failed; none where its reason says it all.
func (m *Monitor) facts(l *locState) Facts {
	switch l.Reason {
	case "http_status":
		f := Facts{Expected: m.acceptedWords()}
		if l.HTTPStatus > 0 {
			f.Seen = strconv.Itoa(l.HTTPStatus)
		}
		return f
	case "body", "keyword":
		keyword, absent := m.keyword()
		if keyword = store.CleanText(keyword, maxExpected, false); absent {
			return Facts{Seen: keyword}
		}
		return Facts{Expected: keyword}
	case "dns_answer":
		f := Facts{Seen: l.Seen}
		if m.DNS != nil {
			f.Expected = listed(m.DNS.Expected)
		}
		return f
	case "json_query":
		f := Facts{Seen: l.Seen}
		if q := m.jsonQuery(); q != nil {
			f.Expected = condition(q.Path, q.Operator, q.Value)
		}
		return f
	case "value":
		f := Facts{Seen: l.Seen}
		if m.SNMP != nil {
			f.Expected = condition("", m.SNMP.Operator, m.SNMP.Expected)
		}
		return f
	case "tls":
		if !l.CertExpiry.IsZero() && l.CertExpiry.Before(l.At) {
			return Facts{Seen: l.CertExpiry.UTC().Format(time.DateOnly)}
		}
	}
	return Facts{}
}

// failingFacts are those of the locations failing for reason, what each saw named once.
func (m *Monitor) failingFacts(s *state, reason string, failing []string) Facts {
	var out Facts
	var seen []string
	for _, id := range failing {
		l := s.Locations[id]
		if l == nil || l.Reason != reason {
			continue
		}
		f := m.facts(l)
		if out.Expected = f.Expected; f.Seen != "" && !slices.Contains(seen, f.Seen) {
			seen = append(seen, f.Seen)
		}
	}
	slices.Sort(seen)
	if len(seen) > maxListed {
		seen = append(seen[:maxListed], "…")
	}
	out.Seen = strings.Join(seen, ", ")
	return out
}

// acceptedWords are the statuses the monitor accepts, a whole class as 2xx; "" for a kind that names none.
func (m *Monitor) acceptedWords() string {
	var accepted []string
	switch {
	case m.Type == TypeHTTP && m.HTTP != nil:
		accepted = m.HTTP.Accepted
	case m.Type == TypeBrowser && m.Browser != nil:
		accepted = m.Browser.Accepted
	case m.Type != TypeHTTP && m.Type != TypeBrowser:
		return ""
	}
	if len(accepted) == 0 {
		return "2xx"
	}
	out := make([]string, 0, len(accepted))
	for _, a := range accepted {
		if a = strings.ReplaceAll(a, " ", ""); len(a) == 7 && a[1:4] == "00-" && a[5:] == "99" && a[0] == a[4] {
			a = a[:1] + "xx"
		}
		out = append(out, a)
	}
	return listed(out)
}

// keyword is what the answer must hold, or, when absent, must not.
func (m *Monitor) keyword() (keyword string, absent bool) {
	switch {
	case m.HTTP != nil:
		return m.HTTP.Keyword, m.HTTP.KeywordAbsent
	case m.Browser != nil:
		return m.Browser.Keyword, m.Browser.KeywordAbsent
	case m.MQTT != nil:
		return m.MQTT.Keyword, false
	}
	return "", false
}

func (m *Monitor) jsonQuery() *JSONQuery {
	switch {
	case m.HTTP != nil:
		return m.HTTP.JSONQuery
	case m.MongoDB != nil:
		return m.MongoDB.JSONQuery
	case m.MQTT != nil:
		return m.MQTT.JSONQuery
	}
	return nil
}

// condition is a comparison as its form has it: status == ok; a value alone for ==.
func condition(what, operator, value string) string {
	if operator == "" {
		operator = "=="
	}
	if what == "" && operator == "==" {
		return store.CleanText(value, maxExpected, false)
	}
	return store.CleanText(strings.TrimSpace(what+" "+operator+" "+value), maxExpected, false)
}

// listed are the first few of values, comma-separated.
func listed(values []string) string {
	if len(values) > maxListed {
		values = append(slices.Clone(values[:maxListed]), "…")
	}
	return store.CleanText(strings.Join(values, ", "), maxExpected, false)
}

// Why says why a check failed in words, in language l: the reason, with what was seen and expected where
// they say more.
func Why(l i18n.Lang, reason string, f Facts) string {
	seen, expected := f.Seen, f.Expected
	both := seen != "" && expected != ""
	switch {
	case both && reason == "http_status":
		return i18n.T(l, "HTTP %s, expected %s", seen, expected)
	case seen != "" && reason == "http_status":
		return i18n.T(l, "HTTP %s", seen)
	case expected != "" && (reason == "body" || reason == "keyword"):
		return i18n.T(l, "Keyword “%s” not found", expected)
	case seen != "" && (reason == "body" || reason == "keyword"):
		return i18n.T(l, "Keyword “%s” found", seen)
	case both && reason == "dns_answer":
		return i18n.T(l, "DNS answered %s, expected %s", seen, expected)
	case seen != "" && reason == "dns_answer":
		return i18n.T(l, "DNS answered %s", seen)
	case expected != "" && reason == "dns_answer":
		return i18n.T(l, "Unexpected DNS answer, expected %s", expected)
	case both && reason == "json_query":
		return i18n.T(l, "JSON query gave %s, expected %s", seen, expected)
	case seen != "" && reason == "json_query":
		return i18n.T(l, "JSON query gave %s", seen)
	case expected != "" && reason == "json_query":
		return i18n.T(l, "JSON query did not match, expected %s", expected)
	case both && reason == "value":
		return i18n.T(l, "Value %s, expected %s", seen, expected)
	case seen != "" && reason == "value":
		return i18n.T(l, "Value %s", seen)
	case expected != "" && reason == "value":
		return i18n.T(l, "Value did not match, expected %s", expected)
	case seen != "" && reason == "tls":
		return i18n.T(l, "Certificate expired on %s", seen)
	}
	return ReasonWords(l, reason)
}
