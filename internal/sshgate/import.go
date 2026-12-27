package sshgate

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Importing machines from a CSV file, as JumpServer does: a header row naming the columns (name and
// address; accounts, groups, labels and note when wanted), then a machine a row. Lists in a cell are
// separated by semicolons: accounts "beacon;deploy:Deploys the site" (a note after the colon), groups by
// ID, path ("Production / Databases") or a name no other group has, labels "env=prod;role=web". The
// address is host[:port], or connector for a machine behind NAT.
//
// A preview checks every row as adding the machine would (its name, address, accounts, groups and
// labels, a name or address another machine has, a repeat in the file, and whether the caller may add
// it) without reaching any machine, and says what is wrong with each. Importing adds the rows without
// problems, twenty at a time, each exactly as Add does (waiting at most 15 seconds for its host keys): Beacon pins each machine's host key, and each is in
// the audit log. Rows with problems are left out. Each machine added says what remains to do on it: the
// setup to run as root, or the connector to start; the chat hears one line for the whole file.

// MaxImportRows and maxImportBytes bound one file.
const (
	MaxImportRows  = 500
	MaxImportBytes = 1 << 20
	importParallel = 20
	importWait     = 15 * time.Second // for each machine's host keys
)

// Import columns, and the other names a header may give them.
var (
	importColumns = []string{"name", "address", "accounts", "groups", "labels", "note"}
	importAliases = map[string]string{"hostname": "name", "host": "address", "ip": "address", "account": "accounts", "account(s)": "accounts",
		"group": "groups", "label": "labels", "notes": "note", "comment": "note", "description": "note"}
)

// ImportRow is one row of the file as Beacon reads it, and what became of it. State is ready (it can be
// added), problem (Problems say why), added (Next says what remains on the machine) or failed (Error says
// why: the machine could not be reached, say).
type ImportRow struct {
	Line     int                    `json:"line"`
	Name     string                 `json:"name"`
	Address  string                 `json:"address"`
	Accounts []store.MachineAccount `json:"accounts,omitempty"`
	Groups   []string               `json:"groups,omitempty"`
	Labels   map[string]string      `json:"labels,omitempty"`
	Note     string                 `json:"note,omitempty"`
	State    string                 `json:"state"`
	Problems []string               `json:"problems,omitempty"`
	Error    string                 `json:"error,omitempty"`
	Code     string                 `json:"code,omitempty"`
	// Next is what remains on a machine added: the lines to run on it as root (Setup), or, behind NAT,
	// the connector's script to run there once its key is set.
	Setup     string          `json:"setup,omitempty"`
	Connector *ConnectorSetup `json:"connector,omitempty"`
	HostKey   string          `json:"host_key_fingerprint,omitempty"`
}

// Import row states.
const (
	ImportReady   = "ready"
	ImportProblem = "problem"
	ImportAdded   = "added"
	ImportFailed  = "failed"
)

// ImportResult is a file previewed or imported: its rows and how many are in each state.
type ImportResult struct {
	Committed bool        `json:"committed"`
	Rows      []ImportRow `json:"rows"`
	Ready     int         `json:"ready"`
	Problems  int         `json:"problems"`
	Added     int         `json:"added"`
	Failed    int         `json:"failed"`
}

// ErrImportFile is a file that is not one Beacon can read as machines.
var ErrImportFile = errors.New("the file is not a CSV of machines")

// ImportMachines reads a CSV file of machines and checks every row (commit false), or adds those without
// problems (commit true). Who needs what adding a machine needs (machines:write, access to all machines;
// an account other than beacon, a person or an agent).
func (g *Gate) ImportMachines(ctx context.Context, who Actor, file []byte, commit bool) (ImportResult, error) {
	if g == nil {
		return ImportResult{}, ErrDisabled
	}
	rows, err := g.readImport(file)
	if err != nil {
		return ImportResult{}, err
	}
	return g.ImportRows(ctx, who, rows, commit)
}

// ImportRows is ImportMachines for rows read already (a preview's, which the console sends back in
// parts to import): each is checked again, its groups by ID, path or name.
func (g *Gate) ImportRows(ctx context.Context, who Actor, rows []ImportRow, commit bool) (ImportResult, error) {
	if g == nil {
		return ImportResult{}, ErrDisabled
	}
	if err := g.mayChange(who, machineChange{}); err != nil {
		return ImportResult{}, err
	}
	if len(rows) == 0 || len(rows) > MaxImportRows {
		return ImportResult{}, fmt.Errorf("%w: 1 to %d machines", ErrImportFile, MaxImportRows)
	}
	for i := range rows { // what the check and the import fill in, from nothing
		rows[i].State, rows[i].Problems, rows[i].Error, rows[i].Code, rows[i].Setup, rows[i].Connector, rows[i].HostKey = "", nil, "", "", "", nil, ""
	}
	g.checkImport(who, rows)
	out := ImportResult{Committed: commit, Rows: rows}
	if commit {
		g.commitImport(ctx, who, out.Rows)
	}
	for _, r := range out.Rows {
		switch r.State {
		case ImportReady:
			out.Ready++
		case ImportProblem:
			out.Problems++
		case ImportAdded:
			out.Added++
		case ImportFailed:
			out.Failed++
		}
	}
	if commit {
		_ = g.d.Store.Audit(store.AuditEntry{Actor: who.Name, Via: who.Via, Run: who.Run, Reason: who.Reason, Action: "machine_import",
			Detail: fmt.Sprintf("%d rows: %d added, %d failed, %d with problems left out", len(out.Rows), out.Added, out.Failed, out.Problems)})
		if out.Added > 0 {
			g.post(ctx, i18n.T(g.lang(), "%s imported %d machines from a file (%d not added)", who.Name, out.Added, out.Failed+out.Problems))
		}
	}
	return out, nil
}

// readImport reads the file's rows, without checking them yet.
func (g *Gate) readImport(file []byte) ([]ImportRow, error) {
	if len(file) > MaxImportBytes {
		return nil, fmt.Errorf("%w: at most %d KiB", ErrImportFile, MaxImportBytes>>10)
	}
	if !utf8.Valid(file) {
		return nil, fmt.Errorf("%w: save it as UTF-8", ErrImportFile)
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(file, []byte("\xef\xbb\xbf"))))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("%w: the first row names the columns: %s", ErrImportFile, strings.Join(importColumns, ", "))
	}
	col := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(h))
		if alias, ok := importAliases[h]; ok {
			h = alias
		}
		if !slices.Contains(importColumns, h) {
			return nil, fmt.Errorf("%w: column %q is none of %s", ErrImportFile, header[i], strings.Join(importColumns, ", "))
		}
		if _, twice := col[h]; twice {
			return nil, fmt.Errorf("%w: column %s comes twice", ErrImportFile, h)
		}
		col[h] = i
	}
	for _, need := range []string{"name", "address"} {
		if _, ok := col[need]; !ok {
			return nil, fmt.Errorf("%w: no %s column; the first row names the columns: %s", ErrImportFile, need, strings.Join(importColumns, ", "))
		}
	}
	cell := func(rec []string, name string) string {
		if i, ok := col[name]; ok && i < len(rec) {
			return strings.TrimSpace(rec[i])
		}
		return ""
	}
	var rows []ImportRow
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		line, _ := r.FieldPos(0)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrImportFile, err) //nolint:errorlint // one wrapped error is enough
		}
		if strings.TrimSpace(strings.Join(rec, "")) == "" {
			continue
		}
		if len(rows) == MaxImportRows {
			return nil, fmt.Errorf("%w: at most %d machines a file", ErrImportFile, MaxImportRows)
		}
		row := ImportRow{Line: line, Name: cell(rec, "name"), Address: cell(rec, "address"), Note: cell(rec, "note")}
		for _, a := range splitCell(cell(rec, "accounts")) {
			name, note, _ := strings.Cut(a, ":")
			row.Accounts = append(row.Accounts, store.MachineAccount{Name: strings.TrimSpace(name), Note: strings.TrimSpace(note)})
		}
		row.Groups = splitCell(cell(rec, "groups"))
		for _, l := range splitCell(cell(rec, "labels")) {
			k, v, _ := strings.Cut(l, "=") // without one, the value is empty, which the check refuses
			if row.Labels == nil {
				row.Labels = map[string]string{}
			}
			row.Labels[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: no machine after the header row", ErrImportFile)
	}
	return rows, nil
}

