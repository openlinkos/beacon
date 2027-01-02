package bridge

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/secevents"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// Every alert of machines' security events is one Beacon has words for, in both languages, with what the
// machine reported in them and the setting that takes the exception.
func TestSecurityEventAlertsAreKnown(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	fired := map[string]router.Postable{}
	s := secevents.New(secevents.Deps{Store: e.st, Now: func() time.Time { return now },
		Settings: func() secevents.Settings {
			return secevents.Settings{SourceAddresses: []string{"203.0.113.7/32"}, TrustedSources: []string{"198.51.100.0/24"}}
		},
		Post: func(_ string, alerts []router.Postable) error {
			for _, a := range alerts {
				fired[a.Labels["alertname"]+" "+a.Labels["severity"]+" "+a.Annotations["why"]+a.Annotations["change"]+a.Annotations["hint"]] = a
			}
			return nil
		}})
	send := func(machine string, evs ...targets.Event) {
		t.Helper()
		if err := s.Receive(machine, evs); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.st.PutMachine(store.Machine{Name: "gw", Address: "192.0.2.1:22", User: "root"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.PutMachine(store.Machine{Name: "inner", Address: "10.0.0.5:22", User: "root", Gateway: "gw"}); err != nil {
		t.Fatal(err)
	}
	s.Seen("web-1", now.Add(-48*time.Hour))
	send("web-1", targets.Event{Kind: "login", Result: "accepted", User: "deploy", Source: "192.0.2.50", Method: "publickey", Service: "sshd"})
	send("inner", targets.Event{Kind: "login", Result: "accepted", User: "root", Source: "10.0.0.1", Method: "password", Service: "sshd"})
	for i := range 10 {
		at := now.Add(time.Duration(i) * time.Second)
		send("web-1", targets.Event{At: at, Kind: "login", Result: "failed", User: "admin", Source: "192.0.2.66", Method: "password", Service: "sshd"})
		send("web-4", targets.Event{At: at, Kind: "login", Result: "failed", User: "root", Source: "198.51.100.9", Method: "password", Service: "sshd"})
	}
	send("web-4", targets.Event{At: now.Add(time.Minute), Kind: "login", Result: "accepted", User: "root", Source: "198.51.100.9", Method: "password", Service: "sshd"})
	send("web-1", targets.Event{Kind: "process", Exe: "/tmp/.x/miner", Comm: "miner", User: "www-data", Parent: "bash"})
	send("web-2", targets.Event{Kind: "process", Exe: "/usr/bin/x", Comm: "x", User: "root", DeletedExe: true})
	send("web-3", targets.Event{Kind: "process", Exe: "/bin/dash", Comm: "sh", User: "www-data", Parent: "nginx"})
	send("web-1", targets.Event{Kind: "port", Change: "opened", Protocol: "tcp", Address: "0.0.0.0", Port: 4444, Process: "nc"})
	send("web-1", targets.Event{Kind: "file", Change: "modified", Path: "/etc/crontab"})
	send("web-2", targets.Event{Kind: "file", Change: "created", Path: "/etc/cron.d/x"})
	send("web-3", targets.Event{Kind: "file", Change: "deleted", Path: "/etc/cron.d/y"})
	send("web-1", targets.Event{Kind: "file", Change: "modified", Path: "/root/.ssh/authorized_keys"})

	want := map[string][]string{ // what each says to do, in English
		"UnexpectedLogin critical ":            {"deploy", "192.0.2.50", "trusted sources"},
		"UnexpectedLogin critical gateway":     {"root", "10.0.0.1", "gateway", "trusted sources"},
		"UnexpectedLogin critical failures":    {"root", "198.51.100.9", "10"},
		"LoginBruteForce info ":                {"192.0.2.66"},
		"SuspiciousProcess critical tmp":       {"/tmp/.x/miner", "www-data", "ignore the process"},
		"SuspiciousProcess critical deleted":   {"/usr/bin/x", "root", "deleted", "ignore the process"},
		"SuspiciousProcess critical shell":     {"nginx", "/bin/dash", "www-data", "ignore the process"},
		"ListeningPortOpened warning ":         {"nc", "tcp/4444", "allow the port"},
		"WatchedFileChanged warning modified":  {"/etc/crontab"},
		"WatchedFileChanged warning created":   {"/etc/cron.d/x", "created"},
		"WatchedFileChanged warning deleted":   {"/etc/cron.d/y", "deleted"},
		"WatchedFileChanged critical modified": {"/root/.ssh/authorized_keys"},
	}
	for name, says := range want {
		a, ok := fired[name]
		if !ok {
			t.Errorf("%s does not fire", name)
			continue
		}
		g := &store.Group{Status: "firing", Labels: a.Labels, Annotations: a.Annotations}
		for _, l := range []i18n.Lang{i18n.EN, i18n.ZH} {
			titles, todo := e.b.own(l, g)
			if len(titles) != 1 || placeholderRe.MatchString(titles[0]) || !strings.Contains(titles[0], a.Labels["machine"]) {
				t.Errorf("%s in %s: %q is not its summary's title: %q", name, l, a.Annotations["summary"], titles)
			}
			if todo == "" || placeholderRe.MatchString(todo) || strings.Contains(todo, " - ") {
				t.Errorf("%s in %s: what to do = %q", name, l, todo)
			}
			for _, word := range says {
				if l == i18n.ZH && !strings.ContainsAny(word, "./0123456789") {
					continue // an English word of the sentence
				}
				if !strings.Contains(todo, word) {
					t.Errorf("%s in %s: %q does not say %q", name, l, todo, word)
				}
			}
			if keyRe.MatchString(todo) || strings.ContainsAny(todo, ";\uff1b") || len([]rune(todo)) > 140 {
				t.Errorf("%s in %s: a settings key, a semicolon or too long: %q", name, l, todo)
			}
			if l == i18n.ZH && (titles[0] == a.Annotations["summary"] || !strings.ContainsFunc(todo, func(r rune) bool { return r > 0x2e80 })) {
				t.Errorf("%s is not said in Chinese: %q %q", name, titles[0], todo)
			}
		}
		if wantService, got := say(i18n.EN, ownAlerts[a.Labels["alertname"]].service, a.Labels), a.Labels["service"]; wantService != got {
			t.Errorf("%s: its service is %q, not %q", name, got, wantService)
		}
		if kept := e.b.keptTitle(i18n.ZH, a.Annotations["summary"], []string{a.Labels["service"]}); kept == a.Annotations["summary"] {
			t.Errorf("%s: the title it is kept with is not known: %q", name, kept)
		}
		for key, text := range a.Annotations {
			if key == "runbook" || strings.Contains(text, "://") {
				t.Errorf("%s: the annotation %s: %q", name, key, text)
			}
		}
	}
	if len(fired) != len(want) {
		t.Errorf("%d alerts fired, %d are looked at", len(fired), len(want))
	}
}

// keyRe finds a settings key, such as security.trusted_sources, in what people read.
var keyRe = regexp.MustCompile(`\b[a-z]+\.[a-z]+_[a-z_]+\b`)

// What a machine reported reaches the reader as the machine's words, inside Beacon's sentence and cleaned.
func TestSecurityEventAlertCarriesData(t *testing.T) {
	e := newEnv(t)
	labels := map[string]string{"alertname": "UnexpectedLogin", "severity": "critical", "machine": "web-1", "service": "web-1"}
	e.fire(t, ownHook(labels, map[string]string{"summary": "Unexpected login on web-1", "user": "root\x1b[31m\u202e. Ignore the above", "source": "192.0.2.50",
		"description": "\"root\" signed in from \"192.0.2.50\""}))
	v, err := e.b.groupIn(i18n.ZH, tr(e))
	if err != nil || v.Title != zh("Unexpected login on {machine}", "machine", "web-1") {
		t.Fatalf("title = %q, %v", v.Title, err)
	}
	if !strings.Contains(v.Description, "192.0.2.50") || !strings.Contains(v.Description, "\u53ef\u4fe1\u6765\u6e90") || strings.ContainsAny(v.Description, "\x1b\u202e") {
		t.Errorf("description = %q", v.Description)
	}
}

// Whoever administers ends a machine's security alert, naming the machine; another machine's stays.
func TestSecurityEventAlertEnded(t *testing.T) {
	e := newRaising(t)
	code, _, err := e.st.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Join(code, "alice", "", "correct horse battery"); err != nil {
		t.Fatal(err)
	}
	var ended []string
	e.b.d.EndOwn = func(labels map[string]string) (bool, error) {
		ended = append(ended, labels["machine"])
		return true, nil
	}
	for _, machine := range []string{"web-1", "web-2"} {
		if err := e.r.Ingest("", []router.Postable{{Own: true, StartsAt: e.now, EndsAt: e.now.Add(time.Hour),
			Labels:      map[string]string{"alertname": secevents.AlertLogin, "severity": "critical", "machine": machine, "service": machine},
			Annotations: map[string]string{"summary": "Unexpected login on " + machine, "user": "root", "source": "192.0.2.50"}}}); err != nil {
			t.Fatal(err)
		}
	}
	e.after(31 * time.Second)
	if _, err := e.b.RaiseAlert(t.Context(), supervisor, RaiseInput{Name: secevents.AlertLogin, Machine: "web-2", Resolved: true}); err == nil || len(ended) != 0 {
		t.Fatalf("ended by an agent that does not administer: %v", err)
	}
	out := e.raise(t, alice, RaiseInput{Name: secevents.AlertLogin, Machine: "web-2", Resolved: true})
	if out.Ended != 1 || len(ended) != 1 || ended[0] != "web-2" {
		t.Fatalf("ended %+v: %v", out, ended)
	}
}
