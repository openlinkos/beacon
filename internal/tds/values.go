package tds

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// maxVariant is the longest sql_variant: its base type, its properties and a value of 8000 bytes.
const maxVariant = 8016

// Text reads a value of the column's type as text, whatever its type: numbers as numbers, money with
// four decimal places, dates and times as SQL Server writes them (2006-01-02 15:04:05.123), text as it
// is (varchar in UTF-8 when it is, else as Latin-1), binary data as 0x and hexadecimal digits, a
// uniqueidentifier in its usual form. Nil is NULL. Keep bounds the bytes of a value kept (0: all); a
// longer one is cut, and truncated says so.
func (t *Tokens) Text(col Column, keep int) (v *string, truncated bool, err error) {
	text := func(s string) (*string, bool, error) { return &s, false, nil }
	switch col.Type {
	case 0x1f: // the type of NULL
		return nil, false, nil
	case 0x3a, 0x3d, 0x3c, 0x7a, 0x24, 0x28, 0x29, 0x2a, 0x2b, 0x6e, 0x6f: // dates, times, money, uniqueidentifier
		n := fixedLength(col.Type)
		if n < 0 {
			if n, err = t.U8(); err != nil || n == 0 {
				return nil, false, err
			}
		}
		b, err := t.Bytes(n)
		if err != nil {
			return nil, false, err
		}
		s, err := scalar(col, b)
		if err != nil {
			return nil, false, err
		}
		return text(s)
	case 0x37, 0x3f: // decimal and numeric of old
		n, err := t.U8()
		if err != nil || n == 0 {
			return nil, false, err
		}
		b, err := t.Bytes(n)
		if err != nil {
			return nil, false, err
		}
		return text(Decimal(b, col.Scale))
	case 0x2f, 0x27, 0x2d, 0x25: // char, varchar, binary and varbinary of old: a byte of length
		n, err := t.U8()
		if err != nil || n == 0xff {
			return nil, false, err
		}
		b, err := t.kept(n, keep, nil)
		if err != nil {
			return nil, false, err
		}
		return chars(col.Type, b, keep > 0 && n > keep)
	case 0x22, 0x23, 0x63: // image, text, ntext: a text pointer and a timestamp, then the value
		n, err := t.U8()
		if err != nil || n == 0 {
			return nil, false, err
		}
		if err := t.Skip(n + 8); err != nil {
			return nil, false, err
		}
		size, err := t.Length()
		if err != nil {
			return nil, false, err
		}
		b, err := t.kept(size, keep, nil)
		if err != nil {
			return nil, false, err
		}
		return chars(col.Type, b, keep > 0 && size > keep)
	case 0xf1, 0xf0, 0xa5, 0xad, 0xa7, 0xaf, 0xe7, 0xef: // xml (UTF-16), a CLR type (binary), binary and text
		b, cut, err := t.charsKept(col.PLP || col.Type == 0xf1 || col.Type == 0xf0, keep)
		if err != nil || b == nil {
			return nil, false, err
		}
		return chars(col.Type, b, cut)
	case 0x62: // sql_variant: its base type and properties, then the value
		n, err := t.Length()
		if err != nil || n == 0 {
			return nil, false, err
		}
		if n > maxVariant {
			return nil, false, protocolError("a sql_variant of %d bytes", n)
		}
		b, err := t.kept(n, 0, nil)
		if err != nil {
			return nil, false, err
		}
		s, err := variant(b)
		if err != nil {
			return nil, false, err
		}
		return text(s)
	}
	s, ok, err := t.Value(col)
	switch {
	case err != nil:
		return nil, false, err
	case !ok:
		return nil, false, protocolError("a value of TDS type 0x%02x that is not known", col.Type)
	case s == "": // a number's NULL
		return nil, false, nil
	}
	return text(s)
}

// fixedLength is the length of a value of a type of fixed length, without a byte of length before it;
// -1 for a type whose values give theirs.
func fixedLength(typ byte) int {
	switch typ {
	case 0x3a, 0x7a: // smalldatetime, smallmoney
		return 4
	case 0x3d, 0x3c: // datetime, money
		return 8
	}
	return -1
}

// chars is a character or binary value of the type as text: varchar as UTF-8 when it is, else read as
// Latin-1; nvarchar, ntext and xml from UTF-16; binary as 0x and hexadecimal digits. Cut says it is
// the start of a longer value.
func chars(typ byte, b []byte, cut bool) (*string, bool, error) {
	var s string
	switch typ {
	case 0xe7, 0xef, 0x63, 0xf1:
		s = FromUCS2(b)
	case 0xa5, 0xad, 0x2d, 0x25, 0x22, 0xf0:
		s = "0x" + strings.ToUpper(hex.EncodeToString(b))
	default:
		if utf8.Valid(b) {
			s = string(b)
		} else {
			r := make([]rune, len(b))
			for i, c := range b {
				r[i] = rune(c)
			}
			s = string(r)
		}
	}
	return &s, cut, nil
}

