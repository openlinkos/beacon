package ha

// The lease over a live PostgreSQL, when BEACON_TEST_POSTGRES_DSN names one (CI's service
// container): two leases over one lease row, the second waiting; the first stopping and the second
// taking over after an explicit release; and Single running what only the leader runs, stopping it on
// leadership loss and starting it again.

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/openlinkos/beacon/internal/testutil/pgtest"
)

// testDSN opens a database of the test's own, so that no lease of another test, or of a goroutine it left, is there.
func testDSN(t *testing.T) string {
	t.Helper()
	dsn := pgtest.Database(t)
	if dsn == "" {
		t.Skip("BEACON_TEST_POSTGRES_DSN names the PostgreSQL server the lease tests run on")
	}
	return dsn
}

func testPool(t *testing.T) *sql.DB {
	t.Helper()
	return pool(t, testDSN(t))
}

func pool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("the test DSN is not valid")
	}
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// runs has l renew its lease, and waits until it holds it. stop ends it, as the end of the test does, and returns
// once the lease is released.
func runs(t *testing.T, l *Lease) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	wait := l.GoRun(ctx)
	stop = func() { cancel(); wait() }
	t.Cleanup(stop)
	waitForLease(t, l.Leader, l.o.ID+" to take the lease")
	return stop
}