// splitCell splits a cell's list at semicolons.
func splitCell(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// importAddress normalises a row's address as Add does, or says what is wrong with it.
func importAddress(addr string) (string, error) {
	if addr == store.ConnectorAddress {
		return addr, nil
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, "22")
	}
	h, port, _ := net.SplitHostPort(addr)
	if n, err := strconv.Atoi(port); h == "" || err != nil || n < 1 || n > 65535 {
		return "", errors.New("the address is a host name or address, optionally with :port (1 to 65535), or connector for a machine behind NAT")
	}
	return addr, nil
}

// checkImport checks each row as Add would, without reaching any machine: State is ready or problem.
func (g *Gate) checkImport(who Actor, rows []ImportRow) {
	groups := g.d.Store.MachineGroups()
	paths := store.GroupPaths(groups)
	findGroup := func(ref string) (string, error) {
		norm := func(s string) string {
			return strings.ToLower(strings.Join(strings.Fields(strings.ReplaceAll(s, "/", " / ")), " "))
		}
		var byName []string
		for _, gr := range groups {
			switch {
			case gr.ID == ref, norm(paths[gr.ID]) == norm(ref):
				return gr.ID, nil
			case strings.EqualFold(gr.Name, ref):
				byName = append(byName, gr.ID)
			}
		}
		switch len(byName) {
		case 1:
			return byName[0], nil
		case 0:
			return "", fmt.Errorf("no machine group %q", ref)
		}
		return "", fmt.Errorf("more than one machine group is called %q: give its path", ref)
	}
	names, addrs := map[string]int{}, map[string]int{}
	local := cli(who) || g.d.LocalMachines
	for i := range rows {
		r := &rows[i]
		problem := func(format string, args ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, args...)) }
		if !store.MachineName.MatchString(r.Name) {
			problem("a machine's name is its host name: lower case letters, digits and dashes")
		} else if first, seen := names[r.Name]; seen {
			problem("the name %s is on line %d already", r.Name, first)
		} else {
			names[r.Name] = r.Line
			if m, exists := g.d.Store.Machine(r.Name); exists {
				problem("a machine called %s exists (at %s)", m.Name, m.Address)
			}
		}
		addr, err := importAddress(r.Address)
		if err != nil {
			problem("%v", err)
		} else {
			r.Address = addr
			if addr != store.ConnectorAddress {
				if first, seen := addrs[addr]; seen {
					problem("the address %s is on line %d already", addr, first)
				}
				addrs[addr] = r.Line
				if h, _, _ := net.SplitHostPort(addr); !local && LocalHost(h) {
					problem("%s is this host's own address or link; only beacon machine import on the host adds a machine there", addr)
				}
				if why := g.d.Store.MachineAlias(store.Machine{Name: r.Name, Address: addr}); why != "" {
					problem("%s", why)
				}
			}
		}
		var ids []string
		for _, ref := range r.Groups {
			id, err := findGroup(ref)
			if err != nil {
				problem("%v", err)
				continue
			}
			ids = append(ids, id)
		}
		r.Groups = ids
		in := r.input()
		m := store.Machine{Name: r.Name, User: in.User, Accounts: in.Accounts, Labels: r.Labels}
		if err := g.d.Store.CheckMachineAssets(m); err != nil {
			problem("%v", err)
		}
		if err := g.mayRegister(who, in, store.Machine{}, false); err != nil {
			problem("%s", strings.TrimPrefix(err.Error(), ErrForbidden.Error()+": "))
		} else if err := g.mayMove(who, func(reach store.Reach) error {
			return reach.MovesMachine(store.Machine{Name: r.Name}, store.Machine{Name: r.Name, Labels: r.Labels, Groups: ids})
		}); err != nil {
			problem("%s", strings.TrimPrefix(err.Error(), ErrForbidden.Error()+": "))
		}
		if utf8.RuneCountInString(r.Note) > 500 {
			problem("the note is at most 500 characters")
		}
		r.State = ImportReady
		if len(r.Problems) > 0 {
			r.State = ImportProblem
		}
	}
}

