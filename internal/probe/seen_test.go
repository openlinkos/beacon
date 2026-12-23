package probe

import (
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestWhatACheckSaw: a comparison that does not hold gives the value it was made with, cut to one short
// value; a certificate that is not taken gives its expiry, which may be why.
func TestWhatACheckSaw(t *testing.T) {
	value := `"down"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"status":`+value+`}`) }))
	t.Cleanup(srv.Close)
	m := httpModule(HTTPModule{JSONQuery: &JSONQuery{Path: "status", Operator: "==", Value: "ok"}})
	check := func() Result { return (&Prober{}).runT(m, srv.URL) }
	r := check()
	wantReason(t, "a value that is another", r, ReasonJSON)
	if r.Seen != "down" {
		t.Errorf("seen %q", r.Seen)
	}
	value = `"` + strings.Repeat("x", 500) + `"`
	if r = check(); r.Reason != ReasonJSON || len(r.Seen) > 110 || !strings.HasPrefix(r.Seen, "xxx") {
		t.Errorf("a long value: %q", r.Seen)
	}
	value = `"ok"`
	if r = check(); !r.Success || r.Seen != "" {
		t.Errorf("a check that passes: %+v", r)
	}

	ca := newTestCA(t)
	pair, _, _ := ca.issue(t, 2, false, "other.example.test") // of another name, from a CA nobody knows
	secure := httptest.NewUnstartedServer(http.NotFoundHandler())
	secure.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	secure.Config.ErrorLog = log.New(io.Discard, "", 0) // the handshake refused on purpose
	secure.StartTLS()
	t.Cleanup(secure.Close)
	r = (&Prober{}).runT(httpModule(HTTPModule{}), secure.URL)
	wantReason(t, "a certificate not taken", r, ReasonTLS)
	found := false
	for _, s := range r.Samples {
		if s.Name == certExpirySample {
			found = time.Unix(int64(s.Value), 0).After(time.Now())
		}
	}
	if !found {
		t.Errorf("its expiry is not among the samples: %+v", r.Samples)
	}
}
