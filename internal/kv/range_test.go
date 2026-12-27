package kv

// What a Range's callback may do: read and write in the same transaction. The tests run on the backend
// openAny picks, on a transaction with changes over it, and on PostgreSQL's transaction over a
// connection that refuses a second statement while the first has its rows open, as PostgreSQL's does
// ("conn busy") and SQLite's does not: so that a run without a PostgreSQL server finds it too.

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// busyConn is a connection to SQLite with one statement at a time, as PostgreSQL's.
type busyConn struct {
	driver.Conn
	open int // the rows not closed yet
}

var errConnBusy = errors.New("conn busy")

func (c *busyConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	return c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
}

func (c *busyConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if c.open > 0 {
		return nil, errConnBusy
	}
	return c.Conn.(driver.ExecerContext).ExecContext(ctx, q, args)
}

func (c *busyConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if c.open > 0 {
		return nil, errConnBusy
	}
	rows, err := c.Conn.(driver.QueryerContext).QueryContext(ctx, q, args)
	if err != nil {
		return nil, err
	}
	c.open++
	return &busyRows{Rows: rows, c: c}, nil
}

type busyRows struct {
	driver.Rows
	c *busyConn
}

func (r *busyRows) Close() error {
	r.c.open--
	return r.Rows.Close()
}

type busyConnector struct{ path string }

func (busyConnector) Driver() driver.Driver { return &sqlite.Driver{} }

func (c busyConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.Driver().Open(c.path)
	if err != nil {
		return nil, err
	}
	return &busyConn{Conn: conn}, nil
}

// busyDB runs PostgreSQL's transactions on such a connection.
type busyDB struct{ db *sql.DB }

func openBusy(t *testing.T) busyDB {
	t.Helper()
	lite, path := openSQLite(t) // makes the tables
	if err := lite.Close(); err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(busyConnector{path})
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return busyDB{db}
}

func (b busyDB) run(write bool, fn func(Tx) error) error {
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	st := newPgTx(context.Background(), tx, write)
	return finishWrite(tx, st, fn(st))
}

func (b busyDB) View(fn func(Tx) error) error   { return b.run(false, fn) }
func (b busyDB) Update(fn func(Tx) error) error { return b.run(true, fn) }
func (b busyDB) Close() error                   { return b.db.Close() }

// overDB makes the changes of its transactions in memory, over the database's.
type overDB struct {
	DB
	c Changes
}

func (o overDB) View(fn func(Tx) error) error {
	return o.DB.View(func(tx Tx) error { return fn(o.c.Over(tx)) })
}
func (o overDB) Update(fn func(Tx) error) error { return o.View(fn) }

