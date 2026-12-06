package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// beacon database: the databases Beacon keeps the logins of (PostgreSQL, MySQL, SQL Server, MongoDB and
// Redis), from the host, which
// may add one at this host's own address (as only beacon machine adds a machine there). A login's
// password is read from a file or standard input, never from the command line, and never shown again.

const databaseUsage = `database list
database add NAME -engine postgres|mysql|sqlserver|mongodb|redis -address HOST[:PORT] -accounts a,b:note
         [-via MACHINE] [-tls off|require|verify] [-ca @FILE] [-tls-server-name NAME] [-default-database DB]
         [-auth-source DB] [-labels k=v,...] [-groups g,...] [-critical] [-note TEXT] [-replace]
database set NAME [-address HOST[:PORT]] [-via MACHINE|-] [-tls off|require|verify] [-ca @FILE|-]
         [-tls-server-name NAME|-] [-default-database DB|-] [-auth-source DB|-] [-accounts a,b:note]
         [-labels k=v,...|-] [-groups g,...|-] [-critical true|false] [-note TEXT]
database remove NAME
database login NAME [-account ACCOUNT] [-user USER] [-password-file FILE|-]
database login NAME [-account ACCOUNT] -clear`

// databaseCmd is beacon database.
func databaseCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, databaseUsage)
		return 2
	}
	ctx := context.Background()
	switch args[0] {
	case "list":
		if len(args) != 1 {
			fmt.Fprintln(stderr, databaseUsage)
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		list, err := c.Databases(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tENGINE\tADDRESS\tVIA\tTLS\tACCOUNTS\tGROUPS\tNOTE")
		for _, d := range list {
			name := d.Name
			if d.Critical {
				name += " (critical)"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", name, d.Engine, d.Address, orDash(d.Via), d.TLS, databaseAccountsText(d), strings.Join(d.Groups, ","), d.Note)
		}
		_ = tw.Flush()
		return 0
	case "add":
		return databaseAdd(ctx, args[1:], stdout, stderr)
	case "set":
		return databaseSet(ctx, args[1:], stdout, stderr)
	case "login":
		return databaseLogin(ctx, args[1:], stdout, stderr)
	case "remove":
		if len(args) != 2 {
			fmt.Fprintln(stderr, "database remove NAME")
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		if err := c.RemoveDatabase(ctx, args[1]); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "database %s removed, with the logins Beacon kept for it; its sessions stay on record\n", args[1])
		return 0
	}
	fmt.Fprintln(stderr, databaseUsage)
	return 2
}

// databaseAccountsText says a database's accounts and whether Beacon keeps a login for each.
func databaseAccountsText(d sshgate.DatabaseView) string {
	var parts []string
	for _, a := range d.Accounts {
		state := "no login"
		if a.LoginSet {
			state = "login kept"
		}
		parts = append(parts, a.Name+" ("+state+")")
	}
	return strings.Join(parts, ", ")
}

// databaseRoute says where a database is and how Beacon reaches it.
func databaseRoute(d sshgate.DatabaseView) string {
	s := d.Engine + " at " + d.Address
	if d.Via != "" {
		s += " through " + d.Via
	}
	return s + ", TLS " + d.TLS
}

// databaseAdd is beacon database add.
func databaseAdd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("database add", flag.ContinueOnError)
	fs.SetOutput(stderr)
	engine := fs.String("engine", "", "postgres, mysql (MariaDB is mysql), sqlserver, mongodb or redis")
	address := fs.String("address", "", "HOST or HOST:PORT as Beacon, or the machine it goes through, dials it (by default 5432, 3306, 1433, 27017 or 6379)")
	via := fs.String("via", "", "the machine Beacon reaches it through, as a gateway (none: Beacon's own host)")
	tlsMode := fs.String("tls", "", "off (the default), require (encrypted) or verify (encrypted, the certificate checked)")
	ca := fs.String("ca", "", "the PEM bundle its certificate chains to, for verify (@FILE); none: the system's roots")
	tlsName := fs.String("tls-server-name", "", "the name its certificate is checked for (none: the address's host)")
	defaultDB := fs.String("default-database", "", "the database on the server a client that names none signs in to (Redis's: a number)")
	authSource := fs.String("auth-source", "", "MongoDB's: the database its users are defined in (none: admin)")
	accounts := fs.String("accounts", "", "its accounts, the names clients and access rules use: name or name:note, comma-separated")
	labels := fs.String("labels", "", "labels: key=value, comma-separated")
	groups := fs.String("groups", "", "the machine groups it sits in, comma-separated")
	critical := fs.Bool("critical", false, "core: only an owner changes it, or the mark")
	note := fs.String("note", "", "what the database is")
	replace := fs.Bool("replace", false, "add it again in place of the database of this name: a new registration, without its logins")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 || *engine == "" || *address == "" || *accounts == "" {
		fmt.Fprintln(stderr, databaseUsage)
		return 2
	}
	caPEM, err := fileArg(*ca)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	in := sshgate.DatabaseInput{Name: pos[0], Engine: *engine, Address: *address, Via: *via, TLS: *tlsMode, CA: caPEM, TLSServerName: *tlsName,
		Default: *defaultDB, AuthSource: *authSource, Accounts: accountsArg(*accounts), Groups: list(*groups), Critical: *critical, Note: *note,
		Replace: *replace}
	if *labels != "" {
		if in.Labels, err = labelsArg(*labels); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	v, err := c.AddDatabase(ctx, in)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var names []string
	for _, a := range v.Accounts {
		names = append(names, a.Name)
	}
	fmt.Fprintf(stdout, "added database %s (%s) with the accounts %s\n", v.Name, databaseRoute(v), strings.Join(names, ", "))
	fmt.Fprintf(stdout, "keep a login:        beacon database login %s -account %s -user USER -password-file -\n", v.Name, names[0])
	fmt.Fprintf(stdout, "let someone use it:  beacon access add -name NAME -subjects agent:AGENT -databases %s -database-accounts %s\n", v.Name, names[0])
	return 0
}

// databaseSet is beacon database set: what is given changes, the rest stays.
func databaseSet(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("database set", flag.ContinueOnError)
	fs.SetOutput(stderr)
	// These go to the database as given, "-" for none (below).
	fs.String("address", "", "HOST or HOST:PORT")
	fs.String("via", "", "the machine Beacon reaches it through (\"-\" for none: Beacon's own host)")
	fs.String("tls", "", "off, require or verify")
	fs.String("tls-server-name", "", "the name its certificate is checked for (\"-\" for none)")
	fs.String("default-database", "", "the database a client that names none signs in to (\"-\" for none)")
	fs.String("auth-source", "", "MongoDB's: the database its users are defined in (\"-\" for none: admin)")
	fs.String("note", "", "what the database is")
	ca := fs.String("ca", "", "the PEM bundle its certificate chains to (@FILE; \"-\" for none: the system's roots)")
	accounts := fs.String("accounts", "", "every account: name or name:note, comma-separated; an account left out loses its login")
	labels := fs.String("labels", "", "every label: key=value, comma-separated (\"-\" for none)")
	groups := fs.String("groups", "", "every machine group it sits in, comma-separated (\"-\" for none)")
	critical := fs.String("critical", "", "true or false")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 {
		fmt.Fprintln(stderr, databaseUsage)
		return 2
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if len(set) == 0 {
		fmt.Fprintln(stderr, databaseUsage)
		return 2
	}
	orNone := func(s string) *string {
		if s == "-" {
			s = ""
		}
		return &s
	}
	var up sshgate.DatabaseUpdate
	for name, into := range map[string]**string{"address": &up.Address, "via": &up.Via, "tls": &up.TLS, "tls-server-name": &up.TLSServerName,
		"default-database": &up.Default, "auth-source": &up.AuthSource, "note": &up.Note} {
		if set[name] {
			*into = orNone(fs.Lookup(name).Value.String())
		}
	}
	if set["ca"] {
		caPEM := ""
		if *ca != "-" {
			var err error
			if caPEM, err = fileArg(*ca); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
		}
		up.CA = &caPEM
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
	v, err := c.UpdateDatabase(ctx, pos[0], up)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "database %s: %s; accounts %s; groups %s; labels %s; version %d\n", v.Name, databaseRoute(v), databaseAccountsText(v),
		orDash(strings.Join(v.Groups, ",")), orDash(labelsText(v.Labels)), v.Version)
	if slices.ContainsFunc([]string{"address", "via", "tls", "ca", "tls-server-name"}, func(f string) bool { return set[f] }) {
		fmt.Fprintf(stdout, "a new address, route or TLS forgets the logins Beacon kept: keep them again with beacon database login %s\n", v.Name)
	}
	return 0
}

// databaseLogin is beacon database login: keep an account's login, read from a file or standard input,
// or forget it. With one account, -account may be left out.
func databaseLogin(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("database login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	account := fs.String("account", "", "the database's account in Beacon (none: its only one)")
	user := fs.String("user", "", "the server's user name to sign in as")
	pwFile := fs.String("password-file", "", "a file holding the password, or - for standard input")
	clearIt := fs.Bool("clear", false, "forget the login Beacon keeps")
	pos, ok := positional(fs, args)
	if !ok || len(pos) != 1 {
		fmt.Fprintln(stderr, databaseUsage)
		return 2
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !*clearIt && !set["user"] && !set["password-file"] || *clearIt && (set["user"] || set["password-file"]) {
		fmt.Fprintln(stderr, databaseUsage)
		return 2
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	name := pos[0]
	if *account == "" {
		a, err := onlyAccount(ctx, c, name)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		*account = a
	}
	if *clearIt {
		if _, err := c.ClearDatabaseLogin(ctx, name, *account); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "Beacon keeps no login for account %s of database %s now\n", *account, name)
		return 0
	}
	var in sshgate.DatabaseLoginInput
	if set["user"] {
		in.User = user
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
	if _, err := c.SetDatabaseLogin(ctx, name, *account, in); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "Beacon keeps the login for account %s of database %s and signs in with it for whoever may use it; nobody reads it back\n", *account, name)
	return 0
}

// onlyAccount is the one account of database name, or an error that names its accounts.
func onlyAccount(ctx context.Context, c *ctl.Client, name string) (string, error) {
	list, err := c.Databases(ctx)
	if err != nil {
		return "", err
	}
	for _, d := range list {
		if d.Name != name {
			continue
		}
		if len(d.Accounts) == 1 {
			return d.Accounts[0].Name, nil
		}
		var names []string
		for _, a := range d.Accounts {
			names = append(names, a.Name)
		}
		return "", fmt.Errorf("database %s has the accounts %s: name one with -account", name, strings.Join(names, ", "))
	}
	return "", fmt.Errorf("no such database called %q", name)
}

// databaseSelectorText writes a rule's databases and the accounts it gives on them.
func databaseSelectorText(r store.AccessRule) string {
	sel := selectorText(r.Databases)
	if sel == "" {
		return "-"
	}
	if len(r.DatabaseAccounts) > 0 {
		sel += " as " + strings.Join(r.DatabaseAccounts, ",")
	}
	return sel
}
