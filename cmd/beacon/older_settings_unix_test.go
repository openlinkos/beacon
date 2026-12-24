//go:build !windows

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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
	hold := make(chan os.Signal, 16)
	signal.Notify(hold, syscall.SIGTERM)
	defer signal.Stop(hold)
	bodies := make(chan string, 16)
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies <- string(b)
	}))
	defer receiver.Close()

	d, err := os.MkdirTemp("", "beacon") // short: the admin socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	data := filepath.Join(d, "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "beacon.db")
	listen := freeAddr(t)
	key, err := secrets.LoadOrCreateKey(filepath.Join(data, "master.key"))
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
		mgr, err := config.OpenManager(st, key, config.Seed{PublicURL: "http://" + listen})
		if err != nil {
			t.Fatal(err)
		}
		do(st, mgr)
	}
	var rules string
	t.Setenv("BEACON_DATA_DIR", data)
	t.Setenv("BEACON_LANGUAGE", "en")
	t.Setenv("BEACON_PUBLIC_URL", "http://"+listen)
	t.Setenv("BEACON_VM_URL", "http://127.0.0.1:1") // nothing listens there
	var logs syncBuffer
	var done chan int
	start := func() (stop func()) {
		done = make(chan int, 1)
		go func(done chan int) {
			done <- run([]string{"serve", "-data-dir", data, "-listen", listen, "-gateway-listen", "off", "-ssh-listen", "off"}, &logs, &logs)
		}(done)
		return sync.OnceFunc(func() {
			if len(done) == 1 {
				return // it ended by itself
			}
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Error("serve did not stop on SIGTERM")
			}
		})
	}
	call := func(method, path, body string) (int, string) {
		req, _ := http.NewRequest(method, "http://"+listen+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+rules)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			select {
			case code := <-done:
				done <- code
				t.Fatalf("%s: serve ended with %d:\n%s", what, code, logs.String())
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: not in time:\n%s", what, logs.String())
			}
		}
	}
	healthy := func() bool { code, _ := call("GET", "/healthz", ""); return code == 200 }
	stop := start() // the version before, which made what a first start makes
	defer func() { stop() }()
	wait("the first start", healthy)
	stop()
	read(func(st *store.Store, mgr *config.Manager) {
		rules = mgr.RulesToken()
		testutil.OlderSettings(t, st, key, `{"critical":{"channel":"notification_webhook"},"warning":{"channel":"none"},"info":{"channel":"none"}}`,
			map[string]string{"notification_webhook_url": receiver.URL + "/url-marker", "notification_webhook_secret": "secret-marker"})
	})
	room := testutil.FullDisk(t, path)

	stop = start()
	wait("start", healthy)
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
	case <-time.After(20 * time.Second):
		t.Fatalf("the alert did not reach the webhook:\n%s", logs.String())
	}
	room()
	wait("ready", func() bool { code, _ := call("GET", "/readyz", ""); return code == 200 })
	stop()
	read(func(st *store.Store, mgr *config.Manager) {
		if chs := st.Channels(); len(chs) != 1 || chs[0].ID != "notification-webhook" || mgr.Older() != nil {
			t.Errorf("channels %+v, left %+v", chs, mgr.Older())
		}
	})
	if strings.Contains(logs.String(), "marker") {
		t.Errorf("a secret in the log: %s", logs.String())
	}
}
