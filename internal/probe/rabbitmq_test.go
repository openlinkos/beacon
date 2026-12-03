package probe

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeRabbit is a node's management API: the health checks for the user probe with password s3cret;
// alarm puts an alarm in effect on the cluster or the node (alarms, local-alarms).
func fakeRabbit(t *testing.T, alarm string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, pw, ok := r.BasicAuth(); !ok || u != "probe" || pw != "s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"not_authorized","reason":"Login failed"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/health/checks/alarms", "/api/health/checks/local-alarms":
			if strings.HasSuffix(r.URL.Path, "/"+alarm) {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"status":"failed","reason":"There are alarms in effect in the cluster","alarms":[{"resource":"disk","node":"rabbit@a"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func TestRabbitMQ(t *testing.T) {
	p := &Prober{SecretsDir: secretsWith(t, "s3cret")}
	well := fakeRabbit(t, "")
	alarmed := fakeRabbit(t, "alarms")
	local := fakeRabbit(t, "local-alarms")
	mod := func(nodes ...string) Module {
		return Module{Prober: "rabbitmq", RabbitMQ: RabbitMQModule{Username: "probe", PasswordFile: "pw", Nodes: nodes}}
	}
	wantReason(t, "well", runService(t, p, mod(), well.URL), "")
	wantReason(t, "well, with a slash", runService(t, p, mod(), well.URL+"/"), "")
	wantReason(t, "cluster alarm", runService(t, p, mod(), alarmed.URL), ReasonAlarm)
	wantReason(t, "local alarm", runService(t, p, mod(), local.URL), ReasonAlarm)
	wrong := mod()
	wrong.RabbitMQ.Username = "other"
	wantReason(t, "wrong user", runService(t, p, wrong, well.URL), ReasonAuth)
	if r := runService(t, p, mod(), alarmed.URL); !strings.Contains(r.Detail, "alarms in effect") || strings.Contains(r.Detail, "s3cret") {
		t.Errorf("the alarm's detail: %q", r.Detail)
	}

	// the nodes in turn: up on the first that is well; the last failure when none is
	closed := func() string {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		_ = ln.Close()
		return "http://" + ln.Addr().String()
	}()
	wantReason(t, "a node down, the next well", runService(t, p, mod(well.URL), closed), "")
	wantReason(t, "an alarm, the next well", runService(t, p, mod(local.URL, well.URL), alarmed.URL), "")
	wantReason(t, "all down", runService(t, p, mod(closed), alarmed.URL), ReasonConnect)

	// a node that hangs leaves the next its share of the time
	hung := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(hung.Close)
	m := mod(well.URL)
	m.Timeout = Duration(time.Second)
	wantReason(t, "a hung node, the next well", runService(t, p, m, hung.URL), "")
	m = mod()
	m.Timeout = Duration(300 * time.Millisecond)
	wantReason(t, "hung", runService(t, p, m, hung.URL), ReasonTimeout)

	// not RabbitMQ: no health checks (an old version), and an answer that is not the checks' JSON
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>hello</html>") }))
	t.Cleanup(other.Close)
	wantReason(t, "not json", runService(t, p, mod(), other.URL), ReasonProtocol)
	old := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(old.Close)
	wantReason(t, "no health checks", runService(t, p, mod(), old.URL), ReasonHTTPStatus)

	secure := httptest.NewTLSServer(well.Config.Handler)
	t.Cleanup(secure.Close)
	wantReason(t, "untrusted", runService(t, p, mod(), secure.URL), ReasonTLS)
	m = mod()
	m.RabbitMQ.TLSConfig = &TLSConfig{InsecureSkipVerify: true}
	if r := runService(t, p, m, secure.URL); !r.Success || !hasCertExpiry(r) {
		t.Errorf("tls: %+v", r)
	}

	for want, m := range map[string]Module{
		"rabbitmq.nodes":                 {Prober: "rabbitmq", RabbitMQ: RabbitMQModule{Username: "u", Nodes: []string{"amqp://rabbit.example.com"}}},
		"rabbitmq.username":              {Prober: "rabbitmq", RabbitMQ: RabbitMQModule{Username: "a:b"}},
		"a username":                     {Prober: "rabbitmq"},
		"rabbitmq.password_file":         {Prober: "rabbitmq", RabbitMQ: RabbitMQModule{Username: "u", PasswordFile: "../pw"}},
		"not a management URL such as h": {Prober: "rabbitmq", RabbitMQ: RabbitMQModule{Username: "u", Nodes: []string{"https://u:p@rabbit.example.com"}}},
	} {
		err := m.check()
		if err == nil {
			err = CheckSecretFiles(&Modules{Modules: map[string]*Module{"m": &m}})
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if (&Module{Prober: "rabbitmq"}).Protocol() != 5 {
		t.Error("rabbitmq is of the fifth protocol")
	}
}
