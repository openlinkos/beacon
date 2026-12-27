package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil"
)

// filledEnv is wholeServer with alice's agent root, which has the owner role and edits her collection Ops, and
// alice signed in, who fills in what root asks for.
type filledEnv struct {
	t     *testing.T
	e     *testutil.Env
	s     *Server
	c     client
	alice *browser
	root  string
	ops   string          // the collection's id
	log   *testutil.Heard // the default log
}

func newFilledEnv(t *testing.T) *filledEnv {
	t.Helper()
	x := &filledEnv{t: t, log: testutil.Listen(t)}
	x.e, x.s, x.c = wholeServer(t)
	x.e.Store.SetInputKey(twoFactorKey(t))
	x.e.Store.SetMachineLoginKey(twoFactorKey(t))
	x.e.Bridge.SetCallbackKey(twoFactorKey(t))
	x.root = agentOf(t, x.e, "root", "alice", store.PresetOwner)
	x.alice = &browser{c: x.c}
	x.must(200, x.alice, "POST", "sign-in", `{"username": "alice", "password": "correct horse battery"}`)
	x.ops = x.must(201, x.alice, "POST", "vault/collections", `{"name": "Ops"}`)["id"].(string)
	for _, what := range []string{`"collection_id": "` + x.ops + `"`, `"personal": true`} {
		x.must(201, x.alice, "POST", "vault/grants", `{"agent": "root", `+what+`, "mode": "edit", "until": "`+time.Now().Add(20*24*time.Hour).UTC().Format(time.RFC3339)+`"}`)
	}
	return x
}

func (x *filledEnv) must(want int, b *browser, method, path, body string) map[string]any {
	x.t.Helper()
	code, out := b.do(method, "/api/v1/"+path, body)
	if code != want {
		x.t.Fatalf("%s %s: %d %v", method, path, code, out)
	}
	return out
}

// ask has root ask for v in body.
func (x *filledEnv) ask(method, path, body string) string {
	x.t.Helper()
	code, out := x.c.do("POST", "/api/v1/inputs", x.root, strings.Replace(asked(method, "/api/v1/"+path, body), `"label": "Value"`, `"label": "Value", "multiline": true`, 1))
	id, _ := out["id"].(string)
	if code != 201 {
		x.t.Errorf("asking for %s %s %s: %d %v", method, path, body, code, out)
	}
	return id
}

// quoting is an SSH server that lets anybody in and says back what it was given, on a line of its own, before it
// fails: the machine a login is given to that repeats it.
func quoting(t *testing.T) (address, hostKey string) {
	t.Helper()
	key := testutil.Signer(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				given := ""
				cfg := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) { given = string(pw); return nil, nil }}
				cfg.AddHostKey(key)
				_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nch := range chans {
					ch, in, err := nch.Accept()
					if err != nil {
						return
					}
					go func() {
						for r := range in {
							_ = r.Reply(r.Type == "exec", nil)
							if r.Type == "exec" {
								_, _ = fmt.Fprintln(ch, "sh: not for "+given)
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
								_ = ch.Close()
							}
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String(), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))
}

// quotingFeishu is a Feishu app whose API refuses with what it was signed in with.
type quotingFeishu struct {
	feishu.API
	id, secret string
}

func (f quotingFeishu) SendCard(context.Context, string, feishu.Card, string) (string, error) {
	return "", errors.New("no app " + f.id + " with " + f.secret)
}

// clientKey is a client certificate and its key, as PEM.
func clientKey(t *testing.T) (cert, key string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	of := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, of, of, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
}

// A secretCall is an operation that takes a secret, with the body an agent asks for it in: v stands for the value, and
// TRY for a letter of its own each time. good is a value it takes, for the field as openapi.yaml marks it, and goes is
// what the person is told of where it goes: a server, or what the sentence says instead of one (TestDialogSaysWhere).
type secretCall struct{ route, path, body, good, field, goes string }

// What the sentence says of a value that is sent to no server the call names.
const (
	itsAddress = "as the address "
	signsOnly  = "to sign "
	nowhere    = " sent nowhere."
	keptInOps  = "Kept in “Ops”"
)

func (c secretCall) String() string { return c.route + " " + c.field + " " + c.path }

// askCall has root ask for the value of c.
func (x *filledEnv) askCall(c secretCall, try string) string {
	x.t.Helper()
	method, _, _ := strings.Cut(c.route, " ")
	return x.ask(method, c.path, strings.ReplaceAll(c.body, "TRY", try))
}

