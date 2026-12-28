package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/kv"
	"github.com/openlinkos/beacon/internal/oauth"
	"github.com/openlinkos/beacon/internal/store"
)

// `beacon login` signs an agent's command line in as MCP clients sign in: OAuth's authorization code with PKCE, to a
// port on the loopback interface. The person allows it on Beacon's own consent page, where they choose the agent, and
// no token passes through a terminal, a chat or an environment. What it gets is kept in a file of the user's alone:
// an access token that lasts an hour and a refresh token that each use replaces, both ended by `beacon logout`, on the
// agent's page or when the time the person allowed is over. BEACON_TOKEN, where it is set, comes first.

const loginUsage = `beacon login https://BEACON [-agent NAME] [-no-browser]
beacon logout [https://BEACON]`

const (
	loginWait   = 10 * time.Minute // for the person to sign in and allow it
	loginEarly  = 2 * time.Minute  // before its end an access token is replaced
	lockWait    = 45 * time.Second // for another process that is replacing the token: longer than its request takes
	maxAnswered = 1 << 20
)

// signIn is an agent's sign-in to one Beacon.
type signIn struct {
	Agent   string    `json:"agent"`
	Client  string    `json:"client_id"`
	Access  string    `json:"access_token"`
	Until   time.Time `json:"access_until"`
	Refresh string    `json:"refresh_token"`
}

// loginClient sends tokens to the address given alone: a redirect is an answer.
var loginClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// login is `beacon login`. open shows an address in the person's browser.
func login(args []string, stdin io.Reader, stdout, stderr io.Writer, open func(address string) error) int {
	var address string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		address, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	agent := fs.String("agent", "", "the agent to sign in as, which the page then has chosen")
	quiet := fs.Bool("no-browser", false, "print the page's address and open nothing")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if address == "" && fs.NArg() == 1 {
		address = fs.Arg(0)
	} else if fs.NArg() > 0 {
		fmt.Fprintln(stderr, loginUsage)
		return 2
	}
	base, err := beaconAddress(cmp.Or(address, os.Getenv("BEACON_URL")))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	kept, err := readSignIns()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *agent == "" {
		*agent = kept[base].Agent
	}
	if *quiet {
		open = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), loginWait)
	defer cancel()
	if !terminal(stdin) {
		stdin = nil
	}
	in, person, err := newSignIn(ctx, base, *agent, stdin, stdout, open)
	var before signIn
	if err == nil {
		err = changeSignIns(ctx, func(all map[string]signIn) error { before, all[base] = all[base], in; return nil })
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := before.end(ctx, base); err != nil {
		fmt.Fprintf(stderr, "the sign-in before this one could not be ended: %v\n", err)
	}
	fmt.Fprintf(stdout, "signed in to %s as agent %s of %s\n", base, in.Agent, person)
	return 0
}

