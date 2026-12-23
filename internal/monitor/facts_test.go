package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
)

// TestFactsOfAFailure: a failed check's state, its change and its alert say what was seen and what was
// expected where the reason alone hides it, whatever the server said made harmless; the reason stays a code.
func TestFactsOfAFailure(t *testing.T) {
	http := func(h HTTP) Monitor { m := web(0); m.HTTP = &h; return m }
	dns := Monitor{ID: "web", Name: "Website", Type: TypeDNS, Target: "example.com", Severity: "critical", DNS: &DNS{Expected: []string{"192.0.2.9", "192.0.2.8"}}}
	at := time.Date(2026, 11, 30, 12, 1, 0, 0, time.UTC)
	for _, c := range []struct {
		name           string
		m              Monitor
		us, de         Result // what each location saw
		seen, expected string
		en             string
	}{
		{"a status", web(0), Result{Reason: "http_status", HTTPStatus: 502}, Result{Reason: "http_status", HTTPStatus: 502}, "502", "2xx",
			"HTTP 502, expected 2xx"},
		{"two statuses, some accepted", http(HTTP{Accepted: []string{"200-299", "301"}}), Result{Reason: "http_status", HTTPStatus: 503}, Result{Reason: "http_status", HTTPStatus: 502},
			"502, 503", "2xx, 301", "HTTP 502, 503, expected 2xx, 301"},
		{"a keyword missing", http(HTTP{Keyword: "Welcome"}), Result{Reason: "body", HTTPStatus: 200}, Result{Reason: "body", HTTPStatus: 200}, "", "Welcome",
			"Keyword “Welcome” not found"},
		{"a keyword that must be absent", http(HTTP{Keyword: "error", KeywordAbsent: true}), Result{Reason: "keyword"}, Result{Reason: "keyword"}, "error", "",
			"Keyword “error” found"},
		{"a DNS answer", dns, Result{Reason: "dns_answer", Seen: "198.51.100.7"}, Result{Reason: "timeout"}, "198.51.100.7", "192.0.2.9, 192.0.2.8",
			"DNS answered 198.51.100.7, expected 192.0.2.9, 192.0.2.8"},
		{"an older probe's DNS answer", dns, Result{Reason: "dns_answer"}, Result{Reason: "dns_answer"}, "", "192.0.2.9, 192.0.2.8",
			"Unexpected DNS answer, expected 192.0.2.9, 192.0.2.8"},
		{"a server that says too much", http(HTTP{JSONQuery: &JSONQuery{Path: "status", Value: "ok"}}),
			Result{Reason: "json_query", Seen: "<b>@all</b>\x1b[31m\u202e [click](https://evil.example/)\n`x`"}, Result{Reason: "timeout"},
			"\uff1cb\uff1e\uff20all\uff1c/b\uff1e \uff3bclick\uff3d(https\uff1a//evil.example/) \uff40x\uff40", "status == ok",
			"JSON query gave \uff1cb\uff1e\uff20all\uff1c/b\uff1e \uff3bclick\uff3d(https\uff1a//evil.example/) \uff40x\uff40, expected status == ok"},
		{"an expired certificate", web(0), Result{Reason: "tls", CertExpiry: at.Add(-50 * time.Hour)}, Result{Reason: "tls"}, "2026-11-28", "",
			"Certificate expired on 2026-11-28"},
		{"another handshake", web(0), Result{Reason: "tls", CertExpiry: at.Add(50 * time.Hour)}, Result{Reason: "tls"}, "", "", "TLS handshake failed"},
		{"a reason that says it all", web(0), Result{Reason: "timeout", HTTPStatus: 200}, Result{Reason: "timeout"}, "", "", "Timed out"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, c.m)
			h.now = at
			c.us.Location, c.de.Location = "us", "de"
			rs := []Result{c.us, c.de}
			for i := range rs {
				rs[i].Monitor, rs[i].At = "web", at
			}
			h.e.Observe(rs)
			h.e.Tick()
			s := h.e.Summary(h.monitors[0], 0)
			want := Facts{Seen: c.seen, Expected: c.expected}
			if s.Status != StatusDown || s.Reason != c.us.Reason || s.Facts != want {
				t.Fatalf("state: %+v, want %+v", s, want)
			}
			if ev := h.e.Events("web", 1); len(ev) != 1 || ev[0].Expected != c.expected || !strings.Contains(c.seen, ev[0].Seen) || ev[0].Seen == "" != (c.seen == "") { // of the first location to fail
				t.Errorf("change: %+v", ev)
			}
			a, ok := h.firing(AlertDown)
			if !ok || a.Annotations["reason"] != c.us.Reason || a.Annotations["seen"] != c.seen || a.Annotations["expected"] != c.expected ||
				a.Annotations["description"] != "Website is down from de, us: "+c.en+"." {
				t.Errorf("alert: %v", a.Annotations)
			}
			if got := Why(i18n.EN, s.Reason, s.Facts); got != c.en {
				t.Errorf("in English %q, want %q", got, c.en)
			}
			if got := Why(i18n.ZH, s.Reason, s.Facts); got == c.en || !strings.Contains(got, c.seen) || !strings.Contains(got, c.expected) {
				t.Errorf("in Chinese %q", got)
			}
			// kept over a restart, and gone with the failure
			h.e.Flush()
			h.e = h.evaluator()
			if s := h.e.Summary(h.monitors[0], 0); s.Facts != want {
				t.Errorf("after a restart: %+v", s.Facts)
			}
			h.check("web", map[string]bool{"us": true, "de": true})
			if s := h.e.Summary(h.monitors[0], 0); s.Status != StatusUp || s.Facts != (Facts{}) {
				t.Errorf("recovered: %+v", s)
			}
			for _, l := range h.e.Locations(h.monitors[0]) {
				if l.Facts != (Facts{}) {
					t.Errorf("a location that passes: %+v", l)
				}
			}
		})
	}
}

// A group's alert says what its monitors saw: in words for people, and their HTTP statuses by id.
func TestGroupSaysWhatItsMonitorsSaw(t *testing.T) {
	shop, api := web(0), web(0)
	shop.Parent, api.Parent = "site", "site"
	api.ID, api.Name = "api", "API"
	h := newHarness(t, Monitor{ID: "site", Type: TypeGroup}, shop, api)
	h.now = h.now.Add(time.Minute)
	h.e.Observe([]Result{{Monitor: "web", Location: "us", At: h.now, Reason: "http_status", HTTPStatus: 502}, {Monitor: "api", Location: "us", At: h.now, Reason: "connect"}})
	h.e.Tick()
	g := groupAlert(h).Annotations
	if g["description"] != "site is down: API (Connection failed), Website (HTTP 502, expected 2xx)." || g["members"] != "api: connect, web: http_status" || g["members_http"] != "web: 502" {
		t.Errorf("the group's alert: %v", g)
	}
}

// What a server says is cut, and none of it makes a mention or markup.
func TestCleanSeen(t *testing.T) {
	got := cleanSeen("<!channel> " + strings.Repeat("\u957f", 200))
	if n := len([]rune(got)); n > maxSeen || strings.ContainsAny(got, "<>@!") || !strings.HasPrefix(got, "\uff1c\uff01channel\uff1e \u957f") {
		t.Errorf("%d characters: %q", n, got)
	}
}
