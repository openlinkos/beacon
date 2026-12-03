package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/metrics"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/s3"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// shellCommands reads, for the evidence and the timeline, the commands run at a shell's prompt from a
// session's transcript, without their output.
func shellCommands(gate *sshgate.Gate) func(string) []bridge.ShellCommand {
	return func(id string) []bridge.ShellCommand {
		t, err := gate.Session(id)
		if err != nil {
			return nil
		}
		out := make([]bridge.ShellCommand, 0, len(t.Commands))
		for _, c := range t.Commands {
			out = append(out, bridge.ShellCommand{Command: c.Command, Exit: c.Exit, Started: c.Started})
		}
		return out
	}
}

// newGate builds the SSH channel using the database-stored Ed25519 host key and certificate authority;
// returns nil when the SSH listener is disabled.
func newGate(boot config.Bootstrap, cfg *config.Config, host, ca ssh.Signer, st *store.Store, bot *notify.GroupBot, pages *link.Pages, m *metrics.Metrics, log *slog.Logger) (*sshgate.Gate, error) {
	if boot.SSHListen == "" || host == nil || ca == nil {
		return nil, nil
	}
	lang := i18n.ZH
	if cfg.Language == "en" {
		lang = i18n.EN
	}
	d := sshgate.Deps{
		Store:           st,
		HostKey:         host,
		CA:              ca,
		SourceAddresses: cfg.SSH.SourceAddresses,
		Dir:             filepath.Join(boot.DataDir, "recordings"),
		Keep:            cfg.SSH.Keep.D(),
		Lang:            lang,
		Metrics:         m,
		Log:             log,
		PublicAddress:   cfg.SSH.PublicAddress,
		Pages:           pages,
		Watermark:       cfg.SSH.Watermark,
	}
	if bot != nil {
		d.Bot = bot
	}
	if cfg.SSH.Recordings == "s3" {
		files, err := s3.NewStore(s3.Options{
			Endpoint:        cfg.SSH.RecordingsS3.Endpoint,
			Region:          cfg.SSH.RecordingsS3.Region,
			Bucket:          cfg.SSH.RecordingsS3.Bucket,
			AccessKeyID:     cfg.Secrets.S3AccessKeyID,
			SecretAccessKey: cfg.Secrets.S3SecretAccessKey,
			Dir:             d.Dir,
			Log:             log,
		})
		if err != nil {
			return nil, err
		}
		d.Files = files
	}
	return sshgate.New(d)
}

// keyArg is a public key given on the command line, or @FILE to read it from a file.
func keyArg(s string) (string, error) {
	if path, ok := strings.CutPrefix(s, "@"); ok {
		b, err := os.ReadFile(path) //nolint:gosec // the operator names the file
		return strings.TrimSpace(string(b)), err
	}
	return s, nil
}

// positional splits args into flags (parsed by fs) and positional arguments, in any order.
func positional(fs *flag.FlagSet, args []string) ([]string, bool) {
	var pos []string
	rest := args
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			return nil, false
		}
		rest = fs.Args()
		if len(rest) > 0 {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	return pos, true
}

