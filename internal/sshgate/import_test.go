package sshgate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/ports"
)

// TestImportMachines: a preview checks every row as adding the machine would and reaches no machine;
// importing adds the rows without problems, pinning their host keys, each in the audit log, and says
// what remains on each; rows with problems are left out, a machine that cannot be reached fails alone,
// and whoever may not add machines may not import them.
func TestImportMachines(t *testing.T) {
	t.Parallel()
	e := setup(t)
	ctx := context.Background()
	root := Actor{Name: "root", Via: "cli"}
	prod, err := e.st.SaveMachineGroup(store.MachineGroup{Name: "Production"}, "root", "cli")
	if err != nil {
		t.Fatal(err)
	}
	web, err := e.st.SaveMachineGroup(store.MachineGroup{Name: "Web", Parent: prod.ID}, "root", "cli")
	if err != nil {
		t.Fatal(err)
	}
	file := "\xef\xbb\xbfName,Address,Account(s),Groups,Labels,Note\n" +
		"web-1," + e.nat.addr + ",\"beacon;deploy:Deploys the site\",Production / Web,env=prod;role=web,Serves www.example.com\n" +
		"nat-1,connector,,web,,Behind NAT\n" +
		"Bad_Name,192.0.2.1,,,,\n" +
		"web-1,192.0.2.2,,,,\n" +
		"box,192.0.2.3,,,,\n" +
		"twin," + e.tg.addr + ",,,,\n" +
		"lost,127.0.0.1:1,,nothing,env,\n" +
		"gone," + ports.Refusing(t) + ",,,,\n" +
		"\n"
	if _, err := e.g.ImportMachines(ctx, Actor{Name: "claude-code", Via: "api", Key: "token:claude-code"}, []byte(file), false); !errors.Is(err, ErrForbidden) {
		t.Errorf("a token without machines:write: %v", err)
	}
	if _, err := e.g.ImportMachines(ctx, root, []byte("host,ip\nx,y\n"), false); !errors.Is(err, ErrImportFile) {
		t.Errorf("a file without the columns: %v", err)
	}

	res, err := e.g.ImportMachines(ctx, root, []byte(file), false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Committed || len(res.Rows) != 8 || res.Ready != 3 || res.Problems != 5 {
		t.Fatalf("the preview: %+v", res)
	}
	want := map[string]string{
		"Bad_Name": "host name",
		"web-1":    "on line 2 already",
		"box":      "a machine called box exists",
		"twin":     "dialled at",
		"lost":     "no machine group \"nothing\"; invalid machine labels",
	}
	for _, r := range res.Rows {
		if w, ok := want[r.Name]; ok && r.Line > 2 {
			if r.State != ImportProblem || !strings.Contains(strings.Join(r.Problems, "; "), w) {
				t.Errorf("line %d %s: %s %v, want a problem with %q", r.Line, r.Name, r.State, r.Problems, w)
			}
		}
	}
	first := res.Rows[0]
	if first.Line != 2 || first.State != ImportReady || !slices.Equal(first.Groups, []string{web.ID}) || first.Labels["role"] != "web" ||
		len(first.Accounts) != 2 || first.Accounts[1].Note != "Deploys the site" {
		t.Errorf("the first row: %+v", first)
	}
	if res.Rows[1].Groups[0] != web.ID {
		t.Errorf("a group by a name no other group has: %+v", res.Rows[1])
	}
	if _, ok := e.st.Machine("web-1"); ok {
		t.Fatal("a preview added a machine")
	}

	res, err = e.g.ImportMachines(ctx, root, []byte(file), true)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Committed || res.Added != 2 || res.Failed != 1 || res.Problems != 5 {
		t.Fatalf("the import: %+v", res)
	}
	m, ok := e.st.Machine("web-1")
	if !ok || m.HostKey == "" || m.User != "beacon" || !m.HasAccount("deploy") || m.Labels["env"] != "prod" || !slices.Equal(m.Groups, []string{web.ID}) {
		t.Errorf("web-1 as imported: %+v", m)
	}
	for _, r := range res.Rows {
		switch r.Name {
		case "web-1":
			if r.Line == 2 && (r.State != ImportAdded || !strings.Contains(r.Setup, "beacon_ca.pub") || r.HostKey == "") {
				t.Errorf("web-1's next step: %+v", r)
			}
		case "nat-1":
			if r.State != ImportAdded || r.Connector == nil {
				t.Errorf("nat-1's next step: %+v", r)
			}
		case "gone":
			if r.State != ImportFailed || r.Code != "machine.unreachable" {
				t.Errorf("a machine that cannot be reached: %+v", r)
			}
		}
	}
	entries, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "machine_add", Limit: 10})
	if len(entries) != 2 {
		t.Errorf("each machine added is in the audit log: %d", len(entries))
	}
	if entries, _, _ := e.st.AuditQuery(store.AuditFilter{Action: "machine_import", Limit: 10}); len(entries) != 1 || !strings.Contains(entries[0].Detail, "2 added, 1 failed") {
		t.Errorf("the import is in the audit log: %+v", entries)
	}
	// the preview's rows, sent back: checked again
	again, err := e.g.ImportRows(ctx, root, []ImportRow{res.Rows[0]}, false)
	if err != nil || again.Rows[0].State != ImportProblem {
		t.Errorf("a row imported already, sent again: %+v %v", again, err)
	}
}
