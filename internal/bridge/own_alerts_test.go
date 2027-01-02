package bridge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/secevents"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/watch"
)

// ownHook is a firing group of one alert with these labels and annotations, as the rule engine sends it.
func ownHook(labels, annotations map[string]string) alertmanager.Webhook {
	return alertmanager.Webhook{Version: "4", GroupKey: "{}:{" + labels["alertname"] + "}", Status: "firing", GroupLabels: map[string]string{"alertname": labels["alertname"], "service": labels["service"]},
		CommonLabels: labels, CommonAnnotations: annotations,
		Alerts: []alertmanager.Alert{{Status: "firing", Fingerprint: "f0", Labels: labels, Annotations: annotations, StartsAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}}}
}

// zh says words in Chinese, with values for their {placeholders} in pairs.
func zh(text string, pairs ...string) string {
	values := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		values[pairs[i]] = pairs[i+1]
	}
	return say(i18n.ZH, text, values)
}

func expiryHook(kind, name, summary string) alertmanager.Webhook {
	return ownHook(map[string]string{"alertname": "ResourceExpiring", "severity": "critical", "service": name, "resource": name, "kind": kind},
		map[string]string{"summary": summary, "description": "Renew " + name + ", or let it lapse on purpose."})
}

// withResources gives the catalogue two locations and these resources, each "name kind date".
func withResources(t *testing.T, e *env, resources ...string) {
	t.Helper()
	text := "locations:\n  - {id: edge-2, name: Germany - Frankfurt, region: overseas}\n  - {id: edge-3, name: Japan - Tokyo, region: overseas}\nresources:\n"
	for _, r := range resources {
		f := strings.Fields(r)
		text += fmt.Sprintf("  - {name: %s, kind: %s, expires: %q}\n", f[0], f[1], f[2])
	}
	cat, err := catalog.Parse(map[string][]byte{"c.yaml": []byte(text)})
	if err != nil {
		t.Fatal(err)
	}
	e.b.d.Catalog = func() *catalog.Catalog { return cat }
}

// An alert that something expires says when by the catalogue's date and today's, in the reader's language,
// whatever the rule wrote when it fired; and what the rule wrote stays beside it.
func TestExpiryStaysRight(t *testing.T) {
	e := newEnv(t)
	withResources(t, e, "edge-2 vps 2026-10-30", "nas vps 2026-10-30")
	const wrote = "vps edge-2 expires in -6d 0h 30m 0s"
	e.fire(t, expiryHook("vps", "edge-2", wrote))
	id := tr(e)
	for _, c := range []struct{ now, en, zh string }{
		{"2026-10-01", "edge-2 expires in 29 days", "edge-2 " + i18n.T(i18n.ZH, "expires in %d days", 29)},
		{"2026-10-29", "edge-2 expires tomorrow", "edge-2 " + i18n.T(i18n.ZH, "expires tomorrow")},
		{"2026-10-30", "edge-2 expires today", "edge-2 " + i18n.T(i18n.ZH, "expires today")},
		{"2026-10-31", "edge-2 expired yesterday", "edge-2 " + i18n.T(i18n.ZH, "expired yesterday")},
		{"2026-11-25", "edge-2 expired 26 days ago", "edge-2 " + i18n.T(i18n.ZH, "expired %d days ago", 26)},
	} {
		e.now, _ = time.Parse(time.DateOnly, c.now)
		e.now = e.now.Add(9 * time.Hour)
		for l, want := range map[i18n.Lang]string{i18n.EN: c.en, i18n.ZH: c.zh, "": c.en} {
			v, err := e.b.groupIn(l, id)
			if err != nil || v.Title != want || v.Annotations["summary"] != wrote || v.Service != "edge-2" {
				t.Errorf("%s in %q: %q %v %v, want %q", c.now, l, v.Title, v.Annotations, err, want)
			}
		}
	}
	v, _ := e.b.groupIn(i18n.ZH, id)
	if want := zh("It ended on {date} and its probe results are refused. Renew it and enter the new date.", "date", "2026-10-30"); v.Description != want { // it is a location's machine
		t.Errorf("what to do: %q", v.Description)
	}
	g := e.st.Groups()[0]
	if s := e.b.plainFiring(&g); !strings.Contains(s, "edge-2 expired 26 days ago") || strings.Contains(s, "-6d 0h") {
		t.Errorf("the chat: %s", s)
	}
	if s := cardText(e.b.card(t.Context(), &g)); !strings.Contains(s, "edge-2 expired 26 days ago") || strings.Contains(s, "-6d 0h") {
		t.Errorf("the card: %s", s)
	}
	if tr := e.b.transitionOf(&g); tr.Title != "edge-2 expired 26 days ago" {
		t.Errorf("the channels: %q", tr.Title)
	}

	withResources(t, e, "edge-2 vps 2027-10-30") // renewed: said at once
	if v, _ := e.b.groupIn(i18n.EN, id); v.Title != "edge-2 expires in 339 days" {
		t.Errorf("renewed: %q", v.Title)
	}
	resolved := expiryHook("vps", "edge-2", wrote)
	resolved.Status, resolved.Alerts[0].Status, resolved.Alerts[0].EndsAt = "resolved", "resolved", e.now
	e.fire(t, resolved)
	if v, _ := e.b.groupIn(i18n.ZH, id); v.Title != zh("Expiry of {name}", "name", "edge-2") || v.Description != "" {
		t.Errorf("over: %q %q", v.Title, v.Description)
	}
}

