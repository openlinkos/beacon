package targets

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// design is the collection configuration as the gateway sends it.
const design = `{"location":"","collection":{"interval_seconds": 15,
 "plugins": {"cpu": true, "memory": true, "filesystem": true, "disk": true, "network": true, "pressure": true, "time": true,
             "filefd": true, "vmstat": true, "netstat": true, "sockstat": true, "conntrack": true, "stat": true,
             "processes": true, "systemd": false},
 "processes": [{"name": "nginx", "comm": "nginx", "cmdline": ""}],
 "security": {"logins": true, "processes": true, "ports": true,
              "files": ["/root/.ssh/authorized_keys", "/etc/passwd"]}}}`

func TestCollectionAsSent(t *testing.T) {
	var s Settings
	if err := json.Unmarshal([]byte(design), &s); err != nil {
		t.Fatal(err)
	}
	c := s.Collection
	if c == nil || c.Interval() != 15*time.Second || !c.Plugin("cpu") || c.Plugin("systemd") || len(c.Processes) != 1 || c.Processes[0].Comm != "nginx" ||
		c.Security == nil || !c.Security.Logins || !c.Security.Processes || !c.Security.Ports || len(c.Security.Files) != 2 {
		t.Fatalf("collection %+v", c)
	}
	for _, p := range Plugins {
		if _, named := c.Plugins[p]; !named {
			t.Errorf("the design does not name the plugin %s", p)
		}
	}
}

// TestSettingsWithoutCollection: what a gateway older than the collection configuration sends, and what
// this one sends for a machine that has none, reads as no configuration; and settings without one are
// written without the field, as an older collector was sent them.
func TestSettingsWithoutCollection(t *testing.T) {
	var s Settings
	if err := json.Unmarshal([]byte(`{"location":"edge-1","probe_retries":1,"seen":true}`), &s); err != nil || s.Collection != nil {
		t.Fatalf("settings %+v %v", s, err)
	}
	b, _ := json.Marshal(Settings{Location: "edge-1"})
	if strings.Contains(string(b), "collection") {
		t.Fatalf("settings without a collection configuration: %s", b)
	}
}

func TestCollectionDefaultsAndBounds(t *testing.T) {
	var none *Collection
	if none.Interval() != DefaultCollectionInterval || !none.Plugin("cpu") || none.Plugin("systemd") || none.Plugin("no-such") {
		t.Fatal("the defaults of no configuration")
	}
	for seconds, want := range map[int]time.Duration{0: 15 * time.Second, 1: 5 * time.Second, 5: 5 * time.Second, 60: time.Minute, 300: 300 * time.Second, 86400: 300 * time.Second, -3: 15 * time.Second} {
		if got := (&Collection{IntervalSeconds: seconds}).Interval(); got != want {
			t.Errorf("interval of %d seconds = %s, want %s", seconds, got, want)
		}
	}
	// a plugin the configuration does not name keeps its default; one it does not know is never on
	c := &Collection{Plugins: map[string]bool{"cpu": false, "systemd": true, "no-such": true}}
	if c.Plugin("cpu") || !c.Plugin("systemd") || !c.Plugin("memory") || c.Plugin("no-such") {
		t.Fatal("plugins by name")
	}
}

// TestEventsAsSent: the four kinds of security event as the design writes them.
func TestEventsAsSent(t *testing.T) {
	for line, check := range map[string]func(Event) bool{
		`{"at": "2027-01-02T03:04:05Z", "kind": "login", "result": "accepted", "user": "root", "source": "203.0.113.5", "method": "publickey", "service": "sshd", "cert_ca": "SHA256:abc", "id": "s1-7"}`: func(e Event) bool {
			return e.CertCA == "SHA256:abc" && e.ID == "s1-7" && e.At.Equal(time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)) && e.Result == "accepted" && e.User == "root" && e.Source == "203.0.113.5" && e.Method == "publickey" && e.Service == "sshd"
		},
		`{"at": "2027-01-02T03:04:05Z", "kind": "process", "pid": 7, "ppid": 1, "user": "www-data", "exe": "/tmp/x", "comm": "x", "cmdline": "/tmp/x -q", "parent": "nginx", "deleted_exe": true}`: func(e Event) bool {
			return e.PID == 7 && e.PPID == 1 && e.User == "www-data" && e.Exe == "/tmp/x" && e.Comm == "x" && e.Cmdline == "/tmp/x -q" && e.Parent == "nginx" && e.DeletedExe
		},
		`{"at": "2027-01-02T03:04:05Z", "kind": "port", "change": "opened", "protocol": "tcp", "address": "0.0.0.0", "port": 4444, "process": "nc", "initial": true}`: func(e Event) bool {
			return e.Initial && e.Change == "opened" && e.Protocol == "tcp" && e.Address == "0.0.0.0" && e.Port == 4444 && e.Process == "nc"
		},
		`{"at": "2027-01-02T03:04:05Z", "kind": "file", "path": "/etc/passwd", "change": "modified", "sha256": "ab", "mode": "0644", "owner": "root"}`: func(e Event) bool {
			return e.Path == "/etc/passwd" && e.Change == "modified" && e.SHA256 == "ab" && e.Mode == "0644" && e.Owner == "root"
		},
	} {
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil || !ValidEventKind(e.Kind) || !check(e) {
			t.Errorf("%s reads as %+v (%v)", line, e, err)
		}
		again, _ := json.Marshal(e)
		var back Event
		if err := json.Unmarshal(again, &back); err != nil || back != e {
			t.Errorf("%s written as %s", line, again)
		}
	}
	if ValidEventKind("") || ValidEventKind("other") {
		t.Fatal("kinds")
	}
}
