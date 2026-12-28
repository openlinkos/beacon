package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/openlinkos/beacon/internal/ctl"
)

const recipientsUsage = "config recipients list\n" +
	"config recipients set NAME [-feishu OPEN_ID|-] [-telegram USER_ID|-] [-slack MEMBER_ID|-]    (add NAME, or change it; -: no ID in that chat)\n" +
	"config recipients remove NAME"

// recipientsCmd says who is notified of alerts and may act on them in the chat (feishu.on_call). A token may not
// change it, since whoever is a recipient acts there with their name: an owner does, in the console, and the
// host's root here, so that an installation can be scripted.
func recipientsCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("config recipients set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	feishu := fs.String("feishu", "", "the person's Feishu open ID (ou_...)")
	telegram := fs.String("telegram", "", "the person's Telegram user ID, a number")
	slack := fs.String("slack", "", "the person's Slack member ID (U... or W...)")
	verb := ""
	if len(args) > 0 {
		verb, args = args[0], args[1:]
	}
	var in ctl.Recipient
	ok := false
	switch verb {
	case "list":
		ok = len(args) == 0
	case "set":
		if args, ok = positional(fs, args); ok {
			given := map[string]bool{}
			fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
			for _, id := range []struct {
				flag  string
				value *string
				into  **string
			}{{"feishu", feishu, &in.OpenID}, {"telegram", telegram, &in.TelegramID}, {"slack", slack, &in.SlackID}} {
				if !given[id.flag] {
					continue
				}
				if *id.value == "-" {
					*id.value = ""
				}
				*id.into = id.value
			}
			ok = len(args) == 1 && in != (ctl.Recipient{})
		}
	case "remove":
		ok = len(args) == 1
	}
	if !ok {
		fmt.Fprintln(stderr, recipientsUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	ctx := context.Background()
	var out ctl.Recipients
	var err error
	switch verb {
	case "list":
		out, err = c.Recipients(ctx)
	case "set":
		out, err = c.SetRecipient(ctx, args[0], in)
	default:
		out, err = c.RemoveRecipient(ctx, args[0])
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tFEISHU\tTELEGRAM\tSLACK")
	for _, p := range out.Recipients {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, orDash(p.OpenID), orDash(p.TelegramID), orDash(p.SlackID))
	}
	_ = tw.Flush()
	for _, l := range out.Chatless {
		fmt.Fprintf(stderr, "(not in use yet: %s)\n", l)
	}
	return 0
}
