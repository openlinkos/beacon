package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// People and their agents on the command line, through the admin socket: the first account's setup
// link, invitations, roles, disabling, reset links; agents with their first token and what connects each
// kind of client with it, as the console shows it; claiming a legacy token. The links and the secret are printed once, on stdout; the rest goes
// to stderr.

const userUsage = `user list
user invite -role viewer|auditor|oncall|operator|owner [-note TEXT]
user withdraw ID                    (an invitation, by its ID in user list)
user disable NAME | user enable NAME
user role NAME viewer|auditor|oncall|operator|owner
user reset NAME                     (a link for a new password; it also removes their SSH keys, passkeys and security keys)
user two-factor-reset NAME          (for someone who lost their authenticator and recovery codes)
user sign-out NAME                  (their console sessions end; they may sign in again)
user remove NAME                    (for good, with their agents and their personal vault)
` + userGroupUsage

const agentUsage = `agent add NAME -owner USER [-role readonly|auditor|oncall|operator|owner] [-machines all|a,b] [-expires 365d|never] [-ssh-key KEY|@FILE] [-until END]
agent add NAME -owner USER -scopes a,b    (custom scopes, still within USER's role)
agent list
` + agentRoleUsage + `
agent machines NAME all|a,b|none          (all: every machine, cluster and database its owner reaches; name@72h, name@2026-12-31 or name@never: when its access to a machine ends)
` + agentUntilUsage + `
` + agentTokenUsage + `
` + agentSSHKeyUsage + `
agent disable NAME | agent enable NAME
` + agentDirectoryUsage + `
agent callback NAME -url URL [-kinds command,secret] [-secret-file FILE | -new-secret]
agent callback NAME -test | -remove
agent remove NAME`

// announceSetup writes, while Beacon has no account, a one-time link to make the first one (an owner,
// valid 30 minutes) to the log, and says how many legacy tokens wait to be claimed.
func announceSetup(br *bridge.Bridge, st *store.Store, log *slog.Logger) {
	if n := len(br.LegacyTokens()); n > 0 {
		log.Info("legacy tokens keep working; an owner can claim each as an agent of a person on the console's Tokens page or with beacon token claim", "legacy_tokens", n)
	}
	if st.HasAccounts() {
		return
	}
	l, err := br.SetupLink("start")
	if err != nil {
		log.Warn("cannot make the setup link", "err", err)
		return
	}
	attrs := []any{"setup_link", l.URL, "expires", l.Expires.Format(time.RFC3339)}
	if strings.HasPrefix(l.URL, "/") { // as beacon setup says it
		attrs = append(attrs, "note", "public_url is not set: put Beacon's own address in front of the path")
	}
	log.Warn("Beacon has no accounts yet: open this one-time link within 30 minutes to make the first, an owner; beacon setup prints a new one", attrs...)
}

// sshConfig is the ssh configuration for a principal: a block for each machine it reaches and the
// channel's known_hosts line; empty without the channel's public address.
func sshConfig(gate *sshgate.Gate) func(string, string) string {
	return func(key, machine string) string {
		address := gate.PublicAddress()
		if address == "" {
			return ""
		}
		if machine != "" {
			cfg, hosts := gate.ConnectionConfig(sshgate.Actor{Key: key}, address, machine)
			if cfg == "" {
				return ""
			}
			return "# " + sshgate.PersonalConfigPath + "\n" + cfg + "\n\n# ~/.ssh/known_hosts\n" + hosts
		}
		l, err := gate.List(sshgate.Actor{Key: key}, address)
		if err != nil || l.SSHConfig == "" {
			return ""
		}
		return "# ~/.ssh/config\n" + l.SSHConfig + "\n\n# ~/.ssh/known_hosts\n" + l.KnownHosts
	}
}

