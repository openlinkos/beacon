package sshgate

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
)

// testVault is a vault of items by id for the tests: what it lends is told apart by the id, its label.
type testVault struct {
	mu     sync.Mutex
	items  map[string]string
	refuse error // what Check answers
	late   error // what Lend answers, once Check let it pass
	lent   []SecretPlace
}

func (v *testVault) Check(want []SecretField) error {
	for _, w := range want {
		if _, ok := v.items[w.Item]; !ok {
			return &SecretRefusal{Status: 404, Code: "vault.not_found", Err: errors.New("no item with this id is granted to you")}
		}
	}
	return v.refuse
}

func (v *testVault) Lend(_ context.Context, at SecretPlace, want []SecretField) ([]SecretValue, *mask.Masker, error) {
	if v.late != nil {
		return nil, nil, v.late
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.lent = append(v.lent, at)
	var out []SecretValue
	var hide []mask.Secret
	for _, w := range want {
		out = append(out, SecretValue{Used: store.UsedSecret{Item: w.Item, Name: w.Item, Field: w.Field}, Value: v.items[w.Item]})
		hide = append(hide, mask.Secret{Value: v.items[w.Item], Label: "[secret:" + w.Item + "]"})
	}
	return out, mask.New(hide...), nil
}

func (v *testVault) places() []SecretPlace {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.lent)
}

var vaultAgent = Actor{Name: "claude-code", Via: "mcp", Key: "token:claude-code", Run: "g1/d1", Reason: "dump it"}

const (
	testPassword = `s3cr3t $(id) 'q' "d" \n é`
	testKey      = "-----BEGIN KEY-----\nAAAAB3NzaC1yc2EAAAADAQAB\nQmVhY29uIGlzIGEgdGVzdA\n-----END KEY-----\n"
	testToken    = "tok_0123456789abcdef"
)

// commands are what the machine was asked to run.
func (tg *target) commands() string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return strings.Join(tg.asked, "\n---\n")
}

