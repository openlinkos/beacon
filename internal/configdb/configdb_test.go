package configdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/probe"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

func TestMain(m *testing.M) { quick.Main(m) }

const modulesYAML = `# how probes check
modules:
  http_head:
    prober: http
    timeout: 20s # slow sites
    http:
      method: HEAD
      valid_status_codes: [200]
  tcp_443:
    prober: tcp
    tcp: {tls: true}
`

// legacyFiles is a deployment's files as they were before monitors: the catalogue split over two files
// with a heartbeat, targets for every kind of prefix, and a module file with comments.
func legacyFiles() Files {
	return Files{
		"catalog/locations.yaml": `locations:
  - {id: edge-a-us1, name: United States - Los Angeles CN2 GIA, region: overseas, network: CN2 GIA, probe: {timeout: 45s, retries: 1}}
  - {id: edge-a-cn1, name: Mainland China - Zhejiang Telecom, region: mainland, network: Telecom, address: 198.51.100.7, rotation: cdn.example.com}
`,
		"catalog/other.yaml": `heartbeats:
  - {name: nas-backup, max_age: 26h, severity: warning, description: Nightly backup of the NAS}
resources:
  - {name: edge-a-us1, kind: vps, expires: 2027-04-02}
  - {name: example.com, kind: domain, expires: 2027-01-15, note: renews automatically}
status_pages:
  - name: home
    title: {en: Example}
    components:
      - {name: web, title: {en: Web}, services: [multi, x]}
`,
		"targets/all-web.yaml":         "- targets: [https://linkos.org/]\n  labels: {module: http_head, service: linkos.org, severity: critical}\n",
		"targets/all-multi.yaml":       "- targets: [https://a.example/, https://example.com/]\n  labels: {module: http_head, service: multi, severity: critical}\n",
		"targets/all-web-x.yaml":       "- targets: [https://x.example/]\n  labels: {module: http_head, service: x}\n",
		"targets/mainland-only.yaml":   "- targets: [https://cn.example/]\n  labels: {module: http_head, service: cn}\n",
		"targets/edge-a-us1-node.yaml": "- targets: ['203.0.113.1:443']\n  labels: {module: tcp_443, service: node, port: '443'}\n",
		"targets/overseas-nodes.yaml":  "- targets: ['203.0.113.2:443']\n  labels: {module: tcp_443, service: node2}\n",
		ModulesFile:                    modulesYAML,
	}
}

type bot struct {
	mu    sync.Mutex
	texts []string
}

func (b *bot) Send(_ context.Context, t string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.texts = append(b.texts, t)
	return nil
}

func (b *bot) last() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.texts) == 0 {
		return ""
	}
	return b.texts[len(b.texts)-1]
}

type env struct {
	s   *Service
	st  *store.Store
	bot *bot
}

// check, summary and warnings observe the configuration in force: whether it passes its checks, what
// it holds, and what it names that Beacon does not know.
func (s *Service) check() error { return s.state.Load().problem }

func (s *Service) summary() string {
	st := s.state.Load()
	out := fmt.Sprintf("%d probe locations, %d monitors, %d resources", len(st.Catalog.Locations), len(st.Monitors), len(st.Catalog.Resources))
	if p := len(st.Catalog.StatusPages); p > 0 {
		out += fmt.Sprintf(", %d status pages", p)
	}
	return out
}

func (s *Service) warnings() []string {
	st := s.state.Load()
	return append(s.unenrolled(st), pageWarnings(st)...)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	b := &bot{}
	return &env{s: Open(Deps{Store: st, Bot: b, Lang: i18n.EN}), st: st, bot: b}
}

var (
	ctx = context.Background()
	api = Actor{Name: "claude-code", Via: "api"}
)

func imported(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	if _, err := e.s.Import(ctx, Actor{Name: "beacon", Via: "start"}, legacyFiles(), "", false); err != nil {
		t.Fatal(err)
	}
	return e
}

