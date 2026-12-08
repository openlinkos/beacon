package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// The probe of a location that runs in Beacon reaches the gateway in process, and is held to what every
// probe is: labelled with its location, filtered, refused once its machine has expired, and able to do
// only what probe:write may. Nothing from the network passes as it.
func TestLocalProbe(t *testing.T) {
	e := newEnv(t, false)
	rt, h := New(e.deps)
	e.h = h
	c := &http.Client{Transport: rt.Local("edge-a-de1")}
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, "http://beacon"+path, strings.NewReader(body))
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	if status, body := do("GET", "/api/v1/targets", ""); status != http.StatusOK || !strings.Contains(body, "linkos.org") {
		t.Fatalf("targets: %d %s", status, body)
	}
	if status, body := do("POST", "/api/v1/import/prometheus?extra_label=location=evil", "probe_success 1 1793436000000\nALERTS 1 1793436000000\n"); status != http.StatusNoContent {
		t.Fatalf("import: %d %s", status, body)
	}
	r, body := e.vm.last()
	if body != "probe_success 1 1793436000000\n" ||
		strings.Join(r.URL.Query()["extra_label"], "|") != "location=edge-a-de1|region=overseas|network=|host=edge-a-de1|job=probe" {
		t.Fatalf("imported as %s %q", r.URL.RawQuery, body)
	}
	if status, _ := do("GET", "/api/v1/query?query=up", ""); status != http.StatusForbidden {
		t.Errorf("a probe's token reads metrics: %d", status)
	}

	expired := &http.Client{Transport: rt.Local("edge-a-cn1")}
	resp, err := expired.Post("http://beacon/api/v1/import/prometheus", "text/plain", strings.NewReader("x 1"))
	if err != nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("a location whose machine expired: %v %v", resp, err)
	}
	if resp != nil {
		_ = resp.Body.Close()
	}

	code(t, e.do("GET", "/api/v1/targets", "", ""), http.StatusUnauthorized, "auth.required")
}