// TestSecretsReachACommandAlone: a command has the vault's values in its environment, in a file and on its
// standard input, to the byte; and what the machine was asked to run, its list of processes, the answer and
// all that Beacon keeps have none of them, also when the command prints them.
func TestSecretsReachACommandAlone(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	var log bytes.Buffer
	e.g.d.Log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	v := &testVault{items: map[string]string{"db": testPassword, "key": testKey, "token": testToken}}
	in := RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "DB_PASSWORD"}, {ID: "key", Field: "private_key", File: "KEY_FILE"}, {ID: "token", Stdin: true}}, Command: `
cat > "$HOME/stdin"; printf %s "$DB_PASSWORD" > "$HOME/env"; cp "$KEY_FILE" "$HOME/file"
ls -ld "$KEY_FILE" | cut -c1-10; ls -ld "$(dirname "$KEY_FILE")" | cut -c1-10; echo "at $KEY_FILE"
ps -axww -o args= > "$HOME/ps"
echo "== $DB_PASSWORD"; cat "$KEY_FILE" >&2; cat "$HOME/stdin"; echo
printf 's3cr3t $('; sleep 0.2; printf "id) 'q' \"d\" \\\\n é"; echo
printf %s "$DB_PASSWORD" | base64
env | grep -c '^_beacon' ; exit 3`}
	r, err := e.g.Run(context.Background(), vaultAgent, "box", in)
	if err != nil {
		t.Fatal(err)
	}
	if r.ExitCode == nil || *r.ExitCode != 3 {
		t.Fatalf("the command's exit status: %+v", r)
	}
	for file, want := range map[string]string{"env": testPassword, "file": testKey, "stdin": testToken} {
		if got, _ := os.ReadFile(filepath.Join(e.tg.home, file)); string(got) != want {
			t.Errorf("%s got %q, want %q", file, got, want)
		}
	}
	modes, rest, _ := strings.Cut(r.Stdout, "at ")
	if modes != "-rw-------\ndrwx------\n" {
		t.Errorf("the modes of the file and its directory: %q", modes)
	}
	path, rest, _ := strings.Cut(rest, "\n")
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) || !strings.Contains(path, "/beacon-") {
		t.Errorf("the file at %s is still there: %v", path, err)
	}
	processes, _ := os.ReadFile(filepath.Join(e.tg.home, "ps"))
	if !bytes.Contains(processes, []byte("dirname")) {
		t.Errorf("the machine's processes have not the command: %s", processes)
	}
	if rest != "== [secret:db]\n[secret:token]\n[secret:db]\n[secret:db]\n0\n" {
		t.Errorf("what the command printed: %q", rest)
	}
	if strings.Trim(r.Stderr, "\n") != "[secret:key]" {
		t.Errorf("on stderr: %q", r.Stderr)
	}

	secret := []string{testPassword, testKey, testToken, "AAAAB3NzaC1yc2EAAAADAQAB", "QmVhY29uIGlzIGEgdGVzdA", base64.StdEncoding.EncodeToString([]byte(testPassword))}
	tr, err := e.g.Session(r.Session)
	if err != nil {
		t.Fatal(err)
	}
	recs, _, err := e.st.CommandRecords(store.RecordFilter{Session: r.Session})
	if err != nil || len(recs) != 1 {
		t.Fatalf("the command records: %+v %v", recs, err)
	}
	if got := fmt.Sprint(recs[0].Secrets); got != "[{db db  DB_PASSWORD} {key key private_key KEY_FILE} {token token  stdin}]" {
		t.Errorf("the record names %s", got)
	}
	if got := v.places(); len(got) != 1 || got[0] != (SecretPlace{Machine: "box", Session: r.Session, For: "a command", Run: "g1/d1", Reason: "dump it"}) {
		t.Errorf("the vault was told %+v", got)
	}
	if tr.Stdin != "[secret:token]" {
		t.Errorf("the transcript's stdin: %q", tr.Stdin)
	}
	audit := fmt.Sprintf("%+v", e.st.AuditLog(100))
	for what, text := range map[string]string{"the commands asked for": e.tg.commands(), "the machine's list of processes": string(processes), "the answer": fmt.Sprintf("%+v", r), "the transcript": fmt.Sprintf("%+v", tr),
		"the audit log": audit, "the log": log.String(), "the chat": e.bot.all()} {
		for _, s := range secret {
			if strings.Contains(text, s) {
				t.Errorf("%s has %q", what, s)
			}
		}
	}
	e.noSecrets(t, secret...)
	e.noSecrets(t, `s3cr3t $(id)`)
}

// TestSecretsUnderEachShell: what gives a command its secrets runs with whatever sh the machine has, and the
// command with its account's own shell.
func TestSecretsUnderEachShell(t *testing.T) {
	t.Parallel()
	needShell(t)
	for _, name := range []string{"bash", "dash", "ksh", "mksh", "zsh", "busybox", "yash"} {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		t.Run(name, func(t *testing.T) {
			bin, home := t.TempDir(), t.TempDir()
			sh := "#!/bin/sh\nexec " + quote(path) + " \"$@\"\n"
			if name == "busybox" {
				sh = "#!/bin/sh\nexec " + quote(path) + " sh \"$@\"\n"
			}
			if err := os.WriteFile(filepath.Join(bin, "sh"), []byte(sh), 0o755); err != nil {
				t.Fatal(err)
			}
			values := []SecretValue{{Value: testPassword}, {Value: testKey}, {Value: "/nowhere"}, {Value: "a\n\n b\\ \r\n"}}
			refs := []SecretRef{{Env: "A"}, {File: "B"}, {Env: "PATH"}, {Env: "IFS"}}
			p := placeInCommand(`printf %s "$A" > a; IFS=; while read -r l; do printf '%s\n' "$l"; done < "$B" > b; read -r l; printf %s "$l" > in; printf %s "${B%/*}" > dir; exit 7`,
				"the rest\n", refs, values, nil)
			cmd := exec.Command(path, "-c", p.command)
			if name == "busybox" {
				cmd = exec.Command(path, "sh", "-c", p.command)
			}
			cmd.Dir, cmd.Stdin = home, bytes.NewReader(p.stdin)
			cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + home, "SHELL=/bin/sh", "TMPDIR=" + home}
			out, err := cmd.CombinedOutput()
			if ee := (*exec.ExitError)(nil); !errors.As(err, &ee) || ee.ExitCode() != 7 {
				t.Fatalf("%v: %s", err, out)
			}
			for file, want := range map[string]string{"a": testPassword, "b": testKey, "in": "the rest"} {
				if got, _ := os.ReadFile(filepath.Join(home, file)); string(got) != want {
					t.Errorf("%s got %q, want %q", file, got, want)
				}
			}
			dir, _ := os.ReadFile(filepath.Join(home, "dir"))
			if _, err := os.Stat(string(dir)); len(dir) == 0 || !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the directory %s is still there", dir)
			}
		})
	}
}

