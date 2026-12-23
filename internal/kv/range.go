package kv

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// sqlTx is what the transactions of SQLite and PostgreSQL have in common: a transaction of database/sql,
// the first error, which fails it, and the walk of a bucket.
//
// A walk reads a page of keys and values, closes the statement, and only then calls back. A callback can
// so read and write in the same transaction: a connection to PostgreSQL runs no other statement while
// one has its rows open, and what an open statement of SQLite's sees of a change to its table is not
// defined.
type sqlTx struct {
	tx     *sql.Tx
	write  bool
	dollar bool // placeholders are $1, $2, … and not ?
	ctx    context.Context
	err    error   // first read or write that failed; later calls no-op and Update/View return it
	walks  []*walk // the Ranges whose callbacks are running, one inside the other
}

// How much a walk reads at a time: the rows of its first page (a walk is often stopped at once), four
// times as many in each later one up to a most, and the bytes at which a page ends early.
const (
	pageRows    = 16
	pageRowsMax = 1024
	pageBytes   = 1 << 20
)

// walk is a Range under way.
type walk struct {
	bucket  []byte
	reverse bool
	at      []byte // the key its callback was last called for; nil before the first
	changed bool   // a key it has yet to come to was put or deleted since its page was read
}

type entry struct{ k, v []byte }

func (t *sqlTx) fail(err error) error {
	if t.err == nil {
		t.err = err
	}
	return t.err
}

func (t *sqlTx) context() context.Context {
	if t.ctx != nil {
		return t.ctx
	}
	return context.Background()
}

// query is a statement written with ? placeholders as the backend takes it, its arguments beside it.
func (t *sqlTx) query(sql string, args ...any) (string, []any) {
	if len(args) == 0 || !t.dollar {
		return sql, args
	}
	var b strings.Builder
	n := 0
	for {
		i := strings.IndexByte(sql, '?')
		if i < 0 {
			b.WriteString(sql)
			return b.String(), args
		}
		n++
		b.WriteString(sql[:i])
		fmt.Fprintf(&b, "$%d", n)
		sql = sql[i+1:]
	}
}

// changed tells the walks that have yet to come to key that it was put or deleted.
func (t *sqlTx) changed(bucket, key []byte) {
	for _, w := range t.walks {
		if ahead := bytes.Compare(key, w.at); bytes.Equal(w.bucket, bucket) && (ahead > 0 && !w.reverse || ahead < 0 && w.reverse) {
			w.changed = true
		}
	}
}

func (t *sqlTx) Range(bucket []byte, r Range, fn func(k, v []byte) bool) {
	w := &walk{bucket: bucket, reverse: r.Reverse}
	t.walks = append(t.walks, w)
	defer func() { t.walks = t.walks[:len(t.walks)-1] }()
	for limit := pageRows; t.err == nil; limit = min(4*limit, pageRowsMax) {
		page, more := t.page(bucket, r, w.at, limit)
		w.changed = false
		for _, e := range page {
			w.at = e.k
			if !fn(e.k, e.v) || t.err != nil {
				return
			}
			if w.changed { // the rest of the page is not what the bucket holds now
				more, limit = true, pageRows/4
				break
			}
		}
		if !more {
			return
		}
	}
}

// page reads the next keys and values of a walk, at most limit of them, that come after the key after
// (nil: from the walk's start), and says whether there may be more.
func (t *sqlTx) page(bucket []byte, r Range, after []byte, limit int) (page []entry, more bool) {
	q := "SELECT k, v FROM kv WHERE bucket = ?"
	args := []any{string(bucket)}
	if len(r.Prefix) > 0 {
		q += " AND k >= ?"
		args = append(args, r.Prefix)
		if end := prefixEnd(r.Prefix); end != nil {
			q += " AND k < ?"
			args = append(args, end)
		}
	}
	switch {
	case after != nil && r.Reverse:
		q += " AND k < ?"
		args = append(args, after)
	case after != nil:
		q += " AND k > ?"
		args = append(args, after)
	case len(r.Start) > 0 && r.Reverse:
		q += " AND k < ?"
		args = append(args, r.Start)
	case len(r.Start) > 0:
		q += " AND k >= ?"
		args = append(args, r.Start)
	}
	if r.Reverse {
		q += " ORDER BY k DESC LIMIT ?"
	} else {
		q += " ORDER BY k ASC LIMIT ?"
	}
	q, args = t.query(q, append(args, limit)...)
	rows, err := t.tx.QueryContext(t.context(), q, args...)
	if err != nil {
		_ = t.fail(err)
		return nil, false
	}
	defer func() { _ = rows.Close() }()
	for size := 0; rows.Next(); {
		var e entry
		if err := rows.Scan(&e.k, &e.v); err != nil {
			_ = t.fail(err)
			return nil, false
		}
		if e.k == nil { // the empty key: nil would be none
			e.k = []byte{}
		}
		if e.v == nil {
			e.v = []byte{}
		}
		page = append(page, e)
		if size += len(e.k) + len(e.v); size >= pageBytes {
			return page, true
		}
	}
	if err := rows.Err(); err != nil {
		_ = t.fail(err)
		return nil, false
	}
	return page, len(page) == limit
}