// A resource removed from the catalogue while its alert fires has no date any more: the alert claims none, and ends
// at the watch's next look and the router's next delivery, ten and five seconds apart as Beacon runs them.
func TestRemovedResourceEndsItsAlert(t *testing.T) {
	e := newRouted(t)
	withResources(t, e.env, "nas vps 2026-10-03", "example.org domain 2026-10-20")
	w := watch.New(watch.Deps{Catalog: func() *catalog.Catalog { return e.b.d.Catalog() }, Store: e.st, Now: func() time.Time { return e.now }, Post: e.r.Ingest})
	w.Tick()
	e.after(time.Second)
	about := func(service string) store.Group {
		t.Helper()
		for _, g := range e.st.Groups() {
			if e.b.service(&g) == service {
				return g
			}
		}
		t.Fatalf("no alert of %s", service)
		return store.Group{}
	}
	says := func(l i18n.Lang, title, description string) {
		t.Helper()
		if v, err := e.b.groupIn(l, about("nas").ID); err != nil || v.Title != title || (v.Description == "") != (description == "") {
			t.Errorf("in %q: %q, %q %v, want %q, %q", l, v.Title, v.Description, err, title, description)
		}
	}
	says(i18n.EN, "nas expired 27 days ago", "renew it")

	withResources(t, e.env, "example.org domain 2026-10-20") // nas is removed
	if g := about("nas"); !g.Firing() {
		t.Fatal("it ended before anything looked")
	}
	says(i18n.EN, "Expiry of nas", "")
	says(i18n.ZH, zh("Expiry of {name}", "name", "nas"), "")
	g := about("nas")
	if s := e.b.plainFiring(&g); strings.Contains(s, "expires soon") {
		t.Errorf("the chat: %s", s)
	}
	e.now = e.now.Add(10 * time.Second)
	w.Tick()
	e.after(5 * time.Second)
	if g := about("nas"); g.Firing() {
		t.Error("it fires on without its resource")
	}
	if g := about("example.org"); !g.Firing() {
		t.Error("the other resource's alert ended too")
	}
	says(i18n.EN, "Expiry of nas", "")
}

