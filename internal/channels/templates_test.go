package channels

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/store"
)

// A channel's own title and body: placeholders in braces or the template's fields, a few functions,
// and nothing that loops, calls or reads what the data does not hold.
func TestTemplatesChecked(t *testing.T) {
	for _, ok := range [][2]string{
		{"{status}: {monitor}", "{monitor} is {status} since {time}\nWhy: {reason}\nFrom: {locations}\n{url}"},
		{`{{if eq .Event "resolved"}}OK{{else}}DOWN{{end}} {{upper .Monitor}}`, `{{default "no reason" .Reason}} · {{lower .Severity}} · {{len .Locations}}`},
		{"", "{{with .Reason}}because {{.}}{{end}}"},
		{"{nothing} stays as it is", "{{/* a comment */}}{event} {title}"},
	} {
		if err := CheckTemplates(ok[0], ok[1]); err != nil {
			t.Errorf("%q, %q: %v", ok[0], ok[1], err)
		}
	}
	for _, bad := range []struct{ title, body, want string }{
		{"two\nlines", "", "one line"},
		{"{{.Nope}}", "", ".Nope is not a field"},
		{"", "{{range 1000000000}}x{{end}}", "range is not allowed"},
		{"", `{{printf "%*d" 1000000000 1}}`, "printf is not allowed"},
		{"", `{{call .Monitor}}`, "call is not allowed"},
		{"", `{{define "x"}}y{{end}}{{template "x"}}`, "not allowed"},
		{"", `{{.Monitor.Name}}`, "not a field"},
		{"", "{{monitor}}", "function \"monitor\" not defined"},
		{"", "{{if}}", "missing value"},
		{strings.Repeat("x", 301), "", "at most 300"},
		{"", strings.Repeat("x", 4001), "at most 4000"},
		{"", "{{upper .Monitor | upper | upper}}{{.Title}}\x00", "control characters"},
	} {
		err := CheckTemplates(bad.title, bad.body)
		if !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%q, %q: %v, want %q", bad.title, bad.body, err, bad.want)
		}
	}
	if expand("{monitor} {{monitor}} {url} {{.URL}} {other}") != "{{.Monitor}} {{monitor}} {{.URL}} {{.URL}} {other}" {
		t.Errorf("expand: %q", expand("{monitor} {{monitor}} {url} {{.URL}} {other}"))
	}
	// what a template makes is bounded, and stops the template when it would be too long
	tmpl, err := parseTemplate("body_template", `{{.Monitor}}{{.Monitor}}{{.Monitor}}`, maxBodyTemplate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := execute(tmpl, TemplateData{Monitor: strings.Repeat("x", 2000)}, maxBody); !errors.Is(err, errTooLong) {
		t.Errorf("too long: %v", err)
	}
}

