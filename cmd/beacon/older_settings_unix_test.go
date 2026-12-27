//go:build !windows

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// TestUpgradeWithAFullDisk starts Beacon with a webhook among its settings, from before there were
// notification channels, and a database that takes no writes: it runs, says that it is not ready, and a
// critical alert reaches the webhook as it did before; and once there is room the webhook is a channel.
func TestUpgradeWithAFullDisk(t *testing.T) {
	bodies := make(chan string, 16)
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies <- string(b)
	}))
	defer receiver.Close()

	h := newHost(t)
	const public = "http://localhost:17001"
	t.Setenv("BEACON_PUBLIC_URL", public)
	if err := os.MkdirAll(h.data, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.data, "beacon.db")
	key, err := secrets.LoadOrCreateKey(filepath.Join(h.data, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	read := func(do func(*store.Store, *config.Manager)) {
		t.Helper()
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = st.Close() }()
		mgr, err := config.OpenManager(st, key, config.Seed{PublicURL: public})
		if err != nil {
			t.Fatal(err)
		}
		do(st, mgr)
	}
	var rules string
	call := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, h.url()+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+rules)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	healthy := func() bool { code, _ := call("GET", "/healthz", ""); return code == 200 }
	h.start() // the version before, which made what a first start makes
	h.wait("the first start is healthy", healthy)
	h.stop()
	read(func(st *store.Store, mgr *config.Manager) {
		rules = mgr.RulesToken()
		testutil.OlderSettings(t, st, key, `{"critical":{"channel":"notification_webhook"},"warning":{"channel":"none"},"info":{"channel":"none"}}`,
			map[string]string{"notification_webhook_url": receiver.URL + "/url-marker", "notification_webhook_secret": "secret-marker"})
	})
	room := testutil.FullDisk(t, path)

	h.start()
	h.wait("it runs on a full disk", healthy)
	if code, body := call("GET", "/readyz", ""); code != 503 || !strings.Contains(body, "the database takes no writes") {
		t.Errorf("readiness: %d %s", code, body)
	}
	if code, body := call("POST", "/api/v2/alerts", `[{"labels":{"alertname":"ServiceDown","service":"shop","severity":"critical"},"annotations":{"summary":"Shop is down"}}]`); code != 200 {
		t.Fatalf("the alert: %d %s", code, body)
	}
	select {
	case got := <-bodies:
		var said struct {
			Version int
			Event   string
			Alert   struct{ Title string }
		}
		if err := json.Unmarshal([]byte(got), &said); err != nil || said.Version != 1 || said.Event != "firing" || !strings.Contains(said.Alert.Title, "Shop") {
			t.Errorf("the webhook got %s", got)
		}
	case <-time.After(time.Minute):
		t.Fatalf("the alert did not reach the webhook:\n%s", h.logs.String())
	}
	room()
	h.wait("it is ready", func() bool { code, _ := call("GET", "/readyz", ""); return code == 200 })
	h.stop()
	read(func(st *store.Store, mgr *config.Manager) {
		if chs := st.Channels(); len(chs) != 1 || chs[0].ID != "notification-webhook" || mgr.Older() != nil {
			t.Errorf("channels %+v, left %+v", chs, mgr.Older())
		}
	})
	if strings.Contains(h.logs.String(), "marker") {
		t.Errorf("a secret in the log: %s", h.logs.String())
	}
}