// TestSecretFilesGoWhenACommandIsCutShort: the file of a command that ran past its time is removed all the
// same, and so is that of one whose access ended.
func TestSecretFilesGoWhenACommandIsCutShort(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	v := &testVault{items: map[string]string{"db": testPassword}}
	in := RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", File: "F"}}, Command: `echo "$F" > where; sleep 20`, Timeout: 1}
	gone := func(why string) {
		t.Helper()
		b, _ := os.ReadFile(filepath.Join(e.tg.home, "where"))
		dir := filepath.Dir(strings.TrimSpace(string(b)))
		if !strings.Contains(dir, "/beacon-") {
			t.Fatalf("%s: the file was at %q", why, dir)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %s is still there", why, dir)
		}
		_ = os.Remove(filepath.Join(e.tg.home, "where"))
	}
	r, err := e.g.Run(context.Background(), vaultAgent, "box", in)
	if err != nil || !r.TimedOut || r.Note != "" {
		t.Fatalf("%+v %v", r, err)
	}
	gone("a timeout")

	in.Timeout = 30
	done := make(chan error, 1)
	go func() {
		_, err := e.g.Run(context.Background(), vaultAgent, "box", in)
		done <- err
	}()
	waitFor(t, "the command to run", func() bool {
		b, _ := os.ReadFile(filepath.Join(e.tg.home, "where"))
		return bytes.HasSuffix(b, []byte("\n"))
	})
	if err := e.st.SetTime(PauseKey, time.Now()); err != nil {
		t.Fatal(err)
	}
	e.g.Recheck()
	if err := <-done; !errors.Is(err, ErrPaused) {
		t.Fatalf("a pause: %v", err)
	}
	gone("a pause")
}

// TestSecretsRefused: a command that may not have its secrets does not run, and there is no session of it.
func TestSecretsRefused(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	v := &testVault{items: map[string]string{"db": testPassword}}
	ran := func() bool { _, err := os.Stat(filepath.Join(e.tg.home, "ran")); return err == nil }
	for what, c := range map[string]struct {
		in   RunInput
		code string
	}{
		"no vault":                       {RunInput{Secrets: []SecretRef{{ID: "db", Env: "A"}}}, "vault.unavailable"},
		"an item that is not granted":    {RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "A"}, {ID: "other", Env: "B"}}}, "vault.not_found"},
		"no item":                        {RunInput{Vault: v, Secrets: []SecretRef{{Env: "A"}}}, "bad_input"},
		"nowhere to go":                  {RunInput{Vault: v, Secrets: []SecretRef{{ID: "db"}}}, "bad_input"},
		"two places to go":               {RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "A", Stdin: true}}}, "bad_input"},
		"a name that is a command":       {RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "A=1;id;B"}}}, "bad_input"},
		"one name for two":               {RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "A"}, {ID: "db", File: "A"}}}, "bad_input"},
		"a name of the script's own":     {RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "_beacon_sh"}}}, "bad_input"},
		"two standard inputs":            {RunInput{Vault: v, Stdin: "x", Secrets: []SecretRef{{ID: "db", Stdin: true}}}, "bad_input"},
		"a grant that ended just before": {RunInput{Vault: &testVault{items: v.items, late: &SecretRefusal{Status: 404, Code: "vault.not_found", Err: errors.New("gone")}}, Secrets: []SecretRef{{ID: "db", Env: "A"}}}, "vault.not_found"},
	} {
		c.in.Command = "touch ran"
		_, err := e.g.Run(context.Background(), vaultAgent, "box", c.in)
		if err == nil || ErrorCode(err) != c.code || ran() {
			t.Errorf("%s: %v (%s), ran %v", what, err, ErrorCode(err), ran())
		}
	}
	if got := e.st.Sessions(10, nil); len(got) != 0 {
		t.Errorf("sessions of commands that did not run: %+v", got)
	}
	if len(v.places()) != 0 {
		t.Error("the vault gave a secret to a command that did not run")
	}
	if err := e.st.PutMachine(store.Machine{Name: "switch-1", Protocol: store.ProtocolTelnet, Address: "192.0.2.7:23", User: "admin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.g.Run(context.Background(), vaultAgent, "switch-1", RunInput{Command: "show version", Vault: v, Secrets: []SecretRef{{ID: "db", Env: "A"}}}); ErrorCode(err) != "secret.unsupported" {
		t.Errorf("a Telnet device: %v", err)
	}
	if _, err := e.g.WriteFileWith(context.Background(), vaultAgent, "switch-1", WriteInput{Path: "/x", Content: "{{secret:a}}", Vault: v, Secrets: []SecretFill{{ID: "db", Name: "a"}}}); !errors.Is(err, ErrTelnet) {
		t.Errorf("a file on a Telnet device: %v", err)
	}
}

