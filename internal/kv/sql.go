package kv

import (
	"context"
	"database/sql"
	"slices"
)

// SQL is what a SQL backend gives the rest of the store: the key-value space (DB), the handles the
// event tables live beside, the migration's combined transaction, and what the command line's checks
// ask of the database itself. SQLite and PostgreSQL both satisfy it; which one a deployment runs is
// the storage.driver configuration, and nothing above this interface knows the difference.
type SQL interface {
	DB
	// Handle is the read pool, for what lives beside the key-value space (the event tables); a
	// query on it sees the committed state, not what an open Update holds.
	Handle() *sql.DB
	// WriteHandle is the write pool, whose single connection serialises the writes; a transaction
	// on it can span the key-value space and the event tables at once.
	WriteHandle() *sql.DB
	// UpdateBoth runs fn in one write transaction, giving it the key-value space and the
	// database/sql transaction under it, for what spans the two (a migration copies buckets and
	// writes the event tables' records together).
	UpdateBoth(fn func(tx Tx, raw *sql.Tx) error) error
	// EmptyLog takes what was deleted out of the database's write-ahead log too, after a retention run,
	// and reports whether it could; when not, a later call does. PostgreSQL's log is its server's.
	EmptyLog(ctx context.Context) (bool, error)
	// Health is the backend's own check of the whole database: "ok", or the findings. SQLite runs
	// its integrity check; PostgreSQL reads every table the store keeps.
	Health() (string, error)
	// Buckets names every bucket that holds a key or has a sequence, whichever package keeps it, in order.
	Buckets(ctx context.Context) ([]string, error)
	// Where names the database for the command line, without any secret the DSN carries.
	Where() string
}

// bucketNames answers Buckets for both backends.
func bucketNames(ctx context.Context, db *sql.DB) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT bucket FROM kv UNION SELECT bucket FROM sequences")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	slices.Sort(names) // a PostgreSQL database's collation would order them its own way
	return names, rows.Err()
}