// Where a vmalert still runs the rule for it too, whose metric outlives the resource by some minutes, the alert of a
// removed resource goes on until the rule engine ends it as well: as the same alert, of which nobody is told again.
func TestRemovedResourceIsToldOnceUnderARuleEngine(t *testing.T) {
	e := newRouted(t)
	withResources(t, e.env, "nas vps 2026-10-03")
	w := watch.New(watch.Deps{Catalog: func() *catalog.Catalog { return e.b.d.Catalog() }, Store: e.st, Now: func() time.Time { return e.now }, Post: e.r.Ingest})
	vmalert := func(ends time.Duration) {
		t.Helper()
		in := []router.Postable{{StartsAt: e.now.Add(-time.Hour), EndsAt: e.now.Add(ends),
			Labels: map[string]string{"alertname": "ResourceExpiring", "severity": "critical", "resource": "nas", "kind": "vps",
				"service": "nas", "failure_domain": "nas", "alertgroup": "expiry"}, // vmalert adds the rule's group
			Annotations: map[string]string{"summary": "vps nas expires in -30m 0s"}}}
		w.Adopt(in)
		if err := e.r.Ingest("", in); err != nil {
			t.Fatal(err)
		}
	}
	pass := func(d time.Duration) {
		for end := e.now.Add(d); e.now.Before(end); {
			w.Heard("edge-2", e.now)
			w.Heard("edge-3", e.now)
			w.Tick()
			e.after(10 * time.Second)
		}
	}
	w.Tick()
	vmalert(20 * time.Minute)
	pass(5 * time.Minute)
	if got := e.heard(); got != "firing critical" {
		t.Fatalf("told of the alert: %q", got)
	}
	if _, err := e.b.Ack(t.Context(), e.group().ID, alice, ""); err != nil {
		t.Fatal(err)
	}
	e.told = nil
	cards, buzzes := len(e.fs.sends), len(e.fs.buzzes)

	withResources(t, e.env, "other vps 2027-10-03")
	for range 2 { // the rule finds the old metric for two evaluations more
		vmalert(20 * time.Minute)
		pass(5 * time.Minute)
		g := e.group()
		if !g.Firing() || len(g.Alerts) != 1 || len(g.Joins) != 0 || g.Ack == nil {
			t.Fatalf("the rule engine still says it: %s, %d alerts, joined %+v, acknowledged %+v", g.Status, len(g.Alerts), g.Joins, g.Ack)
		}
		if v, _ := e.b.groupIn(i18n.EN, g.ID); v.Title != "Expiry of nas" || v.Description != "" || v.Alerts != 1 {
			t.Errorf("meanwhile: %q %q, %d alerts", v.Title, v.Description, v.Alerts)
		}
	}
	if got := e.heard(); got != "" || len(e.fs.sends) != cards || len(e.fs.buzzes) != buzzes {
		t.Errorf("told again: %q, %d cards, %d buzzes", got, len(e.fs.sends)-cards, len(e.fs.buzzes)-buzzes)
	}
	for range 2 { // vmalert repeats that an alert ended
		vmalert(0)
		pass(5 * time.Minute)
	}
	if got, g := e.heard(), e.group(); got != "resolved critical" || g.Firing() {
		t.Errorf("over: %q, %s", got, g.Status)
	}
}

// Only Beacon's own rules' alerts are said in its words: not those of a rule whose summary a person changed,
// of another rule of the same name, nor of whoever sends alerts with a token.
func TestWordsOfOthersStay(t *testing.T) {
	for name, w := range map[string]alertmanager.Webhook{
		"changed":      expiryHook("vps", "edge-2", "Pay the bill of edge-2"),
		"other labels": expiryHook("vps", "edge-2", "vps edge-9 expires in 5d"),
		"other name":   ownHook(map[string]string{"alertname": "Renewals", "service": "edge-2", "resource": "edge-2", "kind": "vps"}, map[string]string{"summary": "vps edge-2 expires in 5d"}),
		"sent": func() alertmanager.Webhook {
			w := expiryHook("vps", "edge-2", "vps edge-2 expires in 5d")
			w.CommonLabels[router.SenderLabel] = "ci"
			return w
		}(),
	} {
		e := newEnv(t)
		withResources(t, e, "edge-2 vps 2026-10-30")
		e.fire(t, w)
		v, err := e.b.groupIn(i18n.ZH, tr(e))
		if err != nil || v.Title != w.CommonAnnotations["summary"] || v.Description != w.CommonAnnotations["description"] || v.Annotations != nil {
			t.Errorf("%s: %q %q %v", name, v.Title, v.Description, v.Annotations)
		}
	}
}