// TestJobsWithSecrets: each machine of a job has the secret for its own session, and a job's output is
// masked as it comes.
func TestJobsWithSecrets(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	e.second(t)
	v := &testVault{items: map[string]string{"token": testToken}}
	in := JobInput{Command: `printf 'x \033[1mtok_\033[0m'; echo "0123456789abcdef $T"`, Machines: []string{"box", "other"}, Vault: v, Secrets: []SecretRef{{ID: "token", Env: "T"}}}
	j, err := e.g.StartJob(context.Background(), vaultAgent, in)
	if err != nil {
		t.Fatal(err)
	}
	j = e.waitJob(t, j.ID)
	sessions := map[string]bool{}
	for _, r := range j.Results {
		if r.State != "ok" || r.Output != "x [secret:token] [secret:token]\n" {
			t.Errorf("%s: %+v", r.Machine, r)
		}
		sessions[r.Machine+" "+r.Session] = true
	}
	for _, p := range v.places() {
		if !sessions[p.Machine+" "+p.Session] {
			t.Errorf("lent to %+v, which is no session of the job", p)
		}
		delete(sessions, p.Machine+" "+p.Session)
	}
	if len(sessions) != 0 {
		t.Errorf("sessions the vault was not told of: %v", sessions)
	}
	e.noSecrets(t, testToken)
	in.Secrets = []SecretRef{{ID: "other", Env: "T"}}
	if _, err := e.g.StartJob(context.Background(), vaultAgent, in); ErrorCode(err) != "vault.not_found" {
		t.Errorf("a job with an item that is not granted: %v", err)
	}
}

