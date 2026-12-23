package store

import (
	"fmt"
	"testing"
	"time"
)

// TestMachineConnectivity: each machine's checks are read with its enrolment, for as many machines as
// there are, and not those of a machine that was added again or is gone.
func TestMachineConnectivity(t *testing.T) {
	s, _ := open(t)
	if got := s.MachineConnectivity(); len(got) != 0 {
		t.Fatalf("no machine was checked: %+v", got)
	}
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	const machines = 40
	registered := map[string]string{}
	for i := range machines {
		name := fmt.Sprintf("edge-%02d", i)
		m, err := s.RegisterMachine(Machine{Name: name, Address: fmt.Sprintf("10.0.0.%d", i+1), User: "beacon"}, nil, "api")
		if err != nil {
			t.Fatal(err)
		}
		registered[name] = m.Registration()
		for n, status := range []string{"timed_out", "ready", "ready"} {
			was, checked, err := s.SetMachineConnectivity(name, m.Registration(), "beacon", status, at.Add(time.Duration(n)*time.Hour))
			if err != nil || checked != (n > 0) || n == 1 && was.Status != "timed_out" {
				t.Fatalf("check %d of %s: %+v %v %v", n, name, was, checked, err)
			}
		}
	}
	got := s.MachineConnectivity()
	if len(got) != machines {
		t.Fatalf("%d machines were checked, not %d", len(got), machines)
	}
	for name, c := range got {
		last, ok := c.Last("beacon")
		if !ok || last.Status != "ready" || last.Checks != 2 || !last.From.Equal(at.Add(time.Hour)) || !last.To.Equal(at.Add(2*time.Hour)) || c.Registration != registered[name] {
			t.Fatalf("%s: %+v", name, c)
		}
	}
	if err := s.DeleteMachine("edge-00"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterMachine(Machine{Name: "edge-00", Address: "10.0.1.1", User: "beacon"}, nil, "api"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMachine("edge-01"); err != nil {
		t.Fatal(err)
	}
	got = s.MachineConnectivity()
	if _, again := got["edge-00"]; again || len(got) != machines-2 {
		t.Fatalf("a machine added again starts unchecked: %d machines, %+v", len(got), got["edge-00"])
	}
}
