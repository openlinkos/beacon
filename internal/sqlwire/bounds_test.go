package sqlwire

import (
	"bufio"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/mysqlwire"
)

// A row's values take room in a Result whatever they hold: rows of many NULLs count against its limit as
// others do.
func TestResultKeepsNullsBounded(t *testing.T) {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	r, used := Result{}, 0
	for range 10_000 {
		r.keep(Limits{Rows: 10_000, Bytes: 1 << 20}, &used, make([][]byte, 1600)) // PostgreSQL's widest table
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if kept := int64(after.HeapAlloc) - int64(before.HeapAlloc); kept > 2<<20 || !r.Truncated || len(r.Rows) == 0 {
		t.Errorf("%d rows of NULLs kept in %d KiB, truncated %t", len(r.Rows), kept>>10, r.Truncated)
	}
	runtime.KeepAlive(r)
}

// What a server says of itself while a connection is signed in on is bounded.
func TestPostgresParametersBounded(t *testing.T) {
	c := &Conn{}
	n := 0
	for c.addParam(strings.Repeat("n", 100)+string(rune('a'+n%26)), strings.Repeat("v", 1000)) {
		if n++; n > 10_000 {
			t.Fatal("10,000 parameters kept")
		}
	}
	for range 100 {
		c.setParam("another", strings.Repeat("v", 1<<20))
		c.setParam(c.params[0][0], strings.Repeat("v", 1<<20))
	}
	size := 0
	for _, p := range c.params {
		size += len(p[0]) + len(p[1])
	}
	if n < 500 || size > maxNames+2<<10 {
		t.Errorf("%d parameters kept, %d bytes", n, size)
	}
}

// A MySQL result's columns are bounded together, not only one by one.
func TestMySQLColumnNamesBounded(t *testing.T) {
	r, w := io.Pipe()
	defer func() { _ = r.Close() }()
	name := strings.Repeat("n", 60_000)
	col := append([]byte{3, 'd', 'e', 'f', 0, 0, 0, 0xfc, byte(len(name) & 0xff), byte(len(name) >> 8)}, name...)
	col = append(col, 0, 0x0c, 0x3f, 0, 1, 0, 0, 0, 8, 0x81, 0, 0, 0, 0)
	go func() {
		seq := byte(0)
		for range 300 {
			if _, err := w.Write(mysqlwire.Packets(&seq, col)); err != nil {
				return
			}
		}
		_ = w.Close()
	}()
	c := &Conn{engine: MySQL, rd: bufio.NewReader(r)}
	var res Result
	if _, err := c.myResultSet([]byte{0xfd, 0x60, 0xea, 0}, &res, Limits{}.orDefaults()); !errors.Is(err, ErrProtocol) || len(res.Columns) > maxNames/len(name)+1 {
		t.Errorf("%d columns read: %v", len(res.Columns), err)
	}
}