func TestWriteFileWithSecrets(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	v := &testVault{items: map[string]string{"db": `p&{{secret:key}}\1 é`, "key": testKey}}
	dir := t.TempDir()
	write := func(name, content string, fills ...SecretFill) (string, store.TransferRecord) {
		t.Helper()
		path := filepath.ToSlash(filepath.Join(dir, name))
		w, err := e.g.WriteFileWith(ctx, vaultAgent, "box", WriteInput{Path: path, Content: content, Secrets: fills, Vault: v})
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		if w.Bytes != len(got) {
			t.Errorf("%s: %d bytes said, %d written", name, w.Bytes, len(got))
		}
		rec := lastTransfer(t, e.st, path)
		if len(fills) > 0 && rec.SHA256Before+rec.SHA256After != "" {
			t.Errorf("%s: a hash of a file with a secret: %+v", name, rec)
		}
		return string(got), rec
	}
	diff := func(rec store.TransferRecord) string {
		t.Helper()
		d, err := e.g.TransferDiffFor(ctx, owner, rec.Seq)
		if err != nil {
			t.Fatalf("%s: %v", rec.Path, err)
		}
		return d.Diff
	}
	db, key := SecretFill{ID: "db", Name: "db"}, SecretFill{ID: "key", Name: "key"}

	const conf = "user = app\npassword = {{secret:db}} # ours\n"
	got, rec := write("app.conf", conf, db)
	if got != "user = app\npassword = "+v.items["db"]+" # ours\n" {
		t.Fatalf("the file: %q", got)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "app.conf")); fi.Mode().Perm() != 0o600 {
		t.Errorf("a new file's mode: %v", fi.Mode())
	}
	if d := diff(rec); !strings.Contains(d, "+password = [secret:db] # ours") {
		t.Errorf("the diff of a new file: %s", d)
	}

	// a file that had another password: its mode stays, and that password is not on record either
	_ = os.WriteFile(filepath.Join(dir, "old.conf"), []byte("user = web\npassword = Winter-2019 # ours\n"), 0o640)
	_ = os.Chmod(filepath.Join(dir, "old.conf"), 0o640)
	_, rec = write("old.conf", conf, db)
	if fi, _ := os.Stat(filepath.Join(dir, "old.conf")); fi.Mode().Perm() != 0o640 {
		t.Errorf("an existing file's mode: %v", fi.Mode())
	}
	if d := diff(rec); !strings.Contains(d, "-user = web\n") || !strings.Contains(d, "-password = [secret:earlier] # ours\n") || !strings.Contains(d, "+password = [secret:db] # ours\n") {
		t.Errorf("the diff of a change: %s", d)
	}

	// a secret alone on its line: nothing tells which line of the old file was one
	got, rec = write("bundle.txt", "{{secret:key}}\nnote\n", key)
	if got != testKey+"\nnote\n" || !strings.Contains(diff(rec), "+[secret:key]\n+note\n") {
		t.Fatalf("a key: %q, %s", got, diff(rec))
	}
	_ = os.WriteFile(filepath.Join(dir, "bundle.txt"), []byte("Another-Old-Secret\n"), 0o600)
	if _, rec = write("bundle.txt", "{{secret:key}}\nnote\n", key); rec.Diff || rec.DiffOmitted != store.DiffSecret {
		t.Errorf("over a file that had one: %+v", rec)
	}

	// without secrets a place is text like any other
	if got, _ = write("plain.txt", conf); got != conf {
		t.Errorf("a file without secrets: %q", got)
	}

	for what, in := range map[string]WriteInput{
		"a place no secret is for": {Content: "{{secret:db}} {{secret:other}}", Secrets: []SecretFill{db}},
		"a secret without a place": {Content: "{{secret:db}}", Secrets: []SecretFill{db, key}},
		"a name twice":             {Content: "{{secret:db}}", Secrets: []SecretFill{db, db}},
		"a name that is none":      {Content: "{{secret:a b}}", Secrets: []SecretFill{{ID: "db", Name: "a b"}}},
		"no name":                  {Content: "x", Secrets: []SecretFill{{ID: "db"}}},
	} {
		in.Path, in.Vault = filepath.Join(dir, "no"), v
		if _, err := e.g.WriteFileWith(ctx, vaultAgent, "box", in); !errors.Is(err, ErrBadInput) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "no")); err == nil {
		t.Error("a refused write wrote")
	}
	if strings.Contains(e.tg.commands(), "p&") {
		t.Error("the secret is in the command the machine was asked to run")
	}
	e.noSecrets(t, v.items["db"], "AAAAB3NzaC1yc2EAAAADAQAB", "Winter-2019", "Another-Old-Secret")
	for _, p := range v.places() {
		if p.For != "a file" || p.Session == "" || p.Machine != "box" {
			t.Errorf("the vault was told %+v", p)
		}
	}
}

