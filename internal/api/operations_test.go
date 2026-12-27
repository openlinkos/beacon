package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/clientip"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/monitor"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

// wholeServer is the API with everything it serves on, alice an owner and bob a member with his agent codex.
func wholeServer(t *testing.T) (*testutil.Env, *Server, client) {
	t.Helper()
	store.PasswordParams = store.Argon2Params{Time: 1, Memory: 64, Threads: 1}
	key := bytes.Repeat([]byte{0x5a}, 32)
	var gate *sshgate.Gate
	e := testutil.NewWith(t, func(d *bridge.Deps) {
		var err error
		if gate, err = sshgate.New(sshgate.Deps{Store: d.Store, HostKey: testutil.Signer(t), CA: testutil.Signer(t), Dir: filepath.Join(t.TempDir(), "rec"), Lang: i18n.EN, Log: slog.Default()}); err != nil {
			t.Fatal(err)
		}
		d.Jobs = AlertJobs(gate)
	})
	fatal := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mgr, err := config.OpenManager(e.Store, key, config.Seed{PublicURL: "https://beacon.example.com"})
	fatal(err)
	ch, err := channels.New(channels.Deps{Store: e.Store, Bridge: e.Bridge, Key: key})
	fatal(err)
	m, err := mail.New(mail.Deps{Store: e.Store, Key: key})
	fatal(err)
	v, err := vault.Open(key, vault.Deps{Store: e.Store, AnchorDir: t.TempDir()})
	fatal(err)
	e.Bridge.SetVault(v.MayRead)
	e.Bridge.SetPersonal(v.HoldsPersonal)
	auth := &Auth{Store: e.Store, IP: clientip.New([]netip.Prefix{netip.MustParsePrefix("198.51.100.1/32")})}
	k, err := kube.New(kube.Deps{Store: e.Store, Gate: gate, Key: key, Auth: auth, Log: slog.Default(), LocalClusters: true})
	fatal(err)
	gate.LinkTelnetLogins(v)
	gate.LinkDatabaseLogins(v)
	k.UseVault(v)
	v.RegisterPlace(channels.LinkKind, ch.LinkPlace())
	v.RegisterPlace(config.LinkKind, SettingPlace(mgr))
	cfg := configdb.Open(configdb.Deps{Store: e.Store, Bot: e.Bot, Lang: i18n.EN})
	ev := monitor.New(monitor.Deps{Monitors: cfg.Monitors, Locations: func() map[string]string { return nil }, Store: e.Store})
	s := &Server{Bridge: e.Bridge, SSH: gate, SSHAddress: "ssh.example.com:17002", Auth: auth, Log: slog.Default(), Config: cfg, Settings: mgr,
		Status: status.New(status.Deps{Config: cfg, Bridge: e.Bridge, Store: e.Store, PublicURL: "https://beacon.example.com"}),
		Vault:  v, Monitors: &monitors.Service{Config: cfg, Eval: ev, Bridge: e.Bridge}, Channels: ch, Mail: m, Kube: k}
	s.Console = cookieConsole{s}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	people(t, e)
	return e, s, client{t, srv}
}

// agentOf makes an agent with a preset and answers its token.
func agentOf(t *testing.T, e *testutil.Env, name, person, preset string) string {
	t.Helper()
	out, err := e.Bridge.CreateAgent(t.Context(), bridge.Actor{Name: "cli:root", Via: "cli"}, bridge.AgentInput{Name: name, Owner: person,
		Preset: preset, Machines: store.AllAccess(), TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return out.Secret
}

var inBraces = regexp.MustCompile(`\{[a-z_]+\}`)

// TestOperationsAsDescribed: every route is found with its description, by its template and with values in it, and
// what the description says of who may call it is what the route answers. An owner's agent with the owner
// preset is refused with auth.person_required exactly where the operation is marked: a new route for people
// alone needs a console session's guard or x-person-only in openapi.yaml.
func TestOperationsAsDescribed(t *testing.T) {
	e, s, c := wholeServer(t)
	root := agentOf(t, e, "root", "alice", store.PresetOwner)
	ops := s.Operations()
	if routes := len(Routes) + len(PublicRoutes); len(ops) != routes {
		t.Errorf("%d operations of %d routes", len(ops), routes)
	}
	for _, o := range ops {
		path := inBraces.ReplaceAllString(o.Path, "x1")
		for _, p := range []string{o.Path, path} {
			if found, err := s.Operation(o.Method, p); err != nil || p == o.Path && found != o {
				t.Errorf("%s %s: %v %v", o.Method, p, found, err)
			}
		}
		if o.Summary == "" || len(o.Tags) == 0 {
			t.Errorf("%s has no summary or tag", o.Name())
		}
		if b, err := json.Marshal([]any{o.Parameters, o.Body, o.Responses}); err != nil || strings.Contains(string(b), "$ref") {
			t.Errorf("%s: a reference is left: %v", o.Name(), err)
		}
		if o.Public || strings.HasSuffix(o.Path, "/devices/current") { // the browser extension's own
			continue
		}
		code, out := c.do(o.Method, path, root, map[bool]string{false: "{}"}[o.Method == "GET"])
		if refused := out["code"] == "auth.person_required"; refused != o.Person {
			t.Errorf("%s: a person's alone %v, but the route answers %d %v", o.Name(), o.Person, code, out)
		}
	}
}
