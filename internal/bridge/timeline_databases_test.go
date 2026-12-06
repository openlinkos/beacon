package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// TestTimelineOfADatabase: a database Beacon keeps the login of narrows the timeline to its sessions,
// its statements (each saying its account, its rows or its error, and where to replay it) and its
// changes; its session's own audit entry is told by the session, not again.
func TestTimelineOfADatabase(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := func(d time.Duration) time.Time { return e.now.Add(d) }
	id := at(-20*time.Minute).Format("20060102-150405") + "-000009-1"
	if err := e.st.PutSession(store.SessionRecord{ID: id, Agent: "alice / claude", Principal: "agent:claude", Via: "ssh",
		Machine: store.DatabaseTarget("orders"), Account: "ro", Kind: "database", Recording: "2026/x/" + id,
		Started: at(-20 * time.Minute), Ended: at(-19 * time.Minute), Run: "A1/d1"}); err != nil {
		t.Fatal(err)
	}
	one := int64(1)
	if err := e.st.RecordCommands([]store.CommandRecord{
		{Time: at(-20 * time.Minute), Session: id, Offset: 1.5, Actor: "alice / claude", Via: "ssh", Kind: store.KindSQL, Machine: store.DatabaseTarget("orders"),
			Account: "ro", Command: "SELECT 1", Database: "orders", DatabaseUser: "orders_ro", Rows: &one, Ms: 3, Run: "A1/d1"},
		{Time: at(-20 * time.Minute).Add(time.Second), Session: id, Offset: 2.5, Actor: "alice / claude", Via: "ssh", Kind: store.KindSQL,
			Machine: store.DatabaseTarget("orders"), Account: "ro", Command: "SELECT bad", Database: "orders", DatabaseUser: "orders_ro",
			Error: "42703 column \"bad\" does not exist", Run: "A1/d1"},
		{Time: at(-15 * time.Minute), Session: "elsewhere", Actor: "bob", Via: "ssh", Kind: store.KindSQL, Machine: "db-1", Command: "SELECT 2"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, a := range []store.AuditEntry{
		{Time: at(-30 * time.Minute), Actor: "alice", Via: "console", Action: "database_add", Target: store.DatabaseTarget("orders"), Detail: "postgres at db.example.com:5432"},
		{Time: at(-19 * time.Minute), Actor: "alice / claude", Via: "ssh", Action: "database_session", Target: store.DatabaseTarget("orders")},
	} {
		if err := e.st.Audit(a); err != nil {
			t.Fatal(err)
		}
	}
	page, err := e.b.TimelineTrusted(ctx, TimelineQuery{Database: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(kindsOf(page.Events), " "); got != "config session sql sql" {
		t.Fatalf("kinds: %s", got)
	}
	sel, bad := page.Events[2], page.Events[3]
	if sel.Target != `database orders as ro (orders_ro@orders)` || sel.Result != "1 rows" || sel.Offset == nil || *sel.Offset != 1.5 || sel.Machine != "" {
		t.Errorf("a statement: %+v", sel)
	}
	if !strings.HasPrefix(bad.Result, "42703") {
		t.Errorf("a statement that failed: %+v", bad)
	}
	if s := page.Events[1]; s.Target != "database orders as ro" || s.Machine != "" {
		t.Errorf("the session: %+v", s)
	}
	if page.Events[0].Target != "database orders" {
		t.Errorf("the change: %+v", page.Events[0])
	}
	if _, err := e.b.TimelineTrusted(ctx, TimelineQuery{Database: "orders", Cluster: "prod"}); !errors.Is(err, ErrBadInput) {
		t.Errorf("a cluster and a database: %v", err)
	}
}
