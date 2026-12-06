package gateway

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/store"
)

// A probe's screenshot is kept for its own location, of a monitor it checks in a browser, and refused
// otherwise with a code that says why; a gateway without a place for them answers 404, as an older one.
func TestScreenshots(t *testing.T) {
	e := newEnv(t, false)
	now := e.deps.Now()
	var kept []store.Screenshot
	e.deps.Screenshots = func(s store.Screenshot) error {
		if s.Monitor != "shop" || s.Location != "edge-a-us1" {
			return fmt.Errorf("%w: %s from %s", ErrNotChecked, s.Monitor, s.Location)
		}
		kept = append(kept, s)
		return nil
	}
	e.h = Handler(e.deps)
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{7}, 100)...)
	send := func(token, query, contentType string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/screenshots?"+query, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		return rec
	}
	at := strconv.FormatInt(now.Add(-time.Minute).UnixMilli(), 10)

	code(t, send(e.probe, "monitor=shop&at="+at+"&ok=0&reason=http_status&status=503&location=edge-a-de1", "image/jpeg", jpeg), http.StatusNoContent, "")
	if len(kept) != 1 {
		t.Fatalf("kept %d", len(kept))
	}
	s := kept[0]
	if s.Location != "edge-a-us1" || s.Kind != store.ScreenshotFailure || s.Reason != "http_status" || s.HTTPStatus != 503 ||
		!s.At.Equal(now.Add(-time.Minute)) || !bytes.Equal(s.Data, jpeg) || !s.Received.Equal(now) {
		t.Fatalf("kept %+v", s)
	}
	code(t, send(e.probe, "monitor=shop&at="+at+"&ok=1", "image/jpeg", jpeg), http.StatusNoContent, "")
	if kept[1].Kind != store.ScreenshotSuccess || kept[1].Reason != "" {
		t.Fatalf("a passed check's: %+v", kept[1])
	}

	for _, tc := range []struct {
		name, token, query, contentType string
		body                            []byte
		status                          int
		code                            string
	}{
		{"another location's monitor", e.probe2, "monitor=shop&at=" + at + "&ok=1", "image/jpeg", jpeg, http.StatusBadRequest, "screenshot.not_checked"},
		{"a monitor not checked in a browser", e.probe, "monitor=api&at=" + at + "&ok=1", "image/jpeg", jpeg, http.StatusBadRequest, "screenshot.not_checked"},
		{"not a JPEG", e.probe, "monitor=shop&at=" + at + "&ok=1", "image/jpeg", []byte("<script>alert(1)</script>"), http.StatusUnsupportedMediaType, "screenshot.type"},
		{"not said to be a JPEG", e.probe, "monitor=shop&at=" + at + "&ok=1", "text/html", jpeg, http.StatusUnsupportedMediaType, "screenshot.type"},
		{"too large", e.probe, "monitor=shop&at=" + at + "&ok=1", "image/jpeg", append(jpeg, make([]byte, probe.MaxScreenshot)...), http.StatusRequestEntityTooLarge, "screenshot.too_large"},
		{"too old", e.probe, "monitor=shop&at=" + strconv.FormatInt(now.Add(-2*time.Hour).UnixMilli(), 10) + "&ok=1", "image/jpeg", jpeg, http.StatusBadRequest, "bad_input"},
		{"a reason that is not a word", e.probe, "monitor=shop&at=" + at + "&ok=0&reason=" + "%22%7D", "image/jpeg", jpeg, http.StatusBadRequest, "bad_input"},
		{"no outcome", e.probe, "monitor=shop&at=" + at, "image/jpeg", jpeg, http.StatusBadRequest, "bad_input"},
		{"not a monitor's id", e.probe, "monitor=../x&at=" + at + "&ok=1", "image/jpeg", jpeg, http.StatusBadRequest, "bad_input"},
		{"an expired location", e.expired, "monitor=shop&at=" + at + "&ok=1", "image/jpeg", jpeg, http.StatusForbidden, "location.inactive"},
		{"not a probe", e.host, "monitor=shop&at=" + at + "&ok=1", "image/jpeg", jpeg, http.StatusForbidden, "auth.scope"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code(t, send(tc.token, tc.query, tc.contentType, tc.body), tc.status, tc.code)
		})
	}
	if len(kept) != 2 {
		t.Fatalf("kept %d after the refusals", len(kept))
	}

	// a location sends at most screenshotLimit a minute
	for i := len(kept); i < screenshotLimit+5; i++ {
		send(e.probe, "monitor=shop&at="+at+"&ok=1", "image/jpeg", jpeg)
	}
	code(t, send(e.probe, "monitor=shop&at="+at+"&ok=1", "image/jpeg", jpeg), http.StatusTooManyRequests, "screenshot.too_many")

	// without a place for them, the route is not there
	e.deps.Screenshots = nil
	e.h = Handler(e.deps)
	if rec := send(e.probe, "monitor=shop&at="+at+"&ok=1", "image/jpeg", jpeg); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`) {
		t.Fatalf("older gateway: %d %s", rec.Code, rec.Body)
	}
}
