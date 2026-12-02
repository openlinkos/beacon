package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/openlinkos/beacon/internal/sshgate"
)

// machineImportCmd checks a CSV file of machines, row by row, and with -commit adds the rows without
// problems; then says what remains on the machines added: the setup to run on them as root, or the
// connector to start, once for each set of machines that need the same.
func machineImportCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("machine import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	commit := fs.Bool("commit", false, "add the rows without problems; without it, only check the file")
	pos, ok := positional(fs, args)
	if !ok {
		return 2
	}
	if len(pos) != 1 {
		fmt.Fprintln(stderr, "machine import FILE [-commit]   (a CSV file with a header row: name, address, accounts, groups, labels, note)")
		return 2
	}
	file, err := os.ReadFile(pos[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	c, ok := dial(stderr)
	if !ok {
		return 1
	}
	res, err := c.ImportMachines(ctx, file, *commit)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "LINE\tNAME\tADDRESS\tSTATE\tWHY")
	for _, r := range res.Rows {
		why := strings.Join(r.Problems, "; ")
		if r.Error != "" {
			why = r.Error
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", r.Line, r.Name, r.Address, r.State, why)
	}
	_ = tw.Flush()
	if !*commit {
		fmt.Fprintf(stdout, "%d ready, %d with problems; run again with -commit to add the ready ones\n", res.Ready, res.Problems)
		if res.Problems > 0 {
			return 1
		}
		return 0
	}
	fmt.Fprintf(stdout, "%d added, %d failed, %d with problems left out\n", res.Added, res.Failed, res.Problems)
	printNext(stdout, res.Rows)
	if res.Failed+res.Problems > 0 {
		return 1
	}
	return 0
}

// printNext says what remains on the machines added, once for each set that needs the same setup.
func printNext(stdout io.Writer, rows []sshgate.ImportRow) {
	type next struct {
		text     string
		machines []string
	}
	var nexts []*next
	add := func(text, machine string) {
		for _, n := range nexts {
			if n.text == text {
				n.machines = append(n.machines, machine)
				return
			}
		}
		nexts = append(nexts, &next{text: text, machines: []string{machine}})
	}
	for _, r := range rows {
		switch {
		case r.State != sshgate.ImportAdded:
		case r.Connector != nil:
			add("Behind NAT: set its connector key (beacon machine connector NAME -key …), then run its setup, which the machine's page shows.", r.Name)
		case r.Setup != "":
			add("On each, as root, if not done yet:\n  "+strings.ReplaceAll(strings.TrimRight(r.Setup, "\n"), "\n", "\n  "), r.Name)
		}
	}
	for _, n := range nexts {
		slices.Sort(n.machines)
		fmt.Fprintf(stdout, "\n%s\n%s\n", strings.Join(n.machines, ", "), n.text)
	}
}