func ids(ms []monitor.Monitor) string {
	var out []string
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return strings.Join(out, ",")
}

// An import of the files from before monitors gives monitors; an export writes them in the new layout,
// and importing the export changes nothing.
func TestImportLegacyAndExportRoundTrip(t *testing.T) {
	e := imported(t)
	if got := ids(e.s.Monitors()); got != "cn,linkos.org,multi-1,multi-2,nas-backup,node,node2,x" {
		t.Fatalf("monitors: %s", got)
	}
	m, _ := e.s.Monitor("multi-2")
	if m.Type != monitor.TypeHTTP || m.Target != "https://example.com/" || m.HTTP.Method != "HEAD" || strings.Join(m.HTTP.Accepted, ",") != "200" ||
		m.Timeout != 20 || m.Retries != 2 || m.WarnDays() != 14 || m.Name != "multi (https://example.com/)" {
		t.Errorf("an HTTP target: %+v %+v", m, m.HTTP)
	}
	if n, _ := e.s.Monitor("node"); n.Type != monitor.TypeTCP || !n.TCP.TLS || strings.Join(n.Locations, ",") != "edge-a-us1" || n.Labels["port"] != "443" {
		t.Errorf("a location's target: %+v", n)
	}
	if n, _ := e.s.Monitor("node2"); strings.Join(n.Regions, ",") != "overseas" {
		t.Errorf("a region's target: %+v", n)
	}
	if h, _ := e.s.Monitor("nas-backup"); h.Type != monitor.TypePush || h.Interval != 26*3600 || h.Severity != "warning" {
		t.Errorf("a heartbeat: %+v", h)
	}
	if hb, ok := e.s.Catalog().Heartbeat("nas-backup"); !ok || hb.MaxAge.D().Hours() != 26 {
		t.Errorf("push monitors are the catalogue's heartbeats for the gateway: %+v", hb)
	}
	if p, _ := e.s.Catalog().StatusPage("home"); strings.Join(p.Components[0].Services, ",") != "multi-1,multi-2,x" {
		t.Errorf("a status page names the monitors of its services: %+v", p.Components[0].Services)
	}
	if n := e.s.Targets().Count(); n != 7 {
		t.Errorf("targets: %d", n)
	}
	if got := e.s.summary(); got != "2 probe locations, 8 monitors, 2 resources, 1 status pages" {
		t.Errorf("summary: %s", got)
	}
	out, v, err := e.s.Export()
	if err != nil || v != 1 {
		t.Fatalf("export: %v %v", v, err)
	}
	if strings.Join(slicesOf(out), ",") != "catalog/locations.yaml,catalog/resources.yaml,catalog/status_pages.yaml,monitors/monitors.yaml" {
		t.Fatalf("export: %v", slicesOf(out))
	}
	if again, err := e.s.Import(ctx, api, out, "", false); err != nil || !again.Unchanged {
		t.Fatalf("importing an export changes nothing: %+v %v", again, err)
	}
	dir := t.TempDir()
	for _, p := range []string{"catalog/old.yaml", "targets/all-gone.yaml", ModulesFile, "targets/notes.txt"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o750)
		if err := os.WriteFile(filepath.Join(dir, p), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	written, removed, err := WriteDir(dir, out)
	if err != nil || len(written) != 4 || strings.Join(removed, ",") != "catalog/old.yaml,targets/all-gone.yaml,targets/modules.yml" {
		t.Fatalf("WriteDir: %v %v %v", written, removed, err)
	}
	back, err := ReadDir(dir)
	if err != nil || !maps.Equal(back, out) {
		t.Fatalf("ReadDir gives back what was written: %v %v", slicesOf(back), err)
	}
	s2 := Open(Deps{Store: e.st})
	if s2.Version() != 1 || s2.summary() != e.s.summary() || s2.check() != nil {
		t.Errorf("reopened: %d %s %v", s2.Version(), s2.summary(), s2.check())
	}
}

func slicesOf(f Files) []string { return sortedKeys(f) }

// A database from before monitors is served as monitors at once, and Migrate stores them, once.
func TestMigrateLegacyDatabase(t *testing.T) {
	e := newEnv(t)
	put := func(key string, v any) store.ConfigWrite {
		b, _ := json.Marshal(v)
		return store.ConfigWrite{Key: key, Value: b}
	}
	mods, _ := json.Marshal(modulesYAML)
	writes := []store.ConfigWrite{
		put("location/edge-1", map[string]string{"id": "edge-1", "name": "Los Angeles", "region": "overseas"}),
		put("targets/all-web", []targets.Group{{Targets: []string{"https://example.com/"}, Labels: map[string]string{"module": "http_head", "service": "example.com"},
			Machine: &targets.MachineBinding{Name: "web-1", Registration: "r1"}}}),
		put("heartbeat/backup", map[string]string{"name": "backup", "max_age": "26h", "severity": "warning"}),
		{Key: "modules", Value: mods},
	}
	if _, err := e.st.CommitConfig(store.ConfigChange{Action: "import"}, writes); err != nil {
		t.Fatal(err)
	}
	s := Open(Deps{Store: e.st})
	if s.check() != nil || ids(s.Monitors()) != "backup,example.com" || s.Targets().Count() != 1 {
		t.Fatalf("served as monitors before the migration: %v %s", s.check(), ids(s.Monitors()))
	}
	ch, notes, err := s.Migrate(ctx)
	if err != nil || ch.Unchanged || ch.Action != "migrate" || len(notes) != 0 {
		t.Fatalf("migrate: %+v %v %v", ch, notes, err)
	}
	raw, err := s.Item("monitors", "example.com")
	if err != nil || !strings.Contains(string(raw), `"registration":"r1"`) {
		t.Fatalf("stored: %s %v", raw, err)
	}
	if _, err := s.Item("monitors", "backup"); err != nil {
		t.Fatal(err)
	}
	entries, _, _ := e.st.Config()
	for k := range entries {
		if strings.HasPrefix(k, "targets/") || strings.HasPrefix(k, "heartbeat/") || k == "modules" {
			t.Errorf("left behind: %s", k)
		}
	}
	again, _, err := s.Migrate(ctx)
	if err != nil || !again.Unchanged || s.Version() != ch.Version {
		t.Fatalf("a second migration changes nothing: %+v %v", again, err)
	}
	reopened := Open(Deps{Store: e.st})
	if again, _, _ := reopened.Migrate(ctx); !again.Unchanged || ids(reopened.Monitors()) != "backup,example.com" {
		t.Fatalf("after a restart: %+v", again)
	}
}

// Monitors are put, checked, paused and deleted; the probes get what they can read.
func TestMonitors(t *testing.T) {
	e := imported(t)
	add := monitor.Monitor{ID: "api", Name: "API", Type: monitor.TypeHTTP, Target: "https://api.example.com/health", Interval: 30,
		HTTP: &monitor.HTTP{JSONQuery: &monitor.JSONQuery{Path: "status", Value: "ok"}}, Tags: []monitor.Tag{{Name: "prod", Value: "eu"}},
		Locations: []string{"edge-a-cn1"}}
	saved, ch, err := e.s.SaveMonitor(ctx, api, add, "new api", 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Timeout != 20 || saved.Severity != "critical" || len(ch.Items) != 2 || ch.Items[0].Kind != KindMonitor || ch.Items[1].Kind != KindTag {
		t.Fatalf("saved: %+v %+v", saved, ch.Items)
	}
	if tags := e.s.Tags(); len(tags) != 1 || tags[0].Name != "prod" || !monitor.ValidColor(tags[0].Color) {
		t.Errorf("a new tag gets a colour: %+v", tags)
	}
	module := monitor.ModuleName("api")
	if e.s.ModuleProtocol(module) != 2 || strings.Contains(string(e.s.ModulesFor(1)), module) || !strings.Contains(string(e.s.ModulesFor(2)), module) {
		t.Errorf("a JSON query needs protocol 2")
	}
	if _, err := probe.ParseModules(e.s.ModulesFor(1)); err != nil {
		t.Errorf("older probes read their modules: %v", err)
	}
	db := monitor.Monitor{ID: "db", Type: monitor.TypePostgres, Target: "db.example.com", Postgres: &monitor.SQL{Username: "probe", PasswordFile: "pg"}}
	if _, _, err := e.s.SaveMonitor(ctx, api, db, "", 0); err != nil {
		t.Fatal(err)
	}
	dbModule := monitor.ModuleName("db")
	if e.s.ModuleProtocol(dbModule) != 3 || strings.Contains(string(e.s.ModulesFor(2)), dbModule) || !strings.Contains(string(e.s.ModulesFor(3)), dbModule) ||
		!strings.Contains(string(e.s.ModulesFor(9)), dbModule) || !strings.Contains(string(e.s.ModulesFor(2)), module) {
		t.Errorf("a service monitor needs protocol 3, and a probe of protocol 2 still gets the rest")
	}
	grpc := monitor.Monitor{ID: "orders", Type: monitor.TypeGRPC, Target: "orders.example.com:443", GRPC: &monitor.GRPC{Service: "shop.Orders"}}
	if _, _, err := e.s.SaveMonitor(ctx, api, grpc, "", 0); err != nil {
		t.Fatal(err)
	}
	grpcModule := monitor.ModuleName("orders")
	if e.s.ModuleProtocol(grpcModule) != 4 || strings.Contains(string(e.s.ModulesFor(3)), grpcModule) || !strings.Contains(string(e.s.ModulesFor(4)), grpcModule) ||
		!strings.Contains(string(e.s.ModulesFor(3)), dbModule) {
		t.Errorf("a gRPC monitor needs protocol 4, and a probe of protocol 3 still gets the rest")
	}
	mtls := monitor.Monitor{ID: "partner", Type: monitor.TypeHTTP, Target: "https://partner.example.com/health", HTTP: &monitor.HTTP{
		ProxyURL: "socks5h://proxy.example.com:1080", TLSConfig: &monitor.TLSFiles{CertFile: "probe.pem", KeyFile: "probe-key.pem"},
		OAuth2: &monitor.OAuth2{ClientID: "beacon", ClientSecretFile: "oauth-secret", TokenURL: "https://auth.example.com/token"}}}
	if _, _, err := e.s.SaveMonitor(ctx, api, mtls, "", 0); err != nil {
		t.Fatal(err)
	}
	mtlsModule := monitor.ModuleName("partner")
	if e.s.ModuleProtocol(mtlsModule) != 5 || strings.Contains(string(e.s.ModulesFor(4)), mtlsModule) || !strings.Contains(string(e.s.ModulesFor(5)), mtlsModule) ||
		!strings.Contains(string(e.s.ModulesFor(4)), grpcModule) || strings.Contains(string(e.s.ModulesFor(4)), "oauth2") {
		t.Errorf("a monitor with a proxy, a client certificate or OAuth 2 needs protocol 5, and a probe of protocol 4 still gets the rest")
	}
	for _, m := range []monitor.Monitor{
		{ID: "events", Type: monitor.TypeKafka, Target: "kafka.example.com", Kafka: &monitor.Kafka{Topic: "orders"}},
		{ID: "queue", Type: monitor.TypeRabbitMQ, Target: "https://rabbit.example.com:15672", RabbitMQ: &monitor.RabbitMQ{Username: "probe"}},
		{ID: "mc", Type: monitor.TypeGame, Target: "mc.example.com", Game: &monitor.Game{Protocol: "minecraft"}},
	} {
		if _, _, err := e.s.SaveMonitor(ctx, api, m, "", 0); err != nil {
			t.Fatal(err)
		}
		name := monitor.ModuleName(m.ID)
		if e.s.ModuleProtocol(name) != 5 || strings.Contains(string(e.s.ModulesFor(4)), name) || !strings.Contains(string(e.s.ModulesFor(5)), name) ||
			strings.Contains(string(e.s.ModulesFor(4)), "prober: "+m.Type) || !strings.Contains(string(e.s.ModulesFor(4)), grpcModule) {
			t.Errorf("a %s monitor needs protocol 5, and a probe of protocol 4 neither gets it nor loses the rest", m.Type)
		}
	}
	shop := monitor.Monitor{ID: "shop", Type: monitor.TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-a-us1"},
		Browser: &monitor.Browser{Keyword: "Welcome"}}
	if _, _, err := e.s.SaveMonitor(ctx, api, shop, "", 0); err != nil {
		t.Fatal(err)
	}
	shopModule := monitor.ModuleName("shop")
	if e.s.ModuleProtocol(shopModule) != 6 || strings.Contains(string(e.s.ModulesFor(5)), shopModule) || !strings.Contains(string(e.s.ModulesFor(6)), shopModule) ||
		strings.Contains(string(e.s.ModulesFor(5)), "prober: browser") || !strings.Contains(string(e.s.ModulesFor(5)), mtlsModule) {
		t.Errorf("a browser monitor needs protocol 6, and a probe of protocol 5 neither gets it nor loses the rest")
	}
	for p := 1; p <= 5; p++ {
		if _, err := probe.ParseModules(e.s.ModulesFor(p)); err != nil {
			t.Errorf("probes of protocol %d read their modules: %v", p, err)
		}
	}
	groups := e.s.Targets().For("edge-a-cn1", "mainland", []string{"edge-a-us1", "edge-a-cn1"})
	found := false
	for _, g := range groups {
		if g.Labels["monitor"] == "api" {
			found = g.IntervalSeconds == 30 && g.Labels["service"] == "api" && g.Labels["module"] == module
		}
	}
	if !found {
		t.Errorf("the location probes the monitor: %+v", groups)
	}
	bad := add
	bad.Target = "ftp://x"
	if _, _, err := e.s.SaveMonitor(ctx, api, bad, "", 0); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "target") {
		t.Errorf("a bad target: %v", err)
	}
	bad = add
	bad.Locations = []string{"nowhere"}
	if _, _, err := e.s.SaveMonitor(ctx, api, bad, "", 0); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "nowhere") {
		t.Errorf("an unknown location: %v", err)
	}
	if _, _, err := e.s.SaveMonitor(ctx, api, add, "", 1); !errors.Is(err, ErrConflict) {
		t.Errorf("an old version: %v", err)
	}
	if _, err := e.s.SetPaused(ctx, api, []string{"api", "x"}, true, ""); err != nil {
		t.Fatal(err)
	}
	for _, g := range e.s.Targets().For("edge-a-cn1", "mainland", nil) {
		if g.Labels["monitor"] == "api" || g.Labels["monitor"] == "x" {
			t.Error("paused monitors are not probed")
		}
	}
	group := monitor.Monitor{ID: "web", Name: "Web", Type: monitor.TypeGroup, UpsideDown: true}
	if _, _, err := e.s.SaveMonitor(ctx, api, group, "", 0); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "upside_down") {
		t.Errorf("a group has no upside-down mode of its own: %v", err)
	}
	if _, err := e.s.Put(ctx, api, KindMonitor, "web", json.RawMessage(`{"type": "group", "upside_down": true}`), ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("nor through the configuration's routes: %v", err)
	}
	group.UpsideDown = false
	if _, _, err := e.s.SaveMonitor(ctx, api, group, "", 0); err != nil {
		t.Fatal(err)
	}
	child, _ := e.s.Monitor("x")
	child.Parent = "web"
	if _, _, err := e.s.SaveMonitor(ctx, api, child, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DeleteMonitors(ctx, api, []string{"web", "api"}, ""); err != nil {
		t.Fatal(err)
	}
	if x, _ := e.s.Monitor("x"); x.Parent != "" {
		t.Error("a deleted group's monitors leave it")
	}
	if _, err := e.s.DeleteMonitors(ctx, api, []string{"nope"}, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting what is not there: %v", err)
	}
	if _, err := e.s.Put(ctx, api, "targets", "all-x", json.RawMessage(`[]`), ""); err == nil {
		t.Error("target sets are monitors now")
	}
	if _, err := e.s.SaveTag(ctx, api, "prod", monitor.TagDef{Name: "production", Color: "#112233"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DeleteTag(ctx, api, "production", ""); err != nil {
		t.Fatal(err)
	}
}

// A designated machine is checked against who designates it, and at its current registration.
func TestMonitorMachine(t *testing.T) {
	e := imported(t)
	if err := e.st.PutMachine(store.Machine{Name: "web-1", Address: "198.51.100.10:22", User: "ops", HostKey: "ssh-ed25519 AAAA"}); err != nil {
		t.Fatal(err)
	}
	mc, _ := e.st.Machine("web-1")
	m, _ := e.s.Monitor("x")
	m.Machine = &targets.MachineBinding{Name: "web-1", Registration: "stale"}
	owner := store.Principal{User: "alice", Scopes: []string{"config:write", "machines:write", "machines:ssh"}, MachineAccess: store.MachineAccess{Access: store.AccessAll}}
	who := Actor{Name: "alice", Via: "api", Principal: &owner}
	if _, _, err := e.s.SaveMonitor(ctx, who, m, "", 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("a stale registration: %v", err)
	}
	m.Machine.Registration = mc.Registration()
	reader := store.Principal{User: "bob", Scopes: []string{"config:write"}}
	if _, _, err := e.s.SaveMonitor(ctx, Actor{Name: "bob", Via: "api", Principal: &reader}, m, "", 0); !errors.Is(err, ErrMachineScope) {
		t.Fatalf("without machines:write: %v", err)
	}
	if _, _, err := e.s.SaveMonitor(ctx, who, m, "", 0); err != nil {
		t.Fatal(err)
	}
	if got, ok := e.s.MonitorMachine("x"); !ok || got.Name != "web-1" {
		t.Errorf("the monitor's machine: %+v", got)
	}
}

func TestHistoryAndRevert(t *testing.T) {
	e := imported(t)
	m, _ := e.s.Monitor("x")
	m.Interval = 120
	_, ch2, err := e.s.SaveMonitor(ctx, api, m, "slower", 0)
	if err != nil {
		t.Fatal(err)
	}
	ch3, err := e.s.Put(ctx, api, "resources", "example.org", json.RawMessage(`{"kind": "domain", "expires": "2027-06-01"}`), "")
	if err != nil {
		t.Fatal(err)
	}
	all, err := e.s.History(HistoryFilter{})
	if err != nil || len(all) != 3 || all[0].Version != ch3.Version || all[0].Items[0].After != nil {
		t.Fatalf("history: %+v %v", all, err)
	}
	if h, _ := e.s.History(HistoryFilter{Kind: "monitors", Key: "x"}); len(h) != 2 || h[0].Version != ch2.Version {
		t.Errorf("one monitor's history: %+v", h)
	}
	if _, err := e.s.Revert(ctx, api, ch2.Version, "too slow"); err != nil {
		t.Fatal(err)
	}
	if x, _ := e.s.Monitor("x"); x.Interval != 60 {
		t.Errorf("reverted: %+v", x)
	}
	if got := e.bot.last(); got != "claude-code reverted configuration change 2 via API: 0 added, 1 changed, 0 removed (version 4)\nNote: too slow" {
		t.Errorf("echo: %q", got)
	}
	if _, err := e.s.Revert(ctx, api, 3, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.Revert(ctx, api, 1, "start over"); err != nil || len(e.s.Monitors()) != 0 {
		t.Errorf("an import is stored as monitors, and reverting it removes them: %v %d", err, len(e.s.Monitors()))
	}
	if _, err := e.s.Revert(ctx, api, 99, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown version: %v", err)
	}
}

func TestReloadAndBadState(t *testing.T) {
	e := imported(t)
	s2 := Open(Deps{Store: e.st, Lang: i18n.EN})
	if _, err := e.s.Put(ctx, api, "locations", "eu-1", json.RawMessage(`{"name": "Europe", "region": "overseas"}`), ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := s2.Catalog().Location("eu-1"); ok {
		t.Fatal("the other service saw the change without Reload")
	}
	s2.Reload()
	if _, ok := s2.Catalog().Location("eu-1"); !ok {
		t.Fatal("Reload did not pick up the change")
	}
	bad, _ := json.Marshal(map[string]string{"id": "a", "name": "x", "region": "earth"})
	if _, err := e.st.CommitConfig(store.ConfigChange{Action: "put"}, []store.ConfigWrite{{Key: "location/a", Value: bad}}); err != nil {
		t.Fatal(err)
	}
	s := Open(Deps{Store: e.st})
	if err := s.check(); err == nil || !strings.Contains(err.Error(), "earth") {
		t.Errorf("Check: %v", err)
	}
	if _, ok := s.Monitor("x"); !ok {
		t.Error("the rest is served")
	}
	if _, err := s.Put(ctx, api, "locations", "a", json.RawMessage(`{"name": "x", "region": "overseas"}`), ""); err != nil || s.check() != nil {
		t.Errorf("putting it right: %v %v", err, s.check())
	}
	version := e.s.Version()
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	e.s.Reload()
	if e.s.Version() != version || !strings.Contains(e.bot.last(), "configuration from the database failed") {
		t.Fatalf("a failed read keeps what is in memory: %d %q", e.s.Version(), e.bot.last())
	}
}

func TestReadDirAndPaths(t *testing.T) {
	d := t.TempDir()
	if _, err := ReadDir(d); err == nil || !strings.Contains(err.Error(), "holds no configuration") {
		t.Errorf("an empty import directory is refused: %v", err)
	}
	if _, _, err := WriteDir(d, Files{"../escape.yaml": "x"}); err == nil {
		t.Error("an export cannot write outside its directory")
	}
	if _, err := newEnv(t).s.Import(ctx, api, Files{"catalog/../../x.yaml": "x"}, "", false); !errors.Is(err, ErrBadInput) {
		t.Errorf("an import names only its own files: %v", err)
	}
	f := legacyFiles()
	f[ModulesFile] = modulesYAML + "  repo:\n    prober: git\n    git: {username: u, password_file: /run/secrets/git}\n"
	if _, err := newEnv(t).s.Import(ctx, api, f, "", false); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "secrets directory") {
		t.Errorf("a module reads files only from the probe's secrets directory: %v", err)
	}
}

func TestEchoes(t *testing.T) {
	e := newEnv(t)
	e.s.d.Lang = i18n.ZH
	if _, err := e.s.Import(ctx, Actor{Name: "beacon", Via: "start"}, legacyFiles(), "", false); err != nil {
		t.Fatal(err)
	}
	zh := func(format string, args ...any) string { return i18n.T(i18n.ZH, format, args...) }
	m, _ := e.s.Monitor("x")
	m.Interval = 300
	if _, _, err := e.s.SaveMonitor(ctx, Actor{Name: "codex", Via: "mcp"}, m, "", 0); err != nil {
		t.Fatal(err)
	}
	want := zh("%s changed %s %s via %s (version %d)", "codex", zh("monitor"), "x", "MCP", 2)
	if got := e.bot.last(); got != want || !strings.HasPrefix(got, "codex ") {
		t.Errorf("zh: %q", got)
	}
}
