package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/notify"
	"github.com/openlinkos/beacon/internal/store"
)

func language(cfg *config.Config) i18n.Lang {
	if cfg != nil && cfg.Language == "en" {
		return i18n.EN
	}
	return i18n.ZH
}

// openConfig opens the monitoring catalogue and the monitors in the database.
func openConfig(cfg *config.Config, st *store.Store, bot *notify.GroupBot, log *slog.Logger) *configdb.Service {
	d := configdb.Deps{Store: st, Lang: language(cfg), Log: log}
	if bot != nil {
		d.Bot = bot
	}
	return configdb.Open(d)
}

// migrateMonitors stores heartbeats, target sets and modules from before monitors as monitors, once;
// the instance that leads does it, and it changes nothing afterwards.
func migrateMonitors(ctx context.Context, cdb *configdb.Service, log *slog.Logger) {
	ch, notes, err := cdb.Migrate(ctx)
	switch {
	case err != nil:
		log.Error("heartbeats, target sets and modules could not be stored as monitors; they are served as monitors meanwhile", "err", err)
	case !ch.Unchanged:
		log.Info("heartbeats, target sets and modules are now monitors", "version", ch.Version, "items", len(ch.Items))
	}
	for _, n := range notes {
		log.Warn("migrating to monitors", "note", n)
	}
}

func warningLines(ws []string) string {
	var sb strings.Builder
	for _, w := range ws {
		sb.WriteString("\n  warning: " + w)
	}
	return sb.String()
}

const configUsage = "config import DIR [-dry-run] [-note TEXT] | config export DIR | config history [-limit 20] | config revert VERSION [-note TEXT] | config rules-token [-rotate]\n" +
	recipientsUsage

// configCmd imports, exports, lists and reverts monitoring configuration or reads/rotates the rules token.
func configCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, configUsage)
		return 2
	}
	if args[0] == "recipients" {
		return recipientsCmd(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("config "+args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	dryRun := fs.Bool("dry-run", false, "say what the import would change, and change nothing")
	note := fs.String("note", "", "why: kept with the change and shown in the alert chat")
	limit := fs.Int("limit", 20, "how many changes to list")
	rotate := fs.Bool("rotate", false, "generate and store a new rules token")
	pos, ok := positional(fs, args[1:])
	if !ok {
		return 2
	}
	ctx := context.Background()
	switch {
	case args[0] == "import" && len(pos) == 1:
		files, err := configdb.ReadDir(pos[0])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		ch, err := c.ImportConfig(ctx, ctl.ImportRequest{Files: files, Note: *note, DryRun: *dryRun})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		printChange(stdout, ch, *dryRun)
		return 0
	case args[0] == "export" && len(pos) == 1:
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err := c.ExportConfig(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		written, removed, err := configdb.WriteDir(pos[0], out.Files)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "exported version %d to %s: %d files\n", out.Version, pos[0], len(written))
		for _, p := range removed {
			fmt.Fprintf(stdout, "  removed %s, which the configuration does not hold\n", p)
		}
		return 0
	case args[0] == "history" && len(pos) == 0:
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		list, err := c.ConfigHistory(ctx, *limit)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "VERSION\tTIME\tWHO\tVIA\tACTION\tITEMS\tNOTE")
		for _, ch := range list {
			what := strconv.Itoa(len(ch.Items))
			if len(ch.Items) == 1 {
				what = ch.Items[0].Op + " " + ch.Items[0].Kind + " " + ch.Items[0].Key
			}
			fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", ch.Version, ch.Time.Local().Format(time.DateTime), ch.Actor, ch.Via, ch.Action, what, ch.Note)
		}
		_ = tw.Flush()
		return 0
	case args[0] == "revert" && len(pos) == 1:
		v, err := strconv.ParseInt(pos[0], 10, 64)
		if err != nil || v < 1 {
			fmt.Fprintln(stderr, "config revert VERSION: the version is a whole number, as config history lists it")
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		ch, err := c.RevertConfig(ctx, ctl.RevertRequest{Version: v, Note: *note})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		printChange(stdout, ch, false)
		return 0
	case args[0] == "rules-token" && len(pos) == 0:
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		tok, err := c.RulesToken(ctx, *rotate)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, tok)
		return 0
	}
	fmt.Fprintln(stderr, configUsage)
	return 2
}

func printChange(w io.Writer, ch store.ConfigChange, dryRun bool) {
	switch {
	case ch.Unchanged:
		fmt.Fprintf(w, "nothing to change: version %d holds this already%s\n", ch.Version, warningLines(ch.Warnings))
		return
	case dryRun:
		fmt.Fprintf(w, "would change %d items (nothing changed):\n", len(ch.Items))
	default:
		fmt.Fprintf(w, "version %d: %s of %d items\n", ch.Version, ch.Action, len(ch.Items))
	}
	if len(ch.Items) == 0 {
		fmt.Fprintln(w, "  only the module file's comments or layout")
	}
	for _, it := range ch.Items {
		fmt.Fprintf(w, "  %s %s %s\n", map[string]string{"added": "+", "changed": "~", "removed": "-"}[it.Op], it.Kind, it.Key)
	}
	if len(ch.Warnings) > 0 {
		fmt.Fprintln(w, strings.TrimPrefix(warningLines(ch.Warnings), "\n"))
	}
}
