package sshgate

import (
	"encoding/binary"
	"testing"
)

func TestFileAttrs(t *testing.T) {
	t.Parallel()
	b := binary.BigEndian.AppendUint32(nil, 0x1|0x4|0x8)
	b = binary.BigEndian.AppendUint64(b, 1234)
	b = binary.BigEndian.AppendUint32(b, 0o040755)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, 1700000000)
	size, perm, mtime, rest := attrs(b)
	mode, typ := modeString(perm)
	if size != 1234 || mode != "drwxr-xr-x" || typ != "dir" || mtime.Unix() != 1700000000 || len(rest) != 0 {
		t.Errorf("attrs: %d %s %s %v %d", size, mode, typ, mtime, len(rest))
	}
	if mode, typ := modeString(0o100644); mode != "-rw-r--r--" || typ != "file" {
		t.Errorf("a file: %s %s", mode, typ)
	}
}