// A channel with templates says firing and recovery in its own words, with the monitor's name, the
// failing locations by name, the reason, the link and the time; channels without keep Beacon's words.
func TestTemplatesUsedForFiringAndRecovery(t *testing.T) {
	ms := []monitor.Monitor{{ID: "web", Name: "Website", Channels: []string{"ops", "plain"}}, {ID: "shop", Name: "Shop", Type: monitor.TypeGroup, Channels: []string{"plain"}},
		{ID: "shop-api", Name: "Shop API", Parent: "shop"}}
	s, st, now := newService(t, ms)
	s.d.LocationName = func(id string) string { return map[string]string{"edge-1": "Los Angeles"}[id] }
	ctx := context.Background()
	who := Actor{Name: "alice", Via: "api"}
	if _, err := s.Save(ctx, who, Input{ID: "ops", Name: "Ops", Type: "discord", Secrets: map[string]string{"webhook_url": "https://example.com/hook"},
		TitleTemplate: "{{printf \"%d\" 1}}"}, false); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "printf is not allowed") {
		t.Errorf("a template it may not use: %v", err)
	}
	v, err := s.Save(ctx, who, Input{ID: "ops", Name: "Ops", Type: "discord", Secrets: map[string]string{"webhook_url": "https://example.com/hook"},
		TitleTemplate: "{status}: {monitor}",
		BodyTemplate:  "{{if eq .Event \"resolved\"}}{monitor} is back at {time}.{{else}}{monitor} fails from {locations}: {reason}.{{end}}\nSee {url}\n"}, false)
	if err != nil || v.TitleTemplate != "{status}: {monitor}" || !strings.HasSuffix(v.BodyTemplate, "See {url}") {
		t.Fatalf("save: %+v %v", v, err)
	}
	if _, err := s.Save(ctx, who, Input{ID: "plain", Name: "Plain", Type: "discord", Secrets: map[string]string{"webhook_url": "https://example.com/hook"}}, false); err != nil {
		t.Fatal(err)
	}
	starts := now.Add(-3 * time.Minute)
	s.Notify(bridge.Transition{Event: "firing", Group: "g1", Severity: "critical", Title: "Website is down", Monitor: "web", Reason: "timeout",
		Locations: "edge-1, edge-2", URL: "https://status.example.com/alerts/g1", StartsAt: starts})
	s.Notify(bridge.Transition{Event: "resolved", Group: "g1", Severity: "critical", Title: "Website is down", Monitor: "web",
		URL: "https://status.example.com/alerts/g1", StartsAt: starts, ResolvedAt: *now})
	s.Notify(bridge.Transition{Event: "firing", Group: "g2", Severity: "critical", Title: "Shop is down", Monitor: "shop", Reason: "connect",
		Members: "shop-api: connect, shop-web: http_status", MembersHTTP: "shop-web: 502", StartsAt: starts})
	s.Notify(bridge.Transition{Event: "firing", Group: "g3", Severity: "critical", Title: "Website is down", Monitor: "web", Reason: "http_status",
		Facts: monitor.Facts{Seen: "502", Expected: "2xx"}, StartsAt: starts})
	got := map[string]Message{}
	for _, n := range st.Notices() {
		var m Message
		if err := json.Unmarshal(n.Body, &m); err != nil {
			t.Fatal(err)
		}
		got[n.Channel+" "+n.Event+" "+n.Group] = m
	}
	if m := got["ops firing g1"]; m.Title != "Firing: Website" || !m.Templated ||
		m.Text != "Website fails from Los Angeles, edge-2: timeout.\nSee https://status.example.com/alerts/g1" || m.URL == "" {
		t.Errorf("firing in its own words: %+v", m)
	}
	if m := got["ops resolved g1"]; m.Title != "Resolved: Website" || m.Text != "Website is back at 2026-12-01 08:00 UTC.\nSee https://status.example.com/alerts/g1" {
		t.Errorf("recovery in its own words: %+v", m)
	}
	if m := got["plain firing g1"]; m.Title != "[Firing] Website is down" || m.Text != "Critical · Timed out · from Los Angeles, edge-2" || m.Templated ||
		m.Reason != "timeout" {
		t.Errorf("a channel without templates says what fails and where, in words: %+v", m)
	}
	if line(got["ops firing g1"]) != "Firing: Website\nWebsite fails from Los Angeles, edge-2: timeout.\nSee https://status.example.com/alerts/g1" ||
		line(got["plain firing g1"]) != "[Firing] Website is down\nCritical · Timed out · from Los Angeles, edge-2\nhttps://status.example.com/alerts/g1" {
		t.Errorf("plain text: the link once, where the template put it: %q", line(got["ops firing g1"]))
	}

	if m := got["plain firing g2"]; m.Text != "Critical · Shop API: Connection failed, shop-web: HTTP 502" || m.Reason != "connect" {
		t.Errorf("a group's names its monitors failing and why, in words: %+v", m)
	}
	if m := s.message(bridge.Transition{Event: "resolved", StartsAt: starts, ResolvedAt: *now}); m.Text != "Resolved after 3 min." {
		t.Errorf("how long it lasted: %q", m.Text)
	}
	if m := got["plain firing g3"]; m.Text != "Critical · HTTP 502, expected 2xx" || m.Reason != "http_status" || m.Seen != "502" || m.Expected != "2xx" {
		t.Errorf("what its check saw and expected: %+v", m)
	}

	// an alert somebody raised says so, in Beacon's words and in the channel's own, whatever its templates leave out
	raised := bridge.Transition{Event: "firing", Group: "g4", Severity: "critical", Title: "bob was given the owner role", RaisedBy: "alice / supervisor", StartsAt: starts}
	if m := s.message(raised); m.Text != "Raised by alice / supervisor · Critical" || m.RaisedBy != raised.RaisedBy {
		t.Errorf("a raised alert: %+v", m)
	}
	for _, ev := range []string{bridge.EventResolved, bridge.EventReminder, bridge.EventSeverityRaised} {
		raised.Event = ev
		if m := s.message(raised); !strings.HasPrefix(m.Text, "Raised by alice / supervisor · ") {
			t.Errorf("%s: %q", ev, m.Text)
		}
	}
	chs := st.Channels()
	for _, n := range s.prepare(raised, chs, heard{}).Notices {
		var m Message
		if err := json.Unmarshal(n.Body, &m); err != nil || !strings.HasPrefix(m.Text, "Raised by alice / supervisor") {
			t.Errorf("%s: %+v %v", n.Channel, m, err)
		}
		if v1, _ := json.Marshal(webhookV1(m)); !strings.Contains(string(v1), `"raised_by":"alice / supervisor"`) {
			t.Errorf("the older webhook: %s", v1)
		}
	}
	code, _, err := st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAgent(store.Agent{Name: "supervisor", DisplayName: "Night watch", Owner: "alice", Preset: "operator"}); err != nil {
		t.Fatal(err)
	}
	if m := s.message(raised); !strings.HasPrefix(m.Text, "Raised by alice / Night watch · ") || m.RaisedBy != "alice / supervisor" {
		t.Errorf("raised by an agent with a display name: %+v", m)
	}

	// the preview: the same words, from sample values
	p, err := s.Preview("{status}: {monitor}", "{monitor} · {reason} · {locations}")
	if err != nil || p.Firing.Title != "Firing: Shop" || p.Firing.Text != "Shop · http_status · Los Angeles, Frankfurt" || p.Resolved.Title != "Resolved: Shop" {
		t.Errorf("preview: %+v %v", p, err)
	}
	if p, err := s.Preview("", ""); err != nil || p.Firing.Title != "[Firing] Shop is down" || !strings.HasSuffix(p.Firing.Text, "https://status.example.com/alerts/a1b2c3") {
		t.Errorf("preview without templates: %+v %v", p, err)
	}

	// in the chat's language no part of either is left in English, how long it lasted included
	s.d.Lang = func() i18n.Lang { return i18n.ZH }
	english := regexp.MustCompile(`[a-z]{2}|\d[mhs]`)
	p, err = s.Preview("", "")
	for _, m := range []PreviewMessage{p.Firing, p.Resolved} {
		if said := strings.NewReplacer("Shop", "", "2xx", "", "https://status.example.com/alerts/a1b2c3", "").Replace(m.Title + " " + m.Text); err != nil || english.MatchString(said) {
			t.Errorf("a preview in Chinese: %q %v", said, err)
		}
	}
	if m := s.message(bridge.Transition{Event: "resolved", StartsAt: starts, ResolvedAt: *now}); english.MatchString(m.Text) || !strings.Contains(m.Text, " 3 ") {
		t.Errorf("how long it lasted, in Chinese: %q", m.Text)
	}
	if _, err := s.Preview("{{.Nope}}", ""); !errors.Is(err, ErrBadInput) {
		t.Errorf("preview of a bad template: %v", err)
	}
}