// A monitor's alerts are said in the reader's language too, with why and from where.
func TestMonitorsAlertsInTheReadersLanguage(t *testing.T) {
	e := newEnv(t)
	labels := map[string]string{"alertname": "ServiceDown", "service": "shop", "severity": "critical"}
	e.fire(t, ownHook(labels, map[string]string{"summary": "Shop is down", "reason": "connection", "locations": "Tokyo, Frankfurt",
		"description": "The check fails from Tokyo, Frankfurt: connection."}))
	v, _ := e.b.groupIn(i18n.ZH, tr(e))
	if v.Title != zh("{name} is down", "name", "Shop") || !strings.HasSuffix(v.Description, " · "+i18n.T(i18n.ZH, "from %s", "Tokyo, Frankfurt")) || v.Annotations["summary"] != "Shop is down" {
		t.Errorf("in Chinese: %q %q %v", v.Title, v.Description, v.Annotations)
	}
	if v, _ := e.b.groupIn(i18n.EN, tr(e)); v.Title != "Shop is down" || v.Annotations != nil {
		t.Errorf("in English: %q %v", v.Title, v.Annotations)
	}

	// what its check saw and expected, for a reason that hides it; and to the channels, with the codes
	e = newEnv(t)
	e.fire(t, ownHook(labels, map[string]string{"summary": "Shop is down", "reason": "http_status", "seen": "502", "expected": "2xx", "locations": "Tokyo",
		"description": "The check fails from Tokyo: HTTP 502, expected 2xx."}))
	v, _ = e.b.groupIn(i18n.ZH, tr(e))
	if !strings.HasPrefix(v.Description, i18n.T(i18n.ZH, "HTTP %s, expected %s", "502", "2xx")+" · ") {
		t.Errorf("in Chinese: %q", v.Description)
	}
	g, _ := e.st.Group(tr(e))
	if tr := e.b.transitionOf(&g); tr.Reason != "http_status" || tr.Seen != "502" || tr.Expected != "2xx" {
		t.Errorf("to the channels: %+v", tr)
	}
	e.b.lang = i18n.ZH
	if tr := e.b.transitionOf(&g); tr.Title != zh("{name} is down", "name", "Shop") {
		t.Errorf("to the channels, in Beacon's own language: %q", tr.Title)
	}
	e = newEnv(t)
	e.fire(t, ownHook(map[string]string{"alertname": "CertificateExpiring", "service": "shop", "severity": "warning"},
		map[string]string{"summary": "The certificate of Shop expires in 14 days", "description": "The certificate of https://shop.example.com/ expires on 2026-11-01. Renew it, or say what renews it."}))
	if v, _ := e.b.groupIn(i18n.ZH, tr(e)); v.Title != zh("The certificate of {name} {when}", "name", "Shop", "when", i18n.T(i18n.ZH, "expires in %d days", 2)) || !strings.Contains(v.Description, "2026-11-01") {
		t.Errorf("a certificate: %q %q", v.Title, v.Description)
	}
}

// A group of several alerts names the first and counts the others.
func TestSeveralOwnAlerts(t *testing.T) {
	e := newEnv(t)
	alert := func(loc string) alertmanager.Alert {
		return alertmanager.Alert{Status: "firing", Fingerprint: loc, Labels: map[string]string{"location": loc, "service": "probe-" + loc, "alertname": "ProbeLocationDown"},
			Annotations: map[string]string{"summary": "Probe location " + loc + " has sent no results for 10 minutes"}, StartsAt: e.now}
	}
	w := ownHook(map[string]string{"alertname": "ProbeLocationDown", "severity": "warning"}, nil)
	w.Alerts = []alertmanager.Alert{alert("edge-2"), alert("edge-3")}
	e.fire(t, w)
	if v, _ := e.b.groupIn(i18n.ZH, tr(e)); v.Title != i18n.T(i18n.ZH, "%s and %d more", zh("Probe location {location} stopped reporting", "location", "edge-2"), 1) || v.Description == "" {
		t.Errorf("several: %q %q", v.Title, v.Description)
	}
}

// The incidents that are over are kept with what the rule wrote and said in the reader's language.
func TestKeptTitles(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		title    string
		services []string
		zh       string
	}{
		{"vps edge-2 expires in -6d 0h 30m 0s", []string{"edge-2"}, zh("Expiry of {name}", "name", "edge-2")},
		{"vps edge-2 expires in -6d 0h 30m 0s", []string{"other"}, "vps edge-2 expires in -6d 0h 30m 0s"},
		{"Probe location edge-2 has sent no results for 10 minutes", []string{"probe-edge-2"}, zh("Probe location {location} stopped reporting", "location", "edge-2")},
		{"Shop is down", []string{"shop"}, zh("{name} is down", "name", "Shop")},
		{"Shop is down", nil, "Shop is down"},
		{"The disk is full", []string{"db"}, "The disk is full"},
		{"Shop is unreachable from mainland China and 2 more", []string{"shop", "pay", "git"}, i18n.T(i18n.ZH, "%s and %d more", zh("{name} is unreachable from mainland China", "name", "Shop"), 2)},
	} {
		if got := e.b.keptTitle(i18n.ZH, c.title, c.services); got != c.zh {
			t.Errorf("%q: %q, want %q", c.title, got, c.zh)
		}
	}
}

