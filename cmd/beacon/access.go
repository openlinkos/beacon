package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// The bastion on the command line, as beacon on the host: access and command rules (beacon access),
// machine groups and a machine's assets (beacon machine group, machine set, machine who), and ending a
// session (beacon ssh terminate).

// list splits a comma-separated flag.
func list(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// labelsArg reads key=value,key=value.
func labelsArg(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range list(s) {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return nil, fmt.Errorf("label %q: write key=value", kv)
		}
		out[k] = v
	}
	return out, nil
}

// databasesArg reads port=kind,port=kind: the ports behind a machine that are databases.
func databasesArg(s string) ([]store.MachineDatabase, error) {
	out := []store.MachineDatabase{}
	for _, d := range list(s) {
		p, kind, ok := strings.Cut(d, "=")
		port, err := strconv.Atoi(p)
		if !ok || err != nil {
			return nil, fmt.Errorf("database port %q: write port=kind, kind postgres or mysql", d)
		}
		out = append(out, store.MachineDatabase{Port: port, Kind: kind})
	}
	return out, nil
}

// databasesText writes database ports as port=kind.
func databasesText(list []store.MachineDatabase) string {
	var parts []string
	for _, d := range list {
		parts = append(parts, fmt.Sprintf("%d=%s", d.Port, d.Kind))
	}
	return strings.Join(parts, ",")
}

// accountsArg reads name,name:note…
func accountsArg(s string) []store.MachineAccount {
	var out []store.MachineAccount
	for _, a := range list(s) {
		name, note, _ := strings.Cut(a, ":")
		out = append(out, store.MachineAccount{Name: name, Note: note})
	}
	return out
}

// selectorArg reads machines as rules select them: all, names, group:ID, label:KEY=VALUE.
func selectorArg(s string) store.MachineSelector {
	var sel store.MachineSelector
	for _, x := range list(s) {
		switch {
		case x == "all":
			sel.All = true
		case strings.HasPrefix(x, "group:"):
			sel.Groups = append(sel.Groups, strings.TrimPrefix(x, "group:"))
		case strings.HasPrefix(x, "label:"):
			k, v, _ := strings.Cut(strings.TrimPrefix(x, "label:"), "=")
			sel.Labels = append(sel.Labels, store.LabelSelector{Key: k, Value: v})
		default:
			sel.Names = append(sel.Names, x)
		}
	}
	return sel
}

// subjectsArg reads subjects: everyone, user:NAME, group:NAME, agent:NAME, token:NAME.
func subjectsArg(s string) ([]store.Subject, error) {
	var out []store.Subject
	for _, x := range list(s) {
		sub, ok := store.SubjectOf(x)
		if !ok {
			return nil, fmt.Errorf("subject %q: everyone, user:NAME, group:NAME, agent:NAME or token:NAME", x)
		}
		out = append(out, sub)
	}
	return out, nil
}

func selectorText(sel store.MachineSelector) string {
	var parts []string
	if sel.All {
		parts = append(parts, "all")
	}
	parts = append(parts, sel.Names...)
	for _, g := range sel.Groups {
		parts = append(parts, "group:"+g)
	}
	for _, l := range sel.Labels {
		parts = append(parts, "label:"+l.Key+"="+l.Value)
	}
	return strings.Join(parts, ",")
}

func subjectsText(subs []store.Subject) string {
	var parts []string
	for _, s := range subs {
		parts = append(parts, s.Key())
	}
	return strings.Join(parts, ",")
}

func accessCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	ctx := context.Background()
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	switch args[0] {
	case "list":
		rules, err := c.AccessRules(ctx)
		if err != nil {
			return fail(err)
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tNAME\tSUBJECTS\tMACHINES\tACCOUNTS\tACTIONS\tSTATE")
		for _, r := range rules {
			accounts := "all"
			if len(r.Accounts) > 0 {
				accounts = strings.Join(r.Accounts, ",")
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Name, subjectsText(r.Subjects), selectorText(r.Machines), accounts, strings.Join(r.Actions, ","), r.State)
		}
		_ = tw.Flush()
		return 0
	case "add":
		fs := flag.NewFlagSet("access add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		name := fs.String("name", "", "what the rule is for")
		subjects := fs.String("subjects", "", "everyone, user:NAME, group:NAME, agent:NAME, token:NAME, comma-separated")
		machines := fs.String("machines", "", "all, machine names, group:ID, label:KEY=VALUE, comma-separated; a critical machine only by name")
		accounts := fs.String("accounts", "", "the machines' accounts it allows; every account when left out")
		clusters := fs.String("clusters", "", "Kubernetes clusters, selected as machines are, which the action kube lets the subjects use")
		actions := fs.String("actions", strings.Join(store.Actions, ","), strings.Join(store.RuleActions, ", ")+"; kube alone with -clusters and no -machines")
		from := fs.String("from", "", "valid from (RFC 3339)")
		until := fs.String("until", "", "valid until (RFC 3339)")
		sources := fs.String("sources", "", "only from these networks: CIDRs or addresses, comma-separated; from anywhere when left out")
		windows := fs.String("windows", "", "only at these times: [DAYS] HH:MM-HH:MM, semicolon-separated (mon-fri 09:00-18:00;sat 10:00-14:00); at any time when left out")
		zone := fs.String("time-zone", "", "the windows' time zone, such as Asia/Shanghai; UTC when left out")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		subs, err := subjectsArg(*subjects)
		if err != nil {
			return fail(err)
		}
		r := store.AccessRule{Name: *name, Subjects: subs, Machines: selectorArg(*machines), Accounts: list(*accounts), Actions: list(*actions),
			Sources: list(*sources), TimeZone: *zone}
		if *clusters != "" {
			r.Clusters = selectorArg(*clusters)
			given := false
			fs.Visit(func(f *flag.Flag) { given = given || f.Name == "actions" })
			switch {
			case !given && *machines == "":
				r.Actions = []string{store.ActionKube}
			case !given:
				r.Actions = append(r.Actions, store.ActionKube)
			}
		}
		for _, text := range strings.Split(*windows, ";") {
			if strings.TrimSpace(text) == "" {
				continue
			}
			w, err := store.ParseTimeWindow(text)
			if err != nil {
				return fail(err)
			}
			r.Windows = append(r.Windows, w)
		}
		for _, t := range []struct {
			text string
			into *time.Time
		}{{*from, &r.ValidFrom}, {*until, &r.ValidUntil}} {
			if t.text != "" {
				if *t.into, err = time.Parse(time.RFC3339, t.text); err != nil {
					return fail(fmt.Errorf("%s: write an RFC 3339 time", t.text))
				}
			}
		}
		v, err := c.AddAccessRule(ctx, r)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "access rule %s added: %s\n", v.ID, store.RuleSummary(v.AccessRule))
		return 0
	case "remove", "enable", "disable":
		if len(args) != 2 {
			fmt.Fprintf(stderr, "access %s ID\n", args[0])
			return 2
		}
		verb, id := args[0], args[len(args)-1]
		var err error
		if verb == "remove" {
			err = c.DeleteAccessRule(ctx, id)
		} else {
			_, err = c.EnableAccessRule(ctx, id, verb == "enable")
		}
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "access rule %s: %s\n", id, map[string]string{"remove": "removed", "enable": "enabled", "disable": "disabled"}[verb])
		return 0
	case "reach":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "access reach user:NAME|agent:NAME|token:NAME")
			return 2
		}
		a, err := c.Access(ctx, args[1])
		if err != nil {
			return fail(err)
		}
		switch {
		case a.Every:
			fmt.Fprintf(stdout, "%s reaches every machine as every account (an owner)\n", a.Name)
		case a.All:
			fmt.Fprintf(stdout, "%s reaches every machine that is not critical, and:\n", a.Name)
		default:
			fmt.Fprintf(stdout, "%s reaches:\n", a.Name)
		}
		for _, m := range a.Machines {
			fmt.Fprintf(stdout, "  %s\t%s\n", m.Machine, grantText(m.Access))
		}
		return 0
	case "commands":
		return commandRulesCmd(ctx, c, args[1:], stdout, stderr)
	}
	usage(stderr)
	return 2
}

func grantText(grants []store.AccountGrant) string {
	var parts []string
	for _, g := range grants {
		parts = append(parts, g.Account+" ("+strings.Join(g.Actions, ",")+")")
	}
	return strings.Join(parts, "; ")
}