// everySecret is a filledEnv with something of every kind that keeps a secret, and a call for each field of each
// operation that takes one, in the same order every time.
type everySecret struct {
	*filledEnv
	calls []secretCall
	items map[string]string // the vault items, by type
	open  []string          // the values that are no secret themselves: a certificate, and a kubeconfig, mostly its cluster's address
	seen  atomic.Int32      // the test messages that were sent
}

func newEverySecret(t *testing.T) *everySecret {
	t.Helper()
	x := &everySecret{filledEnv: newFilledEnv(t)}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { // says back what it got
		b, _ := io.ReadAll(r.Body)
		x.seen.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, "no: %s %v %s", r.URL, r.Header, b)
	}))
	t.Cleanup(receiver.Close)

	ch, err := channels.New(channels.Deps{Store: x.e.Store, Bridge: x.e.Bridge, Key: make([]byte, 32), Feishu: func(id, secret, _ string) feishu.API { return quotingFeishu{id: id, secret: secret} }})
	if err != nil {
		t.Fatal(err)
	}
	x.s.Channels = ch
	address, hostKey := quoting(t)
	for _, name := range []string{"fresh", "spare"} {
		if err := x.e.Store.PutMachine(store.Machine{Name: name, Address: address, User: "beacon", HostKey: hostKey}); err != nil {
			t.Fatal(err)
		}
	}
	x.must(201, x.alice, "POST", "machines", `{"name": "switch-1", "address": "192.0.2.20", "protocol": "telnet"}`)
	x.must(201, x.alice, "POST", "databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com", "accounts": [{"name": "ro"}]}`)
	x.must(201, x.alice, "POST", "kubernetes/clusters", `{"name": "prod", "server": "https://k8s.example.com:6443", "token": "expired-token"}`)
	hook := `{"id": "oncall", "name": "On call", "kind": "webhook", "url": "` + receiver.URL + `"}`
	x.must(200, x.alice, "PATCH", "settings/alerting", `{"settings": {"pushover": {"api": "`+receiver.URL+`"}, "feishu": {"chat_id": "oc_1", "on_call": [{"open_id": "ou_1", "name": "Alice"}]}, "agents": [`+hook+`]},
		"secrets": {"agent_secrets": {"oncall": {"secret": "a-first-secret-of-the-hook"}}, "feishu_app_id": "cli_0", "feishu_app_secret": "s", "pushover_user_key": "k", "pushover_token": "p"}}`)
	x.must(200, x.alice, "PATCH", "settings/email", `{"settings": {"email": {"host": "mail.example.com", "from": "beacon@example.com", "username": "beacon"}}, "secrets": {"email_password": "p"}}`)
	x.must(200, x.alice, "PATCH", "settings/storage", `{"settings": {"victoriametrics": {"url": "https://metrics.example.com", "username": "beacon"}}, "secrets": {"victoriametrics_password": "p"}}`)
	x.must(200, x.alice, "PATCH", "settings/ssh", `{"settings": {"ssh": {"recordings_s3": {"endpoint": "https://s3.example.com", "region": "eu", "bucket": "sessions"}}}, "secrets": {"s3_access_key_id": "a", "s3_secret_access_key": "b"}}`)
	items := map[string]string{}
	for typ, content := range map[string]string{
		"login": `"login": {"username": "ci"}`, "card": `"card": {"brand": "Visa"}`, "identity": `"identity": {"city": "Leeds"}`, "api": `"api": {"endpoint": "https://api.example.com/v1", "secret": "a-first-one"}`,
	} {
		items[typ] = x.must(201, x.alice, "POST", "vault/items", `{"type": "`+typ+`", "name": "An item, `+typ+`", "collection_ids": ["`+x.ops+`"], `+content+`}`)["id"].(string)
	}
	items["ssh_key"] = x.must(201, x.alice, "POST", "vault/items", `{"type": "ssh_key", "name": "An SSH key", "generate_key": true, "collection_ids": ["`+x.ops+`"]}`)["id"].(string)

	cert, key := clientKey(t)
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	sshKey := string(pem.EncodeToMemory(block))
	kubeconfig := "apiVersion: v1\nkind: Config\ncurrent-context: c\nclusters: [{name: k, cluster: {server: \"https://other.example.com:6443\"}}]\nusers: [{name: u, user: {token: kube-config-token-7731}}]\ncontexts: [{name: c, context: {cluster: k, user: u}}]\n"
	const v = `{"$input": "v"}`
	host := strings.TrimPrefix(receiver.URL, "http://")
	calls := []secretCall{
		{"PUT /agents/{name}/callback", "agents/codex/callback", `{"url": "` + receiver.URL + `", "secret": ` + v + `}`, "a-callback-secret-of-24-characters", "secret", host},
		{"PUT /databases/{name}/accounts/{account}/login", "databases/orders/accounts/ro/login", `{"user": "orders_ro", "password": ` + v + `}`, "pa55-for-orders", "password", "db.example.com:5432"},
		{"POST /kubernetes/clusters", "kubernetes/clusters", `{"name": "one-TRY", "server": "https://one.example.com:6443", "token": ` + v + `}`, "token-of-cluster-one", "token", "one.example.com:6443"},
		{"POST /kubernetes/clusters", "kubernetes/clusters", `{"name": "two-TRY", "kubeconfig": ` + v + `}`, kubeconfig, "kubeconfig", "sent to the server it names."},
		{"POST /kubernetes/clusters", "kubernetes/clusters", `{"name": "three-TRY", "server": "https://three.example.com:6443", "client_certificate": ` + jsonOf(cert) + `, "client_key": ` + v + `}`, key, "client_key", "three.example.com:6443"},
		{"POST /kubernetes/clusters", "kubernetes/clusters", `{"name": "four-TRY", "server": "https://four.example.com:6443", "client_key": ` + jsonOf(key) + `, "client_certificate": ` + v + `}`, cert, "client_certificate", "four.example.com:6443"},
		{"PATCH /kubernetes/clusters/{name}", "kubernetes/clusters/prod", `{"token": ` + v + `}`, "a-newer-token-of-prod", "token", "k8s.example.com:6443"},
		{"PATCH /kubernetes/clusters/{name}", "kubernetes/clusters/prod", `{"client_certificate": ` + jsonOf(cert) + `, "client_key": ` + v + `}`, key, "client_key", "k8s.example.com:6443"},
		{"PATCH /kubernetes/clusters/{name}", "kubernetes/clusters/prod", `{"client_key": ` + jsonOf(key) + `, "client_certificate": ` + v + `}`, cert, "client_certificate", "k8s.example.com:6443"},
		{"PUT /machines/{name}/accounts/{account}/login", "machines/switch-1/accounts/beacon/login", `{"username": "admin", "password": ` + v + `}`, "pa55-of-the-switch", "password", "192.0.2.20:23"},
		{"POST /machines/{name}/setup", "machines/fresh/setup", `{"username": "root", "password": ` + v + `}`, "pa55-of-root", "password", address},
		{"POST /machines/{name}/setup", "machines/fresh/setup", `{"username": "admin", "password": "its-own", "sudo_password": ` + v + `}`, "pa55-of-sudo", "sudo_password", address},
		{"POST /machines/{name}/setup", "machines/fresh/setup", `{"username": "root", "private_key": ` + v + `}`, sshKey, "private_key", address},
		{"POST /machines/{name}/setup", "machines/fresh/setup", `{"username": "root", "private_key": ` + jsonOf(sshKey) + `, "passphrase": ` + v + `}`, "a-passphrase-7731", "passphrase", address},
		{"POST /notification-channels/test", "notification-channels/test", `{"name": "Push", "type": "gotify", "settings": {"server_url": "` + receiver.URL + `"}, "secrets": {"app_token": ` + v + `}}`, "gotify-token-7731", "secrets.*", host},
		{"POST /notification-channels/test", "notification-channels/test", `{"name": "Hook", "type": "webhook", "secrets": {"signing_secret": "a-signing-secret-of-24-chars", "url": ` + v + `}}`, receiver.URL + "/hook-7731", "secrets.*", itsAddress},
		{"POST /settings/alerting/test", "settings/alerting/test", `{"channel": "pushover", "secrets": {"pushover_user_key": "a-key", "pushover_token": ` + v + `}}`, "pushover-token-7731", "secrets.pushover_token", host},
		{"POST /settings/alerting/test", "settings/alerting/test", `{"channel": "pushover", "secrets": {"pushover_token": "a-token", "pushover_user_key": ` + v + `}}`, "pushover-key-7731", "secrets.pushover_user_key", host},
		{"POST /settings/alerting/test", "settings/alerting/test", `{"channel": "bark", "secrets": {"bark_url": ` + v + `}}`, receiver.URL + "/bark-7731", "secrets.bark_url", itsAddress},
		{"POST /settings/alerting/test", "settings/alerting/test", `{"channel": "feishu_group_bot", "secrets": {"feishu_webhook_url": ` + v + `}}`, receiver.URL + "/feishu-7731", "secrets.feishu_webhook_url", itsAddress},
		{"POST /settings/alerting/test", "settings/alerting/test", `{"channel": "feishu_group_bot", "secrets": {"feishu_webhook_url": "` + receiver.URL + `", "feishu_webhook_secret": ` + v + `}}`, "feishu-signing-7731", "secrets.feishu_webhook_secret", signsOnly},
		{"POST /settings/alerting/test", "settings/alerting/test", `{"channel": "feishu_app", "settings": {"feishu": {"chat_id": "oc_1"}}, "secrets": {"feishu_app_id": "cli_1", "feishu_app_secret": ` + v + `}}`, "feishu-app-7731", "secrets.feishu_app_secret", "open.feishu.cn"},
		{"POST /settings/alerting/test", "settings/alerting/test", `{"channel": "feishu_app", "settings": {"feishu": {"chat_id": "oc_1"}}, "secrets": {"feishu_app_secret": "s", "feishu_app_id": ` + v + `}}`, "cli_feishu-7731", "secrets.feishu_app_id", "open.feishu.cn"},
		{"POST /vault/logins", "vault/logins", `{"uri": "https://shop.example.com/", "username": "bob", "password": ` + v + `}`, "shop-password-7731", "password", "shop.example.com"},
		{"PUT /vault/items/{id}/password", "vault/items/" + items["login"] + "/password", `{"password": ` + v + `}`, "ci-password-7731", "password", keptInOps},
		{"PUT /vault/items/{id}/totp", "vault/items/" + items["login"] + "/totp", `{"totp": ` + v + `}`, "JBSWY3DPEHPK3PXPJBSWY3DP", "totp", keptInOps},
	}
	for _, how := range []string{"PATCH /settings/{section}", "PUT /settings"} {
		for _, section := range slices.Sorted(maps.Keys(SettingsSections)) {
			for _, name := range SettingsSections[section].secrets {
				path, field := map[string]string{"PATCH /settings/{section}": "settings/" + section, "PUT /settings": "settings"}[how], "secrets.*"
				if name == "agent_secrets" {
					calls = append(calls,
						secretCall{how, path, `{"secrets": {"agent_secrets": {"oncall": {"secret": ` + v + `}}}}`, "the-hook-s-secret-of-24-characters", "secrets.agent_secrets.*.secret", signsOnly},
						secretCall{how, path, `{"secrets": {"agent_secrets": {"oncall": {"header_map": {"X-Api-Key": ` + v + `}}}}}`, "a-header-value-7731", "secrets.agent_secrets.*.header_map.*", host})
					continue
				}
				good := name + "-7731"
				if strings.HasSuffix(name, "_url") {
					good = "https://secret.example.com/" + good
				}
				goes := map[string]string{"email_password": "mail.example.com:587", "victoriametrics_password": "metrics.example.com", "hibp_api_key": "haveibeenpwned.com",
					"s3_access_key_id": "s3.example.com", "s3_secret_access_key": "s3.example.com", "pushover_user_key": host, "pushover_token": host,
					"feishu_app_id": "open.feishu.cn", "feishu_app_secret": "open.feishu.cn", "feishu_verification_token": nowhere, "feishu_encrypt_key": nowhere,
					"feishu_webhook_secret": signsOnly, "feishu_webhook_url": itsAddress, "bark_url": itsAddress, "healthchecks_bridge_url": itsAddress}[name]
				calls = append(calls, secretCall{how, path, `{"secrets": {"` + name + `": ` + v + `}}`, good, field, goes})
			}
		}
	}
	for _, typ := range slices.Sorted(maps.Keys(channels.Providers)) {
		fields := channels.Providers[typ]
		for _, f := range fields {
			if !f.Secret {
				continue
			}
			// what the other fields need is not this test's: those of a save that is refused are looked for as well
			settings, secrets := map[string]any{}, map[string]any{}
			goes := itsAddress
			for _, o := range fields {
				good := map[string]string{"url": "https://provider.example.com/" + o.Name, "email": "ops@example.com", "number": "587"}[o.Kind]
				switch {
				case o.Name == f.Name:
					secrets[o.Name] = map[string]any{"$input": "v"}
				case !o.Required:
				case o.Secret && good != "":
					secrets[o.Name] = good
				case o.Secret:
					secrets[o.Name] = "another-secret-" + o.Name
				case o.Kind == "choice":
					settings[o.Name] = o.Choices[0]
				case good != "":
					settings[o.Name] = good
				default:
					settings[o.Name] = "15550100000"
				}
			}
			switch typ { // what the fields say between them and is not marked
			case "email", "mailgun", "sendgrid", "resend", "brevo":
				settings["from"], settings["to"] = "beacon@example.com", "ops@example.com"
				if typ == "mailgun" {
					settings["domain"] = "mg.example.com"
				}
			case "threema":
				settings["from"], settings["to"] = "*BEACON1", "ECHOECHO"
			case "apprise_api":
				if f.Name != "config_key" && f.Name != "urls" {
					secrets["config_key"] = "ops"
				}
			case "zulip":
				settings["recipients"] = "ops@example.com"
			case "slack":
				if f.Name != "webhook_url" {
					settings["actions"], settings["channel_id"] = "on", "C0123ABCD"
					for _, o := range []string{"bot_token", "app_token"} {
						if o != f.Name {
							secrets[o] = map[string]string{"bot_token": "xoxb-1", "app_token": "xapp-1"}[o]
						}
					}
				}
			}
			good := map[string]string{"slack.bot_token": "xoxb-", "slack.app_token": "xapp-"}[typ+"."+f.Name] + f.Name + "-7731-of-" + typ
			if f.Kind == "url" {
				good = "https://provider.example.com/" + good
			}
			id := strings.ReplaceAll(typ+"-"+f.Name, "_", "-") + "-TRY"
			if f.Signs {
				goes = signsOnly
			} else if f.Kind != "url" {
				at, _ := channels.SentTo(typ, texts(settings), texts(secrets)) // which goes there by TestSentToIsWhereItSends
				goes = serverName(at)
			}
			body, _ := json.Marshal(map[string]any{"id": id, "name": id, "type": typ, "settings": settings, "secrets": secrets})
			calls = append(calls, secretCall{"POST /notification-channels", "notification-channels", string(body), good, "secrets.*", goes})
		}
	}
	calls = append(calls, secretCall{"PUT /notification-channels/{id}", "notification-channels/ops", `{"name": "Ops", "type": "discord", "secrets": {"webhook_url": ` + v + `}}`, "https://discord.example.com/hook-7731", "secrets.*", itsAddress})
	x.must(201, x.alice, "POST", "notification-channels", `{"id": "ops", "name": "Ops", "type": "discord", "secrets": {"webhook_url": "https://discord.example.com/first"}}`)
	contents := []struct{ typ, body, good, field string }{
		{"login", `"login": {"password": ` + v + `}`, "login-password-7731", "login.password"},
		{"login", `"login": {"totp": ` + v + `}`, "KRSXG5CTMVRXEZLUKRSXG5CT", "login.totp"},
		{"card", `"card": {"number": ` + v + `}`, "4000 0566 5566 5556", "card.number"},
		{"card", `"card": {"code": ` + v + `}`, "code-7731", "card.code"},
		{"identity", `"identity": {"ssn": ` + v + `}`, "ssn-900-7731", "identity.ssn"},
		{"identity", `"identity": {"passport_number": ` + v + `}`, "passport-7731", "identity.passport_number"},
		{"identity", `"identity": {"license_number": ` + v + `}`, "licence-7731", "identity.license_number"},
		{"api", `"api": {"endpoint": "https://api.example.com/v1", "secret": ` + v + `}`, "api-secret-7731", "api.secret"},
		{"ssh_key", `"ssh_key": {"private_key": ` + v + `}`, sshKey, "ssh_key.private_key"},
		{"login", `"fields": [{"name": "PIN", "type": "hidden", "value": ` + v + `}]`, "hidden-7731", "fields[].value (type hidden)"},
	}
	for _, c := range contents {
		calls = append(calls,
			secretCall{"POST /vault/items", "vault/items", `{"type": "` + c.typ + `", "name": "Another, ` + c.typ + `", "collection_ids": ["` + x.ops + `"], ` + c.body + `}`, c.good, c.field, keptInOps},
			secretCall{"PATCH /vault/items/{id}", "vault/items/" + items[c.typ], `{` + c.body + `}`, c.good, c.field, keptInOps})
	}

	x.calls, x.items, x.open = calls, items, []string{cert, kubeconfig}
	for _, o := range x.s.Operations() {
		if o.Person {
			continue
		}
		for _, field := range secretFields(o.Body) {
			if !slices.ContainsFunc(calls, func(c secretCall) bool {
				method, route, _ := strings.Cut(c.route, " ")
				return o.Name() == method+" "+prefix+strings.TrimPrefix(route, "/") && c.field == field
			}) {
				t.Errorf("%s takes a secret in %s, which has no call here", o.Name(), field)
			}
		}
	}
	return x
}

// everyCall gives each the calls of everySecret by their number, in parts that run side by side, each with a server of
// its own: they are a few hundred, and one after the other they were a quarter of what this package's tests took. It is
// over when all of them are.
func everyCall(t *testing.T, each func(t *testing.T, x *everySecret, calls map[int]secretCall)) {
	t.Helper()
	const parts = 4
	var mu sync.Mutex
	var all []string // what the calls are, which every part has in the same order
	made := map[int]bool{}
	t.Run("calls", func(t *testing.T) {
		for part := range parts {
			t.Run(fmt.Sprint(part), func(t *testing.T) {
				t.Parallel()
				x := newEverySecret(t)
				calls, names := map[int]secretCall{}, make([]string, len(x.calls))
				mu.Lock()
				for i, c := range x.calls {
					if names[i] = c.route + " " + c.field; c.route == "POST /notification-channels" {
						names[i] += " " + c.good // which names the type
					}
					if i%parts == part {
						calls[i], made[i] = c, true
					}
				}
				if all == nil {
					all = names
				}
				same := slices.Equal(all, names)
				mu.Unlock()
				if !same {
					t.Fatal("the parts number the calls differently, so some may be left out")
				}
				each(t, x, calls)
			})
		}
	})
	if len(made) != len(all) || len(all) == 0 {
		t.Errorf("%d of %d calls were made", len(made), len(all))
	}
}

// TestFilledSecretIsNowhere: whatever field a secret is asked for, and whether the operation takes the value or
// refuses it, neither the database in the open, nor a log, the chat, the outcome whoever asked reads, nor any answer
// about the object has it afterwards. Each field openapi.yaml marks as taking one is tried (everySecret). Every value is
// filled in first and all of them are looked for at the end, in all that was written meanwhile: the database is searched
// once, not once a value.
func TestFilledSecretIsNowhere(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	kept, took, seen := map[string]bool{}, map[string]bool{}, int32(0)
	everyCall(t, func(t *testing.T, x *everySecret, calls map[int]secretCall) {
		by := x.nowhere(t, calls)
		mu.Lock()
		defer mu.Unlock()
		for _, c := range calls {
			kept[c.route+" "+c.field] = !strings.HasSuffix(c.route, "/setup")
		}
		maps.Copy(took, by)
		seen += x.seen.Load()
	})
	for what, must := range kept { // nothing is proved by an operation that refuses what it should take
		if must && !took[what] {
			t.Errorf("%s took no value", what)
		}
	}
	if seen == 0 {
		t.Error("no test message was sent")
	}
}

// nowhere fills in a value that is refused and one that is taken for each of the calls, and looks for all of them; what
// took one, by route and field.
func (x *everySecret) nowhere(t *testing.T, calls map[int]secretCall) (took map[string]bool) {
	written := journal(t, x.e)
	bad := func(n int) string { return fmt.Sprintf(`Grep-Me <&"'\ 77%04d`, n) } // no field's form, and written differently in JSON
	all, secret := finder{}, finder{}
	outcomes := map[string]string{}
	took = map[string]bool{}
	for i, c := range calls {
		all.add(c.String()+", refused", bad(i))
		all.add(c.String(), c.good)
		secret.add(c.String()+", refused", bad(i))
		if !slices.Contains(x.open, c.good) {
			secret.add(c.String(), c.good)
		}
		for try, value := range map[string]string{"a": bad(i), "b": c.good} {
			id := x.askCall(c, try)
			if id == "" {
				continue
			}
			code, done := x.alice.fill(id, "v", value)
			refused := done["status"] == 400.0 || done["status"] == 422.0
			if code != 200 || done["state"] != map[bool]string{false: "done", true: "open"}[refused] {
				t.Fatalf("%s: %d %v", c, code, done)
			}
			if done["status"].(float64) < 300 && value == c.good {
				took[c.route+" "+c.field] = true
			}
			_, read := x.c.do("GET", "/api/v1/inputs/"+id, x.root, "")
			if refused && (read["code"] == nil || read["error"] != nil || read["error_input"] != nil || read["status"] != nil || read["use"] != nil) {
				t.Errorf("%s: whoever asked reads more of the refusal than its code: %v", c, read)
			}
			if a, ok := read["answer"].(map[string]any); ok {
				for key := range a {
					if key != "id" && key != "name" && key != "version" {
						t.Errorf("%s: the outcome has the answer's %s: %v", c, key, a)
					}
				}
			}
			outcomes["the outcome of "+c.String()+" "+try] = jsonText(read)
			if refused { // an agent has only so many open at once
				x.must(200, x.alice, "POST", "inputs/"+id+"/decline", "")
			}
		}
	}

	look := func(f finder, where, text string) {
		for _, found := range f.in(text) {
			t.Errorf("%s has the value of %s", where, found)
		}
	}
	for where, text := range written() {
		look(all, where, text)
	}
	for where, text := range outcomes {
		look(all, where, text)
	}
	look(all, "the chat", strings.Join(x.e.Bot.Texts, "\n"))
	look(secret, "the log", x.log.String())
	// nor does any answer about what was changed have one, for the agent that asked
	for _, path := range []string{"audit?limit=500", "timeline", "agents/codex", "databases", "databases/orders", "kubernetes/clusters", "kubernetes/clusters/prod", "machines", "machines/switch-1", "machines/fresh",
		"notification-channels", "settings", "settings/alerting", "settings/email", "settings/ssh", "settings/storage", "settings/general", "settings/vault", "vault/items", "vault/items/" + x.items["login"],
		"vault/items/" + x.items["card"], "vault/items/" + x.items["identity"], "vault/items/" + x.items["api"], "vault/items/" + x.items["ssh_key"], "vault/items/" + x.items["login"] + "/history", "inputs"} {
		code, text := x.c.raw("GET", "/api/v1/"+path, x.root)
		if code != 200 {
			t.Errorf("GET %s: %d %s", path, code, text)
		}
		look(secret, "GET "+path, text)
	}
	return took
}