// Every rule that Beacon ships is one it has words for, and says nothing that changes while it fires.
func TestShippedRulesAreKnown(t *testing.T) {
	files, _ := filepath.Glob("../../deploy/rules/*.yml")
	if len(files) < 2 {
		t.Fatalf("the rule files: %v", files)
	}
	label := regexp.MustCompile(`\{\{ *\$labels\.([a-z]+) *\}\}`)
	names := []string{}
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var rules struct {
			Groups []struct {
				Rules []struct {
					Alert       string            `yaml:"alert"`
					Labels      map[string]string `yaml:"labels"`
					Annotations map[string]string `yaml:"annotations"`
				} `yaml:"rules"`
			} `yaml:"groups"`
		}
		if err := yaml.Unmarshal(text, &rules); err != nil {
			t.Fatal(err)
		}
		for _, g := range rules.Groups {
			for _, r := range g.Rules {
				if r.Alert == "" {
					continue
				}
				names = append(names, r.Alert)
				labels := map[string]string{"alertname": r.Alert}
				fill := func(s string) string {
					return label.ReplaceAllStringFunc(s, func(m string) string {
						name := label.FindStringSubmatch(m)[1]
						labels[name] = "x-" + name
						return labels[name]
					})
				}
				summary := fill(r.Annotations["summary"])
				if strings.Contains(summary+r.Annotations["description"], "$value") {
					t.Errorf("%s, %s: an annotation has the value it fired with", f, r.Alert)
				}
				e := newEnv(t)
				g := &store.Group{Status: "firing", Labels: labels, Annotations: map[string]string{"summary": summary}}
				titles, _ := e.b.own(i18n.EN, g)
				if len(titles) != 1 || placeholderRe.MatchString(titles[0]) {
					t.Errorf("%s, %s: %q is not one of its summaries: %q", f, r.Alert, summary, titles)
				}
				if own := ownAlerts[r.Alert]; own.service != "" && r.Labels["service"] != "" {
					if want, got := say(i18n.EN, own.service, labels), fill(r.Labels["service"]); want != got {
						t.Errorf("%s: its service is %q, not %q", r.Alert, got, want)
					}
				}
			}
		}
	}
	for _, want := range []string{"Watchdog", "VMAlertRuleErrors", "VictoriaMetricsDiskLow", "GatewayErrors", "ProbeQueueBacklog"} {
		if !slices.Contains(names, want) {
			t.Errorf("no rule %s", want)
		}
	}
}

