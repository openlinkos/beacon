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
	c Changes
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
	changed := t.c[string(bucket)]
	var keys []string
	for k := range changed {
		at := bytes.Compare([]byte(k), r.Start)
		if bytes.HasPrefix([]byte(k), r.Prefix) && (len(r.Start) == 0 || at >= 0 && !r.Reverse || at < 0 && r.Reverse) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	if r.Reverse {
		slices.Reverse(keys)
	}
	stopped := false
	// the changed keys that come before one of the database's, or with nil all that are left
	before := func(k []byte) bool {
		for len(keys) > 0 {
			if at := bytes.Compare([]byte(keys[0]), k); k != nil && (at >= 0 && !r.Reverse || at <= 0 && r.Reverse) {
				return true
			}
			next := keys[0]
			keys = keys[1:]
			if v := changed[next]; v != nil && !fn([]byte(next), bytes.Clone(v)) {
				stopped = true
				return false
			}
		}
		return true
	}
	t.Tx.Range(bucket, r, func(k, v []byte) bool {
		if !before(k) {
			return false
		}
		if _, ok := changed[string(k)]; ok {
			if keys = keys[1:]; changed[string(k)] == nil { // the changed key is the next one: before stopped at it
				return true
			}
			v = bytes.Clone(changed[string(k)])
		}
		stopped = !fn(k, v)
		return !stopped
	})
	if !stopped {
		before(nil)
	}
}