// held counts the rows of a lease that name holder.
func held(t *testing.T, db *sql.DB, name, holder string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT COUNT(*) FROM leader WHERE name = $1 AND holder = $2`, name, holder).Scan(&n); err != nil {
		t.Error(err)
	}
	return n
}

// TestLeaseTakeover checks contention, graceful release and acquisition after release.
func TestLeaseTakeover(t *testing.T) {
	admin := testPool(t)
	// Keep the lease valid during the handover. Polling bounds only guard test liveness.
	primary := Options{Name: "test", ID: "primary", Renew: 250 * time.Millisecond, Expire: 15 * time.Second}
	standby := primary
	standby.ID = "standby"
	one, err := Open(admin, primary)
	if err != nil {
		t.Fatal(err)
	}
	two, err := Open(admin, standby)
	if err != nil {
		t.Fatal(err)
	}
	oneCtx, stopOne := context.WithCancel(t.Context())
	waitOne := one.GoRun(oneCtx)
	defer func() { stopOne(); waitOne() }()
	waitForLease(t, one.Leader, "the primary to take the lease")

	twoCtx, stopTwo := context.WithCancel(t.Context())
	waitTwo := two.GoRun(twoCtx)
	defer func() { stopTwo(); waitTwo() }()
	waitForLease(t, two.Healthy, "the standby to attempt a take")
	if !one.Leader() || two.Leader() {
		t.Fatal("the primary must be the only leader while both instances run")
	}

	// Quiesce the contender so it cannot insert a new row before we observe the release.
	stopTwo()
	waitTwo()
	if two.epoch.Load() != 0 {
		t.Fatal("the standby took leadership while the primary held the lease")
	}
	var live bool
	if err := admin.QueryRowContext(t.Context(),
		`SELECT holder = $2 AND expires > clock_timestamp() FROM leader WHERE name = $1`,
		primary.Name, primary.ID).Scan(&live); err != nil || !live {
		t.Fatalf("expected a live primary lease before shutdown: held=%t, err=%v", live, err)
	}

	stopOne()
	waitOne()
	if one.Leader() {
		t.Fatal("the primary still reports leadership after shutdown")
	}
	var present bool
	if err := admin.QueryRowContext(t.Context(),
		`SELECT EXISTS (SELECT 1 FROM leader WHERE name = $1)`, primary.Name).Scan(&present); err != nil {
		t.Fatal(err)
	}
	// Expiry leaves the row in place. An absent row proves the primary released it.
	if present {
		t.Fatal("the primary did not delete the lease on shutdown")
	}

	next, err := Open(admin, standby)
	if err != nil {
		t.Fatal(err)
	}
	nextCtx, stopNext := context.WithCancel(t.Context())
	waitNext := next.GoRun(nextCtx)
	defer func() { stopNext(); waitNext() }()
	waitForLease(t, next.Leader, "the standby to take over after release")
}

func waitForLease(t *testing.T, ready func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ready() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !ready() {
		t.Fatalf("timed out waiting for %s", what)
	}
}

// TestSingle: what only the leader may do runs while the lease is held, stops when it is not, and
// runs again when it comes back.
func TestSingle(t *testing.T) {
	// Single's own machinery needs no database: a lease whose leadership it can watch
	o := Options{Name: "test", Renew: 20 * time.Millisecond, Expire: 100 * time.Millisecond}
	l := &Lease{o: o}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	runs, stops := 0, 0
	running := make(chan struct{}, 8)
	stopped := make(chan struct{}, 8)
	Single(ctx, l, func(inner context.Context) {
		mu.Lock()
		runs++
		mu.Unlock()
		running <- struct{}{}
		<-inner.Done() // run until Single cancels: the leader's work
		mu.Lock()
		stops++
		mu.Unlock()
		stopped <- struct{}{}
	})

	l.inner.Store(true) // the lease arrives
	l.heldUntil.Store(time.Now().Add(time.Minute).UnixNano())
	wait(t, running, "fn to start")
	l.inner.Store(false) // and goes
	l.heldUntil.Store(0)
	wait(t, stopped, "fn to stop")
	l.inner.Store(true) // and comes back
	l.heldUntil.Store(time.Now().Add(time.Minute).UnixNano())
	wait(t, running, "fn to start again")
	cancel()
	wait(t, stopped, "fn to stop on the way out")
	mu.Lock()
	defer mu.Unlock()
	if runs != 2 || stops != 2 {
		t.Fatalf("runs %d stops %d; the lease changed twice", runs, stops)
	}
}

func wait(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// TestOptions: the defaults, and the expiry that must outlast the renewal.
func TestOptions(t *testing.T) {
	if _, err := Open(nil, Options{Renew: time.Second, Expire: time.Second}); err == nil {
		t.Error("an expiry equal to the renewal should fail")
	}
	o, err := Options{}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if o.Name != "beacon" || o.Renew != 5*time.Second || o.Expire != 15*time.Second {
		t.Errorf("defaults: %+v", o)
	}
	if o.ID == "" {
		t.Error("the instance needs an id")
	}
}

// TestDefaultIDsDiffer: two instances in one process (same hostname and pid) must not share an id.
func TestDefaultIDsDiffer(t *testing.T) {
	a, err := Options{}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Options{}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID {
		t.Fatalf("two instances got the same id %q", a.ID)
	}
}

func TestLocalLeaseDeadlines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lease := &Lease{}
		start := time.Now()
		lease.heldUntil.Store(start.Add(time.Second).UnixNano())
		lease.healthyUntil.Store(start.Add(2 * time.Second).UnixNano())
		lease.inner.Store(true)

		if !lease.Leader() || !lease.Healthy() {
			t.Fatal("a fresh lease should hold leadership and be healthy")
		}
		time.Sleep(time.Second)
		if lease.Leader() || !lease.Healthy() {
			t.Fatal("at the leadership deadline the lease should still be healthy without holding leadership")
		}
		time.Sleep(time.Second)
		if lease.Healthy() {
			t.Fatal("at the health deadline the lease should no longer be healthy")
		}
	})
}

// TestLeaderExpiresLocally checks that a blocked PostgreSQL renewal leaves the local deadlines in force.
func TestLeaderExpiresLocally(t *testing.T) {
	admin := testPool(t)
	o := Options{Name: "expire", ID: "primary", Renew: 80 * time.Millisecond, Expire: 400 * time.Millisecond}
	one, err := Open(admin, o)
	if err != nil {
		t.Fatal(err)
	}
	runs(t, one)
	// hold the row so the next take hangs (a network partition's stand-in)
	tx, err := admin.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SELECT * FROM leader WHERE name = $1 FOR UPDATE`, o.Name); err != nil {
		t.Fatal(err)
	}
	// The last successful take started before the row lock was acquired. Its local deadlines may
	// still be published by Run after the lock, so follow the recorded leadership deadline.
	latestHealth := time.Now().Add(o.Expire)
	latestLeader := latestHealth.Add(-o.margin())
	for {
		heldUntil := time.Unix(0, one.heldUntil.Load())
		if heldUntil.After(latestLeader) {
			t.Fatalf("leadership deadline %s exceeds the latest possible deadline %s", heldUntil, latestLeader)
		}
		remaining := time.Until(heldUntil)
		if remaining <= 0 {
			break
		}
		time.Sleep(remaining)
	}
	if one.Leader() {
		t.Fatal("Leader stayed true while take was blocked past the local deadline")
	}
	healthyUntil := time.Unix(0, one.healthyUntil.Load())
	if healthyUntil.After(latestHealth) {
		t.Fatalf("health deadline %s exceeds the latest possible deadline %s", healthyUntil, latestHealth)
	}
	if gap := healthyUntil.Sub(time.Unix(0, one.heldUntil.Load())); gap != o.margin() {
		t.Fatalf("time between leadership and health deadlines = %s, want %s", gap, o.margin())
	}
}

