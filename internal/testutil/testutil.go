// Package testutil builds a bridge with fake collaborators, for the tests of the packages above it.
package testutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/probenow"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// AM is a fake silencer, standing in for the router.
type AM struct {
	mu      sync.Mutex
	Created []map[string]string
	Agents  []map[string]string // agents' silences, which mute nothing
	Expired []string
}

func (a *AM) CreateAgentSilence(_ context.Context, l map[string]string, _, _ time.Time, _, _ string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Agents = append(a.Agents, l)
	return fmt.Sprintf("agent-sil-%d", len(a.Agents)), nil
}

func (a *AM) CreateSilence(_ context.Context, l map[string]string, _, _ time.Time, _, _ string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Created = append(a.Created, l)
	return fmt.Sprintf("sil-%d", len(a.Created)), nil
}

func (a *AM) ExpireSilence(_ context.Context, id string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.Expired = append(a.Expired, id)
	return nil
}

func (a *AM) Silences(context.Context) ([]alertmanager.Silence, error) {
	return []alertmanager.Silence{{ID: "sil-1", Comment: "deploy"}}, nil
}

// Bot is a fake group bot.
type Bot struct {
	mu    sync.Mutex
	Texts []string
}

func (b *Bot) Send(_ context.Context, t string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.Texts = append(b.Texts, t)
	return nil
}

// Env is a bridge on a temporary store, with no Feishu app (alerts go to the fake bot).
type Env struct {
	Bridge *bridge.Bridge
	Store  *store.Store
	Path   string // the store's file
	AM     *AM
	Bot    *Bot
	// Location is the configured zone, the one the bridge formats times with; tests that check
	// formatted dates read it rather than the process's own zone (CI runs UTC, the config does not).
	Location *time.Location
}

// New creates an Env with one critical alert group firing; its id is GroupID.
func New(t *testing.T) *Env {
	t.Helper()
	return NewWith(t, nil)
}

// WithAgentRun seeds a pending reference delivery without making a network call.
func WithAgentRun(t *testing.T) *Env {
	t.Helper()
	var cfg *config.Config
	e := NewWith(t, func(deps *bridge.Deps) { cfg = deps.Config })
	cfg.Agents = []config.Agent{{Name: "agent-run", Reporter: "token:runner"}}
	g, ok := e.Store.Group(GroupID())
	if !ok {
		t.Fatal("the test alert is missing")
	}
	g.Agents = []store.AgentCall{{Hook: "agent-run", Kind: "webhook", Event: "firing", Delivery: "test-delivery",
		Status: "pending", At: g.StartsAt, Reporter: "token:runner"}}
	if err := e.Store.PutGroup(g); err != nil {
		t.Fatal(err)
	}
	return e
}

