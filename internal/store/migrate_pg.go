package store

// The move from SQLite to PostgreSQL (`beacon storage migrate --to postgres`): everything the
// SQLite database holds — the key-value space, the sequences, the event tables with their chains,
// checkpoints and signer keys — is copied across in one PostgreSQL transaction, the counts are
// checked against the source before that transaction commits, and a genesis record notes what came
// over. The SQLite file is not touched: the service that runs on SQLite keeps working until the
// configuration names the PostgreSQL DSN, and rolling back is running on the SQLite file again
// (what was written to PostgreSQL after the migration is not in it, as the plan's §10.3 says of
// the bbolt move).

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/kv"
)

// MigrateToPostgres copies the SQLite database at src.Path into the PostgreSQL database dst names,
// when the source is there and the destination holds nothing yet. It reports whether it migrated;
// a missing source database or a destination with anything in it is no error, simply nothing to do.
func MigrateToPostgres(src, dst Options) (bool, error) {
	if !src.isSQLite() {
		return false, errors.New("the source must be a SQLite database: leave storage.driver at sqlite")
	}
	if _, err := os.Stat(src.Path); errors.Is(err, os.ErrNotExist) {
		return false, nil // no SQLite database to copy
	} else if err != nil {
		return false, err
	}
	source, err := kv.OpenSQLite(kv.SQLiteOptions{Path: src.Path, JournalMode: src.JournalMode,
		Synchronous: src.Synchronous, ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer func() { _ = source.Close() }()
	reader, err := newSQLReader(source)
	if err != nil {
		return false, err
	}
	tables, err := sourceTables(source)
	if err != nil {
		return false, err
	}
	// the copy is one transaction, as long as the database is large: the statements keep their
	// timeout, the transaction as a whole gets the time a big audit log takes
	pg, err := kv.OpenPostgres(kv.PostgresOptions{DSN: dst.DSN, PoolSize: dst.PoolSize, StatementTimeout: dst.StatementTimeout,
		TxTimeout: migrateTimeout})
	if err != nil {
		return false, err
	}
	// opening the logs makes the tables and signer keys of the destination's own; the copy then puts
	// the source's keys (in event_keys) in their place, so the checkpoints that come over still verify —
	// and no checkpoint is written while the move runs (an interval nothing can reach), for the
	// first one after the move covers everything, signed with the adopted key
	migOpts := events.Options{Dialect: events.PostgreSQL, SignKey: dst.SignKey, CheckpointInterval: never, Now: time.Now}
	audit, err := events.Open(pg.Handle(), pg.WriteHandle(), "audit_events", migOpts)
	if err != nil {
		_ = pg.Close()
		return false, fmt.Errorf("%w: %w", ErrMigrating, err)
	}
	logs := []string{"secret_uses"} // nothingIn reads it, whether the source has one or not
	for _, t := range tables {
		if t.log() {
			logs = append(logs, t.name)
		}
	}
	for _, name := range logs {
		if _, err := events.Open(pg.Handle(), pg.WriteHandle(), name, migOpts); err != nil {
			_ = pg.Close()
			return false, fmt.Errorf("%w: %w", ErrMigrating, err)
		}
	}
	empty, err := nothingIn(pg)
	if err != nil {
		_ = pg.Close()
		return false, err
	}
	if !empty {
		_ = pg.Close() // migrated already, or someone else's database
		return false, nil
	}
	err = pg.UpdateBoth(func(tx kv.Tx, raw *sql.Tx) error {
		genesis, err := copyBuckets(tx, reader)
		if err != nil {
			return err
		}
		if err := copyTables(source, raw, tables); err != nil {
			return err
		}
		// the genesis record continues the chain the copy just laid down
		event := events.Event{Actor: "beacon", Via: "system", Action: "migrate", Detail: genesis}
		if err := audit.AppendTx(raw, &event); err != nil {
			return err
		}
		return checkMigratedCounts(tx, raw, reader, source, tables)
	})
	if err != nil {
		_ = pg.Close()
		return false, fmt.Errorf("%w: %w", ErrMigrating, err)
	}
	if err := pg.Close(); err != nil {
		return false, fmt.Errorf("%w: the database is in place, but closing it failed: %w", ErrMigrating, err)
	}
	return true, nil
}

// sqlReader reads a SQLite database the way the bbolt migration reads its source: every bucket the
// database holds, the vault's and those of other packages among them, with its count and sequence.
type sqlReader struct {
	db      *kv.SQLite
	buckets [][]byte
}

func newSQLReader(db *kv.SQLite) (*sqlReader, error) {
	names, err := db.Buckets(context.Background())
	if err != nil {
		return nil, err
	}
	r := &sqlReader{db: db}
	for _, name := range names {
		r.buckets = append(r.buckets, []byte(name))
	}
	return r, nil
}

func (r *sqlReader) Buckets() [][]byte { return r.buckets }

func (r *sqlReader) View(fn func(kv.ROTx) error) error {
	return r.db.View(func(tx kv.Tx) error { return fn(roTx{tx}) })
}

func (r *sqlReader) Close() error { return nil }

// roTx is a write-shaped kv.Tx read as the migration's read-only one.
type roTx struct{ tx kv.Tx }

func (t roTx) Get(bucket, key []byte) []byte                         { return t.tx.Get(bucket, key) }
func (t roTx) Range(b []byte, r kv.Range, fn func(k, v []byte) bool) { t.tx.Range(b, r, fn) }
func (t roTx) Count(bucket []byte) int                               { return t.tx.Count(bucket) }
func (t roTx) Sequence(bucket []byte) uint64                         { return t.tx.Sequence(bucket) }

// migrateTimeout bounds the migration's one transaction.
const migrateTimeout = time.Hour

// never is a checkpoint interval nothing can reach: the migration writes no checkpoint of its own.
var never = 87600 * 24 * time.Hour

// sourceTable is a table of the source beside its key-value space: a log, or what the logs share (their
// checkpoints, signer keys and the marks of pruned records).
type sourceTable struct {
	name    string
	columns []string
}

// log reports whether the table is an event log: its records are chained.
func (t sourceTable) log() bool { return slices.Contains(t.columns, "prev_hash") }

// sourceTables reads from the source itself which tables it has and their columns, so that a log added to
// the store moves without being named here.
func sourceTables(src *kv.SQLite) ([]sourceTable, error) {
	rows, err := src.Handle().QueryContext(context.Background(), `SELECT t.name, c.name
		FROM sqlite_master AS t JOIN pragma_table_info(t.name) AS c
		WHERE t.type = 'table' AND t.name NOT LIKE 'sqlite_%' AND t.name NOT IN ('kv', 'sequences')
		ORDER BY t.name, c.cid`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var tables []sourceTable
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			return nil, err
		}
		if n := len(tables); n == 0 || tables[n-1].name != table {
			tables = append(tables, sourceTable{name: table})
		}
		last := &tables[len(tables)-1]
		last.columns = append(last.columns, column)
	}
	return tables, rows.Err()
}

// copyTables takes the tables' rows as they are: the records with their chains, the checkpoints and prune
// marks with their signatures, the signer keys. The chain a copy leaves behind verifies, and anything
// appended (the genesis record above) continues from it. A table this version does not know fails the move.
func copyTables(src *kv.SQLite, raw *sql.Tx, tables []sourceTable) error {
	ctx := context.Background()
	// the keys the destination made when it opened: what comes over was signed with the source's
	if _, err := raw.ExecContext(ctx, `DELETE FROM event_keys`); err != nil {
		return err
	}
	for _, t := range tables {
		if err := copyTable(ctx, src, raw, t); err != nil {
			return fmt.Errorf("%s: %w", t.name, err)
		}
	}
	return nil
}

func copyTable(ctx context.Context, src *kv.SQLite, raw *sql.Tx, t sourceTable) error {
	cols := `"` + strings.Join(t.columns, `", "`) + `"`
	rows, err := src.Handle().QueryContext(ctx, `SELECT `+cols+` FROM "`+t.name+`"`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	ins := fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s)`, t.name, cols, repeatMarks(len(t.columns))) //nolint:gosec // the source's own names
	vals := make([]any, len(t.columns))
	scan := make([]any, len(t.columns))
	for i := range scan {
		scan[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(scan...); err != nil {
			return err
		}
		if _, err := raw.ExecContext(ctx, ins, vals...); err != nil {
			return err
		}
	}
	return rows.Err()
}

// repeatMarks writes the PostgreSQL placeholders the destination takes: $1, $2, …
func repeatMarks(n int) string {
	out := ""
	for i := 1; i <= n; i++ {
		if i > 1 {
			out += ", "
		}
		out += "$" + strconv.Itoa(i)
	}
	return out
}

// checkMigratedCounts holds the copy to what the source held, before the transaction commits: every
// bucket's count and sequence, and every table's rows (the audit's with the genesis record's one more).
func checkMigratedCounts(tx kv.Tx, raw *sql.Tx, src kv.Reader, sqlite *kv.SQLite, tables []sourceTable) error {
	if err := checkCounts(tx, raw, src, 0, 0); err != nil {
		return err
	}
	ctx := context.Background()
	for _, t := range tables {
		var want, got int64
		count := `SELECT COUNT(*) FROM "` + t.name + `"`
		if err := sqlite.Handle().QueryRowContext(ctx, count).Scan(&want); err != nil {
			return err
		}
		if err := raw.QueryRowContext(ctx, count).Scan(&got); err != nil {
			return err
		}
		if t.name == "audit_events" {
			got-- // the genesis record
		}
		if got != want {
			return fmt.Errorf("%s: copied %d of %d rows", t.name, got, want)
		}
	}
	return nil
}