// scalar is a value of a type of a few bytes as text.
func scalar(col Column, b []byte) (string, error) {
	switch col.Type {
	case 0x3c, 0x7a, 0x6e: // money, smallmoney: ten-thousandths, the high half first
		var n int64
		switch len(b) {
		case 4:
			n = int64(int32(binary.LittleEndian.Uint32(b)))
		case 8:
			n = int64(binary.LittleEndian.Uint32(b))<<32 | int64(binary.LittleEndian.Uint32(b[4:]))
		default:
			return "", protocolError("money of %d bytes", len(b))
		}
		sign := ""
		if n < 0 {
			sign, n = "-", -n
		}
		return fmt.Sprintf("%s%d.%04d", sign, n/10000, n%10000), nil
	case 0x3a, 0x3d, 0x6f: // smalldatetime (days, minutes), datetime (days, 300ths of a second)
		base := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
		switch len(b) {
		case 4:
			at := base.AddDate(0, 0, int(binary.LittleEndian.Uint16(b))).Add(time.Duration(binary.LittleEndian.Uint16(b[2:])) * time.Minute)
			return at.Format("2006-01-02 15:04:05"), nil
		case 8:
			ticks := int64(binary.LittleEndian.Uint32(b[4:]))
			at := base.AddDate(0, 0, int(int32(binary.LittleEndian.Uint32(b)))).Add(time.Duration(math.Round(float64(ticks)*10/3)) * time.Millisecond)
			return at.Format("2006-01-02 15:04:05.000"), nil
		}
		return "", protocolError("a datetime of %d bytes", len(b))
	case 0x24: // uniqueidentifier: its first three parts little-endian
		if len(b) != 16 {
			return "", protocolError("a uniqueidentifier of %d bytes", len(b))
		}
		g := []byte{b[3], b[2], b[1], b[0], b[5], b[4], b[7], b[6]}
		g = append(g, b[8:]...)
		h := strings.ToUpper(hex.EncodeToString(g))
		return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
	case 0x28: // date: days since 0001-01-01, in three bytes
		if len(b) != 3 {
			return "", protocolError("a date of %d bytes", len(b))
		}
		return day(b).Format("2006-01-02"), nil
	}
	// time, datetime2, datetimeoffset: the time of day in 10^-scale seconds, then the date, then the
	// offset in minutes
	tb := timeBytes(col.Scale)
	want := tb
	switch col.Type {
	case 0x2a:
		want += 3
	case 0x2b:
		want += 5
	}
	if len(b) != want || col.Scale > 7 {
		return "", protocolError("a time of %d bytes at scale %d", len(b), col.Scale)
	}
	var units uint64
	for i := tb - 1; i >= 0; i-- {
		units = units<<8 | uint64(b[i])
	}
	clock := time.Duration(units) * time.Duration(math.Pow10(9-col.Scale))
	frac := ""
	if col.Scale > 0 {
		frac = "." + strings.Repeat("9", col.Scale)
	}
	if col.Type == 0x29 {
		return time.Time{}.Add(clock).Format("15:04:05" + strings.ReplaceAll(frac, "9", "0")), nil
	}
	at := day(b[tb:]).Add(clock)
	layout := "2006-01-02 15:04:05" + strings.ReplaceAll(frac, "9", "0")
	if col.Type == 0x2a {
		return at.Format(layout), nil
	}
	offset := int(int16(binary.LittleEndian.Uint16(b[tb+3:])))
	return at.In(time.FixedZone("", offset*60)).Format(layout + " -07:00"), nil
}

// timeBytes is how many bytes a time of the scale takes.
func timeBytes(scale int) int {
	switch {
	case scale <= 2:
		return 3
	case scale <= 4:
		return 4
	}
	return 5
}

// day is a date as days since 0001-01-01, in three bytes, little-endian.
func day(b []byte) time.Time {
	days := int(b[0]) | int(b[1])<<8 | int(b[2])<<16
	return time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days)
}

// variant is a sql_variant's value as text: its base type, the count of its properties, the properties
// and the value.
func variant(b []byte) (string, error) {
	if len(b) < 2 || 2+int(b[1]) > len(b) {
		return "", protocolError("a sql_variant of %d bytes", len(b))
	}
	col := Column{Type: b[0]}
	props, v := b[2:2+int(b[1])], b[2+int(b[1]):]
	switch col.Type {
	case 0x6a, 0x6c: // decimal, numeric: precision and scale
		if len(props) != 2 || len(v) == 0 {
			return "", protocolError("a sql_variant decimal of %d bytes", len(v))
		}
		return Decimal(v, int(props[1])), nil
	case 0x29, 0x2a, 0x2b: // time, datetime2, datetimeoffset: the scale
		if len(props) != 1 {
			return "", protocolError("a sql_variant time without its scale")
		}
		col.Scale = int(props[0])
		return scalar(col, v)
	case 0x3a, 0x3d, 0x3c, 0x7a, 0x24, 0x28:
		return scalar(col, v)
	case 0x30, 0x32, 0x34, 0x38, 0x7f, 0x3b, 0x3e:
		if len(v) != fixedSize(col.Type) {
			return "", protocolError("a sql_variant number of %d bytes", len(v))
		}
		return number(col.Type, v), nil
	}
	s, _, _ := chars(col.Type, v, false)
	return *s, nil
}

