package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
	"github.com/openlinkos/beacon/internal/vault"
)

const runSecret = "Zz-4 'run\" value&"

// vaultRunSetup is Beacon with a login and an API credential of alice's in one collection, and an agent of
// hers; what it answers goes through hits.
func vaultRunSetup(t *testing.T) (s *store.Store, v *vault.Service, alice store.Principal, login string, hits *[]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the commands run in sh")
	}
	e := testutil.New(t)
	code, _, err := e.Store.CreateSetupLink()
	if err != nil {
		t.Fatal(err)
	}
	account, err := e.Store.Join(code, "alice", "", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := e.Store.CreateAccountSession(account, time.Hour, store.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	alice, _ = e.Store.AccountPrincipal("alice")
	alice = alice.InConsoleSession(session)
	if v, err = vault.Open(bytes.Repeat([]byte{0x42}, 32), vault.Deps{Store: e.Store, AnchorDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	coll, err := v.CreateCollection(t.Context(), alice, "console", vault.CollectionInput{Name: new("Ops")})
	if err != nil {
		t.Fatal(err)
	}
	in := &[]string{coll.ID}
	it, err := v.CreateItem(t.Context(), alice, "console", vault.ItemInput{Type: vault.TypeLogin, Name: new("db: backup"), CollectionIDs: in,
		Content: vault.Content{Login: &vault.Login{Username: new("backup"), Password: new(runSecret)}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.CreateItem(t.Context(), alice, "console", vault.ItemInput{Type: vault.TypeLogin, Name: new("other"), CollectionIDs: in,
		Content: vault.Content{Login: &vault.Login{Password: new("another-secret")}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.CreateAgent(store.Agent{Name: "runner", Owner: "alice", Preset: "readonly"}); err != nil {
		t.Fatal(err)
	}
	token, _, err := e.Store.CreateAgentToken("runner", time.Hour, "alice")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&api.Server{Bridge: e.Bridge, Auth: &api.Auth{Store: e.Store}, Log: slog.New(slog.DiscardHandler), Vault: v}).Register(mux)
	hits = &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		*hits = append(*hits, rec.Body.String())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	}))
	t.Cleanup(srv.Close)
	t.Setenv("BEACON_URL", srv.URL+"/")
	t.Setenv("BEACON_TOKEN", token)
	t.Setenv(store.RunEnv, "alert-1/delivery-1")
	t.Setenv(store.ReasonEnv, "nightly dump")
	return e.Store, v, alice, it.ID, hits
}

func grantRunner(t *testing.T, v *vault.Service, alice store.Principal, item, mode string) {
	t.Helper()
	if _, err := v.CreateGrant(t.Context(), alice, "console", vault.GrantInput{Agent: "runner", ItemID: item, Mode: mode, Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

func runVault(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := vaultRun(args, strings.NewReader("typed\n"), &out, &errs)
	return code, out.String(), errs.String()
}

// TestVaultRunNeedsTheReadGrant: with a use grant the command does not start, and neither Beacon's answers
// nor the client's words have the value.
func TestVaultRunNeedsTheReadGrant(t *testing.T) {
	_, v, alice, item, hits := vaultRunSetup(t)
	ran := filepath.Join(t.TempDir(), "ran")
	refused := func(what, code string) {
		t.Helper()
		for _, ref := range []string{item, "db: backup", "db: backup:password", item + ":username"} {
			status, out, errs := runVault(t, "-env", "PW="+ref, "--", "sh", "-c", "echo $PW > "+ran)
			if status != 1 || !strings.Contains(errs, code) {
				t.Errorf("%s, %s: exit %d: %s", what, ref, status, errs)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Fatalf("%s: the command ran", what)
			}
			for _, text := range append(*hits, out, errs) {
				quoted, _ := json.Marshal(runSecret)
				if strings.Contains(text, runSecret) || strings.Contains(text, strings.Trim(string(quoted), `"`)) {
					t.Errorf("%s: the value left Beacon: %s", what, text)
				}
			}
		}
	}
	refused("no grant", "is granted to you")
	grantRunner(t, v, alice, item, vault.ModeUse)
	refused("a use grant", "vault.use_only: ")
}

// TestVaultRun: with a read grant the command has the values and the rest of the environment, what it
// prints has not the secrets, its exit status is the client's, and each item is one read on record.
func TestVaultRun(t *testing.T) {
	s, v, alice, item, _ := vaultRunSetup(t)
	grantRunner(t, v, alice, item, vault.ModeRead)
	got := filepath.Join(t.TempDir(), "got")
	t.Setenv("KEPT", "kept")
	status, out, errs := runVault(t, "-env", "PW=db: backup", "-env", "PGUSER=db: backup:username", "--", "sh", "-c",
		`read line; printf '%s|%s|%s|%s' "$PW" "$PGUSER" "$KEPT" "$line" > `+got+`; echo "pw is $PW, user $PGUSER"; echo "$PW" >&2; exit 7`)
	if status != 7 {
		t.Errorf("exit %d: %s", status, errs)
	}
	if b, _ := os.ReadFile(got); string(b) != runSecret+"|backup|kept|typed" {
		t.Errorf("the command had %q", b)
	}
	if out != "pw is [secret:db: backup], user backup\n" || errs != "[secret:db: backup]\n" {
		t.Errorf("printed %q and %q", out, errs)
	}
	reads, err := s.AuditWhere(events.Filter{Actions: []string{"vault.item.read"}, Limit: 10})
	if err != nil || len(reads) != 1 {
		t.Fatalf("%d reads on record: %v", len(reads), err)
	}
	if r := reads[0]; r.Target != item || r.Detail != "vault run" || r.Run != "alert-1/delivery-1" || r.Reason != "nightly dump" || r.Actor != "alice / runner" {
		t.Errorf("the read's entry: %+v", r)
	}

	if status, _, errs := runVault(t, "-env", "PW="+item, "/nowhere/to-be-found"); status != 127 {
		t.Errorf("a command that is not there: exit %d, %s", status, errs)
	}
	if status, _, _ := runVault(t, "-env", "PW="+item, "sh", "-c", "kill -TERM $$"); status != 128+15 {
		t.Errorf("a command a signal ended: exit %d", status)
	}
	if status, _, errs := runVault(t, "-env", "PW="+item+":pin", "true"); status != 1 || !strings.Contains(errs, "it has password, username") {
		t.Errorf("a field it has not: exit %d, %s", status, errs)
	}
	for _, args := range [][]string{{}, {"true"}, {"-env", "PW=" + item}, {"-env", "1PW=" + item, "true"}, {"-env", "PW", "true"},
		{"-env", "PW=" + item, "-env", "PW=" + item, "true"}} {
		if status, _, _ := runVault(t, args...); status != 2 {
			t.Errorf("%q: exit %d", args, status)
		}
	}
}

// TestVaultRunShowsAPrompt: what a command prints before it waits for an answer is seen before one is given.
func TestVaultRunShowsAPrompt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is a shell's")
	}
	stdin, answer := io.Pipe()
	printed, stdout := io.Pipe()
	ended := make(chan int, 1)
	go func() {
		ended <- runMasked([]string{"sh", "-c", `printf 'token %s, sure? ' "$PW"; read -r x; echo "you said $x"`}, append(os.Environ(), "PW=s3cret-value"),
			mask.New(mask.Secret{Value: "s3cret-value", Label: "[secret:db]"}), stdin, stdout, io.Discard)
		_ = stdout.Close()
	}()
	b := make([]byte, 100)
	n, err := printed.Read(b)
	if err != nil || string(b[:n]) != "token [secret:db], sure? " {
		t.Fatalf("%q %v", b[:n], err)
	}
	go func() { _, _ = io.WriteString(answer, "yes\n"); _ = answer.Close() }()
	if rest, err := io.ReadAll(printed); err != nil || string(rest) != "you said yes\n" || <-ended != 0 {
		t.Errorf("%q %v", rest, err)
	}
}

// TestVaultRunGoesNowhereElse: the token goes to BEACON_URL alone, not where that redirects to.
func TestVaultRunGoesNowhereElse(t *testing.T) {
	asked := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	t.Setenv("BEACON_URL", srv.URL)
	t.Setenv("BEACON_TOKEN", "bcn_example")
	if status, _, errs := runVault(t, "-env", "PW=x", "true"); status != 1 || asked || strings.Contains(errs, "bcn_example") {
		t.Errorf("exit %d, followed %v: %s", status, asked, errs)
	}
	t.Setenv("BEACON_URL", "")
	if status, _, errs := runVault(t, "-env", "PW=x", "true"); status != 2 || !strings.Contains(errs, "BEACON_URL") {
		t.Errorf("without an address: exit %d, %s", status, errs)
	}
}

func TestItemNamed(t *testing.T) {
	items := []vault.Item{{ID: "id1", Name: "db"}, {ID: "id2", Name: "db:password"}, {ID: "id3", Name: "twin"}, {ID: "id4", Name: "twin"}, {ID: "id5", Name: "id1"}}
	for ref, want := range map[string]string{"db": "id1 ", "db:username": "id1 username", "db:password": "id2 ", "db:password:totp": "id2 totp", "id1": "id1 ", "id3:username": "id3 username"} {
		id, field, err := itemNamed(items, ref)
		if err != nil || id+" "+field != want {
			t.Errorf("%s is %s %s, %v", ref, id, field, err)
		}
	}
	for ref, want := range map[string]string{"twin": "id3 or id4", "none": "no item called", ":password": "no item called"} {
		if _, _, err := itemNamed(items, ref); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", ref, err)
		}
	}
}