// input is the row as Add takes it: the first account the default.
func (r ImportRow) input() MachineInput {
	in := MachineInput{Name: r.Name, Address: r.Address, Note: r.Note, Accounts: r.Accounts, Labels: r.Labels, Groups: r.Groups, quiet: true}
	if len(r.Accounts) > 0 {
		in.User = r.Accounts[0].Name
	} else {
		in.User = defaultUser
	}
	if len(in.Accounts) == 1 && in.Accounts[0].Note == "" {
		in.Accounts = nil
	}
	return in
}

// commitImport adds the ready rows, importParallel at a time.
func (g *Gate) commitImport(ctx context.Context, who Actor, rows []ImportRow) {
	sem := make(chan struct{}, importParallel)
	var wg sync.WaitGroup
	for i := range rows {
		if rows[i].State != ImportReady {
			continue
		}
		wg.Add(1)
		go func(r *ImportRow) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			actx, cancel := context.WithTimeout(ctx, importWait)
			defer cancel()
			a, err := g.Add(actx, who, r.input())
			if err != nil {
				r.State, r.Error, r.Code = ImportFailed, err.Error(), ErrorCode(err)
				return
			}
			r.State, r.Setup, r.Connector, r.HostKey = ImportAdded, a.Setup, a.Connector, a.Machine.HostKey
		}(&rows[i])
	}
	wg.Wait()
}
