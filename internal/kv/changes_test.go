package kv

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"testing"
)

// TestChangesReadAsWritten: a transaction read with changes over it answers what the database does once
// they are written, whatever is asked.
func TestChangesReadAsWritten(t *testing.T) {
	db, err := OpenSQLite(SQLiteOptions{Path: filepath.Join(t.TempDir(), "s.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	b, rnd := []byte("b"), rand.New(rand.NewPCG(1, 2))
	key := func() []byte { return []byte(fmt.Sprintf("%c%02d", 'a'+rune(rnd.IntN(3)), rnd.IntN(20))) }
	change := func(tx Tx, round int) error {
		for i := range 12 {
			if rnd.IntN(3) == 0 {
				if err := tx.Delete(b, key()); err != nil {
					return err
				}
			} else if err := tx.Put(b, key(), fmt.Appendf(nil, "%d.%d", round, i)); err != nil {
				return err
			}
		}
		return nil
	}
	ask := func(tx Tx) (out []string) {
		out = append(out, fmt.Sprint(tx.Count(b)))
		for _, prefix := range []string{"", "b"} {
			for _, start := range []string{"", "b", "b05", "b055", "z"} {
				for _, reverse := range []bool{false, true} {
					for _, limit := range []int{3, 1000} {
						line := fmt.Sprint(prefix, start, reverse, limit)
						n := 0
						tx.Range(b, Range{Prefix: []byte(prefix), Start: []byte(start), Reverse: reverse}, func(k, v []byte) bool {
							line += fmt.Sprintf(" %s=%s", k, v)
							n++
							return n < limit
						})
						out = append(out, line)
					}
				}
			}
		}
		for i := range 20 {
			out = append(out, string(tx.Get(b, fmt.Appendf(nil, "b%02d", i))))
		}
		return out
	}
	for round := range 40 {
		if err := db.Update(func(tx Tx) error { return change(tx, round) }); err != nil {
			t.Fatal(err)
		}
		changes := Changes{}
		var over, written []string
		if err := db.View(func(tx Tx) error {
			o := changes.Over(tx)
			if err := change(o, 100+round); err != nil {
				return err
			}
			over = ask(o)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.Update(changes.Write); err != nil {
			t.Fatal(err)
		}
		if err := db.View(func(tx Tx) error { written = ask(tx); return nil }); err != nil {
			t.Fatal(err)
		}
		for i := range written {
			if over[i] != written[i] {
				t.Fatalf("round %d:\n over %q\nwritten %q", round, over[i], written[i])
			}
		}
	}
}
