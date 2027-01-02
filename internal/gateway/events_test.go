package gateway

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/targets"
)

// eventsEnv is a gateway that keeps security events and has collection configurations.
func eventsEnv(t *testing.T) (*env, *[]targets.Event, *[]string, *error) {
	t.Helper()
	e := newEnv(t, false)
	var kept []targets.Event
	var hosts []string
	var refuse error
	e.deps.Events = func(host string, events []targets.Event) error {
		if refuse != nil {
			return refuse
		}
		hosts = append(hosts, host)
		kept = append(kept, events...)
		return nil
	}
	e.deps.Collection = func(subject string) *targets.Collection {
		if subject == "worker-us" || subject == "edge-a-us1" {
			return &targets.Collection{IntervalSeconds: 5, Security: &targets.Security{Logins: true}}
		}
		return nil
	}
	e.h = Handler(e.deps)
	return e, &kept, &hosts, &refuse
}

func (e *env) post(path, token string, body []byte, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.Bytes()
}

// TestCollectionInTheSettings: a machine's token and a probe location's are both told their collection
// configuration; a machine without one is told none.
func TestCollectionInTheSettings(t *testing.T) {
	e, _, _, _ := eventsEnv(t)
	for _, token := range []string{e.host, e.probe} {
		rec := e.do("GET", "/api/v1/agent", token, "")
		code(t, rec, http.StatusOK, "")
		var s targets.Settings
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || s.Collection == nil || s.Collection.IntervalSeconds != 5 || !s.Collection.Security.Logins {
			t.Fatalf("settings %s (%v)", rec.Body, err)
		}
	}
	rec := e.do("GET", "/api/v1/agent", e.probe2, "")
	code(t, rec, http.StatusOK, "")
	if strings.Contains(rec.Body.String(), "collection") {
		t.Fatalf("a location without a configuration is told none: %s", rec.Body)
	}
	// a collector of the protocol before asks as it always did, and is answered as it always was
	code(t, e.do("GET", "/api/v1/targets?protocol=7", e.probe, ""), http.StatusOK, "")
	code(t, e.do("GET", "/api/v1/modules?protocol=7", e.probe, ""), http.StatusOK, "")
}

func TestEventsAreStampedWithTheTokensMachine(t *testing.T) {
	e, kept, hosts, _ := eventsEnv(t)
	lines := `{"at":"2026-11-02T23:59:00Z","kind":"login","result":"accepted","user":"root","source":"203.0.113.5","method":"publickey","service":"sshd","host":"evil"}

{"at":"2026-11-02T23:59:01Z","kind":"process","pid":7,"comm":"x","cmdline":"` + strings.Repeat("é", 400) + `"}
{"kind":"port","change":"opened","protocol":"tcp","address":"0.0.0.0","port":4444}
{"at":"2036-01-01T00:00:00Z","kind":"file","path":"/etc/passwd","change":"modified"}
{"at":"2020-01-01T00:00:00Z","kind":"file","path":"/etc/shadow","change":"modified"}
`
	code(t, e.post("/api/v1/events", e.host, gz(lines), "Content-Encoding", "gzip"), http.StatusNoContent, "")
	if len(*hosts) != 1 || (*hosts)[0] != "worker-us" || len(*kept) != 4 {
		t.Fatalf("kept %+v for %v", *kept, *hosts)
	}
	got := *kept
	now := e.deps.Now()
	if got[0].User != "root" || got[0].Source != "203.0.113.5" || !got[0].At.Before(now) {
		t.Errorf("login %+v", got[0])
	}
	if n := len(got[1].Cmdline); n > targets.MaxCmdline || n < targets.MaxCmdline-1 || !strings.HasSuffix(got[1].Cmdline, "é") {
		t.Errorf("the command line is cut at %d bytes on a character: %d", targets.MaxCmdline, n)
	}
	if !got[2].At.Equal(now) || !got[3].At.Equal(now) {
		t.Errorf("an event without a time, or from the future, is of now: %s %s", got[2].At, got[3].At)
	}
	if got[3].Path != "/etc/passwd" {
		t.Errorf("an event older than a week is left out: %+v", got[3])
	}
	if !strings.Contains(scrape(e), `beacon_gateway_last_write_timestamp_seconds{subject="worker-us"}`) {
		t.Error("sending events counts as the machine's writing")
	}

	// plain, and from a probe location: its own ID
	*kept, *hosts = nil, nil
	code(t, e.post("/api/v1/events", e.probe, []byte(`{"kind":"login","result":"failed","user":"admin"}`+"\n")), http.StatusNoContent, "")
	if len(*hosts) != 1 || (*hosts)[0] != "edge-a-us1" || len(*kept) != 1 {
		t.Fatalf("kept %+v for %v", *kept, *hosts)
	}
	// nothing to keep is not a call
	*hosts = nil
	code(t, e.post("/api/v1/events", e.host, nil), http.StatusNoContent, "")
	if len(*hosts) != 0 {
		t.Fatal("an empty post is kept")
	}
}