// commandRulesCmd handles access commands list | add | remove.
func commandRulesCmd(ctx context.Context, c *ctl.Client, args []string, stdout, stderr io.Writer) int {
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	if len(args) == 0 {
		args = []string{""}
	}
	switch {
	case len(args) == 1 && args[0] == "list":
		rules, err := c.CommandRules(ctx)
		if err != nil {
			return fail(err)
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tPRIORITY\tNAME\tACTION\tPATTERN\tSUBJECTS\tMACHINES")
		for _, r := range rules {
			subs := subjectsText(r.Subjects)
			if subs == "" {
				subs = "everyone"
			}
			machines := selectorText(r.Machines)
			if machines == "" {
				machines = "all"
			}
			name := r.Name
			if r.Disabled {
				name += " (off)"
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Priority, name, r.Action, r.Pattern, subs, machines)
		}
		_ = tw.Flush()
		return 0
	case len(args) >= 1 && args[0] == "add":
		fs := flag.NewFlagSet("access commands add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		name := fs.String("name", "", "what the rule is for")
		pattern := fs.String("pattern", "", "a regular expression (RE2) matched against the command line")
		action := fs.String("action", store.CommandBlock, "block, alert or allow")
		priority := fs.Int("priority", 100, "lowest first; the first rule that applies decides")
		subjects := fs.String("subjects", "", "who it applies to (everyone, user:NAME, group:NAME, agent:NAME, token:NAME); everyone when left out")
		machines := fs.String("machines", "", "where it applies (all, names, group:ID, label:KEY=VALUE); every machine when left out")
		message := fs.String("message", "", "what whoever is refused reads")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		subs, err := subjectsArg(*subjects)
		if err != nil {
			return fail(err)
		}
		r, err := c.AddCommandRule(ctx, store.CommandRule{Name: *name, Pattern: *pattern, Action: *action, Priority: *priority, Subjects: subs,
			Machines: selectorArg(*machines), Message: *message})
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "command rule %s added: %s /%s/ at priority %d\n", r.ID, r.Action, r.Pattern, r.Priority)
		return 0
	case len(args) == 2 && args[0] == "remove":
		id := args[len(args)-1]
		if err := c.DeleteCommandRule(ctx, id); err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "command rule %s removed\n", id)
		return 0
	}
	fmt.Fprintln(stderr, "access commands list | add -name N -pattern RE [-action block|alert|allow] [-priority 100] [-subjects …] [-machines …] [-message TEXT] | remove ID")
	return 2
}

// machineGroupCmd handles machine group list | add | remove | put | take.
func machineGroupCmd(args []string, stdout, stderr io.Writer) int {
	ctx := context.Background()
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	fail := func(err error) int { fmt.Fprintln(stderr, err); return 1 }
	if len(args) == 0 {
		args = []string{""}
	}
	switch {
	case len(args) == 1 && args[0] == "list":
		groups, err := c.MachineGroups(ctx)
		if err != nil {
			return fail(err)
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tPATH\tMACHINES")
		for _, g := range groups {
			fmt.Fprintf(tw, "%s\t%s\t%d\n", g.ID, g.Path, g.Machines)
		}
		_ = tw.Flush()
		return 0
	case len(args) >= 2 && args[0] == "add":
		fs := flag.NewFlagSet("machine group add", flag.ContinueOnError)
		fs.SetOutput(stderr)
		parent := fs.String("parent", "", "the group it sits under")
		pos, ok := positional(fs, args[1:])
		if !ok || len(pos) != 1 {
			fmt.Fprintln(stderr, "machine group add NAME [-parent ID]")
			return 2
		}
		g, err := c.SaveMachineGroup(ctx, store.MachineGroup{Name: pos[0], Parent: *parent})
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "machine group %s added: %s\n", g.ID, g.Path)
		return 0
	case len(args) == 2 && args[0] == "remove":
		id := args[len(args)-1]
		if err := c.DeleteMachineGroup(ctx, id); err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "machine group %s removed\n", id)
		return 0
	case len(args) >= 3 && (args[0] == "put" || args[0] == "take"):
		id, names := args[1:2], args[2:]
		var add, remove []string
		if args[0] == "put" {
			add = names
		} else {
			remove = names
		}
		g, err := c.SetGroupMachines(ctx, id[0], add, remove)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "machine group %s (%s) has %d machines\n", g.ID, g.Path, g.Machines)
		return 0
	}
	fmt.Fprintln(stderr, "machine group list | add NAME [-parent ID] | remove ID | put ID MACHINE… | take ID MACHINE…")
	return 2
}

// machineSetCmd handles machine set NAME [-accounts …] [-labels …] [-groups …] [-databases …] [-platform …] [-note …] [-critical …] [-gateway …].
const machineLoginUsage = `machine login NAME [-account ACCOUNT] [-username USER] [-password-file FILE|-] [-login-prompt RE] [-password-prompt RE] [-shell-prompt RE]
machine login NAME [-account ACCOUNT] -clear`

