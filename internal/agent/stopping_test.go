package agent

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// inProcess hands every request over whatever its context says, as the gateway's own transport does for
// Beacon's built-in probe (gateway.Runtime.Local): what is pushed after the stop arrives.
type inProcess struct{}

func (inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	return http.DefaultTransport.RoundTrip(r.WithContext(context.WithoutCancel(r.Context())))
}

// waitingTarget is a target that answers nothing before its caller gives up, and says when one came.
func waitingTarget(t *testing.T) (string, <-chan struct{}) {
	t.Helper()
	asked := make(chan struct{}, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv.URL, asked
}

func waitAsked(t *testing.T, asked <-chan struct{}) {
	t.Helper()
	select {
	case <-asked:
	case <-time.After(10 * time.Second):
		t.Fatal("the check did not start")
	}
}

// reported is what a stopped agent told the gateway, with what it left on the disk for its next start.
func reported(t *testing.T, a *Agent, gw *gateway) string {
	t.Helper()
	out := strings.Join(gw.take(), "")
	files, err := filepath.Glob(filepath.Join(a.queueDir(), "*.prom.gz"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(zr)
		_ = f.Close()
		out += string(b)
	}
	return out
}

// An agent that is stopped breaks off the checks still running, and tells of none of them: neither the gateway
// nor, in its queue, its next start. What it had found before goes out as ever.
func TestStoppingReportsNoBrokenOffCheck(t *testing.T) {
	for name, transport := range map[string]http.RoundTripper{"over the network": nil, "in process": inProcess{}} {
		t.Run(name, func(t *testing.T) {
			a, gw, target := newAgent(t)
			a.cfg.HTTP.Transport = transport
			a.cfg.Parallel = 2 // the last target waits for its turn, which never comes
			waiting, asked := waitingTarget(t)
			gw.targets = `[{"targets":["` + target + `/broken","` + waiting + `/a","` + waiting + `/b","` + waiting + `/c"],"labels":{"module":"http_2xx","service":"web"}}]`
			_, stop := start(t, a)
			waitAsked(t, asked)
			waitAsked(t, asked) // and with that the first has its result
			stop()
			got := reported(t, a, gw)
			if strings.Contains(got, waiting) {
				t.Errorf("a check broken off by the stop is reported:\n%s", got)
			}
			if !strings.Contains(got, `probe_success{instance="`+target+`/broken",job="probe",module="http_2xx",service="web"} 0 `) {
				t.Errorf("a failure found before the stop is lost:\n%s", got)
			}
		})
	}
}

// The same for a check on request, which stays unanswered: the gateway offers it again to the next agent.
func TestStoppingAnswersNoBrokenOffRequest(t *testing.T) {
	for name, transport := range map[string]http.RoundTripper{"over the network": nil, "in process": inProcess{}} {
		t.Run(name, func(t *testing.T) {
			quick(t)
			a, gw, target := newAgent(t)
			a.cfg.HTTP.Transport = transport
			gw.targets = `[{"targets":["` + target + `/ok"],"labels":{"module":"http_2xx","service":"web"}}]`
			gw.requests = make(chan string, 1)
			waiting, asked := waitingTarget(t)
			_, stop := start(t, a)
			const id = "0123456789abcdef"
			gw.requests <- requestBody(id, waiting)
			waitAsked(t, asked)
			if transport != nil { // its next poll hangs whatever its context says: let it go
				close(gw.requests)
			}
			stop()
			if got := reported(t, a, gw); strings.Contains(got, waiting) {
				t.Errorf("a check on request broken off by the stop is reported:\n%s", got)
			}
			if got := gw.answer(id); got != "" {
				t.Errorf("a request broken off by the stop is answered: %s", got)
			}
		})
	}
}