// NewWith is New with a last word on the bridge's dependencies, for tests that add a collaborator.
func NewWith(t *testing.T, tweak func(*bridge.Deps)) *Env {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Language: "en", Location: loc, AckTTL: config.Duration(4 * time.Hour),
		Feishu:     config.Feishu{MonthlyBudget: 1000},
		OnCallByID: map[string]config.OnCaller{},
		Escalation: map[string]config.Policy{"critical": {Channel: "webhook"}, "warning": {Channel: "webhook"}, "info": {Channel: "webhook"}},
	}
	st, path := Store(t)
	e := &Env{Store: st, Path: path, AM: &AM{}, Bot: &Bot{}, Location: loc}
	deps := bridge.Deps{Config: cfg, Store: st, AM: e.AM, Bot: e.Bot}
	if tweak != nil {
		tweak(&deps)
	}
	e.Bridge = bridge.New(deps)
	err = e.Bridge.HandleWebhook(context.Background(), alertmanager.Webhook{
		Version: "4", GroupKey: GroupKey, Status: "firing",
		GroupLabels:       map[string]string{"alertname": "ServiceDown", "service": "hub-example-com"},
		CommonLabels:      map[string]string{"alertname": "ServiceDown", "service": "hub-example-com", "severity": "critical"},
		CommonAnnotations: map[string]string{"summary": "hub.example.com is down"},
		Alerts:            []alertmanager.Alert{{Status: "firing", Fingerprint: "f", StartsAt: time.Now()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// emptyStore is the file of a store that was opened and closed again: the tables, and what a first start writes.
var emptyStore = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "beacon-empty-store-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "s.db")
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	if err := st.Close(); err != nil { // which leaves all of it in the one file
		return nil, err
	}
	return os.ReadFile(path)
})

// Store opens a store of the test's own and names its file. It is a copy of emptyStore, since making the tables takes
// several times as long as all a short test does with them, and it does not wait for the disk: no test cuts the power,
// and on a slow disk that wait was most of a test's time. That a store in service does wait is internal/kv's to check.
func Store(t *testing.T) (*store.Store, string) {
	t.Helper()
	empty, err := emptyStore()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s.db")
	if err := os.WriteFile(path, empty, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.Storage().WriteHandle().ExecContext(t.Context(), "PRAGMA synchronous = OFF"); err != nil {
		t.Fatal(err)
	}
	return st, path
}

// GroupKey is the key of the group New fires; GroupID is its id.
const GroupKey = `{}:{alertname="ServiceDown",service="hub-example-com"}`

// GroupID returns the id of the group New fires.
func GroupID() string { return bridge.GroupID(GroupKey) }

// Token creates a token with scopes and returns its secret. A token with people's scopes is given access
// to all machines, and to no cluster or database: tests of another access set it themselves.
func (e *Env) Token(t *testing.T, name string, scopes ...string) string {
	t.Helper()
	secret, _, err := e.Store.CreateToken(name, scopes, time.Hour, "test")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(scopes, func(sc string) bool { return slices.Contains(store.PeopleScopes, sc) }) {
		if _, err := e.Store.UpdateToken(name, func(tok *store.Token) error { tok.MachineAccess = store.AllMachines(); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	return secret
}

// ProbeBoard is a board of requests to probe on demand over two locations, edge-1 (overseas) and
// edge-2 (mainland), and these target sets:
//
//	all-web.yaml       https://hub.example.com/ (service hub-example-com, the alert's; module http_head)
//	all-tls.yaml       https://hub.example.com/ again, module tls_expiry
//	all-docs.yaml      https://docs.example.com/ and https://www.example.com/ (service docs)
//	overseas-api.yaml  https://api.example.com/ (service api): edge-1 alone probes it
func ProbeBoard(t *testing.T) *probenow.Board {
	t.Helper()
	cat := &catalog.Catalog{Locations: []catalog.Location{
		{ID: "edge-1", Name: "United States - Los Angeles", Region: "overseas"},
		{ID: "edge-2", Name: "Mainland China - Shanghai", Region: "mainland"},
	}}
	set, err := targets.Build(map[string][]targets.Group{
		"all-web.yaml":      {{Targets: []string{"https://hub.example.com/"}, Labels: map[string]string{"module": "http_head", "service": "hub-example-com"}}},
		"all-tls.yaml":      {{Targets: []string{"https://hub.example.com/"}, Labels: map[string]string{"module": "tls_expiry", "service": "hub-example-com"}}},
		"all-docs.yaml":     {{Targets: []string{"https://docs.example.com/", "https://www.example.com/"}, Labels: map[string]string{"module": "http_head", "service": "docs"}}},
		"overseas-api.yaml": {{Targets: []string{"https://api.example.com/"}, Labels: map[string]string{"module": "http_2xx", "service": "api"}}},
	}, []string{"edge-1", "edge-2"})
	if err != nil {
		t.Fatal(err)
	}
	return probenow.New(probenow.Deps{Catalog: func() *catalog.Catalog { return cat }, Targets: func() *targets.Set { return set }})
}
