package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/openlinkos/beacon/internal/mask"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

const vaultRunUsage = `BEACON_URL=https://BEACON BEACON_TOKEN=... beacon vault run -env NAME=ITEM[:FIELD] [-env ...] [--] COMMAND [ARG...]`

// envSecret is what one -env asks for: a field of an item, by the item's id or its name, for a variable.
type envSecret struct{ name, item string }

type envSecrets []envSecret

func (e *envSecrets) String() string { return "" }

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (e *envSecrets) Set(s string) error {
	name, item, ok := strings.Cut(s, "=")
	if !ok || !envNameRE.MatchString(name) || item == "" {
		return errors.New("it is NAME=ITEM or NAME=ITEM:FIELD, NAME an environment variable's")
	}
	if slices.ContainsFunc(*e, func(o envSecret) bool { return o.name == name }) {
		return errors.New("the variable " + name + " is there twice")
	}
	*e = append(*e, envSecret{name, item})
	return nil
}

// vaultRun is `beacon vault run`: a client of the REST API on the machine of whoever runs it. It reads the
// items named with the token in BEACON_TOKEN, which takes a read grant, starts the command with the values
// in its environment and takes them out of what it prints. It returns the command's exit status.
func vaultRun(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("vault run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var want envSecrets
	fs.Var(&want, "env", "NAME=ITEM[:FIELD]: the environment variable, and the vault item by its id or name (repeat for more)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() == 0 || len(want) == 0 {
		fmt.Fprintln(stderr, vaultRunUsage)
		return 2
	}
	c, err := vaultClientOf(os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	values, hide, err := c.values(ctx, want)
	cancel()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	env := os.Environ()
	for i, w := range want {
		env = append(env, w.name+"="+values[i])
	}
	return runMasked(fs.Args(), env, mask.New(hide...), stdin, stdout, stderr)
}

// runMasked runs a command with the environment given, passes its input and the signals sent to this
// process on, and writes what it prints without the secrets.
func runMasked(args, env []string, masks *mask.Masker, stdin io.Reader, stdout, stderr io.Writer) int {
	cmd := exec.CommandContext(context.Background(), args[0], args[1:]...) //nolint:gosec // running what the caller names is what this is for
	cmd.Env = env
	cmd.Stdin = stdin
	out, errs := &maskedWriter{w: stdout, s: masks.Stream()}, &maskedWriter{w: stderr, s: masks.Stream()}
	cmd.Stdout, cmd.Stderr = out, errs
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(stderr, err)
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return 127
		}
		return 126
	}
	ended := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-signals:
				if s == os.Interrupt && terminal(stdin) {
					continue // the terminal gave it to the command too
				}
				_ = cmd.Process.Signal(s)
			case <-ended:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(ended)
	out.end()
	errs.end()
	if cmd.ProcessState == nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if st, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && st.Signaled() {
		return 128 + int(st.Signal())
	}
	return cmd.ProcessState.ExitCode()
}

func terminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

// maskedWriter writes to w without the secrets. It holds the last of a text back, in which a secret could
// begin, until the command prints more or pauses: a prompt has to be seen.
type maskedWriter struct {
	w     io.Writer
	mu    sync.Mutex
	s     *mask.Stream
	pause *time.Timer
}

// maskedPause is how long the command prints nothing before all it printed is written.
const maskedPause = 100 * time.Millisecond

func (m *maskedWriter) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pause == nil {
		m.pause = time.AfterFunc(maskedPause, m.end)
	} else {
		m.pause.Reset(maskedPause)
	}
	if told := m.s.Next(p); len(told) > 0 {
		if _, err := m.w.Write(told); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (m *maskedWriter) end() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pause != nil {
		m.pause.Stop()
	}
	if rest := m.s.Rest(); len(rest) > 0 {
		_, _ = m.w.Write(rest)
	}
}

// vaultClient reads the vault over Beacon's REST API.
type vaultClient struct {
	base, token string
	run, reason string // BEACON_RUN and BEACON_REASON, as over SSH
	http        *http.Client
}

func vaultClientOf(getenv func(string) string) (*vaultClient, error) {
	base, token := strings.TrimRight(getenv("BEACON_URL"), "/"), strings.TrimSpace(getenv("BEACON_TOKEN"))
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil {
		return nil, errors.New("set BEACON_URL to Beacon's address, such as https://beacon.example.com")
	}
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("set BEACON_TOKEN to the agent's token")
	}
	return &vaultClient{base: base, token: token, run: getenv(store.RunEnv), reason: getenv(store.ReasonEnv), http: &http.Client{
		// The token and the secrets are for the address given alone.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *vaultClient) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.run != "" {
		req.Header.Set(store.RunHeader, c.run)
	}
	if reason := store.CleanReason(c.reason); reason != "" {
		req.Header.Set(store.ReasonHeader, reason)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var e struct{ Error, Code string }
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			return fmt.Errorf("%s answered %s: is BEACON_URL Beacon's address?", c.base, res.Status)
		}
		return fmt.Errorf("%s: %s", e.Code, e.Error)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("%s did not answer as Beacon does: is BEACON_URL its address?", c.base)
	}
	return nil
}

// values reads what each -env names, each item once, with what to take out of the command's output.
func (c *vaultClient) values(ctx context.Context, want envSecrets) ([]string, []mask.Secret, error) {
	var list struct {
		Items []vault.Item `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/vault/items", nil, &list); err != nil {
		return nil, nil, err
	}
	read := map[string]vault.Item{}
	out := make([]string, 0, len(want))
	var hide []mask.Secret
	for _, w := range want {
		id, field, err := itemNamed(list.Items, w.item)
		if err != nil {
			return nil, nil, err
		}
		it, ok := read[id]
		if !ok {
			if err := c.do(ctx, http.MethodPost, "/api/v1/vault/items/"+url.PathEscape(id)+"/reveal", vault.RevealInput{Reason: "vault run"}, &it); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", w.item, err)
			}
			read[id] = it
		}
		value, masks, err := it.Take(field)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", w.item, err)
		}
		if strings.ContainsRune(value, 0) {
			return nil, nil, fmt.Errorf("%s: a value with a NUL character does not go in an environment variable", w.item)
		}
		out, hide = append(out, value), append(hide, masks...)
	}
	return out, hide, nil
}

// itemNamed is the item ref names, by its id or its name, whole or before its last colon, where the rest
// is a field.
func itemNamed(items []vault.Item, ref string) (id, field string, err error) {
	refs := [][2]string{{ref, ""}}
	if i := strings.LastIndex(ref, ":"); i > 0 {
		refs = append(refs, [2]string{ref[:i], ref[i+1:]})
	}
	for _, r := range refs {
		var named []string
		for _, it := range items {
			if it.ID == r[0] {
				return it.ID, r[1], nil
			}
			if it.Name == r[0] {
				named = append(named, it.ID)
			}
		}
		switch len(named) {
		case 0:
		case 1:
			return named[0], r[1], nil
		default:
			return "", "", fmt.Errorf("%d items are called %q: name one by its id, %s", len(named), r[0], strings.Join(named, " or "))
		}
	}
	return "", "", fmt.Errorf("no item called %q is granted to you", ref)
}