// What Beacon judges itself besides the monitors has its title and its service too, and names no page elsewhere.
func TestWatchedAlertsAreKnown(t *testing.T) {
	e := newEnv(t)
	withResources(t, e, "example.com domain 2026-10-20", "example.org domain 2026-10-04")
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	fired := map[string]router.Postable{}
	w := watch.New(watch.Deps{Catalog: e.b.d.Catalog, Store: e.st, Now: func() time.Time { return now }, Post: func(_ string, alerts []router.Postable) error {
		for _, a := range alerts {
			fired[a.Labels["alertname"]+" "+a.Labels["severity"]] = a
		}
		return nil
	}})
	join := func(name, role string) {
		code, _, err := e.st.CreateSetupLink()
		if err != nil {
			code, _, err = e.st.CreateInvitation(role, "", store.LinkMaker{Name: "alice", Key: store.LinkCLI})
		}
		if err == nil {
			_, err = e.st.Join(code, name, "", "correct horse battery")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	join("alice", "owner")
	for i := range 60 { // ten minutes in which no location reports
		if i == 50 {
			join("bob", "owner")
			for n := range 10 {
				if err := e.st.RecordSignIn(store.SignIn{Time: now, Username: "alice", Kind: store.SignInConsole, Result: store.SignInWrongPassword, Address: "192.0.2.7"}); err != nil {
					t.Fatal(err)
				}
				if err := e.st.Audit(store.AuditEntry{Time: now, Actor: "alice / builder", Action: "vault.item.read", Target: strconv.Itoa(n)}); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.st.Audit(store.AuditEntry{Time: now, Actor: "alice / builder", Action: "vault.item.use_reflected", Target: "1"}); err != nil {
				t.Fatal(err)
			}
		}
		w.Tick()
		now = now.Add(10 * time.Second)
	}
	for _, name := range append([]string{"ProbeLocationDown warning", "ResourceExpiring warning", "ResourceExpiring critical"}, ownAlertsOn()...) {
		a, ok := fired[name]
		if !ok {
			t.Errorf("%s does not fire: %v", name, fired)
			continue
		}
		titles, _ := e.b.own(i18n.EN, &store.Group{Status: "firing", Labels: a.Labels, Annotations: a.Annotations})
		if len(titles) != 1 || placeholderRe.MatchString(titles[0]) {
			t.Errorf("%s: %q is not one of its summaries: %q", name, a.Annotations["summary"], titles)
		}
		if want, got := say(i18n.EN, ownAlerts[a.Labels["alertname"]].service, a.Labels), a.Labels["service"]; want != got {
			t.Errorf("%s: its service is %q, not %q", name, got, want)
		}
		for key, text := range a.Annotations {
			if key == "runbook" || strings.Contains(text, "://") {
				t.Errorf("%s: the annotation %s: %q", name, key, text)
			}
		}
	}
}

// ownAlertsOn are the alerts the settings switch off, each with its severity: the words for each are tested.
func ownAlertsOn() []string {
	var out []string
	for _, name := range config.OwnAlerts {
		if !slices.Contains(secevents.Alerts, name) { // those of machines' security events: own_alerts_security_test.go
			out = append(out, name+" warning")
		}
	}
	return out
}

// Which addresses and accounts sign-ins fail for is read by whoever may read the sign-in log; the chat, the
// channels, the record and everyone else are told how many.
func TestSignInFailuresNameNobody(t *testing.T) {
	e := newRaising(t)
	reader := func(name string, scopes ...string) store.Principal {
		if _, _, err := e.st.CreateToken(name, scopes, 24*time.Hour, "test"); err != nil {
			t.Fatal(err)
		}
		p, ok := e.st.PrincipalWith("token:"+name, "")
		if !ok {
			t.Fatalf("no token %s", name)
		}
		return p
	}
	watcher, auditor, admin := reader("watcher", "status:read"), reader("auditor", "status:read", "audit:read"), reader("admin", "status:read", "accounts:write")
	post := func(ends time.Time) {
		var alerts []router.Postable
		for i, about := range [][2]string{{"address", "192.0.2.7"}, {"address", "2001:db8:1:2::/64"}, {"account", "dora"}} {
			one := map[string]string{"address": oneAddress, "account": oneAccount}[about[0]]
			alerts = append(alerts, router.Postable{Own: true, StartsAt: e.now, EndsAt: ends,
				Labels:      map[string]string{"alertname": watch.AlertSignIns, "severity": "critical", "service": "beacon", "kind": about[0], "case": strconv.Itoa(i)},
				Annotations: map[string]string{"summary": one, "description": "At least 10.", watch.AboutAnnotation: about[1]}})
		}
		if err := e.r.Ingest("", alerts); err != nil {
			t.Fatal(err)
		}
	}
	quiet := func(what string, v any) {
		t.Helper()
		text, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if s := string(text); strings.Contains(s, "192.0.2.7") || strings.Contains(s, "2001:db8") || strings.Contains(s, "dora") {
			t.Errorf("%s names whom: %s", what, s)
		}
	}
	post(e.now.Add(time.Hour))
	e.after(31 * time.Second)
	const title = "Sign-ins keep failing (accounts: 1, addresses: 2)"
	id := e.group().ID
	list, err := e.b.ListAlerts(watcher, AlertFilter{}, "")
	if err != nil || len(list.Alerts) != 1 || list.Alerts[0].Title != title || list.Alerts[0].About != nil {
		t.Fatalf("a reader of alerts: %+v %v", list, err)
	}
	detail, err := e.b.AlertDetail(t.Context(), watcher, id, "")
	if err != nil {
		t.Fatal(err)
	}
	quiet("the alert", detail)
	quiet("the list", list)
	quiet("the card", e.fs.sends)
	quiet("the channels", e.told)
	if len(e.fs.sends) == 0 || len(e.told) == 0 || !strings.Contains(cardText(e.fs.sends[0]), title) {
		t.Errorf("told: %d cards, %+v", len(e.fs.sends), e.told)
	}
	want := []About{{Kind: "address", Name: "192.0.2.7"}, {Kind: "address", Name: "2001:db8:1:2::/64"}, {Kind: "account", Name: "dora"}}
	for _, p := range []store.Principal{auditor, admin} {
		list, err := e.b.ListAlerts(p, AlertFilter{}, "")
		detail, derr := e.b.AlertDetail(t.Context(), p, id, "")
		if err != nil || derr != nil || !sameAbout(list.Alerts[0].About, want) || !sameAbout(detail.Alert.About, want) {
			t.Errorf("%s reads %+v and %+v: %v %v", p.Token, list.Alerts, detail.Alert.About, err, derr)
		}
	}
	post(e.now)
	e.after(10 * time.Minute)
	if g := e.group(); g.Firing() {
		t.Fatal("it still fires")
	}
	over, err := e.b.ListAlerts(watcher, AlertFilter{State: AlertsResolved}, "")
	if err != nil || len(over.History.Outcomes) != 1 || over.History.Outcomes[0].Title != title {
		t.Fatalf("once it is over: %+v %v", over.History, err)
	}
	quiet("the history", over)
	quiet("the operation log", e.st.AuditLog(100))
	if got, want := e.b.keptTitle(i18n.ZH, title, []string{"beacon"}), zh(bothFail, "accounts", "1", "addresses", "2"); got != want {
		t.Errorf("in Chinese: %q, not %q", got, want)
	}
}

// Alerts of one kind are counted too, in either language, now and in the history.
func TestSignInFailuresAreCounted(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		addresses, accounts int
		en                  string
	}{{1, 0, "Sign-ins from one address keep failing"}, {0, 1, "Sign-ins to one account keep failing"}, {3, 0, "Sign-ins from 3 addresses keep failing"},
		{0, 2, "Sign-ins to 2 accounts keep failing"}, {1, 1, "Sign-ins keep failing (accounts: 1, addresses: 1)"}} {
		g := store.Group{Status: "firing", Labels: map[string]string{"alertname": watch.AlertSignIns}}
		for i := range c.addresses + c.accounts {
			summary := oneAddress
			if i >= c.addresses {
				summary = oneAccount
			}
			g.Alerts = append(g.Alerts, store.Alert{Status: "firing", Labels: map[string]string{"service": "beacon"}, Annotations: map[string]string{"summary": summary}})
		}
		if titles, todo := e.b.own(i18n.EN, &g); len(titles) != 1 || titles[0] != c.en || todo == "" || e.b.recorded(&g) != c.en {
			t.Errorf("%+v: %q, kept as %q", c, titles, e.b.recorded(&g))
		}
		if titles, _ := e.b.own(i18n.ZH, &g); len(titles) != 1 || e.b.keptTitle(i18n.ZH, c.en, []string{"beacon"}) != titles[0] {
			t.Errorf("%+v in Chinese: %q, of the history %q", c, titles, e.b.keptTitle(i18n.ZH, c.en, []string{"beacon"}))
		}
	}
}

func sameAbout(got, want []About) bool {
	return len(got) == len(want) && !slices.ContainsFunc(want, func(a About) bool { return !slices.Contains(got, a) })
}

// A rule fails again and again once its last two runs failed, until one succeeds, a test of the callback is
// taken, or the rule is switched off.
func TestRuleThatKeepsFailing(t *testing.T) {
	refuses := true
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if refuses {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error": "Automation deploy-check is disabled"}`))
		}
	}))
	t.Cleanup(receiver.Close)
	rule := config.Agent{Name: "callback", Kind: config.RuleWebhook, URL: receiver.URL, Secret: strings.Repeat("s", 32), Severities: []string{"critical"}}
	e, _ := healEnv(t, rule)
	again := func() {
		t.Helper()
		e.now = e.now.Add(time.Minute)
		w := alertsOn("web-1")
		w.Alerts[0].StartsAt = e.now
		e.fire(t, w)
		e.calls(t)
		w.Status, w.Alerts[0].Status, w.Alerts[0].EndsAt = "resolved", "resolved", e.now
		e.fire(t, w)
	}
	state := func(what string, runs, stuck int) {
		t.Helper()
		r := e.b.HealingRules("")[0]
		if got := r.Failing; (got == nil) != (runs == 0) || got != nil && got.Runs != runs {
			t.Errorf("%s: failing %+v, want %d runs", what, got, runs)
		}
		if s := e.b.StuckRules(); len(s) != stuck {
			t.Errorf("%s: to handle %+v, want %d", what, s, stuck)
		}
	}
	state("no run", 0, 0)
	again()
	state("one failed", 1, 0)
	if r := e.b.HealingRules("")[0].Runs[0]; r.Code != 400 || r.Error != "400 Bad Request: Automation deploy-check is disabled" {
		t.Errorf("why: %d %q", r.Code, r.Error)
	}
	again()
	state("two failed", 2, 1)
	off := false
	e.b.d.Config.Agents[0].Enabled = &off
	state("off", 0, 0)
	e.b.d.Config.Agents[0].Enabled = nil
	refuses = false
	if out, err := e.b.TestHook(t.Context(), Actor{Name: "alice", Via: "console"}, "callback"); err != nil || !out.OK {
		t.Fatalf("test: %+v %v", out, err)
	}
	state("a test arrived", 0, 0)
	refuses = true
	again()
	state("it fails after the test", 3, 1)
	refuses = false
	again()
	state("one arrived", 0, 0)
}