// eachDB runs test on every kind of transaction.
func eachDB(t *testing.T, test func(t *testing.T, db DB)) {
	t.Run("backend", func(t *testing.T) { test(t, openAny(t)) })
	t.Run("one statement at a time", func(t *testing.T) { test(t, openBusy(t)) })
	t.Run("changes over it", func(t *testing.T) {
		db, err := OpenSQLite(SQLiteOptions{Path: filepath.Join(t.TempDir(), "s.db")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		// every second key is in the database, the others in memory
		put := Changes{}
		if err := db.Update(func(tx Tx) error {
			for i := range manyKeys {
				if i%2 == 0 {
					if err := tx.Put(many, manyKey(i), manyKey(i)); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		test(t, overDB{db, put})
	})
}

// many holds more keys than PostgreSQL's first pages take together.
var many = []byte("many")

const manyKeys = 2 * (pageRows + pageRowsMax)

func manyKey(i int) []byte { return fmt.Appendf(nil, "k%05d", i) }

func fillMany(t *testing.T, db DB) {
	t.Helper()
	if err := db.Update(func(tx Tx) error {
		for i := range manyKeys {
			if err := tx.Put(many, manyKey(i), manyKey(i)); err != nil {
				return err
			}
		}
		return tx.Put([]byte("other"), []byte("k"), []byte("v"))
	}); err != nil {
		t.Fatal(err)
	}
}

// TestRangeCallbackReads: a callback reads the same transaction, whatever it asks, and the walk goes on.
func TestRangeCallbackReads(t *testing.T) {
	eachDB(t, func(t *testing.T, db DB) {
		fillMany(t, db)
		for _, reverse := range []bool{false, true} {
			n := 0
			if err := db.View(func(tx Tx) error {
				tx.Range(many, Range{Prefix: []byte("k"), Reverse: reverse}, func(k, v []byte) bool {
					want := manyKey(n)
					if reverse {
						want = manyKey(manyKeys - 1 - n)
					}
					if !bytes.Equal(k, want) || !bytes.Equal(v, want) {
						t.Fatalf("key %d is %s=%s, not %s", n, k, v, want)
					}
					n++
					if v := tx.Get([]byte("other"), []byte("k")); string(v) != "v" {
						t.Fatalf("Get inside a Range: %q", v)
					}
					if n%500 == 1 {
						if c := tx.Count(many); c != manyKeys {
							t.Fatalf("Count inside a Range: %d", c)
						}
						if s := tx.Sequence(many); s != 0 {
							t.Fatalf("Sequence inside a Range: %d", s)
						}
						// another walk of the same bucket, stopped, and one of another bucket
						var inner []string
						tx.Range(many, Range{Start: manyKey(7)}, func(k, _ []byte) bool {
							inner = append(inner, string(k))
							return len(inner) < 2
						})
						inner = append(inner, keys(tx, "other", Range{})...)
						if !slices.Equal(inner, []string{"k00007", "k00008", "k"}) {
							t.Fatalf("Range inside a Range: %q", inner)
						}
					}
					return true
				})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if n != manyKeys {
				t.Fatalf("the walk (reverse %v) visited %d of %d keys", reverse, n, manyKeys)
			}
		}
	})
}

// TestRangeCallbackWrites: a callback writes to the bucket it walks. The walk goes on from the key it is
// at and sees what was changed ahead of it, and not what was put behind.
func TestRangeCallbackWrites(t *testing.T) {
	eachDB(t, func(t *testing.T, db DB) {
		for _, reverse := range []bool{false, true} {
			// the bucket is the same for both directions: the walk's nth key, and one ahead of it
			fillMany(t, db)
			at := func(n int) []byte {
				if reverse {
					return manyKey(manyKeys - 1 - n)
				}
				return manyKey(n)
			}
			between := func(n int) []byte { // a key between the nth and the one after it
				if reverse {
					return append(at(n+1), 'x')
				}
				return append(at(n), 'x')
			}
			var seen []string
			err := db.Update(func(tx Tx) error {
				var fail error
				tx.Range(many, Range{Reverse: reverse}, func(k, v []byte) bool {
					seen = append(seen, string(k)+"="+string(v))
					switch string(k) {
					case string(at(2)):
						fail = errors.Join(
							tx.Delete(many, at(2)),                     // the key it is at
							tx.Put(many, between(0), []byte("behind")), // not visited
							tx.Put(many, between(2), []byte("ahead")),  // the next one
							tx.Put(many, at(3), []byte("changed")),
							tx.Delete(many, at(4)),
							tx.Put(many, at(manyKeys-1), []byte("last")),
							tx.Put([]byte("other"), k, v))
					case string(at(manyKeys - 1)): // the last one, for now
						end := append(slices.Clone(at(manyKeys-1)), 'z')
						if reverse {
							end = []byte("a")
						}
						fail = tx.Put(many, end, []byte("end"))
					case string(at(5)), string(at(pageRows + 5)):
						fail = tx.Put(many, k, []byte("again")) // its own value: visited once
					}
					return fail == nil
				})
				return fail
			})
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for n := range manyKeys {
				value := string(at(n))
				switch n {
				case 3:
					value = "changed"
				case 4:
					continue
				case manyKeys - 1:
					value = "last"
				}
				want = append(want, string(at(n))+"="+value)
				if n == 2 {
					want = append(want, string(between(2))+"=ahead")
				}
			}
			end := string(at(manyKeys-1)) + "z=end"
			if reverse {
				end = "a=end"
			}
			want = append(want, end)
			if !slices.Equal(seen, want) {
				for i := range min(len(seen), len(want)) {
					if seen[i] != want[i] {
						t.Fatalf("reverse %v: visit %d is %s, not %s", reverse, i, seen[i], want[i])
					}
				}
				t.Fatalf("reverse %v: %d visits, not %d", reverse, len(seen), len(want))
			}
			// back to what it was, for the other direction
			if err := db.Update(func(tx Tx) error {
				var extra []string
				tx.Range(many, Range{}, func(k, _ []byte) bool {
					if len(k) != len(manyKey(0)) {
						extra = append(extra, string(k))
					}
					return true
				})
				for _, k := range extra {
					if err := tx.Delete(many, []byte(k)); err != nil {
						return err
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// TestRangeLargeValues: values larger than a page of PostgreSQL's takes come one by one, and the empty
// key, which is the first, does not end a walk that is read in pages.
func TestRangeLargeValues(t *testing.T) {
	eachDB(t, func(t *testing.T, db DB) {
		b := []byte("large")
		large := bytes.Repeat([]byte("x"), pageBytes*3/4)
		if err := db.Update(func(tx Tx) error {
			for _, k := range []string{"", "a", "b", "c"} {
				if err := tx.Put(b, []byte(k), append([]byte(k), large...)); err != nil {
					return err
				}
			}
			return tx.Put(b, []byte("d"), nil)
		}); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			r    Range
			want string
		}{
			{Range{}, ",a,b,c,d"},
			{Range{Reverse: true}, "d,c,b,a,"},
			{Range{Start: []byte("b")}, "b,c,d"},
			{Range{Start: []byte("c"), Reverse: true}, "b,a,"},
		} {
			var got []string
			if err := db.View(func(tx Tx) error {
				tx.Range(b, c.r, func(k, v []byte) bool {
					if want := append(bytes.Clone(k), large...); string(k) != "d" && !bytes.Equal(v, want) || string(k) == "d" && (v == nil || len(v) != 0) {
						t.Errorf("the value of %q has %d bytes", k, len(v))
					}
					got = append(got, string(k))
					return true
				})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if s := strings.Join(got, ","); s != c.want {
				t.Errorf("%+v: %q, not %q", c.r, s, c.want)
			}
		}
	})
}

// TestRangeStopsWhenItFails: a read that fails inside a callback ends the walk and fails the transaction.
func TestRangeStopsWhenItFails(t *testing.T) {
	db := openBusy(t)
	fillMany(t, db)
	n := 0
	err := db.View(func(tx Tx) error {
		tx.Range(many, Range{}, func(_, _ []byte) bool {
			n++
			_ = tx.(*pgTx).fail(errConnBusy)
			return true
		})
		return nil
	})
	if n != 1 || !errors.Is(err, errConnBusy) {
		t.Fatalf("%d visits, %v", n, err)
	}
}

// TestFailedReadIsLogged: a View that fails says so in the log, once a minute for who read, whether or
// not its caller looks at the error.
func TestFailedReadIsLogged(t *testing.T) {
	db, _ := openSQLite(t)
	var logged bytes.Buffer
	before, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	defer func() { // SetDefault sends the log package into the buffer as well, and does not take it out again
		slog.SetDefault(before)
		log.SetOutput(out)
		log.SetFlags(flags)
	}()
	failedReads.Clear()
	if err := db.View(func(Tx) error { return errors.New("the caller's own") }); err == nil || logged.Len() > 0 {
		t.Fatalf("an error of the caller's own: %v, logged %q", err, logged.String())
	}
	for range 2 {
		_ = db.View(func(tx Tx) error {
			_ = tx.(*sqliteTx).fail(errConnBusy)
			return nil
		})
	}
	if s := logged.String(); strings.Count(s, "database read failed") != 1 || !strings.Contains(s, "reader=kv.TestFailedReadIsLogged") || !strings.Contains(s, "conn busy") {
		t.Fatalf("logged %q", s)
	}
}