// setupCmd prints the one-time link that creates the first account, an owner.
func setupCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: beacon setup\nprints the one-time link that makes the first account, an owner; it takes no arguments\n(BEACON_DATA_DIR names the running service's data directory, /var/lib/beacon by default)")
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	l, err := c.SetupLink(context.Background())
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stderr, "Open this link within 30 minutes (until %s) to make the first account, an owner. It works once:\n", l.Expires.Local().Format(time.DateTime))
	fmt.Fprintln(stdout, l.URL)
	if u, err := url.Parse(l.URL); strings.HasPrefix(l.URL, "/") {
		fmt.Fprintln(stderr, "(public_url is not set: put Beacon's own address in front of the path)")
	} else if err == nil && loopback(u.Hostname()) {
		fmt.Fprintf(stderr, "(on another machine, put the https:// address you open Beacon at in front of %s)\n", u.RequestURI())
	}
	fmt.Fprint(stderr, connectOwnersAgent)
	return 0
}

// connectOwnersAgent says how the first owner's agent connects, once there is an owner for it to act for.
const connectOwnersAgent = `
Then connect your agent. In the console: User management › Agents › Connect agent. Or here, with the username you chose:
  beacon agent add claude-code -owner USERNAME -machines all
which prints what to paste into Claude Code, Codex, Cursor or another MCP client.
Add -role owner for an agent that is to set Beacon up and look after it as you do, or give it later:
  beacon agent role claude-code owner
`

func userCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, userUsage)
		return 2
	}
	if args[0] == "group" {
		return userGroupCmd(args[1:], stdout, stderr)
	}
	ctx := context.Background()
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	switch args[0] {
	case "list":
		out, err := c.Users(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "USERNAME\tDISPLAY NAME\tROLE\tSTATUS\tLAST SIGN-IN\tMACHINES\tAGENTS")
		for _, u := range out.Users {
			status, last := "enabled", "-"
			if u.Disabled {
				status = "disabled"
			}
			if !u.LastSignIn.IsZero() {
				last = u.LastSignIn.Local().Format(time.DateTime)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", u.Username, u.DisplayName, u.Role, status, last, u.MachineAccess().String(), strings.Join(u.Agents, ","))
		}
		_ = tw.Flush()
		if len(out.Invitations) > 0 {
			fmt.Fprintf(stdout, "\n%d invitations not yet used:\n", len(out.Invitations))
			for _, l := range out.Invitations {
				fmt.Fprintf(stdout, "  %s as %s, by %s, until %s %s\n", l.ID, l.Role, l.CreatedBy, l.Expires.Local().Format(time.DateTime), l.Note)
			}
		}
		return 0
	case "invite":
		fs := flag.NewFlagSet("user invite", flag.ContinueOnError)
		fs.SetOutput(stderr)
		role := fs.String("role", "", "what the person may do: "+strings.Join(store.Roles, ", "))
		note := fs.String("note", "", "who the invitation is for, as the list shows it")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || *role == "" {
			fmt.Fprintln(stderr, "user invite -role viewer|auditor|oncall|operator|owner [-note TEXT]")
			return 2
		}
		l, err := c.Invite(ctx, ctl.InviteRequest{Role: *role, Note: *note})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stderr, "An invitation to join as %s, until %s. Send the link to that person only; it works once:\n", l.Role, l.Expires.Local().Format(time.DateTime))
		fmt.Fprintln(stdout, l.URL)
		return 0
	case "withdraw":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "user withdraw ID: an invitation's ID, as user list has it")
			return 2
		}
		l, err := c.WithdrawInvitation(ctx, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s is withdrawn: its link works no longer\n", l.ID)
		return 0
	case "sign-out":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "user sign-out NAME")
			return 2
		}
		out, err := c.SignOutUser(ctx, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s is signed out: %d console sessions ended\n", args[1], out.Sessions)
		return 0
	case "remove":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "user remove NAME\ndeletes the account for good, with their agents and their personal vault; user disable keeps all of it")
			return 2
		}
		out, err := c.RemoveUser(ctx, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		with := ""
		if len(out.Agents) > 0 {
			with = ", with their agents " + strings.Join(out.Agents, ", ")
		}
		fmt.Fprintf(stdout, "%s is removed%s\n", args[1], with)
		return 0
	case "disable", "enable":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "user "+args[0]+" NAME")
			return 2
		}
		disabled := args[0] == "disable"
		u, err := c.UpdateUser(ctx, args[1], bridge.UserChange{Disabled: &disabled})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s is %sd\n", u.Username, args[0])
		return 0
	case "role":
		if len(args) != 3 {
			fmt.Fprintln(stderr, "user role NAME viewer|auditor|oncall|operator|owner")
			return 2
		}
		u, err := c.UpdateUser(ctx, args[1], bridge.UserChange{Role: &args[2]})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "%s is %s now; their sessions and agents follow at once\n", u.Username, u.Role)
		return 0
	case "reset":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "user reset NAME\nprints a link for a new password; using it also removes NAME's SSH keys, passkeys and security keys")
			return 2
		}
		l, err := c.ResetUser(ctx, args[1])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stderr, "With this link %s chooses a new password, once, until %s.\nIt also removes their SSH keys, passkeys and security keys.\nTheir sign-ins and their agents' OAuth sign-ins end; their agents' tokens keep working unless revoked:\n", l.User, l.Expires.Local().Format(time.DateTime))
		fmt.Fprintln(stdout, l.URL)
		return 0
	case "two-factor-reset":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "user two-factor-reset NAME")
			return 2
		}
		if err := c.ResetTwoFactor(ctx, args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stderr, "%s signs in with the password alone now, and sets up two-factor sign-in again when the owner requires it. Their console sessions ended.\n", args[1])
		return 0
	}
	fmt.Fprintln(stderr, userUsage)
	return 2
}

func agentCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, agentUsage)
		return 2
	}
	ctx := context.Background()
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("agent add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		owner := fs.String("owner", "", "the person the agent acts for")
		preset := fs.String("role", "", "what it may do: "+strings.Join(store.Presets, ", ")+"; by default the strongest the owner's role allows, but "+store.PresetOwner+", which administers Beacon and must be named")
		fs.StringVar(preset, "preset", "", "the same as -role, its name before")
		scopes := fs.String("scopes", "", "comma-separated scopes instead of a role (custom), within the owner's role")
		machines := fs.String("machines", "", "the machines it reaches: all (clusters and databases too), or names (name@72h, name@2026-12-31 or name@never for an end); none when empty")
		expires := fs.String("expires", "365d", "its token's lifetime, such as 90d or 720h, or never")
		sshKey := fs.String("ssh-key", "", "a public key for the SSH channel (an authorized_keys line), or @FILE")
		until := fs.String("until", "", "when the agent ends, with every credential it has: 72h, 90d, 2026-12-31 or an RFC 3339 time; it does not when empty")
		pos, ok := positional(fs, args[1:])
		if !ok || len(pos) != 1 || *owner == "" {
			fmt.Fprintln(stderr, agentUsage)
			return 2
		}
		req := ctl.AgentRequest{Name: pos[0], Owner: *owner, Preset: *preset, TTL: *expires, Until: *until}
		if *scopes != "" {
			if *preset != "" && *preset != store.PresetCustom {
				fmt.Fprintln(stderr, "give -role or -scopes, not both")
				return 2
			}
			req.Preset, req.Scopes = store.PresetCustom, strings.Split(*scopes, ",")
		}
		if *machines != "" {
			req.Machines = strings.Split(*machines, ",")
		}
		if *sshKey != "" {
			k, err := keyArg(*sshKey)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			req.SSHKeys = []string{k}
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err := c.AddAgent(ctx, req)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stderr, "agent %s (%s, may do %s) made; its token %s %s. The secret is shown only now:\n",
			out.Agent.Actor, out.Agent.Preset, strings.Join(out.Agent.Scopes, ","), out.Token.Name, expiresWords(tokenEnd(out)))
		fmt.Fprintln(stdout, out.Secret)
		printConnect(stderr, out)
		return 0
	case "list":
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		list, err := c.Agents(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "AGENT\tDISPLAY NAME\tOWNER\tROLE\tSTATUS\tMAY DO\tMACHINES\tUNTIL\tTOKENS\tOAUTH\tKEYS")
		for _, a := range list {
			until, status := "-", "enabled"
			if !a.Ends.IsZero() {
				until = a.Ends.Local().Format(time.DateTime)
			}
			if !a.Ends.IsZero() && !time.Now().Before(a.Ends) {
				status = "ended"
			}
			if a.Disabled {
				status = "disabled"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\n", a.Name, cmp.Or(a.DisplayName, "-"), a.Owner, a.Preset, status, strings.Join(a.Scopes, ","), a.MachineAccess().String(), until, len(a.Tokens), len(a.Grants), len(a.SSHKeys))
		}
		_ = tw.Flush()
		return 0
	case "role":
		return agentRole(args[1:], stdout, stderr)
	case "until":
		return agentUntil(args[1:], stdout, stderr)
	case "token":
		return agentToken(args[1:], stdout, stderr)
	case "ssh-key":
		return agentSSHKey(args[1:], stdout, stderr)
	case "disable", "enable":
		return agentDisable(args[1:], args[0] == "disable", stdout, stderr)
	case "directory":
		return agentDirectory(args[1:], stdout, stderr)
	case "callback":
		return agentCallback(args[1:], stdout, stderr)
	case "machines":
		if len(args) != 3 {
			fmt.Fprintln(stderr, agentUsage)
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		a, err := c.SetAgentMachines(ctx, args[1], strings.Split(args[2], ","))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "agent %s: machines %s\n", a.Actor, a.MachineAccess().String())
		return 0
	case "remove":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "agent remove NAME")
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if err := c.RemoveAgent(ctx, args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "agent %s removed, with its tokens, OAuth sign-ins and keys\n", args[1])
		return 0
	}
	fmt.Fprintln(stderr, agentUsage)
	return 2
}