func TestEventsRefused(t *testing.T) {
	e, kept, _, refuse := eventsEnv(t)
	one := []byte(`{"kind":"login","result":"failed"}` + "\n")
	code(t, e.post("/api/v1/events", e.beat, one), http.StatusForbidden, "auth.scope")
	code(t, e.post("/api/v1/events", e.reader, one), http.StatusForbidden, "auth.scope")
	code(t, e.post("/api/v1/events", e.expired, one), http.StatusForbidden, "location.inactive")
	code(t, e.post("/api/v1/events", "nope", one), http.StatusUnauthorized, "auth.invalid")
	code(t, e.post("/api/v1/events", e.host, []byte("not json\n")), http.StatusBadRequest, "bad_input")
	code(t, e.post("/api/v1/events", e.host, one, "Content-Encoding", "gzip"), http.StatusBadRequest, "bad_input")
	code(t, e.post("/api/v1/events", e.host, one, "Content-Encoding", "br"), http.StatusUnsupportedMediaType, "events.encoding")
	code(t, e.post("/api/v1/events", e.host, bytes.Repeat(one, targets.MaxEvents+1)), http.StatusBadRequest, "events.too_many")
	big := `{"kind":"file","path":"` + strings.Repeat("a", 60<<10) + `"}` + "\n"
	code(t, e.post("/api/v1/events", e.host, gz(strings.Repeat(big, 80)), "Content-Encoding", "gzip"), http.StatusBadRequest, "events.too_large")
	if len(*kept) != 0 {
		t.Fatalf("kept %+v", *kept)
	}
	// While the events cannot be kept the collector is told to send them again.
	*refuse = errors.New("database is locked")
	rec := e.post("/api/v1/events", e.host, one)
	code(t, rec, http.StatusServiceUnavailable, "events.not_kept")
	if strings.Contains(rec.Body.String(), "locked") {
		t.Fatalf("the answer tells what failed inside: %s", rec.Body)
	}
	// a standby keeps nothing
	*refuse = nil
	e.deps.Leader = func() bool { return false }
	e.h = Handler(e.deps)
	code(t, e.post("/api/v1/events", e.host, one), http.StatusServiceUnavailable, "standby")
}

// TestEventsWithoutASink: a gateway that keeps no security events answers as one older than them.
func TestEventsWithoutASink(t *testing.T) {
	e := newEnv(t, false)
	code(t, e.post("/api/v1/events", e.host, []byte(`{"kind":"login"}`+"\n")), http.StatusNotFound, "not_found")
}

// A newer collector's kind, or a field of another type, loses only its own event against this gateway: it
// goes on with its kind alone, for whoever keeps events to drop and count, and the rest of the post is kept.
// Only a line that is not JSON refuses the post.
func TestAnUnknownEventDoesNotRefuseItsPost(t *testing.T) {
	e, kept, _, _ := eventsEnv(t)
	lines := `{"kind":"login","result":"accepted","user":"root","source":"192.0.2.50"}` + "\n" +
		`{"kind":"module","name":"evil.ko","user":"root","path":"/lib/modules/evil.ko"}` + "\n" +
		`{"kind":"port","change":"opened","protocol":"tcp","port":"8080"}` + "\n" +
		`{"kind":{"of":"tomorrow"},"user":"root"}` + "\n" +
		`{"kind":"file","change":"modified","path":"/etc/passwd"}` + "\n"
	code(t, e.post("/api/v1/events", e.host, []byte(lines)), http.StatusNoContent, "")
	if len(*kept) != 5 {
		t.Fatalf("kept %+v", *kept)
	}
	for i, want := range []targets.Event{{Kind: "login", User: "root"}, {Kind: "module"}, {Kind: ""}, {Kind: ""}, {Kind: "file", Path: "/etc/passwd"}} {
		got := (*kept)[i]
		if got.Kind != want.Kind || got.User != want.User || got.Path != want.Path || got.At.IsZero() {
			t.Errorf("event %d went on as %+v, want %+v", i, got, want)
		}
	}
	*kept = nil
	for _, bad := range []string{"not json\n", `{"kind":"login","result":"failed"}` + "\n" + `["kind","login"]` + "\n", `{"kind":"login"` + "\n"} {
		code(t, e.post("/api/v1/events", e.host, []byte(bad)), http.StatusBadRequest, "bad_input")
	}
	if len(*kept) != 0 {
		t.Fatalf("a refused post kept %+v", *kept)
	}
}
