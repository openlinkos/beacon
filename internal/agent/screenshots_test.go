package agent

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/targets"
)

// A browser check asks for a screenshot when it is news: the first check, a failure after passing (then
// every failureShotEvery while it fails), a pass after failing (then every successShotEvery). The agent
// sends each to the gateway with what the centre needs to place it, and sends none for an hour to a
// gateway without the route.
func TestScreenshots(t *testing.T) {
	var mu sync.Mutex
	var got []*http.Request
	missing := false
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != targets.ScreenshotPath || missing {
			http.Error(w, `{"error":"no such endpoint","code":"not_found"}`, http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(nil)
		mu.Lock()
		got = append(got, r)
		mu.Unlock()
		if string(body) != "jpeg" || r.Header.Get("Content-Type") != "image/jpeg" || r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer gw.Close()
	now := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	a := New(Config{Gateway: gw.URL, Token: "tok", StateDir: t.TempDir(), Now: func() time.Time { return now }})
	a.mods = &probe.Modules{Modules: map[string]*probe.Module{"monitor-shop": {Prober: "browser"}, "monitor-api": {Prober: "http"}}}
	shop := job{labels: map[string]string{"module": "monitor-shop", "monitor": "shop", "service": "shop"}, target: "https://shop.example.com/"}
	api := job{labels: map[string]string{"module": "monitor-api", "monitor": "api", "service": "api"}, target: "https://api.example.com/"}
	key := jobKey(targets.Group{Labels: shop.labels}, shop.target)
	status := []probe.Sample{{Name: "probe_http_status_code", Value: 503}}

	check := func(ok bool, wantFailure, wantSuccess bool) {
		t.Helper()
		p := a.shots.policy(key, now)
		if p.Failure != wantFailure || p.Success != wantSuccess {
			t.Fatalf("at %v: asked for %+v, want failure %v success %v", now, p, wantFailure, wantSuccess)
		}
		r := probe.Result{Success: ok, Samples: status}
		if !ok {
			r.Reason = probe.ReasonHTTPStatus
		}
		if ok && p.Success || !ok && p.Failure {
			r.Screenshot = []byte("jpeg")
		}
		results := []probe.Result{r, {Success: false, Reason: "timeout", Screenshot: []byte("not a browser's")}}
		a.sendScreenshots(context.Background(), []job{shop, api}, results, now)
		if results[0].Screenshot != nil {
			t.Fatal("a sent screenshot is still held")
		}
	}
	check(true, true, true) // the first check
	now = now.Add(time.Minute)
	check(false, true, false) // a failure after passing
	now = now.Add(time.Minute)
	check(false, false, true) // still failing: not again so soon
	now = now.Add(failureShotEvery)
	check(false, true, true) // still failing, a while later
	now = now.Add(time.Minute)
	check(true, false, true) // recovered
	now = now.Add(time.Minute)
	check(true, true, false) // still passing: not again within the hour

	mu.Lock()
	n := len(got)
	first, second := got[0].URL.Query(), got[1].URL.Query()
	mu.Unlock()
	if n != 4 {
		t.Fatalf("sent %d screenshots, want 4", n)
	}
	if first.Get("monitor") != "shop" || first.Get("ok") != "1" || first.Get("reason") != "" || first.Get("status") != "503" ||
		first.Get("at") != "1796547600000" {
		t.Errorf("the first: %v", first)
	}
	if second.Get("ok") != "0" || second.Get("reason") != "http_status" {
		t.Errorf("the failure's: %v", second)
	}

	// a gateway without the route: none sent for an hour, and none asked for meanwhile
	missing = true
	now = now.Add(2 * time.Hour)
	a.sendScreenshots(context.Background(), []job{shop}, []probe.Result{{Success: true, Screenshot: []byte("jpeg")}}, now)
	if p := a.shots.policy(key, now.Add(30*time.Minute)); p.Failure || p.Success {
		t.Fatalf("asked for screenshots the gateway does not take: %+v", p)
	}
	if p := a.shots.policy(key, now.Add(shotsMissing+time.Second)); !p.Success {
		t.Fatalf("not asked again after an hour: %+v", p)
	}
	a.shots.forget(map[string]bool{})
	if p := a.shots.policy(key, now.Add(2*shotsMissing)); !p.Failure || !p.Success {
		t.Fatalf("a job checked anew: %+v", p)
	}
}
