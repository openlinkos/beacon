package sshgate

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestSessionCommandsNameRecords checks that a session's list of commands names each one's command
// record, whose output the console opens from the session's page.
func TestSessionCommandsNameRecords(t *testing.T) {
	t.Parallel()
	needShell(t)
	e := setup(t)
	e.run(t, "box", "echo first")
	rec := waitSessions(t, e.st, 1)[0]
	owner := store.Principal{User: "alice", Scopes: []string{"sessions:read"}, MachineAccess: store.MachineAccess{Access: store.AccessEvery}}
	deadline := time.Now().Add(testWait)
	for {
		cmds, err := e.g.SessionCommands(t.Context(), owner, rec.ID)
		if err != nil {
			t.Fatal(err)
		}
		recs, _, _ := e.st.CommandRecords(store.RecordFilter{Machine: "box"})
		if len(cmds) == 1 && len(recs) == 1 && cmds[0].Record == recs[0].Seq && cmds[0].Command == "echo first" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the command names no record: %+v %+v", cmds, recs)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
