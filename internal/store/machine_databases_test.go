package store

import (
	"errors"
	"strings"
	"testing"
)

// A machine's database ports: the well-known ones while it declares none, only its own once it does;
// checked, kept in order, in its history, restored with it, and in the audit log.
func TestMachineDatabases(t *testing.T) {
	s, _ := open(t)
	m, err := s.RegisterMachine(Machine{Name: "db-1", User: "beacon"}, nil, "api")
	if err != nil {
		t.Fatal(err)
	}
	for port, want := range map[int]string{5432: DatabasePostgres, 3306: DatabaseMySQL, 6379: "", 15432: ""} {
		if got := m.DatabaseOn(port); got != want {
			t.Errorf("declaring none, port %d is %q, want %q", port, got, want)
		}
	}

	for _, bad := range [][]MachineDatabase{
		{{Port: 0, Kind: DatabasePostgres}},
		{{Port: 70000, Kind: DatabaseMySQL}},
		{{Port: 5432, Kind: "redis"}},
		{{Port: 5432, Kind: DatabasePostgres}, {Port: 5432, Kind: DatabaseMySQL}},
		make([]MachineDatabase, MaxMachineDatabases+1),
	} {
		if _, _, err := s.PatchMachineMetadata(m.Name, MachineMetadataUpdate{Databases: &bad}, 0, "alice", "api", nil); !errors.Is(err, ErrMachineDatabases) {
			t.Errorf("%v: %v", bad, err)
		}
	}

	declared := []MachineDatabase{{Port: 15432, Kind: DatabasePostgres}, {Port: 13306, Kind: DatabaseMySQL}}
	_, after, err := s.PatchMachineMetadata(m.Name, MachineMetadataUpdate{Databases: &declared}, 0, "alice", "api", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Databases) != 2 || after.Databases[0].Port != 13306 || after.Databases[1].Port != 15432 {
		t.Fatalf("declared ports, in order: %+v", after.Databases)
	}
	for port, want := range map[int]string{15432: DatabasePostgres, 13306: DatabaseMySQL, 5432: "", 3306: ""} {
		if got := after.DatabaseOn(port); got != want {
			t.Errorf("declaring two, port %d is %q, want %q", port, got, want)
		}
	}
	if got, _ := s.Machine(m.Name); len(got.Databases) != 2 {
		t.Fatalf("stored: %+v", got.Databases)
	}
	entries, _, err := s.AuditQuery(AuditFilter{Action: "machine_update"})
	if err != nil || len(entries) == 0 || !strings.Contains(entries[0].Detail, "databases  -> 13306=mysql,15432=postgres") {
		t.Fatalf("audit: %+v %v", entries, err)
	}

	h, err := s.MachineMetadataHistory(m.Name, 0, 10)
	if err != nil || len(h.Revisions) < 2 {
		t.Fatalf("history: %+v %v", h, err)
	}
	first := h.Revisions[len(h.Revisions)-1].Version
	_, restored, err := s.PatchMachineMetadata(m.Name, MachineMetadataUpdate{IfVersion: &after.MetadataVersion}, first, "alice", "api", nil)
	if err != nil || len(restored.Databases) != 0 || restored.DatabaseOn(5432) != DatabasePostgres {
		t.Fatalf("restoring the version without database ports: %+v %v", restored.Databases, err)
	}
}
