package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/store"
)

// The commands that change an agent there is: its role, when it ends, and what it signs in with.

const (
	agentRoleUsage   = "agent role NAME readonly|auditor|oncall|operator|owner\nagent role NAME -scopes a,b    (custom scopes, still within its owner's role)"
	agentUntilUsage  = "agent until NAME END|never    (END: 72h, 90d, 2026-12-31 or an RFC 3339 time)"
	agentTokenUsage  = "agent token NAME [-expires 365d|never]"
	tokenEndUsage    = "token expires NAME 365d|never    (an agent's token, from now; its secret stays)"
	agentSSHKeyUsage = "agent ssh-key NAME add KEY|@FILE | agent ssh-key NAME remove FINGERPRINT"
)

// agentRole gives an agent another role, or custom scopes: within its owner's role, as agent add does.
func agentRole(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent role", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopes := fs.String("scopes", "", "comma-separated scopes instead of a role (custom), within the owner's role")
	pos, ok := positional(fs, args)
	in := ctl.RoleRequest{Role: store.PresetCustom}
	switch {
	case ok && len(pos) == 1 && *scopes != "":
		in.Scopes = strings.Split(*scopes, ",")
	case ok && len(pos) == 2 && *scopes == "" && store.ValidPreset(pos[1]):
		in.Role = pos[1]
	default:
		fmt.Fprintln(stderr, agentRoleUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	a, err := c.SetAgentRole(context.Background(), pos[0], in)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "agent %s is %s now (may do %s); its credentials follow at once\n", a.Actor, a.Preset, strings.Join(a.Scopes, ","))
	for _, g := range a.Grants {
		if g.Limited {
			fmt.Fprintf(stderr, "(its sign-in from %s was allowed less and keeps to that until %s signs in again)\n", g.Client, g.Client)
		}
	}
	return 0
}

// agentUntil says when an agent ends, or that it does not.
func agentUntil(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, agentUntilUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	a, err := c.SetAgentUntil(context.Background(), args[0], args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if a.Ends.IsZero() {
		fmt.Fprintf(stdout, "agent %s has no end\n", a.Actor)
	} else {
		fmt.Fprintf(stdout, "agent %s ends at %s, with every credential it has\n", a.Actor, a.Ends.Local().Format(time.DateTime))
	}
	return 0
}

// agentToken gives an agent there is another token, for one whose token was lost or ends. The secret alone
// goes to stdout.
func agentToken(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent token", flag.ContinueOnError)
	fs.SetOutput(stderr)
	expires := fs.String("expires", "365d", "the token's lifetime, such as 90d or 720h, or never")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 {
		fmt.Fprintln(stderr, agentTokenUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	out, err := c.NewAgentToken(context.Background(), pos[0], *expires)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stderr, "agent %s has a new token, %s, which %s. The secret is shown only now:\n", out.Agent.Actor, out.Token.Name, expiresWords(tokenEnd(out)))
	fmt.Fprintln(stdout, out.Secret)
	printConnect(stderr, out)
	var others []string
	for _, t := range out.Agent.Tokens {
		if t.Name != out.Token.Name {
			others = append(others, t.Name)
		}
	}
	if len(others) > 0 {
		fmt.Fprintf(stderr, "\n(its other tokens keep working: %s; beacon token revoke NAME deletes one)\n", strings.Join(others, ", "))
	}
	return 0
}

// tokenExpires gives an agent's token another lifetime from now, or none; its secret stays.
func tokenExpires(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, tokenEndUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	t, err := c.SetTokenLifetime(context.Background(), args[0], args[1])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "token %s of agent %s / %s %s\n", t.Name, t.Owner, t.Agent, expiresWords(t.Expires))
	return 0
}

// agentSSHKey gives an agent a key for the SSH channel, or takes one away.
func agentSSHKey(args []string, stdout, stderr io.Writer) int {
	if len(args) != 3 || args[1] != "add" && args[1] != "remove" {
		fmt.Fprintln(stderr, agentSSHKeyUsage)
		return 2
	}
	name, what := args[0], args[2]
	ctx := context.Background()
	if args[1] == "remove" {
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if err := c.RemoveAgentSSHKey(ctx, name, what); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "agent %s: SSH key %s removed\n", name, what)
		return 0
	}
	key, err := keyArg(what)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	var k bridge.SSHKeyView
	if k, err = c.AddAgentSSHKey(ctx, name, key); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "agent %s: SSH key %s added\n", name, k.Fingerprint)
	return 0
}
