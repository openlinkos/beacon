package kv

import (
	"bytes"
	"errors"
	"maps"
	"slices"
)

// Changes are puts and deletes that are not in the database: by bucket and key, nil for a deleted one.
type Changes map[string]map[string][]byte

// Size is roughly how much memory the changes take.
func (c Changes) Size() (n int) {
	for _, keys := range c {
		for k, v := range keys {
			n += len(k) + len(v) + 64
		}
	}
	return n
}

// Clone copies the changes, whose keys and values nobody writes to.
func (c Changes) Clone() Changes {
	out := make(Changes, len(c))
	for b, keys := range c {
		out[b] = maps.Clone(keys)
	}
	return out
}

// Write makes the changes in a transaction.
func (c Changes) Write(tx Tx) error {
	for b, keys := range c {
		for k, v := range keys {
			var err error
			if v == nil {
				err = tx.Delete([]byte(b), []byte(k))
			} else {
				err = tx.Put([]byte(b), []byte(k), v)
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Over reads tx as if the changes were made in it. What is written goes into the changes and not to tx;
// sequences and CompareAndSwap, which cannot do without the database, are refused.
func (c Changes) Over(tx Tx) Tx { return &changedTx{Tx: tx, c: c} }

type changedTx struct {
	Tx
	c      Changes
	writes int // how many changes were made, for a Range whose callback makes one
}

var errNotInMemory = errors.New("not without the database")

func (t *changedTx) Get(bucket, key []byte) []byte {
	if v, ok := t.c[string(bucket)][string(key)]; ok {
		return bytes.Clone(v)
	}
	return t.Tx.Get(bucket, key)
}

func (t *changedTx) set(bucket, key, value []byte) error {
	keys := t.c[string(bucket)]
	if keys == nil {
		keys = map[string][]byte{}
		t.c[string(bucket)] = keys
	}
	keys[string(key)] = value
	t.writes++
	return nil
}

func (t *changedTx) Put(bucket, key, value []byte) error {
	return t.set(bucket, key, append([]byte{}, value...))
}

func (t *changedTx) Delete(bucket, key []byte) error { return t.set(bucket, key, nil) }

func (t *changedTx) NextSequence([]byte) (uint64, error)    { return 0, errNotInMemory }
func (t *changedTx) SetSequence([]byte, uint64) error       { return errNotInMemory }
func (t *changedTx) CompareAndSwap(_, _, _, _ []byte) error { return errNotInMemory }

func (t *changedTx) Count(bucket []byte) (n int) {
	t.Range(bucket, Range{}, func(_, _ []byte) bool { n++; return true })
	return n
}

// Range walks the database and the changes together, in the order of their keys.
func (t *changedTx) Range(bucket []byte, r Range, fn func(k, v []byte) bool) {
	var at []byte     // the key fn was last called for; nil before the first
	var keys []string // the changed keys the walk has yet to come to, in its order
	writes := -1      // when keys was read
	read := func() {
		if writes == t.writes {
			return
		}
		keys, writes = keys[:0], t.writes
		for k := range t.c[string(bucket)] {
			key := []byte(k)
			start, on := bytes.Compare(key, r.Start), bytes.Compare(key, at)
			if bytes.HasPrefix(key, r.Prefix) &&
				(len(r.Start) == 0 || start >= 0 && !r.Reverse || start < 0 && r.Reverse) &&
				(at == nil || on > 0 && !r.Reverse || on < 0 && r.Reverse) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		if r.Reverse {
			slices.Reverse(keys)
		}
	}
	stopped := false
	visit := func(k, v []byte) bool {
		at = k
		stopped = !fn(k, v)
		return !stopped
	}
	// the changed keys that come before one of the database's, or with nil all that are left
	before := func(k []byte) bool {
		for read(); len(keys) > 0; read() {
			if to := bytes.Compare([]byte(keys[0]), k); k != nil && (to >= 0 && !r.Reverse || to <= 0 && r.Reverse) {
				return true
			}
			next := keys[0]
			keys = keys[1:]
			if v := t.c[string(bucket)][next]; v != nil && !visit([]byte(next), bytes.Clone(v)) {
				return false
			}
		}
		return true
	}
	t.Tx.Range(bucket, r, func(k, v []byte) bool {
		if !before(k) {
			return false
		}
		if v, ok := t.c[string(bucket)][string(k)]; ok {
			keys = keys[1:] // the changed key is the next one: before stopped at it
			return v == nil || visit(k, bytes.Clone(v))
		}
		return visit(k, v)
	})
	if !stopped {
		before(nil)
	}
}
