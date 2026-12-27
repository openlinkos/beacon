package mcpserver

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

const lentSecret = "Fx-9 lent'value&77"

// lendingSetup is a machine that runs what it is told in sh, a vault with one login in a collection of
// alice's that bob may see, and both doors to them. alice's agent and bob's reach the machine.
type lendingSetup struct {
	gate       *sshgate.Gate
	e          *testutil.Env
	v          *vault.Service
	alice, bob store.Principal
	coll       vault.CollectionView
	item       string
	url        string
	tokens     map[string]string // by agent
	log        *syncBuffer
	dirs       []string // where Beacon keeps things
	asked      func() string
	now        func(time.Duration) // moves the vault's clock on
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newLendingSetup(t *testing.T) *lendingSetup {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the machine's side runs in sh")
	}
	s := &lendingSetup{e: testutil.New(t), tokens: map[string]string{}, log: &syncBuffer{}}
	ctx := t.Context()
	person := func(code, name string) store.Principal {
		account, err := s.e.Store.Join(code, name, "", "correct horse battery")
		if err != nil {
			t.Fatal(err)
		}
		id, _, err := s.e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
		if err != nil {
			t.Fatal(err)
		}
		p, _ := s.e.Store.AccountPrincipal(name)
		return p.InConsoleSession(id)
	}
	code, _, err := s.e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	s.alice = person(code, "alice")
	if code, _, err = s.e.Store.CreateInvitation("operator", "", store.LinkMaker{Name: "cli:root", Key: store.LinkCLI}); err != nil {
		t.Fatal(err)
	}
	s.bob = person(code, "bob")

	var clock struct {
		sync.Mutex
		on time.Duration
	}
	s.now = func(d time.Duration) { clock.Lock(); clock.on += d; clock.Unlock() }
	anchors, records := t.TempDir(), t.TempDir()
	s.dirs = []string{filepath.Dir(s.e.Path), anchors, records}
	log := slog.New(slog.NewTextHandler(s.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	before := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(before) })
	if s.v, err = vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: s.e.Store, AnchorDir: anchors, Log: log, Bot: s.e.Bot,
		Now: func() time.Time { clock.Lock(); defer clock.Unlock(); return time.Now().Add(clock.on) }}); err != nil {
		t.Fatal(err)
	}
	name, login, user, secret := "Ops", "Backup database", "backup", lentSecret
	coll, err := s.v.CreateCollection(ctx, s.alice, "console", vault.CollectionInput{Name: &name,
		Members: &[]vault.Member{{Kind: vault.MemberPerson, Name: "bob", Permission: vault.PermManage}}})
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.v.CreateItem(ctx, s.alice, "console", vault.ItemInput{Type: vault.TypeLogin, Name: &login, CollectionIDs: &[]string{coll.ID},
		Content: vault.Content{Login: &vault.Login{Username: &user, Password: &secret}}})
	if err != nil {
		t.Fatal(err)
	}
	s.coll, s.item = coll, item.ID

	address, host, asked := runningSSHD(t)
	s.asked = asked
	gate, err := sshgate.New(sshgate.Deps{Store: s.e.Store, Dir: records, CA: testutil.Signer(t), Log: log, Bot: s.e.Bot})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"db-1", "db-2"} {
		if err := s.e.Store.PutMachine(store.Machine{Name: name, Address: address, User: "beacon", HostKey: string(ssh.MarshalAuthorizedKey(host))}); err != nil {
			t.Fatal(err)
		}
	}
	for agent, owner := range map[string]string{"alices-agent": "alice", "bobs-agent": "bob"} {
		if _, err := s.e.Store.CreateAgent(store.Agent{Name: agent, Owner: owner, Preset: "operator", MachineAccess: store.MachineAccess{Access: store.AccessAll}}); err != nil {
			t.Fatal(err)
		}
		if s.tokens[agent], _, err = s.e.Store.CreateAgentToken(agent, time.Hour, owner); err != nil {
			t.Fatal(err)
		}
	}
	s.e.Bridge.SetVault(s.v.MayRead)
	s.e.Bridge.SetItemNames(s.v.ItemNames)
	gate.SetItemNames(s.v.ItemNames)
	s.gate = gate
	auth := &api.Auth{Store: s.e.Store}
	mux := http.NewServeMux()
	(&api.Server{Bridge: s.e.Bridge, SSH: gate, Auth: auth, Log: log, Vault: s.v}).Register(mux)
	mux.Handle("/mcp", Handler(s.e.Bridge, SSH{Gate: gate}, auth, log, WithVault(s.v, true)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *lendingSetup) grant(t *testing.T, by store.Principal, agent, mode string) string {
	t.Helper()
	g, err := s.v.CreateGrant(t.Context(), by, "console", vault.GrantInput{Agent: agent, ItemID: s.item, Mode: mode, Until: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return g.ID
}

func (s *lendingSetup) rest(t *testing.T, method, path, token string, body any, headers ...string) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(t.Context(), method, s.url+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

// nowhere fails the test when the secret is in text.
func nowhere(t *testing.T, where, text string) {
	t.Helper()
	quoted, _ := json.Marshal(lentSecret)
	for _, form := range []string{lentSecret, strings.Trim(string(quoted), `"`), `Fx-9 lent'\''value&77`} {
		if strings.Contains(text, form) {
			t.Errorf("the secret is in %s: %.600s", where, text)
		}
	}
}

// TestSecretOfAPersonalItemIsNamedToItsOwner: the record of a command and the timeline say which of its owner's own
// items it was given, to the owner and to nobody else.
func TestSecretOfAPersonalItemIsNamedToItsOwner(t *testing.T) {
	s := newLendingSetup(t)
	name, secret := "Own database", lentSecret
	item, err := s.v.CreateItem(t.Context(), s.alice, "console", vault.ItemInput{Type: vault.TypeLogin, Name: &name, Content: vault.Content{Login: &vault.Login{Password: &secret}}})
	if err != nil {
		t.Fatal(err)
	}
	s.item = item.ID
	s.grant(t, s.alice, "alices-agent", vault.ModeUse)
	cs := connect(t, s.url+"/mcp", s.tokens["alices-agent"])
	if res, text := call(t, cs, "run_command", map[string]any{"machine": "db-1", "command": "true", "secrets": []map[string]any{{"id": s.item, "env": "PW"}}, "reason": "nightly dump"}); res.IsError {
		t.Fatal(text)
	}
	for _, reader := range []struct {
		p       store.Principal
		name    string
		summary string
	}{
		{s.alice, name, "alice / alices-agent used the password of Own database for a command on db-1 (why: nightly dump)"},
		{s.bob, "", "alice / alices-agent: vault.item.use " + s.item},
	} {
		list, err := s.gate.Commands(reader.p, store.RecordFilter{Limit: 10})
		if err != nil || len(list.Commands) != 1 || len(list.Commands[0].Secrets) != 1 {
			t.Fatalf("%s reads the records: %+v %v", reader.p.User, list, err)
		}
		if c := list.Commands[0]; c.Secrets[0].Item != s.item || c.Secrets[0].Name != reader.name || c.Reason != "nightly dump" {
			t.Errorf("%s reads that the command was given %+v (why: %s)", reader.p.User, c.Secrets, c.Reason)
		}
		page, err := s.e.Bridge.TimelineRecords(t.Context(), reader.p, bridge.TimelineQuery{Kinds: []string{bridge.KindSecret}})
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(page.Events, func(e bridge.Event) bool { return e.Type == "vault.item.use" }); i < 0 || page.Events[i].TargetName != reader.name || page.Events[i].Summary != reader.summary {
			t.Errorf("%s reads in the timeline: %+v", reader.p.User, page.Events)
		}
	}
}

// TestSecretsNeverPassThrough: over REST and MCP, a command and a file get a secret its agent may only use,
// and nothing Beacon answers, records, logs, says in the chat, sends as a command line or keeps on disk has
// it. The records name the item, the machine, the session, the run and why.
func TestSecretsNeverPassThrough(t *testing.T) {
	s := newLendingSetup(t)
	s.grant(t, s.alice, "alices-agent", vault.ModeUse)
	token := s.tokens["alices-agent"]
	cs := connect(t, s.url+"/mcp", token)
	dir := t.TempDir()
	got := filepath.Join(dir, "got")
	processes := filepath.Join(dir, "processes")
	print := `; ps -Aww -o command > ` + processes + `; echo "$PW"; echo "$PW" >&2; printf 'say "%s"\n' "$PW"; cat "$PWFILE"`
	secrets := []map[string]any{{"id": s.item, "env": "PW"}, {"id": s.item, "field": "username", "env": "PGUSER"}, {"id": s.item, "file": "PWFILE"}}

	for door, run := range map[string]func(command string) string{
		"MCP": func(command string) string {
			res, text := call(t, cs, "run_command", map[string]any{"machine": "db-1", "command": command, "secrets": secrets, "run": "alert-1/delivery-1", "reason": "nightly dump"})
			if res.IsError {
				t.Fatal(text)
			}
			return text
		},
		"REST": func(command string) string {
			code, text := s.rest(t, "POST", "/api/v1/machines/db-1/run", token, map[string]any{"command": command, "secrets": secrets},
				"X-Beacon-Run", "alert-1/delivery-1", "X-Beacon-Reason", "nightly dump")
			if code != 200 {
				t.Fatal(code, text)
			}
			return text
		},
		"a job over MCP": func(command string) string {
			res, text := call(t, cs, "run_command", map[string]any{"machines": []string{"db-1"}, "command": command, "secrets": secrets, "run": "alert-1/delivery-1", "reason": "nightly dump"})
			if res.IsError {
				t.Fatal(text)
			}
			return text
		},
		"a job over REST": func(command string) string {
			code, text := s.rest(t, "POST", "/api/v1/jobs", token, map[string]any{"machines": []string{"db-1"}, "command": command, "secrets": secrets},
				"X-Beacon-Run", "alert-1/delivery-1", "X-Beacon-Reason", "nightly dump")
			if code != 202 {
				t.Fatal(code, text)
			}
			var j store.Job
			if err := json.Unmarshal([]byte(text), &j); err != nil {
				t.Fatal(err)
			}
			for range 200 {
				if _, text = s.rest(t, "GET", "/api/v1/jobs/"+j.ID, token, nil); strings.Contains(text, `"state": "done"`) {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			return text
		},
	} {
		_ = os.Remove(got)
		answer := run(`printf '%s|%s|%s' "$PGUSER" "$PW" "$(cat "$PWFILE")" > ` + got + print)
		if b, _ := os.ReadFile(got); string(b) != "backup|"+lentSecret+"|"+lentSecret {
			t.Errorf("%s: the command had %q: %s", door, b, answer)
		}
		if !strings.Contains(answer, "[secret:Backup database]") {
			t.Errorf("%s: the output does not say what was taken out: %s", door, answer)
		}
		nowhere(t, "the answer over "+door, answer)
		b, err := os.ReadFile(processes)
		if err != nil || len(b) == 0 {
			t.Fatal("no list of the machine's processes", err)
		}
		nowhere(t, "the machine's processes", string(b))
	}

	path := filepath.Join(dir, "app.conf")
	fill := []map[string]any{{"id": s.item, "name": "password"}}
	if res, text := call(t, cs, "write_file", map[string]any{"machine": "db-1", "path": path, "content": "user = app\npassword = {{secret:password}}\n", "secrets": fill}); res.IsError {
		t.Fatal(text)
	} else {
		nowhere(t, "write_file's answer", text)
	}
	if b, _ := os.ReadFile(path); string(b) != "user = app\npassword = "+lentSecret+"\n" {
		t.Errorf("the file holds %q", b)
	}
	if code, text := s.rest(t, "PUT", "/api/v1/machines/db-1/files/text", token,
		map[string]any{"path": path, "content": "user = other\npassword = {{secret:password}}\n", "secrets": fill}); code != 200 {
		t.Fatal(code, text)
	} else {
		nowhere(t, "the answer to a file written", text)
	}
	if b, _ := os.ReadFile(path); string(b) != "user = other\npassword = "+lentSecret+"\n" {
		t.Errorf("the file holds %q", b)
	}

	// What people and agents read afterwards.
	for _, read := range []string{"/api/v1/sessions", "/api/v1/commands", "/api/v1/file-transfers", "/api/v1/timeline?run=alert-1/delivery-1", "/api/v1/vault/items/" + s.item + "/history", "/api/v1/vault/grants?agent=alices-agent"} {
		code, text := s.rest(t, "GET", read, token, nil)
		if code != 200 {
			t.Errorf("%s: %d %s", read, code, text)
		}
		nowhere(t, read, text)
	}
	records, _, err := s.e.Store.CommandRecords(store.RecordFilter{Machine: "db-1", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, r := range records {
		if len(r.Secrets) == 0 {
			continue
		}
		ran++
		if len(r.Secrets) != 3 || r.Secrets[0] != (store.UsedSecret{Item: s.item, Name: "Backup database", Field: "password", As: "PW"}) {
			t.Errorf("a command record says it used %+v", r.Secrets)
		}
		if _, text := s.rest(t, "GET", "/api/v1/sessions/"+r.Session, token, nil); !strings.Contains(text, "[secret:Backup database]") {
			t.Errorf("no masked transcript: %s", text)
		} else {
			nowhere(t, "a transcript", text)
		}
	}
	if ran != 4 {
		t.Errorf("%d command records name the secrets", ran)
	}
	uses, err := s.e.Store.AuditWhere(events.Filter{Actions: []string{"vault.item.use"}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	told := 0
	for _, u := range uses {
		if u.Target != s.item || u.Machine != "db-1" || u.Session == "" {
			t.Errorf("the vault's entry does not say where: %+v", u)
		}
		if u.Run == "alert-1/delivery-1" && u.Reason == "nightly dump" {
			told++
		}
	}
	if told < 4 {
		t.Errorf("%d of %d entries have the run and the reason: %+v", told, len(uses), uses)
	}

	nowhere(t, "a command line sent to the machine", s.asked())
	nowhere(t, "the log", s.log.String())
	nowhere(t, "the chat", strings.Join(s.e.Bot.Texts, "\n"))
	for _, dir := range s.dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if bytes.Contains(b, []byte("Fx-9 lent")) {
				t.Errorf("the secret is kept in %s", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestSecretsNeedTheGrant: an agent without a grant, with one that ended or was revoked, or whose owner no
// longer sees the item gets no secret into a command or a file, and is told no more than that there is no
// such item. Nothing reaches the machine then.
func TestSecretsNeedTheGrant(t *testing.T) {
	s := newLendingSetup(t)
	target := filepath.Join(t.TempDir(), "never")
	refused := func(what, agent, code string) {
		t.Helper()
		before := s.asked()
		cs := connect(t, s.url+"/mcp", s.tokens[agent])
		for _, c := range []struct {
			tool string
			args map[string]any
		}{
			{"run_command", map[string]any{"machine": "db-1", "command": "touch " + target, "secrets": []map[string]any{{"id": s.item, "env": "PW"}}}},
			{"run_command", map[string]any{"machines": []string{"db-1"}, "command": "touch " + target, "secrets": []map[string]any{{"id": s.item, "env": "PW"}}}},
			{"write_file", map[string]any{"machine": "db-1", "path": target, "content": "{{secret:pw}}", "secrets": []map[string]any{{"id": s.item, "name": "pw"}}}},
		} {
			res, text := call(t, cs, c.tool, c.args)
			if !res.IsError || !strings.Contains(text, code+": ") {
				t.Errorf("%s: %s answered %s", what, c.tool, text)
			}
			if code == "vault.not_found" && strings.Contains(text, "Backup database") {
				t.Errorf("%s: %s tells the item's name: %s", what, c.tool, text)
			}
			nowhere(t, what+" ("+c.tool+")", text)
		}
		if status, text := s.rest(t, "POST", "/api/v1/machines/db-1/run", s.tokens[agent],
			map[string]any{"command": "touch " + target, "secrets": []map[string]any{{"id": s.item, "env": "PW"}}}); status < 400 || !strings.Contains(text, `"code": "`+code+`"`) {
			t.Errorf("%s: REST answered %d %s", what, status, text)
		}
		if _, err := os.Stat(target); err == nil {
			t.Errorf("%s: the command ran", what)
		}
		if after := s.asked(); after != before {
			t.Errorf("%s: something was sent to the machine: %s", what, strings.TrimPrefix(after, before))
		}
	}
	refused("no grant", "alices-agent", "vault.not_found")

	id := s.grant(t, s.alice, "alices-agent", vault.ModeUse)
	if err := s.v.RevokeGrant(t.Context(), s.alice, "console", id); err != nil {
		t.Fatal(err)
	}
	refused("a revoked grant", "alices-agent", "vault.not_found")

	s.grant(t, s.bob, "bobs-agent", vault.ModeUse)
	cs := connect(t, s.url+"/mcp", s.tokens["bobs-agent"])
	if res, text := call(t, cs, "run_command", map[string]any{"machine": "db-1", "command": `test -n "$PW"`, "secrets": []map[string]any{{"id": s.item, "env": "PW"}}}); res.IsError || !strings.Contains(text, `"exit_code":0`) {
		t.Fatalf("the grant does not work at all: %s", text)
	}
	if _, err := s.v.UpdateCollection(t.Context(), s.alice, "console", s.coll.ID, vault.CollectionInput{Members: &[]vault.Member{}, Revision: s.coll.Revision}); err != nil {
		t.Fatal(err)
	}
	refused("an owner who lost the item", "bobs-agent", "vault.not_found")

	s.grant(t, s.alice, "alices-agent", vault.ModeUse)
	s.now(2 * time.Hour)
	refused("a grant that ended", "alices-agent", "vault.not_found")
}

// TestJobTellsTheChatOnce: a job that uses a secret on several machines is one message in the chat, and an
// entry of the audit log for each machine.
func TestJobTellsTheChatOnce(t *testing.T) {
	s := newLendingSetup(t)
	s.grant(t, s.alice, "alices-agent", vault.ModeUse)
	cs := connect(t, s.url+"/mcp", s.tokens["alices-agent"])
	told := func() (n int) {
		for _, text := range s.e.Bot.Texts {
			if strings.Contains(text, "Backup database") && strings.Contains(text, "alices-agent") {
				n++
			}
		}
		return n
	}
	before := told() // of the grant
	res, text := call(t, cs, "run_command", map[string]any{"machines": []string{"db-1", "db-2"}, "command": `test -n "$PW"`, "secrets": []map[string]any{{"id": s.item, "env": "PW"}}})
	if res.IsError {
		t.Fatal(text)
	}
	if n := told() - before; n != 1 {
		t.Errorf("%d messages: %q", n, s.e.Bot.Texts)
	}
	uses, err := s.e.Store.AuditWhere(events.Filter{Actions: []string{"vault.item.use"}, Limit: 10})
	if err != nil || len(uses) != 2 || uses[0].Machine == uses[1].Machine {
		t.Errorf("the uses on record: %+v, %v", uses, err)
	}
}

// TestSecretsWhereTheyCannotGo: a statement on a database and an item without the field asked are refused
// with their codes.
func TestSecretsWhereTheyCannotGo(t *testing.T) {
	s := newLendingSetup(t)
	s.grant(t, s.alice, "alices-agent", vault.ModeUse)
	cs := connect(t, s.url+"/mcp", s.tokens["alices-agent"])
	for name, c := range map[string]struct {
		args map[string]any
		code string
	}{
		"a database":        {map[string]any{"database": "orders", "command": "select 1", "secrets": []map[string]any{{"id": s.item, "env": "PW"}}}, "secret.unsupported: "},
		"a field it hasn't": {map[string]any{"machine": "db-1", "command": "true", "secrets": []map[string]any{{"id": s.item, "field": "pin", "env": "PW"}}}, "bad_input: "},
		"no place":          {map[string]any{"machine": "db-1", "command": "true", "secrets": []map[string]any{{"id": s.item}}}, "bad input: "},
	} {
		if res, text := call(t, cs, "run_command", c.args); !res.IsError || !strings.Contains(text, c.code) {
			t.Errorf("%s: %s", name, text)
		}
	}
}

// runningSSHD is a machine that runs each exec request in sh as sshd does, and what it was asked to run.
func runningSSHD(t *testing.T) (string, ssh.PublicKey, func() string) {
	t.Helper()
	host := testutil.Signer(t)
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(host)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	asked := &syncBuffer{}
	serve := func(nc ssh.NewChannel) {
		ch, reqs, err := nc.Accept()
		if err != nil {
			return
		}
		defer func() { _ = ch.Close() }()
		for r := range reqs {
			if r.Type != "exec" {
				_ = r.Reply(false, nil)
				continue
			}
			var p struct{ Command string }
			_ = ssh.Unmarshal(r.Payload, &p)
			_, _ = asked.Write([]byte(p.Command + "\n"))
			_ = r.Reply(true, nil)
			cmd := exec.Command("sh", "-c", p.Command)
			cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
			in, err := cmd.StdinPipe()
			if err != nil || cmd.Start() != nil {
				return
			}
			go func() { _, _ = io.Copy(in, ch); _ = in.Close() }()
			go ssh.DiscardRequests(reqs)
			_ = cmd.Wait()
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(cmd.ProcessState.ExitCode())}))
			return
		}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				_, channels, requests, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(requests)
				for nc := range channels {
					go serve(nc)
				}
			}()
		}
	}()
	return ln.Addr().String(), host.PublicKey(), asked.String
}