// TestWhatACallerSendsIsOnRecordAsWritten: a caller who may not read a secret and tries values in what they send, the
// command, its standard input or a file, reads no answer in the records of it. What the machine sends is without it.
func TestWhatACallerSendsIsOnRecordAsWritten(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ctx := context.Background()
	const secret = "Quarry-13377-Saffron"
	v := &testVault{items: map[string]string{"token": secret, "other": "Another-Value-07"}}
	guesses := []string{"Quarry-13376-Saffron", secret, base64.StdEncoding.EncodeToString([]byte(secret)), "Quarry-13378-Saffron"}
	list := strings.Join(guesses, " ")
	recording := func(rec store.SessionRecord) string {
		t.Helper()
		b, err := e.g.d.Files.ReadFile(rec.Recording + ".cast")
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	command := "true " + list + `; test "$T" = x || cat >/dev/null; echo "it is $T"`
	r, err := e.g.Run(ctx, vaultAgent, "box", RunInput{Command: command, Stdin: list + "\n", Vault: v, Secrets: []SecretRef{{ID: "token", Env: "T"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Stdout != "it is [secret:token]\n" {
		t.Errorf("what the machine sent: %q", r.Stdout)
	}
	tr, err := e.g.Session(r.Session)
	if err != nil {
		t.Fatal(err)
	}
	recs, _, err := e.st.CommandRecords(store.RecordFilter{Session: r.Session})
	if err != nil || len(recs) != 1 || recs[0].Command != command {
		t.Errorf("the command record: %+v %v", recs, err)
	}
	if tr.Command != command || tr.Stdin != list+"\n" || tr.Stdout != "it is [secret:token]\n" {
		t.Errorf("the transcript: %q, %q, %q", tr.Command, tr.Stdin, tr.Stdout)
	}
	if cast := recording(tr.SessionRecord); !strings.Contains(cast, list+`\n"`) || !strings.Contains(cast, "it is [secret:token]") {
		t.Errorf("the recording: %s", cast)
	}
	// beside a secret that is the standard input itself, which is on record by its name
	if r, err = e.g.Run(ctx, vaultAgent, "box", RunInput{Command: "true " + list + "; wc -c", Vault: v, Secrets: []SecretRef{{ID: "token", Stdin: true}}}); err != nil {
		t.Fatal(err)
	}
	if tr, err = e.g.Session(r.Session); err != nil || tr.Command != "true "+list+"; wc -c" || tr.Stdin != "[secret:token]" {
		t.Errorf("with the secret as its standard input: %q, %q, %v", tr.Command, tr.Stdin, err)
	}
	j, err := e.g.StartJob(ctx, vaultAgent, JobInput{Command: command, Machines: []string{"box"}, Vault: v, Secrets: []SecretRef{{ID: "token", Env: "T"}}})
	if err != nil {
		t.Fatal(err)
	}
	if j = e.waitJob(t, j.ID); j.Command != command || j.Results[0].Output != "it is [secret:token]\n" {
		t.Errorf("the job: %q, %+v", j.Command, j.Results)
	}

	path := filepath.ToSlash(filepath.Join(t.TempDir(), "guesses.conf"))
	content := "tried = " + list + "\ntoken = {{secret:token}} {{secret:other}}\n"
	w, err := e.g.WriteFileWith(ctx, vaultAgent, "box", WriteInput{Path: path, Content: content, Vault: v,
		Secrets: []SecretFill{{ID: "token", Name: "token"}, {ID: "other", Name: "other"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "tried = "+list+"\ntoken = "+secret+" Another-Value-07\n" {
		t.Errorf("the file: %q", got)
	}
	d, err := e.g.TransferDiffFor(ctx, owner, lastTransfer(t, e.st, path).Seq)
	if err != nil || !strings.Contains(d.Diff, "+tried = "+list+"\n+token = [secret:token] [secret:other]\n") {
		t.Errorf("the diff: %s %v", d.Diff, err)
	}
	if tr, err = e.g.Session(w.Session); err != nil {
		t.Fatal(err)
	}
	if cast := recording(tr.SessionRecord); !strings.Contains(cast, "tried = "+list+`\ntoken = [secret:token] [secret:other]`) {
		t.Errorf("the recording of the file: %s", cast)
	}
}

// TestSecretsKeepTheRecordUp: a command whose output is held back until a secret could be told from it ends
// with all of it on record.
func TestSecretsKeepTheRecordUp(t *testing.T) { // not beside others: it compares how long work takes
	needShell(t)
	e := setup(t)
	v := &testVault{items: map[string]string{"token": testToken}}
	start := time.Now()
	r, err := e.g.Run(context.Background(), vaultAgent, "box", RunInput{Vault: v, Secrets: []SecretRef{{ID: "token", Env: "T"}}, Command: `printf 'the end is tok_0123'`})
	if err != nil || r.Stdout != "the end is tok_0123" {
		t.Fatalf("%+v %v after %v", r, err, time.Since(start))
	}
	tr, err := e.g.Session(r.Session)
	if err != nil || tr.Stdout != "the end is tok_0123" {
		t.Errorf("the transcript: %q %v", tr.Stdout, err)
	}
}

// everywhere is all of a session that somebody may read: the answer, the transcript and the recording, as the text
// that is in it.
func (e *env) everywhere(t *testing.T, r RunResult) map[string]string {
	t.Helper()
	tr, err := e.g.Session(r.Session)
	if err != nil {
		t.Fatal(err)
	}
	e.quiesce(t)
	out := map[string]string{"the answer": r.Stdout + r.Stderr, "the transcript": tr.Stdout + tr.Stderr}
	for _, ev := range e.castEvents(t) {
		out["the recording"] += ev.data
	}
	return out
}

type castEv struct {
	at   float64 // in seconds from the start
	data string
}

// castEvents are the output events of the recordings there are.
func (e *env) castEvents(t *testing.T) (out []castEv) {
	t.Helper()
	err := filepath.WalkDir(e.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".cast") {
			return err
		}
		b, err := os.ReadFile(path)
		at := 0.0
		for line := range bytes.Lines(b) {
			var interval float64
			var data string
			if ev, code := castEvent(line); ev != nil && json.Unmarshal(ev[0], &interval) == nil && json.Unmarshal(ev[2], &data) == nil {
				if at += interval; code == "o" {
					out = append(out, castEv{at, data})
				}
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSecretsStayOutHoweverProgramsPrintThem: ordinary programs print a value they were given, whole and
// unchanged, in ways of their own.
func TestSecretsStayOutHoweverProgramsPrintThem(t *testing.T) {
	t.Parallel()
	needShell(t)
	const value = `wJalr/XUtn$FEMI"K7&MDENG!bPxRfiCYEXAMPLEKEY+0123456789abcdefghij`
	for what, c := range map[string]struct{ command, holds string }{
		"the environment as bash writes it": {`bash -c 'export -p; declare -p SECRET; set' | grep SECRET`, `wJalr/XUtn\$FEMI\"K7&MDENG`},
		"base64 of more than 57 bytes":      {`printf %s "$SECRET" | openssl base64`, "d0phbHIvWFV0biRGRU1JIks3Jk1ERU5H"},
		"a URL as curl writes it":           {`curl -s --max-time 1 -G --data-urlencode "k=$SECRET" -w '%{url_effective}\n' http://127.0.0.1:9/; true`, `%24FEMI%22K7%26MDENG`},
		"a hexadecimal dump in lines":       {`printf %s "$SECRET" | xxd -p`, "774a616c722f5855746e2446454d49224b37264d44454e47"},
	} {
		t.Run(what, func(t *testing.T) {
			e := setup(t)
			v := &testVault{items: map[string]string{"db": value}}
			r, err := e.g.Run(t.Context(), vaultAgent, "box", RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "SECRET"}}, Command: c.command})
			if err != nil {
				t.Fatal(err)
			}
			for where, text := range e.everywhere(t, r) {
				if strings.Contains(strings.ToLower(text), strings.ToLower(c.holds)) || !strings.Contains(text, "[secret:db]") && text != "" {
					t.Errorf("%s: %q", where, text)
				}
			}
		})
	}
}

// TestRecordingsHaveNoValueInParts: a value with a terminal's control in it, or half on each of a command's outputs,
// which a replay shows as one, is kept out of the recording as out of the transcript; the controls stay.
func TestRecordingsHaveNoValueInParts(t *testing.T) {
	t.Parallel()
	needShell(t)
	const value = "tok_0123456789abcdef"
	halves := func(between string) string {
		return `printf %s "$S" | cut -c1-8 | tr -d '\n'; ` + between + `; printf '%s\n' "$S" | cut -c9-`
	}
	for what, command := range map[string]string{
		"tput sgr0 of an xterm": halves(`printf '\033(B\033[m'`),
		"NUL":                   halves(`printf '\000'`),
		"a title":               halves(`printf '\033]0;x\007'`),
		"a letter struck over":  halves(`printf 'x\010'`),
		"the other output":      halves("sleep 0.3") + " >&2",
		"a word between":        halves("sleep 0.3; printf 'warning ' >&2; sleep 0.3"),
	} {
		t.Run(what, func(t *testing.T) {
			e := setup(t)
			v := &testVault{items: map[string]string{"db": value}}
			r, err := e.g.Run(t.Context(), vaultAgent, "box", RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "S"}}, Command: command})
			if err != nil {
				t.Fatal(err)
			}
			for where, text := range e.everywhere(t, r) {
				// what is half on each output is no value on either
				if apart := what == "the other output" && where != "the recording"; !apart && (strings.Contains(text, "tok_") || strings.Contains(text, "89abcdef") || !strings.Contains(text, "[secret:db]")) {
					t.Errorf("%s: %q", where, text)
				}
			}
			if what == "a title" && !strings.Contains(e.everywhere(t, r)["the recording"], "\x1b]0;x\a") {
				t.Error("the recording lost the title")
			}
		})
	}
}

// TestRecordingsKeepTheirTimes: what is held back until a secret could be told from it is recorded as it came.
func TestRecordingsKeepTheirTimes(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	v := &testVault{items: map[string]string{"db": "tok_0123456789abcdef"}}
	if _, err := e.g.Run(t.Context(), vaultAgent, "box", RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", Env: "S"}},
		Command: `echo one; sleep 0.5; echo two >&2; sleep 0.5; echo three`}); err != nil {
		t.Fatal(err)
	}
	e.quiesce(t)
	evs := e.castEvents(t)
	if len(evs) != 3 || evs[0].data != "one\n" || evs[1].data != "two\n" || evs[2].data != "three\n" ||
		evs[1].at-evs[0].at < 0.4 || evs[2].at-evs[1].at < 0.4 {
		t.Errorf("%+v", evs)
	}
}

// TestSecretFilesGoWhenTheConnectionBreaks: the machine removes the file of a command whose connection breaks, which goes on
// without it, and whoever asked for it is told where it was.
func TestSecretFilesGoWhenTheConnectionBreaks(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			a, err := ln.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", e.tg.addr)
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, a, b)
			mu.Unlock()
			go func() { _, _ = io.Copy(a, b) }()
			go func() { _, _ = io.Copy(b, a) }()
		}
	}()
	m, _ := e.st.Machine("box")
	m.Address = ln.Addr().String()
	if err := e.st.PutMachine(m); err != nil {
		t.Fatal(err)
	}
	v := &testVault{items: map[string]string{"db": "tok_0123456789abcdef"}}
	done := make(chan error, 1)
	go func() {
		_, err := e.g.Run(context.Background(), vaultAgent, "box", RunInput{Vault: v, Secrets: []SecretRef{{ID: "db", File: "F"}},
			Command: `echo "$F" > where; while [ ! -e stop ]; do sleep 0.1; done; echo over > where`})
		done <- err
	}()
	said := func() string {
		b, _ := os.ReadFile(filepath.Join(e.tg.home, "where"))
		return string(b)
	}
	waitFor(t, "the command to run", func() bool { return strings.HasSuffix(said(), "\n") })
	file := strings.TrimSpace(said())
	if b, err := os.ReadFile(file); err != nil || string(b) != "tok_0123456789abcdef" {
		t.Fatalf("the file: %q %v", b, err)
	}
	mu.Lock()
	for _, c := range conns {
		_ = c.Close()
	}
	mu.Unlock()
	if err := <-done; !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), "the file with the secret may still be on the machine, in the directory "+filepath.Base(filepath.Dir(file))) {
		t.Errorf("what is said of it: %v", err)
	}
	waitFor(t, "the file to go", func() bool {
		_, err := os.Stat(filepath.Dir(file))
		return errors.Is(err, os.ErrNotExist)
	})
	if said() == "over\n" {
		t.Error("the command had ended")
	}
	if err := os.WriteFile(filepath.Join(e.tg.home, "stop"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the command to end", func() bool { return said() == "over\n" })
}