// TestFinderFinds: what TestFilledSecretIsNowhere looks with finds a value wherever and however it is written.
func TestFinderFinds(t *testing.T) {
	t.Parallel()
	e := testutil.New(t)
	written := journal(t, e)
	const quoted, lines = `a "quoted" value 7731`, "first\nthe longest line of them\nlast"
	f := finder{}
	f.add("quoted", quoted)
	f.add("lines", lines)
	for text, want := range map[string]string{
		"it is " + quoted + ".": "quoted", jsonText(map[string]any{"v": quoted}): "quoted", "x" + base64.StdEncoding.EncodeToString([]byte(quoted)): "quoted",
		"cut: the longest line of them": "lines", base64.StdEncoding.EncodeToString([]byte(lines)): "lines",
		quoted + lines: "lines quoted", quoted[1:] + quoted[:len(quoted)-1]: "", "": "", "the ": "",
	} {
		if got := f.in(text); strings.Join(got, " ") != want {
			t.Errorf("in %q: %q, not %q", text, got, want)
		}
	}
	// also what is written over and removed before anybody looks, and what is on record
	const id = "a1b2c3"
	for _, v := range []string{quoted, "something else"} {
		if err := e.Store.PutChannel(store.NotificationChannel{ID: id, Name: v}, nil, store.AuditEntry{Actor: "alice", Action: "channel.create", Detail: v + ", said"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Store.DeleteChannel(id, store.AuditEntry{Actor: "alice", Action: "channel.delete"}); err != nil {
		t.Fatal(err)
	}
	var where []string
	for in, text := range written() {
		if len(f.in(text)) > 0 {
			where = append(where, strings.SplitN(in, "/", 2)[0])
		}
	}
	if slices.Sort(where); len(where) != 2 || !strings.HasPrefix(where[0], "audit_events: channel.create") || where[1] != "notification-channels" {
		t.Errorf("found in %q", where)
	}
}

// TestSecretBlanksElsewhere: a secret is asked for only where the operation never answers what it is given, and the
// refusal names those fields; a value that is no secret is asked for as one; nobody is asked for their own password.
func TestSecretBlanksElsewhere(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	x.must(201, x.alice, "POST", "machines", `{"name": "switch-1", "address": "192.0.2.20", "protocol": "telnet"}`)
	x.must(201, x.alice, "POST", "databases", `{"name": "orders", "engine": "postgres", "address": "db.example.com", "accounts": [{"name": "ro"}]}`)
	const v = `{"$input": "v"}`
	for what, c := range map[string]struct{ method, path, body, names string }{
		"a channel's name":              {"POST", "notification-channels", `{"name": ` + v + `, "type": "telegram", "settings": {"chat_id": "1"}, "secrets": {"bot_token": "b"}}`, "secrets.*"},
		"a channel's setting":           {"POST", "notification-channels", `{"name": "Ops", "type": "telegram", "settings": {"chat_id": ` + v + `}, "secrets": {"bot_token": "b"}}`, "secrets.*"},
		"a cluster's server":            {"POST", "kubernetes/clusters", `{"name": "prod", "server": ` + v + `, "token": "t"}`, "client_certificate, client_key, kubeconfig, token"},
		"the user of a database":        {"PUT", "databases/orders/accounts/ro/login", `{"user": ` + v + `, "password": "p"}`, "password"},
		"the user of a device":          {"PUT", "machines/switch-1/accounts/beacon/login", `{"username": ` + v + `, "password": "p"}`, "password"},
		"a field of the settings":       {"PATCH", "settings/email", `{"settings": {"email": {"host": ` + v + `}}}`, "secrets.*"},
		"an item's name":                {"POST", "vault/items", `{"type": "login", "name": ` + v + `, "collection_ids": ["` + x.ops + `"]}`, "login.password"},
		"an item's notes":               {"POST", "vault/items", `{"type": "note", "name": "N", "notes": ` + v + `, "collection_ids": ["` + x.ops + `"]}`, "login.password"},
		"a field that is shown":         {"POST", "vault/items", `{"type": "login", "name": "N", "fields": [{"name": "PIN", "type": "text", "value": ` + v + `}], "collection_ids": ["` + x.ops + `"]}`, "fields[].value (type hidden)"},
		"a field of a type asked for":   {"POST", "vault/items", `{"type": "login", "name": "N", "fields": [{"name": "PIN", "type": ` + v + `, "value": "1"}], "collection_ids": ["` + x.ops + `"]}`, "login.password"},
		"a note on an operation's part": {"POST", "monitors", `{"name": "Shop", "type": "http", "target": ` + v + `}`, "it has no field for a secret"},
	} {
		code, out := x.c.do("POST", "/api/v1/inputs", x.root, asked(c.method, "/api/v1/"+c.path, c.body))
		if said, _ := out["error"].(string); code != 400 || out["code"] != "input.not_secret_field" || !strings.Contains(said, c.names) || !strings.Contains(said, "secret: false") {
			t.Errorf("%s: %d %v", what, code, out)
		}
	}
	for what, plain := range map[string]bool{"as a secret": false, "as no secret": true} {
		ask := asked("POST", "/api/v1/vault/grants", `{"agent": "root", "personal": true, "mode": "edit", "password": `+v+`}`)
		if plain {
			ask = plainly(ask)
		}
		if code, out := x.c.do("POST", "/api/v1/inputs", x.root, ask); code == 201 {
			t.Errorf("a person's own password is asked for %s: %v", what, out)
		}
	}
}

// TestMachinesWordsAreThePersons: what a machine printed while it had the login says why the setup failed to the
// person who filled it in, then and there; whoever asked reads the code, and nobody the words later on.
func TestMachinesWordsAreThePersons(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	address, hostKey := quoting(t)
	if err := x.e.Store.PutMachine(store.Machine{Name: "fresh", Address: address, User: "beacon", HostKey: hostKey}); err != nil {
		t.Fatal(err)
	}
	const value = "pa55-of-root"
	id := x.ask("POST", "machines/fresh/setup", `{"username": "root", "password": {"$input": "v"}}`)
	code, out := x.alice.fill(id, "v", value)
	if said, _ := out["error"].(string); code != 200 || out["code"] != "machine.setup_failed" || !strings.Contains(said, "sh: not for "+value) {
		t.Errorf("the person: %d %v", code, out)
	}
	for who, read := range map[string]func() (int, map[string]any){
		"the agent":            func() (int, map[string]any) { return x.c.do("GET", "/api/v1/inputs/"+id, x.root, "") },
		"the person, later on": func() (int, map[string]any) { return x.alice.do("GET", "/api/v1/inputs/"+id, "") },
	} {
		if code, out := read(); code != 200 || out["code"] != "machine.setup_failed" || out["error"] != nil {
			t.Errorf("%s: %d %v", who, code, out)
		}
	}
}

// TestVersionsOfFilledCalls: the operations a filled call is held to by a version refuse another one, from anybody.
func TestVersionsOfFilledCalls(t *testing.T) {
	t.Parallel()
	x := newFilledEnv(t)
	item := x.must(201, x.alice, "POST", "vault/items", `{"type": "login", "name": "Mail", "collection_ids": ["`+x.ops+`"], "login": {"username": "ci"}}`)["id"].(string)
	x.must(200, x.alice, "PATCH", "vault/items/"+item, `{"revision": 1, "name": "Mail server"}`)
	for path, body := range map[string]string{
		"password": `{"password": "a-new-one-7731", "revision": 1}`,
		"totp":     `{"totp": "JBSWY3DPEHPK3PXPJBSWY3DP", "revision": 1}`,
	} {
		if code, out := x.alice.do("PUT", "/api/v1/vault/items/"+item+"/"+path, body); code != 409 {
			t.Errorf("%s of an earlier revision: %d %v", path, code, out)
		}
	}
	x.must(200, x.alice, "PUT", "vault/items/"+item+"/password", `{"password": "a-new-one-7731", "revision": 2}`)
	if code, out := x.alice.do("POST", "/api/v1/settings/alerting/test", `{"channel": "bark", "secrets": {"bark_url": "http://127.0.0.1:1/x"}, "if_version": 999}`); code != 409 || out["code"] != "settings.conflict" {
		t.Errorf("a test of other settings: %d %v", code, out)
	}
}