// TestWriteChecksTheLease: a write after another instance takes over is refused.
func TestWriteChecksTheLease(t *testing.T) {
	admin := testPool(t)
	o := Options{Name: "guard", ID: "primary", Renew: 10 * time.Second, Expire: time.Minute}
	one, err := Open(admin, o)
	if err != nil {
		t.Fatal(err)
	}
	o.ID = "standby"
	two, err := Open(admin, o)
	if err != nil {
		t.Fatal(err)
	}
	write := func(l *Lease) error {
		tx, err := admin.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		return l.CheckWrite(context.Background(), tx)
	}
	stop := runs(t, one)
	if err := write(one); err != nil {
		t.Fatalf("the holder should write: %v", err)
	}
	if err := write(two); !errors.Is(err, ErrNotLeader) {
		t.Fatalf("the standby wrote: %v", err)
	}
	stop()
	runs(t, two)
	if err := write(one); !errors.Is(err, ErrNotLeader) {
		t.Fatalf("the old holder still wrote: %v", err)
	}
	if err := write(two); err != nil {
		t.Fatalf("the new holder should write: %v", err)
	}
}

// TestIdleWriteDoesNotBlockTakeover: a write transaction that holds FOR SHARE on the lease
// row (a paused or partitioned primary) is killed at the lease's expiry, so a standby can take
// over instead of waiting on the lock until TCP keepalive gives up.
func TestIdleWriteDoesNotBlockTakeover(t *testing.T) {
	admin := testPool(t)
	expire := time.Second
	one, err := Open(admin, Options{Name: "idle", ID: "primary", Renew: 200 * time.Millisecond, Expire: expire})
	if err != nil {
		t.Fatal(err)
	}
	two, err := Open(admin, Options{Name: "idle", ID: "standby", Renew: 200 * time.Millisecond, Expire: expire})
	if err != nil {
		t.Fatal(err)
	}
	stop := runs(t, one)
	tx, err := admin.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := one.CheckWrite(context.Background(), tx); err != nil {
		t.Fatalf("the holder should write: %v", err)
	}
	var idle string
	if err := tx.QueryRow(`SHOW idle_in_transaction_session_timeout`).Scan(&idle); err != nil || idle != "1s" {
		t.Fatalf("a write that says nothing more may hold the row for %s, want the lease's expiry (%s): %v", idle, expire, err)
	}
	go stop() // which waits for the row too
	waitForLease(t, func() bool {
		held, _, err := two.take(context.Background())
		return err == nil && held
	}, "the standby to take the lease from a write that holds it FOR SHARE")
}

