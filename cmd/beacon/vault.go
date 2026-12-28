package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/openlinkos/beacon/internal/ctl"
	"github.com/openlinkos/beacon/internal/vault"
)

var vaultUsage = `vault import -collection NAME -format FORMAT [-password-file FILE] FILE
vault export -collection NAME -password-file FILE -out FILE
vault purge
vault run -env NAME=ITEM[:FIELD] [-file NAME=ITEM[:FIELD]] [--] COMMAND [ARG...]
formats: ` + strings.Join(vault.ImportFormats, ", ")

// vaultCmd handles what an operator needs of the vault without the console: import into and export a
// collection, and purge the trash and expired Sends now. People's own vaults are never in reach. Its run is
// a client for agents (vault_run.go).
func vaultCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, vaultUsage)
		return 2
	}
	ctx := context.Background()
	readSecret := func(path string) (string, bool) {
		if path == "" {
			return "", true
		}
		b, err := os.ReadFile(path) //nolint:gosec // a file the operator names
		if err != nil {
			fmt.Fprintln(stderr, err)
			return "", false
		}
		return strings.TrimRight(string(b), "\r\n"), true
	}
	switch args[0] {
	case "run":
		return vaultRun(args[1:], os.Stdin, stdout, stderr)
	case "import":
		fs := flag.NewFlagSet("vault import", flag.ContinueOnError)
		fs.SetOutput(stderr)
		collection := fs.String("collection", "", "the collection to import into, by name or id")
		format := fs.String("format", "", "the file's format")
		pwFile := fs.String("password-file", "", "a file holding a password-protected Bitwarden export's password")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 1 || *collection == "" || *format == "" {
			fmt.Fprintln(stderr, vaultUsage)
			return 2
		}
		content, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if len(content) > vault.MaxImport {
			fmt.Fprintln(stderr, "the file is larger than 16 MiB")
			return 1
		}
		password, ok := readSecret(*pwFile)
		if !ok {
			return 1
		}
		text := string(content)
		if bytes.HasPrefix(content, []byte("PK\x03\x04")) { // a zip file (Bitwarden's, 1PUX, Proton Pass's, Dashlane's) goes base64-encoded
			text = base64.StdEncoding.EncodeToString(content)
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err := c.VaultImport(ctx, ctl.VaultImportRequest{Collection: *collection, Format: *format, Content: text, Password: password})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "imported %d items into %s\n", out.Imported, *collection)
		if out.Attachments > 0 {
			fmt.Fprintf(stdout, "with %d attachments\n", out.Attachments)
		}
		if len(out.Collections) > 0 {
			fmt.Fprintf(stdout, "the vaults went into the collections %s\n", strings.Join(out.Collections, ", "))
		}
		for _, p := range out.Problems {
			fmt.Fprintf(stdout, "skipped record %d %s: %s\n", p.Record, p.Name, p.Message)
		}
		return 0
	case "export":
		fs := flag.NewFlagSet("vault export", flag.ContinueOnError)
		fs.SetOutput(stderr)
		collection := fs.String("collection", "", "the collection to export, by name or id")
		pwFile := fs.String("password-file", "", "a file holding the export password (at least 8 characters)")
		outFile := fs.String("out", "", "where to write the password-protected export")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 0 || *collection == "" || *pwFile == "" || *outFile == "" {
			fmt.Fprintln(stderr, vaultUsage)
			return 2
		}
		password, ok := readSecret(*pwFile)
		if !ok {
			return 1
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err := c.VaultExport(ctx, ctl.VaultExportRequest{Collection: *collection, ExportPassword: password})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if err := os.WriteFile(*outFile, []byte(out.Content), 0o600); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "exported %d items to %s\n", out.Items, *outFile)
		return 0
	case "purge":
		if len(args) != 1 {
			fmt.Fprintln(stderr, vaultUsage)
			return 2
		}
		c, ok := dial(stderr)
		if !ok {
			return 1
		}
		out, err := c.VaultPurge(ctx)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "deleted %d trashed items, %d ended grants and %d Sends\n", out.Items, out.Grants, out.Sends)
		return 0
	}
	fmt.Fprintln(stderr, vaultUsage)
	return 2
}