// logout is `beacon logout`: it ends the sign-in at Beacon and forgets it here.
func logout(args []string, stdout, stderr io.Writer) int {
	address := strings.Join(args, " ") // one, or none
	if len(args) > 1 || strings.HasPrefix(address, "-") {
		fmt.Fprintln(stderr, loginUsage)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	kept, err := readSignIns()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	base, err := signedInAt(kept, cmp.Or(address, os.Getenv("BEACON_URL")))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var ended error
	err = changeSignIns(ctx, func(all map[string]signIn) error {
		ended = all[base].end(ctx, base)
		delete(all, base)
		return nil
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if ended != nil {
		fmt.Fprintf(stderr, "forgotten here, but Beacon could not be told: end the sign-in on the agent's page. %v\n", ended)
		return 1
	}
	fmt.Fprintf(stdout, "signed out of %s\n", base)
	return 0
}

// end ends the sign-in at the Beacon at base, with every token of it.
func (in signIn) end(ctx context.Context, base string) error {
	if in.Refresh == "" { // it ended already
		return nil
	}
	_, err := askOAuth(ctx, base+oauth.RevokePath, url.Values{"token": {in.Refresh}, "client_id": {in.Client}})
	return err
}

// beaconAddress is Beacon's address as a person or an agent writes it, with or without https:// and the /mcp an MCP
// client has.
func beaconAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s != "" && !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("give Beacon's address, such as https://beacon.example.com")
	}
	u.Host = strings.ToLower(u.Host)
	return strings.TrimSuffix(strings.TrimRight(u.String(), "/"), oauth.MCPPath), nil
}

// newSignIn has a person allow a new sign-in to the Beacon at base, as the agent called agent when they leave it chosen,
// and says whose agent it became. typed is what they write in their terminal, nil without one.
func newSignIn(ctx context.Context, base, agent string, typed io.Reader, stdout io.Writer, open func(string) error) (in signIn, person string, err error) {
	var server struct {
		Issuer string `json:"issuer"`
	}
	if err := getJSON(ctx, base+oauth.MetadataPath, "", &server); err != nil {
		return in, "", err
	}
	if server.Issuer != base { // whoever answers for another is not the one the person means (RFC 8414)
		return in, "", fmt.Errorf("the Beacon at %s is %s: sign in there", base, store.CleanText(server.Issuer, 200, false))
	}
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return in, "", err
	}
	defer func() { _ = l.Close() }()
	redirect := "http://" + l.Addr().String() + "/callback"
	host, _ := os.Hostname()
	registration, _ := json.Marshal(map[string]any{"client_name": strings.TrimSpace("beacon on " + host), "redirect_uris": []string{redirect},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none"})
	var client struct {
		ID string `json:"client_id"`
	}
	if err := postJSON(ctx, base+oauth.RegisterPath, registration, &client); err != nil {
		return in, "", err
	}
	verifier, err := api.RandomCode()
	if err != nil {
		return in, "", err
	}
	state, err := api.RandomCode()
	if err != nil {
		return in, "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	ask := url.Values{"response_type": {"code"}, "client_id": {client.ID}, "redirect_uri": {redirect}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
	if agent != "" {
		ask.Set("login_hint", agent)
	}
	page := base + oauth.AuthorizePath + "?" + ask.Encode()
	fmt.Fprintf(stdout, "Allow the sign-in in a browser:\n\n  %s\n\n", page)
	if open != nil {
		go func() { _ = open(page) }() // some wait until the browser is closed; the address is there without it
	}
	code, err := allowedCode(ctx, l, base, state, typed, stdout)
	if err != nil {
		return in, "", err
	}
	in, err = tokensOf(ctx, base, client.ID, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err != nil {
		return in, "", err
	}
	var me struct{ Agent, Username string }
	if err := getJSON(ctx, base+"/api/v1/me", in.Access, &me); err != nil {
		return in, "", err
	}
	in.Agent = me.Agent
	return in, me.Username, nil
}

// allowedCode waits for the browser to come back to l with the person's answer. Where the browser runs on another
// computer it cannot, and the person at a terminal pastes the address it ended on.
func allowedCode(ctx context.Context, l net.Listener, issuer, state string, typed io.Reader, stdout io.Writer) (string, error) {
	type answer struct {
		code string
		err  error
	}
	answers := make(chan answer, 1)
	// take reads an answer, and reports whether it is one to this question. The first counts.
	take := func(q url.Values) (ours bool, err error) {
		if q.Get("state") != state || q.Get("iss") != issuer {
			return false, errors.New("this is no answer to this sign-in")
		}
		a := answer{code: q.Get("code")}
		if a.code == "" {
			a.err = errors.New("not signed in: " + store.CleanText(q.Get("error")+" "+q.Get("error_description"), 300, false))
		}
		select {
		case answers <- a:
		default:
		}
		return true, a.err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		ours, err := take(r.URL.Query())
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case !ours:
			http.Error(w, err.Error(), http.StatusBadRequest)
		case err != nil:
			_, _ = io.WriteString(w, "Not signed in. You can close this page.\n")
		default:
			_, _ = io.WriteString(w, "Signed in. You can close this page.\n")
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(l) }()
	defer func() {
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second) // the browser gets its page
		defer cancel()
		_ = srv.Shutdown(done)
	}()
	if typed != nil {
		fmt.Fprintln(stdout, "If the browser is on another computer, it ends on an address that does not open: paste that address here.")
		go func() {
			lines := bufio.NewScanner(typed)
			for lines.Scan() {
				if u, err := url.Parse(strings.TrimSpace(lines.Text())); err == nil {
					if ours, _ := take(u.Query()); ours {
						return
					}
				}
				fmt.Fprintln(stdout, "That is not the address: it begins with http://127.0.0.1 and has a code in it.")
			}
		}()
	}
	select {
	case a := <-answers:
		return a.code, a.err
	case <-ctx.Done():
		return "", errors.New("nobody allowed the sign-in in time: start again")
	}
}

// openBrowser shows an address in the person's browser.
func openBrowser(address string) error {
	command := []string{"xdg-open", address}
	switch runtime.GOOS {
	case "darwin":
		command = []string{"open", address}
	case "windows":
		command = []string{"rundll32", "url.dll,FileProtocolHandler", address}
	}
	return exec.CommandContext(context.Background(), command[0], command[1:]...).Run() //nolint:gosec // the page's address, made here
}

// oauthRefusal is an error of the token endpoint, by its code.
type oauthRefusal struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e oauthRefusal) Error() string {
	if e.Description == "" {
		return e.Code
	}
	return e.Code + ": " + e.Description
}

// tokensOf asks the token endpoint of the Beacon at base for what form is worth.
func tokensOf(ctx context.Context, base, client string, form url.Values) (signIn, error) {
	form.Set("client_id", client)
	asked := time.Now()
	b, err := askOAuth(ctx, base+oauth.TokenPath, form)
	if err != nil {
		return signIn{}, err
	}
	var out struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Lasts   int    `json:"expires_in"`
	}
	if json.Unmarshal(b, &out) != nil || out.Access == "" || out.Refresh == "" {
		return signIn{}, notBeacon(base)
	}
	return signIn{Client: client, Access: out.Access, Refresh: out.Refresh, Until: asked.Add(time.Duration(out.Lasts) * time.Second).UTC()}, nil
}

func notBeacon(base string) error {
	return fmt.Errorf("%s did not answer as Beacon does: is it Beacon's address?", base)
}

func askOAuth(ctx context.Context, address string, form url.Values) ([]byte, error) {
	return answered(ctx, http.MethodPost, address, "application/x-www-form-urlencoded", "", []byte(form.Encode()))
}

func getJSON(ctx context.Context, address, token string, out any) error {
	b, err := answered(ctx, http.MethodGet, address, "", token, nil)
	if err == nil && json.Unmarshal(b, out) != nil {
		err = notBeacon(address)
	}
	return err
}

func postJSON(ctx context.Context, address string, body []byte, out any) error {
	b, err := answered(ctx, http.MethodPost, address, "application/json", "", body)
	if err == nil && json.Unmarshal(b, out) != nil {
		err = notBeacon(address)
	}
	return err
}

// answered sends one request to Beacon and gives the body of a good answer.
func answered(ctx context.Context, method, address, contentType, token string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body)) //nolint:gosec // the address of Beacon the caller gives
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := loginClient.Do(req) //nolint:gosec // as above
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswered))
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= http.StatusBadRequest {
		var no oauthRefusal
		if json.Unmarshal(b, &no) == nil && no.Code != "" {
			return nil, no
		}
	}
	if res.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("%s answered %s: is it Beacon's address?", address, res.Status)
	}
	return b, nil
}

