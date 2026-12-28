package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
)

// The commands that stop an agent, that show one what it may ask for, and that tell one what the others do.

func agentDisable(args []string, disabled bool, stdout, stderr io.Writer) int {
	verb := map[bool]string{true: "disable", false: "enable"}[disabled]
	if len(args) != 1 {
		fmt.Fprintln(stderr, "agent "+verb+" NAME")
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	a, err := c.DisableAgent(context.Background(), args[0], disabled)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if disabled {
		fmt.Fprintf(stdout, "agent %s is disabled: its credentials are refused, and what it had open has ended\n", a.Actor)
	} else {
		fmt.Fprintf(stdout, "agent %s is enabled, with the credentials and access it had\n", a.Actor)
	}
	return 0
}

const agentDirectoryUsage = "agent directory NAME on|off        (on: it sees the names of what its owner has, to ask for them; never a secret)"

func agentDirectory(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || args[1] != "on" && args[1] != "off" {
		fmt.Fprintln(stderr, agentDirectoryUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	a, err := c.ShowDirectory(context.Background(), args[0], args[1] == "on")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if a.Directory {
		fmt.Fprintf(stdout, "agent %s sees the names of what %s has, and no secret\n", a.Actor, a.Owner)
	} else {
		fmt.Fprintf(stdout, "agent %s sees only what it was given\n", a.Actor)
	}
	return 0
}

const agentCallbackUsage = "agent callback NAME -url URL [-kinds a,b] [-secret-file FILE | -new-secret]\nagent callback NAME -test | -remove"

func agentCallback(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent callback", flag.ContinueOnError)
	fs.SetOutput(stderr)
	address := fs.String("url", "", "where Beacon sends the agent what people and agents do")
	kinds := fs.String("kinds", "", "what of it, comma-separated: command, session, file, secret, access, agent, sign_in; all by default")
	secretFile := fs.String("secret-file", "", "a file with the signing secret, at least 24 characters; by default Beacon makes one")
	newSecret := fs.Bool("new-secret", false, "make another signing secret")
	test := fs.Bool("test", false, "call it once, now")
	remove := fs.Bool("remove", false, "take it away")
	pos, ok := positional(fs, args)
	set := *address != ""
	if !ok || len(pos) != 1 || set == (*test || *remove) || *test && *remove || !set && (*kinds != "" || *secretFile != "" || *newSecret) || *secretFile != "" && *newSecret {
		fmt.Fprintln(stderr, agentCallbackUsage)
		return 2
	}
	in := bridge.CallbackInput{URL: *address, NewSecret: *newSecret}
	if *kinds != "" {
		in.Kinds = strings.Split(*kinds, ",")
	}
	if *secretFile != "" {
		b, err := os.ReadFile(*secretFile)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if in.Secret = strings.TrimSpace(string(b)); in.Secret == "" {
			fmt.Fprintln(stderr, "the secret file is empty")
			return 1
		}
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	ctx := context.Background()
	switch {
	case *remove:
		if err := c.RemoveCallback(ctx, pos[0]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "agent %s has no activity callback now\n", pos[0])
	case *test:
		out, err := c.TestCallback(ctx, pos[0])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if !out.OK {
			fmt.Fprintf(stderr, "failed after %s: %s\n", time.Duration(out.DurationMS)*time.Millisecond, out.Error)
			return 1
		}
		fmt.Fprintf(stdout, "ok, %d after %s\n", out.Status, time.Duration(out.DurationMS)*time.Millisecond)
	default:
		out, err := c.SetCallback(ctx, pos[0], in)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stderr, "agent %s is told of %s\n", pos[0], strings.Join(out.Callback.Kinds, ", "))
		if out.Secret != "" {
			fmt.Fprintln(stderr, "Its calls are signed with this secret, shown only now:")
			fmt.Fprintln(stdout, out.Secret)
		}
	}
	return 0
}