func machine(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	ctx := context.Background()
	switch args[0] {
	case "group":
		return machineGroupCmd(args[1:], stdout, stderr)
	case "set":
		return machineSetCmd(args[1:], stdout, stderr)
	case "login":
		return machineLoginCmd(args[1:], stdout, stderr)
	case "who":
		return machineWhoCmd(args[1:], stdout, stderr)
	case "add":
		fs := flag.NewFlagSet("machine add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		user := fs.String("user", "beacon", "the default account on the machine, the principal of Beacon's certificates")
		accounts := fs.String("accounts", "", "more accounts the machine accepts Beacon's certificates for: name or name:note, comma-separated")
		labels := fs.String("labels", "", "labels: key=value, comma-separated")
		groups := fs.String("groups", "", "the machine groups it sits in, comma-separated")
		databases := fs.String("databases", "", "ports behind it that are databases: port=postgres or port=mysql, comma-separated (none: 5432 and 3306 are read as theirs)")
		platform := fs.String("platform", "", "linux (the default) or other")
		critical := fs.Bool("critical", false, "mark the machine critical, for whoever works on it")
		note := fs.String("note", "", "what the machine is")
		replace := fs.Bool("replace", false, "pin the host key of a machine that is added already again")
		key := fs.String("key", "", "connector machines: the public key the machine connects out with (an authorized_keys line), or @FILE")
		hostKey := fs.String("host-key", "", "connector machines: the machine's host key (its /etc/ssh/ssh_host_ed25519_key.pub), or @FILE; learned at its first connection otherwise")
		gateway := fs.String("gateway", "", "the machine Beacon reaches this one through, as ssh -J does; HOST[:PORT] is then its address in the gateway's network")
		protocol := fs.String("protocol", "ssh", "ssh, or telnet for a network device people open in the console's terminal (port 23 by default; not encrypted, no host key)")
		pos, ok := positional(fs, args[1:])
		if !ok {
			return 2
		}
		if len(pos) != 2 {
			fmt.Fprintln(stderr, "machine add NAME HOST[:PORT]|connector [-protocol ssh|telnet] [-gateway MACHINE] [-user beacon] [-accounts a,b:note] [-labels k=v] [-groups g] [-databases port=kind] [-platform linux] [-critical] [-note TEXT] [-replace] [-key KEY|@FILE] [-host-key KEY|@FILE]")
			return 2
		}
		lbl, err := labelsArg(*labels)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		dbs, err := databasesArg(*databases)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		more := accountsArg(*accounts)
		if len(more) > 0 {
			more = append([]store.MachineAccount{{Name: *user}}, more...)
		}
		ck, err := keyArg(*key)
		if err == nil {
			*hostKey, err = keyArg(*hostKey)
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		a, err := c.AddMachine(ctx, sshgate.MachineInput{Name: pos[0], Address: pos[1], Gateway: *gateway, User: *user, Critical: *critical, Note: *note, Replace: *replace,
			ConnectorKey: ck, HostKey: *hostKey, Accounts: more, Labels: lbl, Groups: list(*groups), Databases: dbs, Platform: *platform, Protocol: *protocol})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if a.Connector != nil {
			printConnector(stdout, a)
			return 0
		}
		var names []string
		for _, acc := range a.Machine.Accounts {
			names = append(names, acc.Name)
		}
		at := a.Machine.Address
		if a.Machine.Gateway != "" {
			at += " through the gateway " + a.Machine.Gateway
		}
		if a.Machine.Protocol == store.ProtocolTelnet {
			fmt.Fprintf(stdout, "added the Telnet device %s at %s; give Beacon its login (beacon machine login %s -username USER -password-file -) for agents to reach it, or people sign in at its prompt\n", a.Machine.Name, at, a.Machine.Name)
			fmt.Fprintln(stdout, "Telnet is not encrypted and Beacon cannot verify the device: use it on networks you trust, or through a gateway in the device's network")
			return 0
		}
		fmt.Fprintf(stdout, "added %s at %s as %s; its host key is %s\n", a.Machine.Name, at, strings.Join(names, ","), a.Machine.HostKey)
		fmt.Fprintf(stdout, "On the machine, as root, if not done yet (Beacon's certificates are trusted for %s alone):\n", strings.Join(names, ", "))
		for _, line := range strings.Split(strings.TrimRight(a.Setup, "\n"), "\n") {
			fmt.Fprintf(stdout, "  %s\n", line)
		}
		fmt.Fprintln(stdout, "(see docs/guide/machines.md for sudo and for PerSourcePenaltyExemptList)")
		return 0
	case "import":
		return machineImportCmd(ctx, args[1:], stdout, stderr)
	case "connector":
		fs := flag.NewFlagSet("machine connector", flag.ContinueOnError)
		fs.SetOutput(stderr)
		key := fs.String("key", "", "the public key the machine connects out with (an authorized_keys line), or @FILE")
		pos, ok := positional(fs, args[1:])
		if !ok {
			return 2
		}
		if len(pos) != 1 || *key == "" {
			fmt.Fprintln(stderr, "machine connector NAME -key KEY|@FILE")
			return 2
		}
		k, err := keyArg(*key)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		v, err := c.SetMachineConnector(ctx, pos[0], k)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "machine %s connects out with the key %s; %s\n", v.Name, fingerprintOf(k), connectedText(v))
		return 0
	case "list":
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		l, err := c.Machines(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tADDRESS\tACCOUNTS\tGROUPS\tHOST KEY\tADDED\tNOTE")
		for _, m := range l.Machines {
			name, addr, hk := m.Name, m.Address, m.HostKey
			if m.Critical {
				name += " (critical)"
			}
			if m.Connector {
				addr += " (" + connectedText(m) + ")"
				if hk == "" {
					hk = "(learned at its first connection)"
				}
			}
			if m.Gateway != "" {
				addr += " via " + m.Gateway
			}
			if m.Protocol == store.ProtocolTelnet {
				addr += " (telnet)"
				hk = "none (Telnet)"
			}
			var accounts []string
			for _, a := range m.Accounts {
				accounts = append(accounts, a.Name)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", name, addr, strings.Join(accounts, ","), strings.Join(m.Groups, ","), hk, m.Added.Local().Format(time.DateOnly), m.Note)
		}
		_ = tw.Flush()
		return 0
	case "remove":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "machine remove NAME")
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if err := c.RemoveMachine(ctx, args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "machine %s removed\n", args[1])
		return 0
	case "ca":
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		st, err := c.SSH(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if !st.Enabled {
			fmt.Fprintln(stderr, "the SSH channel is off: start beacon serve without -ssh-listen off")
			return 1
		}
		fmt.Fprintln(stdout, st.TrustedUserCAKey)
		return 0
	}
	usage(stderr)
	return 2
}

// connectedText says whether a connector machine is connected, and since when.
func connectedText(m sshgate.MachineView) string {
	if m.Connected == nil || !*m.Connected {
		return "disconnected"
	}
	return "connected since " + m.ConnectedSince.Local().Format(time.DateTime)
}

// fingerprintOf is the SHA256 fingerprint of a public key line, or the line itself when it does not parse.
func fingerprintOf(line string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return line
	}
	return ssh.FingerprintSHA256(k)
}

// printConnector prints what a machine behind NAT needs on its side.
func printConnector(stdout io.Writer, a sshgate.Added) {
	hk := "its host key is " + a.Machine.HostKey
	if a.Connector.HostKeyPending {
		hk = "its host key will be pinned when it first connects (the audit log and the chat will say so; -host-key pins it now)"
	}
	fmt.Fprintf(stdout, "added %s as a connector machine (user %s): it connects out to Beacon with ssh -R; %s\n", a.Machine.Name, a.Machine.User, hk)
	fmt.Fprintf(stdout, "On the machine, as root (idempotent; see docs/guide/machines.md, Machines behind NAT):\n")
	for _, line := range strings.Split(strings.TrimRight(a.Connector.Script, "\n"), "\n") {
		fmt.Fprintf(stdout, "  %s\n", line)
	}
}

func sshCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) >= 2 && args[0] == "terminate" {
		fs := flag.NewFlagSet("ssh terminate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		reason := fs.String("reason", "", "why, as the session's record, the audit log and the chat will say")
		pos, ok := positional(fs, args[1:])
		if !ok || len(pos) != 1 || *reason == "" {
			fmt.Fprintln(stderr, "ssh terminate SESSION -reason TEXT")
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if err := c.Terminate(context.Background(), pos[0], *reason); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "session %s ended\n", pos[0])
		return 0
	}
	if len(args) >= 2 && args[0] == "lock" {
		fs := flag.NewFlagSet("ssh lock", flag.ContinueOnError)
		fs.SetOutput(stderr)
		reason := fs.String("reason", "", "why, as the user's terminal, the audit log and the chat will say (optional)")
		pos, ok := positional(fs, args[1:])
		if !ok || len(pos) != 1 {
			fmt.Fprintln(stderr, "ssh lock SESSION [-reason TEXT]")
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		l, err := c.Lock(context.Background(), pos[0], *reason)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "session %s locked by %s; beacon ssh unlock %s lets it go on\n", pos[0], l.By, pos[0])
		return 0
	}
	if len(args) == 2 && args[0] == "unlock" {
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if err := c.Unlock(context.Background(), args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "session %s unlocked\n", args[1])
		return 0
	}
	if len(args) != 1 || (args[0] != "pause" && args[0] != "resume" && args[0] != "status") {
		fmt.Fprintln(stderr, "ssh pause | ssh resume | ssh status | ssh terminate SESSION -reason TEXT | ssh lock SESSION [-reason TEXT] | ssh unlock SESSION")
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	ctx := context.Background()
	var st ctl.SSHState
	var err error
	if args[0] == "status" {
		st, err = c.SSH(ctx)
	} else {
		st, err = c.PauseSSH(ctx, args[0] == "pause")
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	switch {
	case !st.Enabled:
		fmt.Fprintln(stdout, "the SSH channel is off")
	case !st.PausedSince.IsZero():
		fmt.Fprintf(stdout, "access to machines is paused since %s\n", st.PausedSince.Local().Format(time.DateTime))
	default:
		fmt.Fprintf(stdout, "agents reach machines; the channel's host key is %s\n", st.HostKey)
	}
	return 0
}

// tokenSSH handles `token ssh-key NAME add KEY|@FILE`, `token ssh-key NAME remove FINGERPRINT` and
// `token machines NAME a,b|all`.
func tokenSSH(args []string, stdout, stderr io.Writer) int {
	ctx := context.Background()
	var out ctl.TokenInfo
	var err error
	switch {
	case args[0] == "ssh-key" && len(args) == 4 && (args[2] == "add" || args[2] == "remove"):
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if args[2] == "add" {
			key, kerr := keyArg(args[3])
			if kerr != nil {
				fmt.Fprintln(stderr, kerr)
				return 1
			}
			out, err = c.AddSSHKey(ctx, args[1], key)
		} else {
			out, err = c.RemoveSSHKey(ctx, args[1], args[3])
		}
	case args[0] == "machines" && len(args) == 3:
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err = c.SetTokenMachines(ctx, args[1], strings.Split(args[2], ","))
	default:
		fmt.Fprintln(stderr, "token ssh-key NAME add KEY|@FILE | token ssh-key NAME remove FINGERPRINT | token machines NAME a,b|all")
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "token %s: SSH keys %s; machines %s\n", out.Name, strings.Join(out.SSHKeys, " "), out.MachineAccess().String())
	return 0
}