// machineLoginCmd keeps the login Beacon signs in to a Telnet device with, or forgets it. The password
// is read from a file, or from standard input with -password-file -, never from the command line.
func machineLoginCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("machine login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	account := fs.String("account", "", "the device's account in Beacon (none: its default one)")
	username := fs.String("username", "", "the device's user name")
	pwFile := fs.String("password-file", "", "a file holding the device's password, or - for standard input")
	loginPrompt := fs.String("login-prompt", "", "the login prompt, a regular expression (\"\" for the default)")
	passwordPrompt := fs.String("password-prompt", "", "the password prompt, a regular expression (\"\" for the default)")
	shellPrompt := fs.String("shell-prompt", "", "the shell prompt, a regular expression (\"\" for the default)")
	clearIt := fs.Bool("clear", false, "forget the login Beacon keeps")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 {
		fmt.Fprintln(stderr, machineLoginUsage)
		return 2
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	ctx := context.Background()
	if *clearIt {
		if _, err := c.ClearTelnetLogin(ctx, pos[0], *account); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "Beacon keeps no login for %s now; a person types it at the device's prompt\n", pos[0])
		return 0
	}
	var in sshgate.TelnetLoginInput
	if set["username"] {
		in.Username = username
	}
	if set["password-file"] {
		var b []byte
		var err error
		if *pwFile == "-" {
			b, err = io.ReadAll(io.LimitReader(os.Stdin, 4096))
		} else {
			b, err = os.ReadFile(*pwFile)
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		pw := strings.TrimRight(string(b), "\r\n")
		clear(b)
		in.Password = &pw
	}
	if set["login-prompt"] {
		in.LoginPrompt = loginPrompt
	}
	if set["password-prompt"] {
		in.PasswordPrompt = passwordPrompt
	}
	if set["shell-prompt"] {
		in.ShellPrompt = shellPrompt
	}
	if len(set) == 0 || len(set) == 1 && set["account"] {
		fmt.Fprintln(stderr, machineLoginUsage)
		return 2
	}
	v, err := c.SetTelnetLogin(ctx, pos[0], *account, in)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	for _, a := range v.Accounts {
		if a.LoginSet && (a.Name == *account || *account == "" && a.Name == v.User) {
			fmt.Fprintf(stdout, "Beacon keeps the login for account %s on %s and signs in with it for whoever opens its shell or runs a command there\n", a.Name, v.Name)
		}
	}
	return 0
}

func machineSetCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("machine set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	accounts := fs.String("accounts", "", "every account, the default first: name or name:note, comma-separated")
	labels := fs.String("labels", "", "every label: key=value, comma-separated (\"-\" for none)")
	groups := fs.String("groups", "", "every machine group it sits in, comma-separated (\"-\" for none)")
	databases := fs.String("databases", "", "every port behind it that is a database: port=postgres or port=mysql, comma-separated (\"-\" for none: 5432 and 3306 are read as theirs)")
	platform := fs.String("platform", "", "linux or other")
	note := fs.String("note", "", "what the machine is")
	critical := fs.String("critical", "", "true or false")
	gateway := fs.String("gateway", "", "the machine Beacon reaches it through (\"-\" for none: Beacon dials its address itself)")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 {
		fmt.Fprintln(stderr, "machine set NAME [-accounts a,b:note] [-labels k=v,…] [-groups g,…] [-databases port=kind,…] [-platform linux|other] [-note TEXT] [-critical true|false] [-gateway MACHINE|-]")
		return 2
	}
	var up sshgate.MachineUpdate
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["gateway"] {
		g := *gateway
		if g == "-" {
			g = ""
		}
		up.Gateway = &g
	}
	if set["accounts"] {
		a := accountsArg(*accounts)
		up.Accounts = &a
	}
	if set["labels"] {
		l := map[string]string{}
		if *labels != "-" {
			var err error
			if l, err = labelsArg(*labels); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		up.Labels = &l
	}
	if set["groups"] {
		g := []string{}
		if *groups != "-" {
			g = list(*groups)
		}
		up.Groups = &g
	}
	if set["databases"] {
		d := []store.MachineDatabase{}
		if *databases != "-" {
			var err error
			if d, err = databasesArg(*databases); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		up.Databases = &d
	}
	if set["platform"] {
		up.Platform = platform
	}
	if set["note"] {
		up.Note = note
	}
	if set["critical"] {
		b, err := strconv.ParseBool(*critical)
		if err != nil {
			fmt.Fprintln(stderr, "-critical is true or false")
			return 2
		}
		up.Critical = &b
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	v, err := c.UpdateMachine(context.Background(), pos[0], up)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var names []string
	for _, a := range v.Accounts {
		names = append(names, a.Name)
	}
	route := ""
	if v.Gateway != "" {
		route = "; through the gateway " + v.Gateway
	}
	fmt.Fprintf(stdout, "machine %s: accounts %s; groups %s; labels %s; databases %s%s; version %d\n", v.Name, strings.Join(names, ","),
		strings.Join(v.Groups, ","), labelsText(v.Labels), databasesText(v.Databases), route, v.Version)
	return 0
}

func labelsText(l map[string]string) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(l)) {
		parts = append(parts, k+"="+l[k])
	}
	return strings.Join(parts, ",")
}

// machineWhoCmd lists who reaches a machine.
func machineWhoCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "machine who NAME")
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	out, err := c.MachineReachers(context.Background(), args[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "WHO\tKIND\tACCESS\tRULES")
	for _, r := range out {
		rules := strings.Join(r.Rules, ",")
		if r.Owner {
			rules = "(owner)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Name, r.Kind, grantText(r.Access), rules)
	}
	_ = tw.Flush()
	return 0
}
