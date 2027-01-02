package hostevents

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// The systemd journal's file, read by hand: only what following new entries needs (the format is
// systemd's "Journal File Format"). A journal file is a header and then objects, each appended after the
// last and never moved. The collector remembers where the last object it read ended, and each time reads
// the objects appended since, up to the header's tail_object_offset. An entry object lists the offsets
// of its data objects, each holding one FIELD=value; it reads the entry's SYSLOG_IDENTIFIER and, for the
// programs that log logins, its MESSAGE.
//
// journald appends an object before it fills it in, through a memory map, so a reading may come upon an
// entry half written. An entry is taken only once it has a sequence number the header's
// tail_entry_seqnum has reached, a time and a boot ID, which journald writes last; until then the
// reading stops there and goes on next time. An entry that stays that way for maxStuck readings is
// passed over, so that one broken entry does not end the collection. Values journald compressed (those over 512
// bytes by default) are passed over, since the standard library has none of its three compressions; no
// login message is that long.

const (
	journalSignature = "LPKSHHRH"

	objectData  = 1
	objectEntry = 3

	incompatibleCompact = 1 << 4
	objectCompressed    = 1 | 2 | 4 // XZ, LZ4, ZSTD

	journalHeaderMin = 208 // up to tail_entry_monotonic, which every version has
	maxEntryItems    = 1024
	maxFieldBytes    = 4 << 10 // of a value read; a longer one is not a login
	maxIdentCache    = 8192
	maxStuck         = 5
)

// journal is an open journal file and the place reading has reached.
type journal struct {
	f       *os.File
	compact bool
	pos     uint64            // the offset after the last object read
	stuck   int               // readings that stopped at pos
	idents  map[uint64]string // SYSLOG_IDENTIFIER by data object; "" for an object that is neither it nor a message
}

// findJournal is the system journal's current file: system.journal under a machine's directory in one
// of dirs, the most recently written when there are several.
func findJournal(dirs []string) (string, error) {
	best, at := "", time.Time{}
	for _, d := range dirs {
		files, _ := filepath.Glob(filepath.Join(d, "*", "system.journal"))
		for _, f := range files {
			if st, err := os.Stat(f); err == nil && (best == "" || st.ModTime().After(at)) {
				best, at = f, st.ModTime()
			}
		}
	}
	if best == "" {
		return "", errors.New("no system.journal")
	}
	return best, nil
}

// openJournal opens a journal file to read the entries appended from now on or, with fromStart, all of
// them.
func openJournal(path string, fromStart bool) (*journal, error) {
	f, err := os.Open(path) //nolint:gosec // the system's journal
	if err != nil {
		return nil, err
	}
	j := &journal{f: f, idents: map[uint64]string{}}
	h, err := j.header()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	j.compact = h.incompatible&incompatibleCompact != 0
	j.pos = h.headerSize
	if !fromStart && h.tailObject >= h.headerSize {
		_, size, err := j.object(h.tailObject)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		j.pos = align8(h.tailObject + size)
	}
	return j, nil
}

func (j *journal) close() { _ = j.f.Close() }

// current reports whether the file is still the one at path: journald renames a full file and starts another.
func (j *journal) current(path string) bool {
	now, err := os.Stat(path)
	if err != nil {
		return true // gone for a moment: keep to the open one
	}
	cur, err := j.f.Stat()
	return err != nil || os.SameFile(now, cur)
}

type journalHeader struct {
	incompatible uint32
	headerSize   uint64
	tailObject   uint64
	tailEntrySeq uint64
}

func (j *journal) header() (journalHeader, error) {
	var b [journalHeaderMin]byte
	if _, err := j.f.ReadAt(b[:], 0); err != nil {
		return journalHeader{}, fmt.Errorf("journal header: %w", err)
	}
	if string(b[:8]) != journalSignature {
		return journalHeader{}, errors.New("not a journal file")
	}
	h := journalHeader{incompatible: binary.LittleEndian.Uint32(b[12:]), headerSize: binary.LittleEndian.Uint64(b[88:]),
		tailObject: binary.LittleEndian.Uint64(b[136:]), tailEntrySeq: binary.LittleEndian.Uint64(b[160:])}
	if h.headerSize < journalHeaderMin {
		return journalHeader{}, errors.New("journal header too short")
	}
	return h, nil
}