// ---- what is kept

// signInsPath is the file of the sign-ins, in the user's own configuration.
func signInsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "beacon", "sign-ins.json"), nil
}

// readSignIns are the sign-ins kept, by Beacon's address. A file others may read is refused: they may have.
func readSignIns() (map[string]signIn, error) {
	all := map[string]signIn{}
	path, err := signInsPath()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path) //nolint:gosec // in the user's configuration
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("others on this computer may read %s: end its sign-ins on the agent's page, remove it and sign in again", path)
	}
	if err := json.NewDecoder(io.LimitReader(f, maxAnswered)).Decode(&all); err != nil {
		return nil, fmt.Errorf("%s cannot be read: remove it and sign in again", path)
	}
	return all, nil
}

// changeSignIns changes the sign-ins kept, one process at a time: a refresh token works once, and one that is sent
// again ends its sign-in.
func changeSignIns(ctx context.Context, change func(map[string]signIn) error) error {
	path, err := signInsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // in the user's configuration
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	for wait := time.After(lockWait); kv.TryLock(lock) != nil; {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-wait:
			return fmt.Errorf("another beacon keeps %s", path+".lock")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	all, err := readSignIns()
	if err != nil {
		return err
	}
	before := maps.Clone(all)
	failed := change(all)
	if maps.Equal(before, all) {
		return failed
	}
	b, err := json.MarshalIndent(all, "", "  ") //nolint:gosec // for the file of the user's alone
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".sign-ins-*") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	err = errors.Join(err, f.Sync(), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return failed
}

// signedInAt is the Beacon meant by address among those signed in to; none: the only one.
func signedInAt(all map[string]signIn, address string) (string, error) {
	if address == "" {
		switch known := slices.Sorted(maps.Keys(all)); len(known) {
		case 0:
			return "", errors.New("not signed in: run beacon login https://BEACON, or set BEACON_URL and BEACON_TOKEN")
		case 1:
			return known[0], nil
		default:
			return "", errors.New("signed in to " + strings.Join(known, " and ") + ": set BEACON_URL to the one you mean")
		}
	}
	base, err := beaconAddress(address)
	if err != nil {
		return "", err
	}
	if _, ok := all[base]; !ok {
		return "", fmt.Errorf("not signed in to %s: run beacon login %s, or set BEACON_TOKEN", base, base)
	}
	return base, nil
}

// signedIn is the address and an access token of the sign-in to the Beacon at address (none: the only one there is),
// replaced when it is about to end, or is the one Beacon refused.
func signedIn(ctx context.Context, address, refused string) (base, token string, err error) {
	good := func(in signIn) bool { return time.Until(in.Until) > loginEarly && in.Access != refused }
	all, err := readSignIns()
	if err != nil {
		return "", "", err
	}
	if base, err = signedInAt(all, address); err != nil {
		return "", "", err
	}
	if in := all[base]; good(in) {
		return base, in.Access, nil
	}
	over := fmt.Errorf("the sign-in to %s has ended: run beacon login %s", base, base)
	err = changeSignIns(ctx, func(all map[string]signIn) error {
		in, ok := all[base]
		if !ok {
			return over
		}
		if token = in.Access; good(in) { // another process did
			return nil
		}
		if in.Refresh == "" {
			return over
		}
		next, err := tokensOf(ctx, base, in.Client, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {in.Refresh}})
		if no, ok := errors.AsType[oauthRefusal](err); ok && no.Code == "invalid_grant" {
			in.Access, in.Refresh, in.Until = "", "", time.Time{} // the agent's name stays for the next one
			all[base] = in
			return over
		}
		if err != nil {
			return err
		}
		next.Agent = in.Agent
		all[base], token = next, next.Access
		return nil
	})
	return base, token, err
}
