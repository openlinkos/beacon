package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/openlinkos/beacon/internal/ctl"
)

const userGroupUsage = "user group list | add NAME [-description TEXT] | remove NAME | put NAME USER… | take NAME USER…"

// userGroupCmd handles user group list | add | remove | put | take: the groups that access rules
// (-subjects group:NAME) and the vault's collections name.
func userGroupCmd(args []string, stdout, stderr io.Writer) int {
	ctx := context.Background()
	fs := flag.NewFlagSet("user group add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	description := fs.String("description", "", "what the group is for")
	verb := ""
	if len(args) > 0 {
		verb, args = args[0], args[1:]
	}
	ok := false
	switch verb {
	case "list":
		ok = len(args) == 0
	case "add":
		if args, ok = positional(fs, args); ok {
			ok = len(args) == 1
		}
	case "remove":
		ok = len(args) == 1
	case "put", "take":
		ok = len(args) >= 2
	}
	if !ok {
		fmt.Fprintln(stderr, userGroupUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	switch verb {
	case "list":
		groups, err := c.UserGroups(ctx)
		if err != nil {
			return fail(err)
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tDESCRIPTION\tMEMBERS")
		for _, g := range groups {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", g.Name, orDash(g.Description), orDash(strings.Join(g.Members, ",")))
		}
		_ = tw.Flush()
	case "add":
		g, err := c.AddUserGroup(ctx, ctl.GroupRequest{Name: args[0], Description: *description})
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "user group %s added\n", g.Name)
	case "remove":
		if err := c.RemoveUserGroup(ctx, args[0]); err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "user group %s removed; its members stay\n", args[0])
	default:
		in := ctl.GroupMembersRequest{Add: args[1:]}
		if verb == "take" {
			in = ctl.GroupMembersRequest{Remove: args[1:]}
		}
		g, err := c.SetGroupMembers(ctx, args[0], in)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "user group %s: %s\n", g.Name, orDash(strings.Join(g.Members, ", ")))
	}
	return 0
}
