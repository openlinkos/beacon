package mcpserver

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vm"
)

// lastSuccessVM answers every instant query with one heartbeat's last success, and has no probes.
type lastSuccessVM struct{ at time.Time }

func (v lastSuccessVM) Query(context.Context, string) ([]vm.Sample, error) { return nil, nil }

func (v lastSuccessVM) QueryAt(context.Context, string, time.Time) ([]vm.Sample, error) {
	return []vm.Sample{{Labels: map[string]string{"heartbeat": "drill-1"}, Value: float64(v.at.Unix())}}, nil
}

func (v lastSuccessVM) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]vm.Series, error) {
	return nil, nil
}

// get_alert answers for a heartbeat's alert: the heartbeat, and the sessions of the agent it called with their
// phase and a shell's commands, each as far as the credential may read it.
func TestHeartbeatEvidenceTools(t *testing.T) {
	t.Parallel()
	start := time.Now().Add(-5 * time.Minute).UTC().Truncate(time.Second)
	zero := 0
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		cat := &catalog.Catalog{Heartbeats: []catalog.Heartbeat{{Name: "drill-1", MaxAge: config.Duration(5 * time.Minute), Severity: "critical", Machine: "develop-1"}}}
		d.Catalog = func() *catalog.Catalog { return cat }
		d.VM = lastSuccessVM{at: start.Add(-6 * time.Minute)}
		d.ShellCommands = func(string) []bridge.ShellCommand {
			return []bridge.ShellCommand{{Command: "systemctl start drill.timer", Exit: &zero, Started: start.Add(2 * time.Minute)}}
		}
	})
	if err := e.Store.PutMachine(store.Machine{Name: "develop-1", Address: "develop-1.example.com:22", User: "beacon"}); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"alertname": "HeartbeatStale", "heartbeat": "drill-1", "service": "drill-1", "severity": "critical"}
	if err := e.Bridge.HandleWebhook(context.Background(), alertmanager.Webhook{Version: "4", GroupKey: "drill", Status: "firing", GroupLabels: labels,
		CommonLabels: labels, Alerts: []alertmanager.Alert{{Status: "firing", Fingerprint: "d", Labels: labels, StartsAt: start}}}); err != nil {
		t.Fatal(err)
	}
	id := start.Add(time.Minute).Format("20060102-150405") + "-abcdef-1"
	if err := e.Store.PutSession(store.SessionRecord{ID: id, Agent: "claude-code", Via: "ssh", Machine: "develop-1", Kind: "shell", Commands: 1,
		Run: bridge.GroupID("drill") + "/d-1", Started: start.Add(time.Minute), Ended: start.Add(3 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(e.Bridge, SSH{}, &api.Auth{Store: e.Store}, slog.Default()))
	defer srv.Close()
	args := map[string]any{"id": bridge.GroupID("drill")}
	metadata := connect(t, srv.URL, e.Token(t, "reader", "status:read"))
	if res, text := call(t, metadata, "get_alert", args); res.IsError || !strings.Contains(text, id) || strings.Contains(text, "systemctl start drill.timer") {
		t.Errorf("get_alert should return session metadata to a status-only credential: %s", text)
	}
	read := connect(t, srv.URL, e.Token(t, "session-reader", "status:read", "sessions:read"))
	res, text := call(t, read, "get_alert", args)
	for _, want := range []string{`"heartbeats":[{`, `"name":"drill-1"`, `"enrolled":true`, `"machine":"develop-1"`, `"phase":"during"`,
		`"shell_commands":[{`, `"command":"systemctl start drill.timer"`, `"record":[{`} {
		if res.IsError || !strings.Contains(text, want) {
			t.Errorf("get_alert lacks %s: %s", want, text)
		}
	}
}