// TestLeaseOutlastsTheLeadersWork: Run releases the lease once what Single runs has returned, and no earlier; and
// what waits for Run (GoRun, as main does before it says that Beacon stopped) returns after both.
func TestLeaseOutlastsTheLeadersWork(t *testing.T) {
	admin := testPool(t)
	one, err := Open(admin, Options{Name: "wait", ID: "primary", Renew: 10 * time.Second, Expire: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitRun := one.GoRun(ctx)
	waitForLease(t, one.Leader, "the instance to take the lease")
	started, left := make(chan struct{}, 1), make(chan struct{})
	Single(ctx, one, func(inner context.Context) {
		started <- struct{}{}
		<-inner.Done()
		time.Sleep(200 * time.Millisecond) // a release that did not wait would come in this time
		if held(t, admin, "wait", "primary") != 1 {
			t.Error("the lease was released while the leader's work went on")
		}
		close(left)
	})
	wait(t, started, "Single to start")
	cancel()
	waitRun()
	select {
	case <-left:
	default:
		t.Error("whoever waits for Run went on before the leader's work returned")
	}
	if held(t, admin, "wait", "primary") != 0 {
		t.Error("the lease was not released")
	}
}

// TestRunReleasesWhenStopHitsATake: cancelling during a renewal still deletes the row.
// A take that sees ctx.Done() returns leader=false; that must not skip release, or the
// standby waits the full expiry for a holder that has already stopped.
func TestRunReleasesWhenStopHitsATake(t *testing.T) {
	admin := testPool(t)
	one, err := Open(admin, Options{Name: "stop-take", ID: "primary", Renew: 500 * time.Millisecond, Expire: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	waitRun := one.GoRun(ctx)
	waitForLease(t, one.Leader, "the instance to take the lease")
	tx, err := admin.Begin() // the next take waits for the row
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SELECT * FROM leader WHERE name = 'stop-take' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	takes := func(want bool) func() bool {
		return func() bool {
			var waits bool
			err := admin.QueryRow(`SELECT EXISTS (SELECT 1 FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE 'INSERT INTO leader%')`).Scan(&waits)
			return err == nil && waits == want
		}
	}
	waitForLease(t, takes(true), "a renewal to be under way")
	cancel()
	waitForLease(t, takes(false), "the renewal to be given up")
	_ = tx.Rollback()
	waitRun()
	if held(t, admin, "stop-take", "primary") != 0 {
		t.Fatal("the lease was not released")
	}
}

// TestStandbyOpensWhilePrimaryHoldsAWrite: a standby starting while the primary holds FOR SHARE
// on the leader row must not wait on ACCESS EXCLUSIVE (CREATE TABLE IF NOT EXISTS / ALTER ADD
// COLUMN): it opens while the row is still held.
func TestStandbyOpensWhilePrimaryHoldsAWrite(t *testing.T) {
	dsn := testDSN(t)
	open := func(id string) *Lease {
		t.Helper()
		db, err := OpenPool(dsn, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		l, err := Open(db, Options{Name: "open-while-write", ID: id, Renew: 10 * time.Second, Expire: time.Minute})
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return l
	}
	one := open("primary")
	runs(t, one)
	tx, err := pool(t, dsn).Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := one.CheckWrite(context.Background(), tx); err != nil {
		t.Fatalf("the holder should write: %v", err)
	}
	open("standby")
	if _, err := tx.Exec(`SELECT 1`); err != nil { // ended by the server once it was idle for the lease's expiry
		t.Fatalf("the standby opened only after the write was over: %v", err)
	}
}

// TestOpenAddsEpochToAnOldTable: a leader table created before epoch existed still gets the column.
func TestOpenAddsEpochToAnOldTable(t *testing.T) {
	admin := testPool(t)
	if _, err := admin.Exec(`CREATE TABLE leader (
		name TEXT PRIMARY KEY,
		holder TEXT NOT NULL,
		expires TIMESTAMPTZ NOT NULL,
		renewed TIMESTAMPTZ NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(admin, Options{Name: "old-table", ID: "primary", Renew: 200 * time.Millisecond, Expire: time.Second}); err != nil {
		t.Fatal(err)
	}
	var has bool
	if err := admin.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'leader' AND column_name = 'epoch'
	)`).Scan(&has); err != nil {
		t.Fatal(err)
	}
	if !has {
		t.Fatal("Open did not add the epoch column to an old leader table")
	}
}