// Runs that say nothing of the rule are not counted, and one its program failed at is.
func TestFailedRuns(t *testing.T) {
	for i, c := range []struct {
		r              HealingRun
		failed, counts bool
	}{
		{HealingRun{Status: "ok"}, false, true},
		{HealingRun{Status: "ok", Run: &store.AgentRun{Status: "running"}}, true, false},
		{HealingRun{Status: "ok", Run: &store.AgentRun{Status: "timed_out"}}, true, true},
		{HealingRun{Status: "pending"}, false, false},
		{HealingRun{Status: store.CallSkipped, JobCall: store.JobCall{Reason: "job.running"}}, false, false},
		{HealingRun{Status: store.CallRefused, JobCall: store.JobCall{Reason: "access.denied"}}, true, true},
		{HealingRun{Status: store.CallRefused, JobCall: store.JobCall{Reason: reasonNoMachine}}, true, false},
		{HealingRun{Status: "failed", JobCall: store.JobCall{Reason: reasonStopped}}, true, false},
	} {
		if failed, counts := c.r.failed(); counts != c.counts || counts && failed != c.failed {
			t.Errorf("%d: %v %v, want %v %v", i, failed, counts, c.failed, c.counts)
		}
	}
	for body, want := range map[string]string{
		`{"error": "off"}`: "off", `{"message": "Not Found", "documentation_url": "x"}`: "Not Found", `{"error": {"message": "no such hook"}}`: "no such hook",
		"plain": "plain", `{"code": 7}`: `{"code": 7}`, "": "",
	} {
		if got := answered([]byte(body)); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
}

// Whoever reads is answered in the language of their account, else in the one the client asks for, else in
// Beacon's own.
func TestReaderLang(t *testing.T) {
	e := newEnv(t)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Join(t.Context(), code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if err := e.b.SetPreferences(store.Principal{User: "alice"}, "api", i18n.ZH, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		p      store.Principal
		accept string
		want   i18n.Lang
	}{
		{store.Principal{User: "alice"}, "en-GB", i18n.ZH},
		{store.Principal{Token: "ci"}, "zh-CN", i18n.ZH},
		{store.Principal{Token: "ci"}, "en", i18n.EN},
		{store.Principal{Token: "ci"}, "", ""},
	} {
		if got := e.b.ReaderLang(c.p, c.accept); got != c.want {
			t.Errorf("%+v asking for %q: %q, want %q", c.p, c.accept, got, c.want)
		}
	}
}