// charsKept reads a value as chars does, keeping at most keep bytes of it (0: all), the rest passed
// over; cut says some was.
func (t *Tokens) charsKept(plp bool, keep int) (b []byte, cut bool, err error) {
	if !plp {
		n, err := t.U16()
		if err != nil || n == 0xffff {
			return nil, false, err
		}
		b, err = t.kept(n, keep, nil)
		return b, keep > 0 && n > keep, err
	}
	head, err := t.Bytes(8)
	if err != nil || binary.LittleEndian.Uint64(head) == math.MaxUint64 { // NULL
		return nil, false, err
	}
	out := []byte{}
	total := 0
	for {
		n, err := t.Length()
		if err != nil || n == 0 {
			return out, keep > 0 && total > keep, err
		}
		total += n
		if out, err = t.kept(n, keep, out); err != nil {
			return nil, false, err
		}
	}
}

// kept reads n bytes onto out, keeping no more than keep bytes in out (0: all), the rest passed over.
func (t *Tokens) kept(n, keep int, out []byte) ([]byte, error) {
	room := n
	if keep > 0 {
		room = max(0, min(n, keep-len(out)))
	}
	if room > 0 {
		b, err := t.Bytes(room)
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
	if room < n {
		if err := t.Skip(n - room); err != nil {
			return nil, err
		}
	}
	if out == nil {
		out = []byte{}
	}
	return out, nil
}

// ReturnValue passes over a RETURNVALUE: a parameter's ordinal, name, status, user type, flags, type
// and value.
func (t *Tokens) ReturnValue() error {
	if err := t.Skip(2); err != nil {
		return err
	}
	if err := t.text(1); err != nil {
		return err
	}
	if err := t.Skip(1 + 4 + 2); err != nil {
		return err
	}
	col, err := t.TypeInfo()
	if err != nil {
		return err
	}
	return t.SkipValue(col)
}

// SkipValue passes over a value of the column's type.
func (t *Tokens) SkipValue(col Column) error {
	switch col.Type {
	case 0x1f:
		return nil
	case 0x30, 0x32, 0x34, 0x38, 0x7f, 0x3b, 0x3e:
		return t.Skip(fixedSize(col.Type))
	case 0x3a, 0x3d, 0x3c, 0x7a:
		return t.Skip(fixedLength(col.Type))
	case 0x26, 0x68, 0x6d, 0x6e, 0x6f, 0x24, 0x28, 0x29, 0x2a, 0x2b, 0x6a, 0x6c, 0x37, 0x3f, 0x2f, 0x27, 0x2d, 0x25:
		n, err := t.U8()
		if err != nil || n == 0xff && (col.Type == 0x2f || col.Type == 0x27 || col.Type == 0x2d || col.Type == 0x25) {
			return err
		}
		return t.Skip(n)
	case 0x22, 0x23, 0x63:
		n, err := t.U8()
		if err != nil || n == 0 {
			return err
		}
		if err := t.Skip(n + 8); err != nil {
			return err
		}
		return t.SkipLong(true)
	case 0x62:
		return t.SkipLong(true)
	}
	if !col.PLP && col.Type != 0xf1 && col.Type != 0xf0 { // xml and a CLR type come in chunks
		n, err := t.U16()
		if err != nil || n == 0xffff {
			return err
		}
		return t.Skip(n)
	}
	head, err := t.Bytes(8)
	if err != nil || binary.LittleEndian.Uint64(head) == math.MaxUint64 {
		return err
	}
	for {
		n, err := t.Length()
		if err != nil || n == 0 {
			return err
		}
		if err := t.Skip(n); err != nil {
			return err
		}
	}
}

// Row reads a ROW (or, with nbc, an NBCROW, whose bitmap of NULLs comes first) of cols: each value
// passed to f, which reads it (with Text) or passes over it (with SkipValue); null says it is NULL and
// nothing is to be read.
func (t *Tokens) Row(cols []Column, nbc bool, f func(i int, null bool) error) error {
	var bitmap []byte
	if nbc {
		var err error
		if bitmap, err = t.Bytes((len(cols) + 7) / 8); err != nil {
			return err
		}
	}
	for i := range cols {
		null := nbc && bitmap[i/8]&(1<<(i%8)) != 0
		if err := f(i, null); err != nil {
			return err
		}
	}
	return nil
}
