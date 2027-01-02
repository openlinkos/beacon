// Command beacon is Beacon's service: monitoring with alert delivery, the SSH channel through
// which people and agents reach machines, credential custody, a REST API and an MCP server.
//
//	beacon serve [-data-dir path] [-listen :17001] [-gateway-listen :17006] [-ssh-listen :17002]
//	beacon config import DIR [-dry-run] | config export DIR | config history | config revert VERSION | config rules-token [-rotate]
//	beacon config recipients list|set|remove
//	beacon setup | user list|invite|withdraw|disable|enable|role|reset|sign-out|remove|group
//	beacon agent add|list|role|machines|until|token|ssh-key|disable|enable|remove
//	beacon token create NAME -scopes a,b [-expires 365d|never] [-ssh-key KEY|@FILE] [-machines all|a,b]
//	beacon token list | token expires NAME 365d|never | token revoke NAME
//	beacon token ssh-key NAME add KEY|@FILE | remove FINGERPRINT; token machines NAME a,b|all
//	beacon machine add NAME HOST[:PORT]|connector | machine connector NAME -key KEY | machine list | machine remove NAME | machine ca
//	beacon ssh pause | ssh resume | ssh status
//	beacon silence create -matchers 'alertname=X,service=Y' -duration 4h -comment TEXT
//	beacon silence list | silence expire ID
//	beacon audit verify | storage check | storage migrate --to postgres
//	beacon enroll probe|host|heartbeat|rules NAME [-rotate]
//	beacon login URL [-agent NAME] | logout [URL]
//	beacon vault run -env NAME=ITEM[:FIELD] [--] COMMAND [ARG...]
//	beacon drill fail 15m | drill off | drill status
//	beacon healthcheck [-url http://127.0.0.1:17001/livez]
//	beacon version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/catalog"
	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/clientip"
	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/exercise"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/gateway"
	"github.com/openlinkos/beacon/internal/ha"
	"github.com/openlinkos/beacon/internal/inventory"
	"github.com/openlinkos/beacon/internal/mail"
	"github.com/openlinkos/beacon/internal/mcpserver"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/monitors"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/oauth"
	"github.com/openlinkos/beacon/internal/probenow"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/server"
	"github.com/openlinkos/beacon/internal/status"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
	"github.com/openlinkos/beacon/internal/version"
	"github.com/openlinkos/beacon/internal/vm"
	"github.com/openlinkos/beacon/internal/watch"
	"github.com/openlinkos/beacon/internal/web"
	"github.com/openlinkos/beacon/internal/web/link"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func usage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  beacon serve [-data-dir DIR] [-listen :17001] [-gateway-listen :17006] [-ssh-listen :17002]
         [-storage sqlite|postgres] [-postgres-dsn-file FILE] [-ha] [-ha-name NAME] [-ha-id ID]
                                              run the service (all settings live in the database); on
                                              its first start, BEACON_PUBLIC_URL, BEACON_VM_URL,
                                              BEACON_SSH_PUBLIC_ADDRESS, BEACON_LANGUAGE (zh or en),
                                              BEACON_TIMEZONE and BEACON_BUILTIN_PROBE (off where
                                              probes of its own run) seed them. The other commands reach it
                                              through -data-dir: set BEACON_DATA_DIR to the same
  beacon config import DIR [-dry-run] [-note TEXT]
                                              make DIR/catalog and DIR/monitors the catalogue and the
                                              monitors, as one change (DIR/targets, the older layout, too)
  beacon config export DIR                    write them there in the same layout
  beacon config history [-limit 20] | config revert VERSION [-note TEXT]
  beacon config rules-token [-rotate]         print or rotate the rule engine's bearer token
  beacon config recipients list | config recipients remove NAME
  beacon config recipients set NAME [-feishu OPEN_ID|-] [-telegram USER_ID|-] [-slack MEMBER_ID|-]
                                              who is notified of alerts and may act on them in the chat; no
                                              token may set it, and an ID may come before its chat is set up
  beacon setup                                print the one-time link that makes the first account, an owner
  beacon user list | user invite -role oncall [-note TEXT]
                                              people, and a one-time link that invites someone
  beacon user withdraw ID                     take back an invitation, by its ID in user list
  beacon user disable NAME | user enable NAME | user role NAME ROLE
  beacon user reset NAME                      a link for a new password; it also removes their SSH keys,
                                              passkeys and security keys
  beacon user two-factor-reset NAME           for someone who lost their authenticator and recovery codes
  beacon user sign-out NAME                   end their console sessions; they may sign in again
  beacon user remove NAME                     delete someone for good, with their agents and their personal vault
  beacon user group list | add NAME [-description TEXT] | remove NAME | put NAME USER… | take NAME USER…
                                              the groups access rules and the vault's collections name
  beacon agent add NAME -owner USER [-role oncall] [-machines all|a,b] [-expires 365d|never]
         [-ssh-key KEY|@FILE] [-until END]
                                              an agent of USER and its token, with the commands that use it
  beacon agent list | agent remove NAME
  beacon agent role NAME ROLE | agent role NAME -scopes a,b
                                              give an agent another role, within its owner's; owner: it
                                              administers Beacon as its owner does
  beacon agent machines NAME all|a,b|none     the machines an agent reaches; all: every machine, cluster
                                              and database its owner does, later ones included
  beacon agent until NAME END|never           when an agent ends, with every credential it has (72h, 2026-12-31)
  beacon agent token NAME [-expires 365d|never]
                                              another token for it, when its own is lost or ends
  beacon agent ssh-key NAME add KEY|@FILE | agent ssh-key NAME remove FINGERPRINT
  beacon agent disable NAME | agent enable NAME
                                              refuse every credential of an agent, and end what it has open
  beacon agent directory NAME on|off          show an agent the names of what its owner has, to ask for them
  beacon agent callback NAME -url URL         tell an agent what people and agents do, as it is recorded
  beacon token claim NAME -owner USER [-agent NAME] [-role R]
                                              make a legacy token an agent of USER
  beacon token create NAME -scopes status:read,alerts:write [-expires 365d|never]
         [-ssh-key KEY|@FILE] [-machines all|a,b]
                                              keys for the SSH channel; the machines it reaches (none by default)
  beacon token list
  beacon token expires NAME 365d|never        how long an agent's token lasts from now; its secret stays
  beacon token revoke NAME
  beacon token ssh-key NAME add KEY|@FILE | token ssh-key NAME remove FINGERPRINT
  beacon token machines NAME all|a,b|none     all: every machine, cluster and database, later ones
                                              included; a machine named may end (name@72h,
                                              name@2026-12-31)
  beacon machine add NAME HOST[:PORT] [-protocol ssh|telnet] [-user beacon] [-accounts a,b:note]
         [-labels k=v] [-groups g] [-platform linux] [-critical] [-note TEXT] [-replace]
                                              pin a machine's host key; prints what the machine needs
  beacon machine add NAME connector -key KEY|@FILE [-host-key KEY|@FILE] [...]
                                              a machine behind NAT, which connects out with ssh -R
  beacon machine add NAME HOST[:PORT] -gateway MACHINE [...]
                                              a machine Beacon reaches through another, as ssh -J does
  beacon machine import FILE [-commit]       check a CSV file of machines (name, address, accounts, groups,
                                              labels, note); -commit adds the rows without problems
  beacon machine connector NAME -key KEY|@FILE
                                              set or change the key it connects out with
  beacon machine list | machine remove NAME | machine ca
  beacon machine set NAME [-accounts a,b:note] [-labels k=v,…] [-groups g,…] [-platform P] [-note T] [-critical B]
         [-gateway MACHINE|-]
  beacon machine login NAME [-account A] [-username U] [-password-file FILE|-] [-login-prompt RE]
         [-password-prompt RE] [-shell-prompt RE] | machine login NAME [-account A] -clear
                                              the login Beacon keeps for a Telnet device and signs in with
  beacon machine who NAME                     who reaches it, as which accounts, through which rules
  beacon machine group list | add NAME [-parent ID] | remove ID | put ID MACHINE… | take ID MACHINE…
  beacon access list | access remove ID | access enable ID | access disable ID
  beacon access add -name N -subjects everyone,user:U,group:G,agent:A,token:T -machines all,NAME,group:ID,label:K=V
         [-accounts a,b] [-from T] [-until T] [-clusters all,NAME,group:ID,label:K=V]
         [-databases all,NAME,group:ID,label:K=V] [-database-accounts a,b]
                                              who may use which machines, as which accounts, and which
                                              Kubernetes clusters and databases: in every way Beacon offers
  beacon access reach user:NAME|agent:NAME|token:NAME
                                              what a subject reaches now
  beacon ssh pause | ssh resume | ssh status
                                              stop or allow everyone's access to machines, clusters and databases
  beacon ssh terminate SESSION -reason TEXT   end a live session now
  beacon kube add NAME -server https://HOST:6443 [-ca @FILE|-insecure] -token @FILE|-client-cert @FILE -client-key @FILE
         [-impersonate] [-labels k=v] [-groups g] [-critical] [-note TEXT] [-replace]
  beacon kube add NAME -kubeconfig FILE [-context NAME] [...]
                                              a Kubernetes cluster and the credential Beacon keeps for it
  beacon kube list | kube remove NAME | kube check NAME
  beacon kube config NAME [-namespace NS] [-token-file PATH] [-run ALERT/DELIVERY] [-ca @FILE]
                                              a kubeconfig that reaches the cluster through Beacon
  beacon database add NAME -engine postgres|mysql|sqlserver|mongodb|redis -address HOST[:PORT] -accounts a,b:note [-via MACHINE]
         [-tls off|require|verify] [-ca @FILE] [-tls-server-name NAME] [-default-database DB] [-auth-source DB]
         [-labels k=v] [-groups g] [-critical] [-note TEXT] [-replace]
                                              a database whose logins Beacon keeps
  beacon database list | database remove NAME
  beacon database set NAME [-address HOST[:PORT]] [-via MACHINE|-] [-tls MODE] [-ca @FILE|-] [-accounts a,b:note]
         [-labels k=v|-] [-groups g|-] [-default-database DB|-] [-auth-source DB|-] [-tls-server-name NAME|-] [-critical B] [-note T]
  beacon database login NAME [-account A] [-user U] [-password-file FILE|-] | database login NAME [-account A] -clear
                                              the login Beacon keeps for an account and signs in with
  beacon silence create -matchers 'alertname=X,service=Y' -duration 4h -comment TEXT
                                              stop notifying alerts with these labels (or -alert GROUP_ID)
  beacon silence list | silence expire ID
  beacon vault import -collection NAME -format FORMAT [-password-file FILE] FILE
  beacon vault export -collection NAME -password-file FILE -out FILE
                                              a collection, without the console (password-protected)
  beacon vault purge                          delete what the trash held for 30 days and expired Sends now
  beacon vault run -env NAME=ITEM[:FIELD] [-file NAME=ITEM[:FIELD]] [...] [--] COMMAND [ARG...]
                                              run a command here with secrets of the vault in its environment, or
                                              in files the variables name, taken out of what it prints: on any
                                              computer, as the agent signed in with beacon login, or the one whose
                                              token is in BEACON_TOKEN, with BEACON_URL
  beacon login https://BEACON [-agent NAME] [-no-browser]
                                              sign this computer's command line in as an agent, in the browser
  beacon logout [https://BEACON]              end that sign-in
  beacon audit verify [-data-dir DIR] [-from-seq N]
                                              check the audit log's hash chain from a checkpoint (default: all)
  beacon storage check [-data-dir DIR]        the database's health: integrity, buckets, audit chain
  beacon storage migrate -to postgres [-data-dir DIR] -postgres-dsn-file FILE
  beacon enroll probe|host|heartbeat|rules NAME [-rotate]
                                              a machine's or rule engine's gateway token (printed once on stdout)
  beacon drill fail 15m | drill off | drill status
  beacon healthcheck [-url URL]               exit 0 when the service answers (the image's health check)
  beacon version
Commands other than serve, login, logout and vault run reach the running service through the data directory: BEACON_DATA_DIR names it
(the -data-dir it was started with; /var/lib/beacon by default).
Roles: `+strings.Join(store.Roles, ", ")+`; agents' presets: `+strings.Join(store.Presets, ", ")+`
Scopes (for machines' tokens and experts): `+strings.Join(store.Scopes, ", ")+`
`)
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], stderr)
	case "config":
		return configCmd(args[1:], stdout, stderr)
	case "token":
		return token(args[1:], stdout, stderr)
	case "setup":
		return setupCmd(args[1:], stdout, stderr)
	case "user":
		return userCmd(args[1:], stdout, stderr)
	case "agent":
		return agentCmd(args[1:], stdout, stderr)
	case "drill":
		return drill(args[1:], stdout, stderr)
	case "enroll":
		return enroll(args[1:], stdout, stderr)
	case "machine":
		return machine(args[1:], stdout, stderr)
	case "ssh":
		return sshCmd(args[1:], stdout, stderr)
	case "access":
		return accessCmd(args[1:], stdout, stderr)
	case "kube":
		return kubeCmd(args[1:], stdout, stderr)
	case "database":
		return databaseCmd(args[1:], stdout, stderr)
	case "silence":
		return silenceCmd(args[1:], stdout, stderr)
	case "vault":
		return vaultCmd(args[1:], stdout, stderr)
	case "login":
		return login(args[1:], os.Stdin, stdout, stderr, openBrowser)
	case "logout":
		return logout(args[1:], stdout, stderr)
	case "audit":
		return auditCmd(args[1:], stdout, stderr)
	case "storage":
		return storageCmd(args[1:], stdout, stderr)
	case "healthcheck":
		return healthcheck(args[1:], stderr)
	case "version", "-version", "--version":
		fmt.Fprintln(stdout, version.String())
		return 0
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	}
	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	usage(stderr)
	return 2
}

// migrateMachineAccess makes legacy implicit machine access explicit once, then moves machine access
// onto access rules once, and logs each change; then makes the rules simple (SimplifyAccessRules), and the
// agents' browser sign-ins follow their agents where that gives them nothing more (MigrateSignInCeilings).
func migrateMachineAccess(st *store.Store, log *slog.Logger) error {
	moved, err := st.MigrateMachineAccess()
	for _, c := range moved {
		log.Warn("machine access made explicit; review whether it should keep reaching these machines", "kind", c.Kind, "name", c.Name, "access", c.Access.String())
	}
	if err != nil {
		return err
	}
	rules, err := st.MigrateAccessRules()
	for _, r := range rules {
		log.Info("machine access moved onto an access rule", "rule", r.ID, "summary", store.RuleSummary(r))
	}
	if err != nil {
		return err
	}
	if err := st.SimplifyAccessRules(); err != nil {
		return err
	}
	n, err := st.MigrateSignInCeilings()
	if n > 0 {
		log.Info("agents' browser sign-ins follow their agents", "sign_ins", n)
	}
	return err
}

func buildNotificationSenders(cfg *config.Config, log *slog.Logger, countFeishu func()) (
	bot *notify.GroupBot,
	feishuAPI feishu.API,
	push *notify.Pushover,
	bark *notify.Bark,
	vmQuery *vm.Client,
	vmStatus *vm.Client,
	vmTransport http.RoundTripper,
) {
	sec := cfg.Secrets
	vmTransport = vm.BasicAuth(http.DefaultTransport, cfg.VictoriaMetrics.Username, sec.VictoriaMetricsPassword)
	if cfg.VictoriaMetrics.URL != "" {
		vmQuery = vm.New(cfg.VictoriaMetrics.URL, &http.Client{Timeout: 5 * time.Second, Transport: vmTransport})
		vmStatus = vm.New(cfg.VictoriaMetrics.URL, &http.Client{Timeout: 30 * time.Second, Transport: vmTransport})
	}
	if sec.FeishuWebhookURL != "" {
		bot = &notify.GroupBot{URL: sec.FeishuWebhookURL, Secret: sec.FeishuWebhookSecret, Keyword: cfg.Feishu.WebhookKeyword}
	}
	if sec.FeishuAppID != "" && sec.FeishuAppSecret != "" {
		feishuAPI = feishu.New(sec.FeishuAppID, sec.FeishuAppSecret, cfg.Feishu.Domain, log, countFeishu)
	}
	if sec.PushoverToken != "" && sec.PushoverUserKey != "" {
		push = &notify.Pushover{
			API:    cfg.Pushover.API,
			Token:  sec.PushoverToken,
			User:   sec.PushoverUserKey,
			Retry:  cfg.Pushover.Retry.D(),
			Expire: cfg.Pushover.Expire.D(),
		}
	}
	if sec.BarkURL != "" {
		bark = &notify.Bark{URL: sec.BarkURL}
	}
	return
}

// loadMasterKey reads the key file. Only data that no key has sealed yet gets a new one: for any other it
// could open nothing, and would hide that the key file is missing.
func loadMasterKey(st *store.Store, path string) ([]byte, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		stored, err := st.LoadSettings()
		if err != nil {
			return nil, err
		}
		if len(stored.SSHKeys) > 0 || len(stored.Secrets) > 0 {
			return nil, fmt.Errorf("the key file %s is missing: put the master.key of this data back", path)
		}
	}
	key, err := secrets.LoadOrCreateKey(path)
	if err != nil {
		return nil, fmt.Errorf("the key file %s: %w", path, err)
	}
	return key, nil
}

func serve(args []string, stderr io.Writer) int {
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	boot, ok := config.ParseServeFlags(args, stderr)
	if !ok {
		return 2
	}
	so := storeOptions(boot)
	if boot.StorageDriver == "sqlite" {
		if migrated, err := store.Migrate(filepath.Join(boot.DataDir, "status.db"), so); err != nil {
			log.Error("cannot start", "err", err)
			return 1
		} else if migrated {
			log.Info("the bbolt database moved into " + so.Path + "; the old file is kept as status.db.pre-sql")
		}
	}
	st, err := store.OpenWith(so)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	defer func() { _ = st.Close() }()

	masterKey, err := loadMasterKey(st, filepath.Join(boot.DataDir, "master.key"))
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	defer clear(masterKey)

	// People's TOTP secrets are sealed with a key of their own, derived from the master key.
	twoFactorKey, err := secrets.DeriveAEAD(masterKey, "beacon/two-factor/v1")
	if err != nil {
		log.Error("cannot derive the two-factor key", "err", err)
		return 1
	}
	st.SetTwoFactorKey(twoFactorKey)
	// The logins Beacon keeps for Telnet devices are sealed with a key of their own, too.
	loginKey, err := secrets.DeriveAEAD(masterKey, "beacon/machine-logins/v1")
	if err != nil {
		log.Error("cannot derive the key for devices' logins", "err", err)
		return 1
	}
	st.SetMachineLoginKey(loginKey)
	// So are the calls agents prepared that wait for a person's values, which are kept nowhere.
	inputKey, err := secrets.DeriveAEAD(masterKey, "beacon/input-requests/v1")
	if err != nil {
		log.Error("cannot derive the key for input requests", "err", err)
		return 1
	}
	st.SetInputKey(inputKey)

	mgr, err := config.OpenManager(st, masterKey, boot.Seed)
	if err != nil {
		log.Error("cannot load settings from database", "err", err)
		return 1
	}
	older, err := newTakeOver(st, masterKey, mgr, log)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	olderCtx, stopOlder := context.WithCancel(context.Background())
	defer stopOlder()
	if !boot.HAEnabled { // of a pair, the one that leads takes over (lead), and the console has the addresses
		<-older.begin(olderCtx)
		if changed, err := mgr.FollowEnvironment(context.Background(), boot.Seed); err != nil {
			log.Error("what the environment says of Beacon's addresses could not be taken into the settings; the settings stay as they are", "err", err)
		} else if len(changed) > 0 {
			log.Info("the settings follow the environment", "changed", strings.Join(changed, ", "))
		}
	}
	followCheckpointInterval(st, mgr)
	cfg, _ := mgr.Current()

	if !boot.HAEnabled {
		if err := migrateMachineAccess(st, log); err != nil {
			log.Error("cannot start", "err", err)
			return 1
		}
	}
	for _, alias := range st.MachineAliases() {
		log.Warn("one machine has two records; remove the one that should not be there", "machines", alias)
	}

	var br *bridge.Bridge
	bot, feishuAPI, push, bark, vmQuery, vmStatus, vmTransport := buildNotificationSenders(
		cfg, log, func() { br.CountFeishuCall() },
	)

	cdb := openConfig(cfg, st, bot, log)
	builtin := &builtinProbe{cdb: cdb, dir: filepath.Join(boot.DataDir, "probe"), log: log,
		run: slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn})).With("probe", config.BuiltinLocation)}
	builtin.set(cfg)
	mgr.Check(func(c *config.Config) error { return cdb.CheckBuiltin(builtinLocation(c)) })
	m := metrics.New(version.Version)
	st.OnAuditFailure(func(e store.AuditEntry, err error) {
		log.Error("audit entry not written", "action", e.Action, "target", e.Target, "via", e.Via, "err", err)
		m.Inc("beacon_audit_write_failures_total", "Audit entries that could not be written after the change they record", "")
	})
	catalog.Register(m, cdb.Catalog)
	m.Register("beacon_token_expiry_timestamp_seconds", "When an API or gateway token expires", "gauge", func() []metrics.Sample {
		var out []metrics.Sample
		for _, t := range st.Tokens() {
			if !t.Endless() { // which has no time to give
				out = append(out, metrics.Sample{Labels: metrics.Labels("token", t.Name, "subject", t.Subject), Value: float64(t.Expires.Unix())})
			}
		}
		return out
	})

	pruneAudit := func() {
		curCfg, _ := mgr.Current()
		if n, err := st.PruneAudit(curCfg.Storage.Audit.Retention.D()); err != nil {
			log.Warn("the audit log could not be pruned", "err", err)
		} else if n > 0 {
			log.Info("the audit log was pruned", "entries", n)
		}
		if n, err := st.PruneSignIns(curCfg.Storage.Audit.Retention.D()); err != nil {
			log.Warn("the sign-in log could not be pruned", "err", err)
		} else if n > 0 {
			log.Info("the sign-in log was pruned", "entries", n)
		}
		if n, err := st.PruneSecurityEvents(curCfg.Storage.SecurityEventRetention.D()); err != nil {
			log.Warn("the security events could not be pruned", "err", err)
		} else if n > 0 {
			log.Info("the security events were pruned", "events", n)
		}
		if _, err := st.PruneInputs(); err != nil {
			log.Warn("old input requests could not be removed", "err", err)
		}
		pruneScreenshots(cdb, st, log)
		if done, err := st.Forget(context.Background()); err != nil {
			log.Warn("the database's log was not emptied of what was deleted; the next run tries again", "err", err)
		} else if !done {
			log.Info("the database's log is in use, and still holds what was deleted until the next run")
		}
	}
	pruneAudit()
	pruneStop := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			select {
			case <-pruneStop:
				return
			case <-t.C:
				pruneAudit()
			}
		}
	}()
	defer close(pruneStop)

	rcfg, err := routerConfig(cfg.Routing)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	rcfg.Maintenance = func(service string, now time.Time) bool { return inMaintenance(st, service, now) }
	rcfg.Capped = func(sender, reason string) {
		m.Inc("beacon_router_alerts_capped_total", "Firing alerts from an alerts:send token dropped because it held as many firing alerts or groups as a sender may",
			metrics.Labels("sender", sender, "reason", reason))
	}
	rt := router.New(rcfg, st, sinkFunc{
		hook: func(ctx context.Context, w alertmanager.Webhook) error { return br.HandleWebhook(ctx, w) },
		silenced: func(ctx context.Context, w alertmanager.Webhook, by store.SilenceRecord) error {
			return br.HandleSilenced(ctx, w, by)
		},
		inhibited: func(ctx context.Context, w alertmanager.Webhook) error { return br.HandleInhibited(ctx, w) },
		watchdog: func() {
			br.Watchdog()
			if found, err := mgr.ExpectRuleEngine(context.Background()); err != nil {
				log.Warn("that a rule engine is in use could not be stored; the next Watchdog tries again", "err", err)
			} else if found {
				log.Info("a rule engine is in use: Beacon is not ready without its Watchdog from now on (System settings › Storage)")
			}
		},
	}, nil, log)
	m.Register("beacon_alerts_firing", "Firing alerts the router holds", "gauge", func() []metrics.Sample {
		return []metrics.Sample{{Value: float64(rt.Firing())}}
	})
	// what the machines' collectors last said, read by the gateway from their pushes (package collectors)
	said := collectors.NewTracker()
	judged := collectors.Judged(st)
	watcher := watch.New(watch.Deps{Catalog: cdb.Catalog, Post: rt.Ingest, Store: st, Log: log, Off: func() []string {
		c, _ := mgr.Current()
		return c.OwnAlertsOff
	}, Machines: func() []watch.Collected {
		collectors.KeepHosts(said, st) // a host token that is gone takes what was said with it
		return judged()
	}})
	secEvents := newSecurityEvents(st, mgr, rt.Ingest, m, log) // security_events.go
	evaluator := newEvaluator(cdb, st, rt, watcher.Reporting, log)
	evaluator.Metrics(m)
	var vmWrite atomic.Pointer[vm.Client] // where recordJudged writes, as the settings say
	vmWrite.Store(vmStatus)
	var vmRead metricsStore // what the alert rules and the metric queries read (alert_rules.go)
	vmRead.set(vmQuery, vmStatus)
	ruleEvaluator := newRuleEvaluator(cdb, st, rt, vmRead.quick.Load, log)

	pageKey, err := st.Secret("pages")
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	signer, err := link.NewRevocableSigner(pageKey, cfg.Pages.LinkTTL.D(), time.Now, st.PageLinkGeneration)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	pages := &link.Pages{Signer: signer, PublicURL: cfg.PublicURL}

	var drillProof *exercise.Authority
	if key, err := st.Secret("drill-observations"); err != nil {
		log.Warn("drill observation verification is unavailable", "err", err)
	} else {
		drillProof = exercise.New(key)
	}

	board := probenow.New(probenow.Deps{Catalog: cdb.Catalog, Targets: cdb.Targets, Metrics: m})

	hostSigner, caSigner := mgr.SSHSigners()
	gate, err := newGate(boot, cfg, hostSigner, caSigner, st, bot, pages, m, log)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}

	var feishuHTTP atomic.Pointer[http.Handler]
	updateFeishuHTTP := func(c *config.Config) {
		if c.Secrets.FeishuAppID != "" && c.Secrets.FeishuAppSecret != "" && c.Feishu.Callback == "http" &&
			c.Secrets.FeishuVerificationToken != "" && c.Secrets.FeishuEncryptKey != "" {
			var h http.Handler = feishu.HTTPHandler(c.Secrets.FeishuVerificationToken, c.Secrets.FeishuEncryptKey, func(ctx context.Context, a feishu.Action) feishu.Response {
				return br.HandleAction(ctx, a)
			})
			feishuHTTP.Store(&h)
		} else {
			feishuHTTP.Store(nil)
		}
	}

	deps := bridge.Deps{
		Config:         cfg,
		Store:          st,
		AM:             rt,
		Catalog:        cdb.Catalog,
		MonitorMachine: cdb.MonitorMachineForScope,
		Metrics:        m,
		Log:            log,
		Pages:          pages,
		ProbeNow:       board,
		Raise:          rt.Raise,
		EndOwn:         endOwnAlert(watcher.End, secEvents.End),
	}
	if vmQuery != nil {
		deps.VM = vmQuery
	}
	if feishuAPI != nil {
		deps.Feishu = feishuAPI
	}
	if bot != nil {
		deps.Bot = bot
	}
	if push != nil {
		deps.Pushover = push
	}
	if bark != nil {
		deps.Bark = bark
	}
	if gate != nil {
		deps.ShellCommands = shellCommands(gate)
		deps.SSHConfig = sshConfig(gate)
		deps.Recheck = gate.Recheck
		deps.Jobs = api.AlertJobs(gate)
	}
	deps.UpsideDown = func(id string) bool { m, ok := cdb.Monitor(id); return ok && m.UpsideDown }
	deps.MonitorDescription = func(id string) string { m, _ := cdb.Monitor(id); return m.Description }

	var wsMu sync.Mutex
	var wsCancel context.CancelFunc
	var wsListener *feishu.Listener
	wsReadyFn := func() bool {
		wsMu.Lock()
		l := wsListener
		wsMu.Unlock()
		return l != nil && l.Ready()
	}
	if deps.Feishu != nil && cfg.Feishu.Callback == "websocket" {
		deps.WSReady = wsReadyFn
	}

	br = bridge.New(deps)
	callbackKey, err := secrets.DeriveAEAD(masterKey, "beacon/agent-callbacks/v1")
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	br.SetCallbackKey(callbackKey)
	mailer, err := mail.New(mail.Deps{Store: st, Key: masterKey, Log: log})
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	mailer.Configure(mailSettings(cfg))
	br.SetMailer(mailer)
	br.UpdateConfig(bridge.RuntimeDeps{
		Config:   cfg,
		Lang:     language(cfg),
		Feishu:   deps.Feishu,
		Pushover: deps.Pushover,
		Bark:     deps.Bark,
		Bot:      deps.Bot,
		VM:       deps.VM,
		WSReady:  deps.WSReady,
	})
	updateFeishuHTTP(cfg)
	announceSetup(br, st, log)

	ipResolver := clientip.New(cfg.Proxies)
	auth := &api.Auth{Store: st, IP: ipResolver, Log: log, Policy: func() api.SignInPolicy {
		c, _ := mgr.Current()
		return api.PolicyOf(c)
	}}
	oa := &oauth.Server{Store: st, Bridge: br, Auth: auth, PublicURL: cfg.PublicURL, Log: log, NoDocuments: !cfg.OAuth.Documents()}
	lang := language(cfg)

	sdeps := status.Deps{Config: cdb, Bridge: br, Store: st, PublicURL: cfg.PublicURL, Location: cfg.Location, Log: log}
	if vmStatus != nil {
		sdeps.VM = vmStatus
	}
	pagesOut := status.New(sdeps)

	var vlt *vault.Service
	if !boot.HAEnabled {
		vaultDeps := vault.Deps{
			Store:          st,
			AnchorDir:      filepath.Join(boot.DataDir, "team-credentials"),
			AllowedHosts:   cfg.Credentials.AllowedHosts,
			ExposedCheck:   cfg.Credentials.ExposedPasswordCheck,
			TwoFactorCheck: cfg.Credentials.TwoFactorDirectoryCheck,
			BreachKey:      cfg.Secrets.HIBPAPIKey,
			Lang:           lang,
			Log:            log,
			// attachments' encrypted files, beside the database; backups take this directory too
			AttachmentDir: filepath.Join(boot.DataDir, "vault-attachments"),
			// file Sends' files, encrypted in the sender's browser; they last 31 days at most
			SendDir:     filepath.Join(boot.DataDir, "vault-sends"),
			SendFileMax: cfg.Credentials.SendFileLimit(),
			// emergency access's steps, told to the people in it by email
			OnEmergency: emergencyNotices(mailer),
		}
		vaultDeps.AttachmentMax, vaultDeps.AttachmentVaultMax = cfg.Credentials.AttachmentLimits()
		if bot != nil {
			vaultDeps.Bot = bot
		}
		vlt, err = vault.Open(masterKey, vaultDeps)
		if err != nil {
			log.Error("the vault is unavailable", "err", err)
		}
		vlt.SetAdmins(cfg.Credentials.Admins)
		br.SetPersonal(vlt.HoldsPersonal) // one that did not open cannot say
	}
	br.SetVault(vlt.MayRead) // without a vault too
	br.SetItemNames(vlt.ItemNames)
	gate.SetItemNames(vlt.ItemNames)
	setCollectors(gate, mgr, said, watcher.MachineSeen, watcher.ForgetMachine)
	br.SetJobs(gate.MayReadJobs)

	notifyChannels, err := newChannels(st, br, masterKey, cdb, mgr, log)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	br.OnNotReady(func() string { return older.notReady(notifyChannels) })
	monitorService := &monitors.Service{Config: cdb, Eval: evaluator, Bridge: br, DefaultChannels: notifyChannels.Defaults,
		Address: func() string {
			c, _ := mgr.Current()
			return c.MachineURL()
		}}
	apiSrv := &api.Server{
		Bridge:          br,
		SSH:             gate,
		SSHAddress:      cfg.SSH.PublicAddress,
		Auth:            auth,
		Log:             log,
		Config:          cdb,
		Settings:        mgr,
		Status:          pagesOut,
		Monitors:        monitorService,
		Channels:        notifyChannels,
		Mail:            mailer,
		Vault:           vlt,
		VaultConfigured: !boot.HAEnabled,
		Security:        secEvents,
		Rules:           ruleEvaluator,
		Metrics:         vmRead.patient.Load,
	}
	if vlt != nil { // what Beacon gives to a command on a machine is masked in what the machine reports of it
		vlt.OnLend(secEvents.Lent)
	}
	kubeSvc, err := newKube(st, gate, masterKey, auth, mgr, log)
	if err != nil {
		log.Error("cannot start", "err", err)
		return 1
	}
	var kubeProxy http.Handler
	if kubeSvc != nil {
		apiSrv.Kube, kubeProxy = kubeSvc, kubeSvc
	}
	webSrv := &web.Server{
		Bridge:   br,
		SSH:      gate,
		Auth:     auth,
		Pages:    pages,
		Lang:     lang,
		Location: cfg.Location,
		Log:      log,
		Store:    st,
		Config:   cdb,
		Version:  version.Version,
		Status:   pagesOut,
		Branding: cfg.Branding,
		OAuth:    oa,
	}
	apiSrv.Console = webSrv // the console calls the API with its session
	webSrv.MonitorFigures = monitorFigures(cdb, evaluator)
	webSrv.MonitorUptime = monitorUptime(cdb, evaluator)

	sd := server.Deps{
		Bridge:   br,
		API:      apiSrv,
		MCP:      mcpserver.Handler(br, mcpserver.SSH{Gate: gate, Address: cfg.SSH.PublicAddress}, auth, log, mcpserver.WithMonitors(monitorService), mcpserver.WithResourceMetadata(oa.ResourceMetadataURL), mcpserver.WithMe(func(p store.Principal) api.Me { return apiSrv.MeOf(p, "") }), mcpserver.WithVault(vlt, !boot.HAEnabled), mcpserver.WithOverview(apiSrv.Overview), mcpserver.WithAPI(apiSrv), mcpserver.WithInputs(apiSrv)),
		Metrics:  m,
		DrillRun: st.DrillRun,
		Exercise: drillProof,
		Log:      log,
		OAuth:    oa,
		Kube:     kubeProxy,
		Web:      webSrv,
		Feishu: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if h := feishuHTTP.Load(); h != nil {
				(*h).ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
		}),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go gate.RunPending(ctx)
	// The places whose credential may come from a vault item register before anyone is served, and before the vault
	// first looks at its links. vlt may be nil: a standby has no open vault, and what is linked keeps its copy.
	gate.LinkTelnetLogins(vlt)
	gate.LinkDatabaseLogins(vlt)
	kubeSvc.UseVault(vlt)
	vlt.RegisterPlace(channels.LinkKind, notifyChannels.LinkPlace())
	vlt.RegisterPlace(config.LinkKind, api.SettingPlace(mgr))
	if vlt != nil {
		go vlt.Run(ctx)
		go vlt.RunLinks(ctx)
	}

	var gwRuntime atomic.Pointer[gateway.Runtime]
	var leaderCtx atomic.Pointer[context.Context]
	restartFeishuWS := func(c *config.Config) {
		wsMu.Lock()
		if wsCancel != nil {
			wsCancel()
			wsCancel = nil
			wsListener = nil
		}
		lctxPtr := leaderCtx.Load()
		if lctxPtr == nil || (*lctxPtr).Err() != nil {
			wsMu.Unlock()
			return
		}
		if c.Secrets.FeishuAppID == "" || c.Secrets.FeishuAppSecret == "" || c.Feishu.Callback != "websocket" {
			wsMu.Unlock()
			return
		}
		subCtx, subCancel := context.WithCancel(*lctxPtr)
		l := feishu.Listen(c.Secrets.FeishuAppID, c.Secrets.FeishuAppSecret, c.Feishu.Domain, func(actx context.Context, a feishu.Action) feishu.Response {
			return br.HandleAction(actx, a)
		}, log)
		wsCancel = subCancel
		wsListener = l
		wsMu.Unlock()
		go func() {
			if err := l.Run(subCtx); err != nil && subCtx.Err() == nil {
				log.Error("feishu long connection stopped", "err", err)
			}
		}()
	}

	var hcURL atomic.Pointer[string]
	initHC := cfg.Secrets.HealthchecksBridgeURL
	hcURL.Store(&initHC)

	built := make(chan struct{}) // closed once all that a change of the settings reaches is there
	mgr.OnChange(func(next *config.Config) {
		<-built // one made while Beacon still starts, by the command line or whoever leads, is not lost
		nextLang := language(next)
		ipResolver.SetTrusted(next.Proxies)
		if nextRouterCfg, rerr := routerConfig(next.Routing); rerr == nil {
			rt.SetConfig(nextRouterCfg)
		}
		signer.SetTTL(next.Pages.LinkTTL.D())
		pages.SetPublicURL(next.PublicURL)
		mailer.Configure(mailSettings(next))

		nbot, nfeishu, npush, nbark, nvmQuery, nvmStatus, nvmTransport := buildNotificationSenders(
			next, log, func() { br.CountFeishuCall() },
		)
		var cdbPoster notify.GroupBot
		_ = cdbPoster
		if nbot != nil {
			cdb.UpdateSettings(nextLang, nbot)
		} else {
			cdb.UpdateSettings(nextLang, nil)
		}
		builtin.set(next)
		if gate != nil {
			gate.SetConnectivityEvery(next.SSH.ConnectivityEvery())
			gate.SetConnectivityAccounts(next.SSH.ConnectivityAll())
			var gbot *notify.GroupBot
			if nbot != nil {
				gbot = nbot
			}
			if gbot != nil {
				gate.UpdateSettings(next.SSH.PublicAddress, next.SSH.SourceAddresses, next.SSH.Keep.D(), nextLang, gbot)
			} else {
				gate.UpdateSettings(next.SSH.PublicAddress, next.SSH.SourceAddresses, next.SSH.Keep.D(), nextLang, nil)
			}
		}
		oa.SetSettings(next.PublicURL, !next.OAuth.Documents())
		webSrv.UpdateSettings(nextLang, next.Location, next.Branding)
		if nvmStatus != nil {
			pagesOut.UpdateSettings(next.PublicURL, next.Location, nvmStatus)
		} else {
			pagesOut.UpdateSettings(next.PublicURL, next.Location, nil)
		}
		vmWrite.Store(nvmStatus)
		vmRead.set(nvmQuery, nvmStatus)
		if vlt != nil {
			if nbot != nil {
				vlt.UpdateSettings(next.Credentials.AllowedHosts, next.Credentials.ExposedPasswordCheck, nextLang, nbot)
			} else {
				vlt.UpdateSettings(next.Credentials.AllowedHosts, next.Credentials.ExposedPasswordCheck, nextLang, nil)
			}
			vlt.SetTwoFactorCheck(next.Credentials.TwoFactorDirectoryCheck)
			vlt.SetBreachKey(next.Secrets.HIBPAPIKey)
			vlt.SetAdmins(next.Credentials.Admins)
			vlt.SetAttachmentLimits(next.Credentials.AttachmentLimits())
			vlt.SetSendFileMax(next.Credentials.SendFileLimit())
		}
		if gw := gwRuntime.Load(); gw != nil {
			var parsedVM *url.URL
			if next.VictoriaMetrics.URL != "" {
				parsedVM, _ = url.Parse(next.VictoriaMetrics.URL)
			}
			gw.Update(parsedVM, nvmTransport, next.Secrets.RulesToken, next.Gateway.ExerciseTarget)
		}
		hc := next.Secrets.HealthchecksBridgeURL
		hcURL.Store(&hc)
		updateFeishuHTTP(next)
		restartFeishuWS(next)

		brt := bridge.RuntimeDeps{
			Config: next,
			Lang:   nextLang,
		}
		if nfeishu != nil {
			brt.Feishu = nfeishu
			if next.Feishu.Callback == "websocket" {
				brt.WSReady = wsReadyFn
			}
		}
		if npush != nil {
			brt.Pushover = npush
		}
		if nbark != nil {
			brt.Bark = nbark
		}
		if nbot != nil {
			brt.Bot = nbot
		}
		if nvmQuery != nil {
			brt.VM = nvmQuery
		}
		br.UpdateConfig(brt)
	})

	var lease *ha.Lease
	var waitLease func()
	single := func(fn func(context.Context)) {
		go fn(ctx)
	}
	if boot.HAEnabled {
		pool, err := ha.OpenPool(boot.PostgresDSN, boot.HAExpire)
		if err != nil {
			log.Error("cannot start", "err", err)
			return 1
		}
		defer func() { _ = pool.Close() }()
		if lease, err = ha.Open(pool, ha.Options{Name: boot.HAName, ID: boot.HAID, Renew: boot.HARenew, Expire: boot.HAExpire, Log: log}); err != nil {
			log.Error("cannot start", "err", err)
			return 1
		}
		st.SetWriteGuard(lease.CheckWrite)
		single = func(fn func(context.Context)) {
			go ha.Single(ctx, lease, fn)
		}
		single(func(context.Context) {
			if err := migrateMachineAccess(st, log); err != nil {
				log.Error("machine access could not be made explicit", "err", err)
			}
		})
		st.RecheckTokens(func() bool { return !lease.Leader() })
		waitLease = lease.GoRun(ctx)
		go func() {
			t := time.NewTicker(30 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if !lease.Leader() {
						cdb.Reload()
						_ = mgr.Reload()
					}
					if err := st.RefreshTokens(); err != nil {
						log.Warn("token cache was not refreshed", "err", err)
					}
				}
			}
		}()
		sd.Standby = func() bool { return !lease.Leader() }
		sd.Live = lease.Healthy
		log.Info("high availability on: this instance answers /healthz with 503 until it holds the leader lease; /livez stays 200 while it can reach the database",
			"lease", boot.HAName, "id", lease.ID(), "renew", boot.HARenew.String(), "expire", boot.HAExpire.String())
	}
	if gate != nil && lease != nil {
		gate.SetLeader(lease.Leader)
	}

	single(func(lctx context.Context) {
		leaderCtx.Store(&lctx)
		curCfg, _ := mgr.Current()
		restartFeishuWS(curCfg)
		<-lctx.Done()
		wsMu.Lock()
		if wsCancel != nil {
			wsCancel()
			wsCancel = nil
			wsListener = nil
		}
		wsMu.Unlock()
	})

	ping := func(pctx context.Context, ok bool) error {
		u := hcURL.Load()
		if u == nil || *u == "" {
			return nil
		}
		return notify.Ping(pctx, nil, *u, ok)
	}
	single(func(lctx context.Context) {
		if err := br.RecordStart(lctx, version.Version); err != nil {
			log.Warn("cannot record this version's start as a change event", "err", err)
		}
		br.Run(lctx, ping)
	})
	go pagesOut.Run(ctx)
	single(func(lctx context.Context) {
		cdb.Reload()
		migrateMonitors(lctx, cdb, log)
		_ = mgr.Reload()
		if lease != nil {
			older.lead(lctx)
		}
		if moved, err := mgr.Migrate(lctx); err != nil {
			log.Error("the default inhibit rule could not be changed to name the machine; it is tried again at the next start", "err", err)
		} else if moved {
			log.Info("the default inhibit rule names the machine now: a critical alert mutes the warning of the same machine only")
		}
		if err := st.RefreshTokens(); err != nil {
			log.Warn("token cache was not refreshed", "err", err)
		}
		rt.Restore(watcher.AdoptGroups(st.Groups()))
		br.RestoreRaised()
		rt.Run(lctx)
		_ = st.SaveKept()
		st.ForgetKept() // whoever leads next begins with the database
	})
	single(func(lctx context.Context) { evaluator.Run(lctx, evaluateEvery) })
	single(func(lctx context.Context) { watcher.Run(lctx, evaluateEvery) })
	single(func(lctx context.Context) { secEvents.Run(lctx, securityEventsEvery) })
	single(ruleEvaluator.Run) // the alert rules, each on its own interval
	single(func(lctx context.Context) { recordJudged(lctx, evaluator, vmWrite.Load, log) })
	single(notifyChannels.Run)
	single(br.RunCallbacks) // what is recorded, to the agents that supervise
	single(mailer.Run)      // Beacon's own email, from the queue in the database
	inv := &inventory.Checker{Catalog: cdb.Catalog}
	inv.Register(m)
	go inv.Run(ctx)

	active := func(id string) error {
		c := cdb.Catalog()
		l, ok := c.Location(id)
		cur, _ := mgr.Current()
		switch {
		case !ok:
			return fmt.Errorf("location %s is not in the catalogue", id)
		case cur.BuiltinProbe.Enabled && id == config.BuiltinLocation:
			return errors.New(bridge.BuiltinNoToken)
		case !c.Expected(l, time.Now()):
			return fmt.Errorf("the machine of location %s has expired", id)
		}
		return nil
	}
	if ln, err := ctl.Listen(ctl.Path(boot.DataDir)); err == nil {
		var machines ctl.Machines
		if gate != nil {
			machines = gate
		}
		socket := http.NewServeMux()
		socket.Handle("/v1/config/", ctl.ConfigHandler(cdb))
		settingsMux := ctl.SettingsHandler(mgr, br.AnnounceSettingsChange)
		socket.Handle("/v1/settings", settingsMux)
		socket.Handle("/v1/settings/", settingsMux)
		silences := ctl.SilenceHandler(br)
		socket.Handle("/v1/silences", silences)
		socket.Handle("/v1/silences/", silences)
		people := ctl.PeopleHandler(br)
		for _, p := range ctl.PeoplePaths {
			socket.Handle(p, people)
		}
		socket.Handle("/v1/drill", ctl.DrillHandler(st, br.RecordDrill))
		if vlt != nil {
			socket.Handle("/v1/vault/", ctl.VaultHandler(vlt))
		}
		if kubeSvc != nil {
			socket.Handle("/v1/kube/", ctl.KubeHandler(kubeSvc, func() string {
				if c, _ := mgr.Current(); c != nil {
					return c.PublicURL
				}
				return ""
			}))
		}
		socket.Handle("/", ctl.Handler(st, active, machines))
		cs := &http.Server{Handler: socket, ReadHeaderTimeout: 5 * time.Second, ConnContext: ctl.ConnContext}
		go func() { _ = cs.Serve(ln) }()
		opened("socket", ln.Addr())
		defer func() { _ = cs.Close() }()
	} else if !errors.Is(err, errors.ErrUnsupported) {
		log.Warn("admin socket unavailable; CLI socket commands will not work", "err", err)
	}

	var vmURL *url.URL
	if cfg.VictoriaMetrics.URL != "" {
		vmURL, _ = url.Parse(cfg.VictoriaMetrics.URL)
	}
	gdeps := gateway.Deps{
		Auth:           auth,
		Catalog:        cdb.Catalog,
		Builtin:        cdb.Builtin,
		Targets:        cdb.Targets,
		Modules:        cdb.ModulesFor,
		ModuleProtocol: cdb.ModuleProtocol,
		VM:             vmURL,
		VMTransport:    vmTransport,
		Alerts: func(sender string, in []router.Postable) error {
			if sender == "" { // an older copy of Beacon's rules judges what the watch does
				watcher.Adopt(in)
			}
			return rt.Ingest(sender, in)
		},
		Changes:    br.RecordChange,
		RulesToken: cfg.Secrets.RulesToken,
		Metrics:    m,
		Log:        log,
		Requests:   board,
		Exercise:   drillProof,
		Results:    evaluator.Observe,
		Heard:      watcher.Heard,
		Collectors: said,
		HeardMachine: func(machine string, at time.Time) {
			watcher.HeardMachine(machine, at)
			secEvents.Seen(machine, at) // a machine's first day with a collector begins with its first push
		},
		Screenshots:    screenshotSink(cdb, st),
		ExerciseTarget: cfg.Gateway.ExerciseTarget,
	}
	// Security events from machines' collectors.
	gdeps.Events = secEvents.Receive
	if lease != nil {
		gdeps.Leader = lease.Leader
	}
	gdeps.Collection = collectionInForce(st) // each machine's collection configuration, with its settings
	gw, gwHandler := gateway.New(gdeps)
	gwRuntime.Store(gw)
	sd.Machines, sd.MachineRoutes = gwHandler, gateway.MachineRoutes // the one address answers machines too
	hs := &http.Server{
		Addr:              boot.Listen,
		Handler:           server.Handler(sd),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
	}
	close(built)
	errc := make(chan error, 3)
	go func() { errc <- listenAndServe(hs, "listen") }()
	var gs *http.Server
	if boot.GatewayListen != "" {
		gs = &http.Server{
			Addr:              boot.GatewayListen,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       server.MachineReadTimeout,
			WriteTimeout:      2 * time.Minute,
			IdleTimeout:       5 * time.Minute,
			Handler:           gwHandler,
		}
		go func() { errc <- listenAndServe(gs, "gateway-listen") }()
	}
	single(builtin.lead(gw, evaluator.Loaded()))
	single(gate.Hold)
	if gate != nil && boot.SSHListen != "" {
		single(func(lctx context.Context) {
			ln, err := (&net.ListenConfig{}).Listen(lctx, "tcp", boot.SSHListen)
			if err != nil {
				if lctx.Err() == nil {
					errc <- fmt.Errorf("ssh-listen: %w", err)
				}
				return
			}
			opened("ssh-listen", ln.Addr())
			go func() {
				<-lctx.Done()
				_ = ln.Close()
			}()
			if err := gate.Serve(lctx, ln); err != nil && lctx.Err() == nil {
				errc <- err
			}
		})
		single(func(lctx context.Context) { gate.Tidy(lctx) })
	}
	log.Info("beacon started",
		"version", version.Version,
		"listen", boot.Listen,
		"feishu_app", deps.Feishu != nil,
		"callback", cfg.Feishu.Callback,
		"pushover", deps.Pushover != nil,
		"locations", len(cdb.Catalog().Locations),
		"gateway", boot.GatewayListen,
		"targets", cdb.Targets().Count(),
		"config_version", cdb.Version(),
		"ssh", map[bool]string{true: boot.SSHListen, false: "off"}[gate != nil],
		"agent_hooks", len(cfg.Agents),
	)
	code := 0
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("server failed", "err", err)
			code = 1
		}
	}
	stop()
	gate.Stop() // before the store closes, and before the lease goes: what is open is put on record
	if waitLease != nil {
		waitLease()
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = hs.Shutdown(sctx)
	if gs != nil {
		_ = gs.Shutdown(sctx)
	}
	if code != 0 {
		return code
	}
	log.Info("beacon stopped")
	return 0
}

// opened is told the address of each listener once it is open, by the name of its flag, and of the admin socket as
// "socket". The service needs none of it: a test asks for port 0 and learns here which port it was given.
var opened = func(flag string, at net.Addr) {}

// listenAndServe is hs.ListenAndServe, which keeps the address it listens at to itself.
func listenAndServe(hs *http.Server, flag string) error {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", hs.Addr)
	if err != nil {
		return err
	}
	opened(flag, ln.Addr())
	return hs.Serve(ln)
}

// sinkFunc hands the router's groups to the bridge, which is created after the router.
type sinkFunc struct {
	hook      func(context.Context, alertmanager.Webhook) error
	silenced  func(context.Context, alertmanager.Webhook, store.SilenceRecord) error
	inhibited func(context.Context, alertmanager.Webhook) error
	watchdog  func()
}

func (s sinkFunc) HandleWebhook(ctx context.Context, w alertmanager.Webhook) error {
	return s.hook(ctx, w)
}
func (s sinkFunc) HandleSilenced(ctx context.Context, w alertmanager.Webhook, by store.SilenceRecord) error {
	return s.silenced(ctx, w, by)
}
func (s sinkFunc) HandleInhibited(ctx context.Context, w alertmanager.Webhook) error {
	return s.inhibited(ctx, w)
}
func (s sinkFunc) Watchdog() { s.watchdog() }

// routerConfig compiles the routing section.
func routerConfig(c config.Routing) (router.Config, error) {
	out := router.Config{GroupBy: c.GroupBy, GroupWait: c.GroupWait.D(), GroupInterval: c.GroupInterval.D(), ResolveTimeout: c.ResolveTimeout.D()}
	for _, r := range c.Routes {
		m, err := router.CompileLabels(r.Match)
		if err != nil {
			return out, err
		}
		route := router.Route{Match: m, GroupBy: r.GroupBy}
		if r.GroupWait != nil {
			wait := r.GroupWait.D()
			route.GroupWait = &wait
		}
		out.Routes = append(out.Routes, route)
	}
	for _, in := range c.Inhibit {
		src, dst, err := in.Sets()
		if err != nil {
			return out, err
		}
		out.Inhibit = append(out.Inhibit, router.Inhibit{Source: src, Target: dst, Equal: in.Equal})
	}
	return out, nil
}

// enroll gives a machine or rule engine its gateway token. The secret alone goes to stdout.
func enroll(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rotate := fs.Bool("rotate", false, "replace the token of a subject that is enrolled already")
	var pos []string
	rest := args
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		rest = fs.Args()
		if len(rest) > 0 {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	if len(pos) != 2 || ctl.EnrollKinds[pos[0]] == "" {
		fmt.Fprintln(stderr, "enroll probe|host|heartbeat|rules NAME [-rotate]")
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	out, err := c.Enroll(context.Background(), ctl.EnrollRequest{Kind: pos[0], Subject: pos[1], Rotate: *rotate})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintln(stdout, out.Secret)
	fmt.Fprintf(stderr, "enrolled %s (%s, expires %s); the token above is not shown again\n",
		out.Token.Name, strings.Join(out.Token.Scopes, ","), out.Token.Expires.Local().Format(time.DateOnly))
	if pos[0] == "probe" {
		sayProbeCommand(c, out.Secret, stdout, stderr)
	}
	return 0
}

// sayProbeCommand says on stderr how the location's probe is started with Docker: with the token when a
// person reads it with the command, and not when the token goes to a file.
func sayProbeCommand(c *ctl.Client, token string, stdout, stderr io.Writer) {
	u, err := c.MachineURL(context.Background())
	if err != nil {
		return // an older service: the token is all it says
	}
	if f, ok := stdout.(*os.File); !ok {
		token = "TOKEN"
	} else if st, err := f.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
		token = "TOKEN"
	}
	fmt.Fprintf(stderr, "Run this on the location's machine:\n\n%s\n\n", bridge.ProbeCommand(u, token))
	if p, err := url.Parse(u); u == "" {
		fmt.Fprintf(stderr, "(public_url is not set: put Beacon's own address in place of %s)\n", bridge.AddressUnknown)
	} else if err == nil && loopback(p.Hostname()) {
		fmt.Fprintf(stderr, "(another machine cannot reach %s: set BEACON_PUBLIC_URL to an address it can)\n", u)
	}
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || ip != nil && ip.IsLoopback()
}

func dial(stderr io.Writer) (*ctl.Client, bool) {
	dataDir := os.Getenv("BEACON_DATA_DIR")
	if dataDir == "" {
		dataDir = config.DefaultDataDir
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := ctl.Dial(ctx, ctl.Path(dataDir))
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) {
			fmt.Fprintf(stderr, "cannot reach the running service at %s: %v\n(run this inside the container: docker exec beacon beacon …; or set BEACON_DATA_DIR to the -data-dir beacon serve was started with)\n", ctl.Path(dataDir), err)
		} else {
			fmt.Fprintln(stderr, err)
		}
		return nil, false
	}
	return c, true
}

func token(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	ctx := context.Background()
	switch args[0] {
	case "create":
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			fmt.Fprintln(stderr, "token create NAME -scopes a,b [-expires 365d|never]")
			return 2
		}
		fs := flag.NewFlagSet("token create", flag.ContinueOnError)
		fs.SetOutput(stderr)
		scopes := fs.String("scopes", "status:read", "comma-separated scopes: "+strings.Join(store.Scopes, ", "))
		expires := fs.String("expires", "365d", "lifetime, such as 90d or 720h, or never")
		sshKey := fs.String("ssh-key", "", "a public key for the SSH channel (an authorized_keys line), or @FILE")
		machines := fs.String("machines", "", "the machines the token reaches: all (clusters and databases too), or names (name@72h, name@2026-12-31 or name@never for an end); none when empty")
		if err := fs.Parse(args[2:]); err != nil {
			return 2
		}
		req := ctl.TokenRequest{Name: args[1], Scopes: strings.Split(*scopes, ","), TTL: *expires}
		if *sshKey != "" {
			k, err := keyArg(*sshKey)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			req.SSHKeys = []string{k}
		}
		if *machines != "" {
			req.Machines = strings.Split(*machines, ",")
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err := c.CreateToken(ctx, req)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stderr, "token %s created with %s, %s. The secret is shown only now:\n", out.Token.Name, strings.Join(out.Token.Scopes, ","), expiresWords(out.Token.Expires))
		fmt.Fprintln(stdout, out.Secret)
		return 0
	case "list":
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		list, err := c.Tokens(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tSCOPES\tMACHINES\tEXPIRES\tLIFETIME\tRENEWED\tCREATED BY")
		for _, t := range list {
			renewed := "-"
			if !t.Renewed.IsZero() {
				renewed = t.Renewed.Local().Format(time.DateOnly)
			}
			scopes, machines := strings.Join(t.Scopes, ","), t.MachineAccess().String()
			if t.Agent != "" {
				scopes, machines = "agent "+t.Agent+"'s", "agent "+t.Agent+"'s"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", t.Name, scopes, machines, expiryColumn(t.Expires), t.Lifetime, renewed, t.CreatedBy)
		}
		_ = tw.Flush()
		return 0
	case "ssh-key", "machines":
		return tokenSSH(args, stdout, stderr)
	case "claim":
		return tokenClaim(args[1:], stdout, stderr)
	case "expires":
		return tokenExpires(args[1:], stdout, stderr)
	case "revoke":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "token revoke NAME")
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if err := c.RevokeToken(ctx, args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "token %s revoked\n", args[1])
		return 0
	}
	usage(stderr)
	return 2
}

func drill(args []string, stdout, stderr io.Writer) int {
	ctx := context.Background()
	var verb, arg string
	for i, a := range args {
		switch i {
		case 0:
			verb = a
		case 1:
			arg = a
		default:
			verb = ""
		}
	}
	if (verb != "fail" || arg == "") && ((verb != "off" && verb != "status") || arg != "") {
		fmt.Fprintln(stderr, "drill fail 15m | drill off | drill status")
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	var (
		state ctl.DrillState
		err   error
	)
	switch verb {
	case "fail":
		state, err = c.Drill(ctx, arg)
	case "off":
		state, err = c.Drill(ctx, "off")
	default:
		state, err = c.DrillStatus(ctx)
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if state.Until.IsZero() || time.Now().After(state.Until) {
		fmt.Fprintln(stdout, "no drill: /drill/healthz answers 200")
	} else {
		fmt.Fprintf(stdout, "drill until %s: /drill/healthz answers 503\n", state.Until.Local().Format(time.DateTime))
	}
	if state.Run != "" {
		fmt.Fprintf(stdout, "drill run %s\n", state.Run)
	}
	if len(state.Observed) > 0 {
		fmt.Fprintf(stdout, "verified drill responses from %s\n", strings.Join(state.Observed, ", "))
	}
	return 0
}

func healthcheck(args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	own := "http://127.0.0.1:17001/livez"
	if os.Getenv("BEACON_PROBE_GATEWAY") != "" { // the image runs beacon-probe in this container
		own = "http://127.0.0.1:17009/healthz"
	}
	u := fs.String("url", own, "address to check")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, *u, nil)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, resp.Status)
		return 1
	}
	return 0
}