func align8(n uint64) uint64 { return (n + 7) &^ 7 }

// object reads the header of the object at off: its type with its flags in the high byte, and its size.
func (j *journal) object(off uint64) (kind uint16, size uint64, err error) {
	var b [16]byte
	if _, err = j.f.ReadAt(b[:], int64(off)); err != nil {
		return 0, 0, err
	}
	size = binary.LittleEndian.Uint64(b[8:])
	if size < 16 {
		return 0, 0, errors.New("journal object not yet written")
	}
	return uint16(b[0]) | uint16(b[1])<<8, size, nil
}

// read hands each new entry's program and message to entry, when it has both. An object journald is
// still writing ends the reading for now, without an error; it goes on from there next time.
func (j *journal) read(entry func(ident, msg string, at time.Time)) error {
	h, err := j.header()
	if err != nil {
		return err
	}
	for j.pos <= h.tailObject {
		kind, size, err := j.object(j.pos)
		if err != nil {
			return nil //nolint:nilerr // not yet written: next time
		}
		if kind&0xff == objectEntry {
			done, err := j.entry(j.pos, size, h.tailEntrySeq, entry)
			if (err != nil || !done) && j.stuck < maxStuck {
				j.stuck++
				return nil
			}
		}
		j.pos, j.stuck = align8(j.pos+size), 0
	}
	return nil
}

// entry reads the entry object at off; it reports false when journald has not finished it.
func (j *journal) entry(off, size, tailSeq uint64, entry func(ident, msg string, at time.Time)) (bool, error) {
	var head [64]byte
	if size < 64 {
		return true, nil
	}
	if _, err := j.f.ReadAt(head[:], int64(off)); err != nil {
		return false, err
	}
	seq, realtime := binary.LittleEndian.Uint64(head[16:]), binary.LittleEndian.Uint64(head[24:])
	if seq == 0 || seq > tailSeq || realtime == 0 || [16]byte(head[40:56]) == [16]byte{} {
		return false, nil
	}
	item := uint64(16)
	if j.compact {
		item = 4
	}
	n := (size - 64) / item
	if n > maxEntryItems {
		return true, nil
	}
	items := make([]byte, n*item)
	if _, err := j.f.ReadAt(items, int64(off+64)); err != nil {
		return false, err
	}
	ident, msg := "", ""
	for i := uint64(0); i < n; i++ {
		var at uint64
		if j.compact {
			at = uint64(binary.LittleEndian.Uint32(items[i*4:]))
		} else {
			at = binary.LittleEndian.Uint64(items[i*16:])
		}
		if known, ok := j.idents[at]; ok {
			if known != "" {
				ident = known
			}
			continue
		}
		field, value, ok := j.data(at)
		switch {
		case !ok:
		case field == "SYSLOG_IDENTIFIER":
			ident = value
			j.remember(at, value)
		case field == "MESSAGE":
			msg = value
		default:
			j.remember(at, "")
		}
	}
	if ident != "" && msg != "" {
		entry(ident, msg, time.UnixMicro(int64(realtime)))
	}
	return true, nil
}

func (j *journal) remember(at uint64, ident string) {
	if len(j.idents) >= maxIdentCache {
		clear(j.idents)
	}
	j.idents[at] = ident
}

// data reads the data object at off: its field's name and value. It reports false for an object that
// is compressed, too long or not a data object.
func (j *journal) data(off uint64) (field, value string, ok bool) {
	kind, size, err := j.object(off)
	payload := uint64(64)
	if j.compact {
		payload = 72
	}
	if err != nil || kind&0xff != objectData || kind>>8&objectCompressed != 0 || size <= payload {
		return "", "", false
	}
	n := size - payload
	if n > maxFieldBytes {
		return "", "", false
	}
	b := make([]byte, n)
	if _, err := j.f.ReadAt(b, int64(off+payload)); err != nil {
		return "", "", false
	}
	name, val, found := bytes.Cut(b, []byte{'='})
	if !found {
		return "", "", false
	}
	return string(name), string(val), true
}
