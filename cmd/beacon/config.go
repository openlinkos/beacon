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

const defaultProbeModules = `modules:
  http_2xx:
    prober: http
    timeout: 20s
    http:
      method: GET
      follow_redirects: false
      preferred_ip_protocol: ip4
      ip_protocol_fallback: false
  http_head:
    prober: http
    timeout: 20s
    http:
      method: HEAD
      valid_status_codes: [200]
      follow_redirects: false
      fail_if_not_ssl: true
      preferred_ip_protocol: ip4
      ip_protocol_fallback: false
      headers:
        Connection: close
        User-Agent: Beacon-Probe/1.0 (+https://github.com/openlinkos/beacon)
  http_get_200:
    prober: http
    timeout: 20s
    http:
      method: GET
      valid_status_codes: [200]
      follow_redirects: false
      fail_if_not_ssl: true
      preferred_ip_protocol: ip4
      ip_protocol_fallback: false
      headers:
        Connection: close
        User-Agent: Beacon-Probe/1.0 (+https://github.com/openlinkos/beacon)
  http_get_healthy:
    prober: http
    timeout: 20s
    http:
      method: GET
      valid_status_codes: [200]
      follow_redirects: false
      fail_if_not_ssl: true
      fail_if_body_not_matches_regexp: ['"status":\s*"(ok|pass|healthy)"']
      preferred_ip_protocol: ip4
      ip_protocol_fallback: false
      headers:
        Connection: close
        User-Agent: Beacon-Probe/1.0 (+https://github.com/openlinkos/beacon)
  tcp_connect:
    prober: tcp
    timeout: 10s
    tcp:
      preferred_ip_protocol: ip4
      ip_protocol_fallback: false
  tcp_tls:
    prober: tcp
    timeout: 10s
    tcp:
      tls: true
      preferred_ip_protocol: ip4
      ip_protocol_fallback: false
  rdap_domain:
    prober: rdap
    timeout: 20s
`

func language(cfg *config.Config) i18n.Lang {
	if cfg != nil && cfg.Language == "en" {
		return i18n.EN
	}
	return i18n.ZH
}

// openConfig opens the monitoring catalogue, probe targets and modules in the database, seeding
// standard probe modules on the very first start when the database is empty.
func openConfig(ctx context.Context, cfg *config.Config, st *store.Store, bot *notify.GroupBot, log *slog.Logger) (*configdb.Service, error) {
	d := configdb.Deps{Store: st, Lang: language(cfg), Log: log}
	if bot != nil {
		d.Bot = bot
	}
	cdb := configdb.Open(d)
	if cdb.Version() == 0 {
		ch, err := cdb.Import(ctx, configdb.Actor{Name: "beacon", Via: "start"}, configdb.Files{
			"targets/modules.yml": defaultProbeModules,
		}, "seed default probe modules", false)
		if err != nil {
			return nil, fmt.Errorf("seeding default probe modules: %w", err)
		}
		log.Info("seeded default probe modules in database", "version", ch.Version, "items", len(ch.Items))
	}
	return cdb, nil
}

func warningLines(ws []string) string {
	var sb strings.Builder
	for _, w := range ws {
		sb.WriteString("\n  warning: " + w)
	}
	return sb.String()
}

const configUsage = "config import DIR [-dry-run] [-note TEXT] | config export DIR | config history [-limit 20] | config revert VERSION [-note TEXT] | config rules-token [-rotate]"

// configCmd imports, exports, lists and reverts monitoring configuration or reads/rotates the rules token.
func configCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, configUsage)
		return 2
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