// tokenEnd is when an agent's new token stops working: with the agent, at the latest; zero: never.
func tokenEnd(out bridge.AgentCreated) time.Time {
	if end := out.Agent.Ends; !end.IsZero() && (out.Token.Expires.IsZero() || end.Before(out.Token.Expires)) {
		return end
	}
	return out.Token.Expires
}

// expiresWords says when a token expires, or that it does not.
func expiresWords(t time.Time) string {
	if t.IsZero() {
		return "never expires"
	}
	return "expires " + t.Local().Format(time.DateOnly)
}

// expiryColumn is when a token expires, in a list.
func expiryColumn(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Format(time.DateOnly)
}

// printConnect prints what connects an agent just made, for each kind of client: the lines the console's
// Connect agent ends on, and what stands in the way of using them.
func printConnect(w io.Writer, out bridge.AgentCreated) {
	for _, sn := range out.Snippets {
		fmt.Fprintf(w, "\n%s:\n%s\n", sn.Title, sn.Text)
	}
	if out.Private {
		fmt.Fprintf(w, "\n(a client that somebody else hosts cannot reach %s: set BEACON_PUBLIC_URL to an address it can)\n", out.Address)
	}
	if out.Agent.MachineAccess().None() {
		fmt.Fprintf(w, "\n(the agent reaches no machine: beacon agent machines %s all, or their names, lets it)\n", out.Agent.Name)
	}
}

// tokenClaim makes a legacy token an agent of a person.
func tokenClaim(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("token claim", flag.ContinueOnError)
	fs.SetOutput(stderr)
	owner := fs.String("owner", "", "the person the agent acts for")
	agent := fs.String("agent", "", "the agent's name; the token's own by default")
	preset := fs.String("role", "", "readonly, oncall, operator or custom (keep its scopes); the token's closest by default")
	fs.StringVar(preset, "preset", "", "the same as -role, its name before")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 || *owner == "" {
		fmt.Fprintln(stderr, "token claim NAME -owner USER [-agent NAME] [-role readonly|oncall|operator|custom]")
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	a, err := c.Claim(context.Background(), ctl.ClaimRequest{Token: pos[0], Owner: *owner, Agent: *agent, Preset: *preset})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "token %s is agent %s's now (%s, may do %s); it keeps its secret and expiry\n", pos[0], a.Actor, a.Preset, strings.Join(a.Scopes, ","))
	return 0
}
