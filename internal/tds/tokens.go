package tds

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Tokens.
const (
	TokenColMetadata  = 0x81
	TokenTabName      = 0xa4
	TokenColInfo      = 0xa5
	TokenOrder        = 0xa9
	TokenError        = 0xaa
	TokenInfo         = 0xab
	TokenReturnValue  = 0xac
	TokenLoginAck     = 0xad
	TokenFeatureAck   = 0xae
	TokenRow          = 0xd1
	TokenNBCRow       = 0xd2
	TokenEnvChange    = 0xe3
	TokenSessionState = 0xe4
	TokenSSPI         = 0xed
	TokenFedAuthInfo  = 0xee
	TokenDone         = 0xfd
	TokenDoneProc     = 0xfe
	TokenDoneInProc   = 0xff
	TokenReturnStatus = 0x79
)

// DONE's status bits.
const (
	DoneMore  = 0x01
	DoneError = 0x02
	DoneCount = 0x10
	DoneAttn  = 0x20
)

// Tokens reads the tokens of a server's answer, little-endian as TDS has them, from a message. Limit
// bounds a four-byte length a token gives of what follows (0: 2 GiB), past which the answer is not TDS.
type Tokens struct {
	m     *Message
	Limit int
}

// NewTokens reads the tokens of message m.
func NewTokens(m *Message) *Tokens { return &Tokens{m: m} }

// TokensOf reads the tokens of a message's payload, read already: a message of one packet, the last,
// whose header is passed.
func TokensOf(payload []byte) *Tokens {
	return &Tokens{m: &Message{r: bytes.NewReader(payload), left: len(payload), last: true, Packets: 1}}
}

// Kind reads a token's type: -1 at the message's end.
func (t *Tokens) Kind() (int, error) {
	var b [1]byte
	if _, err := io.ReadFull(t.m, b[:]); err != nil {
		if errors.Is(err, io.EOF) && t.m.Ended() {
			return -1, nil
		}
		return 0, err
	}
	return int(b[0]), nil
}

// Bytes reads n bytes.
func (t *Tokens) Bytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(t.m, b); err != nil {
		if t.m.Ended() {
			return nil, protocolError("a TDS answer that ends inside a token")
		}
		return nil, err
	}
	return b, nil
}

// U8 reads a byte.
//
//go:noinline // as Bytes, read in many places of the probe: kept out of line
func (t *Tokens) U8() (int, error) {
	b, err := t.Bytes(1)
	if err != nil {
		return 0, err
	}
	return int(b[0]), nil
}

// U16 reads two bytes.
//
//go:noinline // as Bytes, read in many places of the probe: kept out of line
func (t *Tokens) U16() (int, error) {
	b, err := t.Bytes(2)
	if err != nil {
		return 0, err
	}
	return int(binary.LittleEndian.Uint16(b)), nil
}

// Length reads a four-byte length of what follows, which cannot be longer than t.Limit.
//
//go:noinline // as U8 and U16
func (t *Tokens) Length() (int, error) {
	b, err := t.Bytes(4)
	if err != nil {
		return 0, err
	}
	n := binary.LittleEndian.Uint32(b)
	limit := t.Limit
	if limit <= 0 {
		limit = math.MaxInt32
	}
	if int64(n) > int64(limit) {
		return 0, protocolError("a TDS length of %d bytes", n)
	}
	return int(n), nil
}

// Skip passes over n bytes.
func (t *Tokens) Skip(n int) error {
	k, err := io.CopyN(io.Discard, t.m, int64(n))
	if k < int64(n) {
		if t.m.Ended() || err == nil || errors.Is(err, io.EOF) {
			return protocolError("a TDS answer that ends inside a token")
		}
		return err
	}
	return nil
}

// SkipLong passes over what a two-byte (or with long, four-byte) length says.
func (t *Tokens) SkipLong(long bool) error {
	var n int
	var err error
	if long {
		n, err = t.Length()
	} else {
		n, err = t.U16()
	}
	if err != nil {
		return err
	}
	return t.Skip(n)
}

// SkipToken passes over a token of a kind whose content no caller needs: ORDER, TABNAME, COLINFO, SSPI,
// SESSIONSTATE, FEDAUTHINFO, FEATUREEXTACK and RETURNSTATUS. False for another kind, nothing read.
func (t *Tokens) SkipToken(kind int) (bool, error) {
	switch kind {
	case TokenOrder, TokenTabName, TokenColInfo, TokenSSPI:
		return true, t.SkipLong(false)
	case TokenSessionState, TokenFedAuthInfo:
		return true, t.SkipLong(true)
	case TokenFeatureAck:
		for {
			id, err := t.U8()
			if err != nil || id == 0xff {
				return true, err
			}
			if err := t.SkipLong(true); err != nil {
				return true, err
			}
		}
	case TokenReturnStatus:
		return true, t.Skip(4)
	}
	return false, nil
}

// Done reads a DONE, DONEPROC or DONEINPROC: its status and its row count.
func (t *Tokens) Done() (status uint16, count uint64, err error) {
	b, err := t.Bytes(12)
	if err != nil {
		return 0, 0, err
	}
	return binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint64(b[4:]), nil
}

// ServerError is what an ERROR or INFO token says.
type ServerError struct {
	Number  int32
	State   byte
	Class   byte // its severity: above 10, an error
	Message string
}

// Message reads an ERROR or INFO token.
func (t *Tokens) Message() (ServerError, error) {
	n, err := t.U16()
	if err != nil {
		return ServerError{}, err
	}
	b, err := t.Bytes(n)
	if err != nil {
		return ServerError{}, err
	}
	return ParseMessage(b)
}

// ParseMessage reads an ERROR or INFO token's body: its number, state, class and message.
func ParseMessage(b []byte) (ServerError, error) {
	if len(b) < 8 {
		return ServerError{}, protocolError("an ERROR token of %d bytes", len(b))
	}
	e := ServerError{Number: int32(binary.LittleEndian.Uint32(b)), State: b[4], Class: b[5]}
	if n := int(binary.LittleEndian.Uint16(b[6:])); 8+2*n <= len(b) {
		e.Message = FromUCS2(b[8 : 8+2*n])
	}
	return e, nil
}

// EnvChange reads an ENVCHANGE: its type and, for one whose new value is text (the database, the
// language, the character set, the packet size), that value.
func (t *Tokens) EnvChange() (typ byte, value string, err error) {
	n, err := t.U16()
	if err != nil {
		return 0, "", err
	}
	b, err := t.Bytes(n)
	if err != nil || len(b) < 2 {
		return 0, "", err
	}
	if b[0] >= 1 && b[0] <= 6 && 2+2*int(b[1]) <= len(b) {
		value = FromUCS2(b[2 : 2+2*int(b[1])])
	}
	return b[0], value, nil
}

// LoginAck reads a LOGINACK: the server's name and version (Microsoft SQL Server 16.0.4135).
func (t *Tokens) LoginAck() (string, error) {
	n, err := t.U16()
	if err != nil {
		return "", err
	}
	b, err := t.Bytes(n)
	if err != nil {
		return "", err
	}
	if len(b) < 6 || 6+2*int(b[5])+4 > len(b) {
		return "", nil
	}
	// SQL Server pads its name with NULs ("Microsoft SQL Server\x00\x00")
	name, v := strings.TrimRight(FromUCS2(b[6:6+2*int(b[5])]), "\x00"), b[6+2*int(b[5]):]
	return strings.TrimSpace(name + " " + strconv.Itoa(int(v[0])) + "." + strconv.Itoa(int(v[1])) + "." +
		strconv.Itoa(int(binary.BigEndian.Uint16(v[2:])))), nil
}

// ---- columns and values

// Column is a column of a result: its name and its type as TYPE_INFO gives it.
type Column struct {
	Name      string
	Type      byte
	Size      int  // the length TYPE_INFO gives, for the types that give one
	Precision int  // for decimal and numeric
	Scale     int  // for decimal and numeric (decimal places), time, datetime2 and datetimeoffset
	PLP       bool // its values come in chunks (varchar(max) and the like)
}

// Columns reads COLMETADATA: every column, its type and its name. None (0xffff) is nil.
func (t *Tokens) Columns() ([]Column, error) {
	n, err := t.U16()
	if err != nil || n == 0xffff || n == 0 {
		return nil, err
	}
	cols := make([]Column, n)
	for i := range cols {
		if err := t.Skip(6); err != nil { // the user type and the flags
			return nil, err
		}
		col, err := t.TypeInfo()
		if err != nil {
			return nil, err
		}
		if col.Type == 0x22 || col.Type == 0x23 || col.Type == 0x63 { // image, text and ntext name their table
			parts, err := t.U8()
			if err != nil {
				return nil, err
			}
			for range parts {
				if err := t.text(2); err != nil {
					return nil, err
				}
			}
		}
		k, err := t.U8()
		if err != nil {
			return nil, err
		}
		name, err := t.Bytes(2 * k)
		if err != nil {
			return nil, err
		}
		col.Name = FromUCS2(name)
		cols[i] = col
	}
	return cols, nil
}

// text passes over text whose length, in characters, is given in one or two bytes.
func (t *Tokens) text(lengthBytes int) error {
	n, err := t.U8()
	if lengthBytes == 2 {
		n, err = t.U16()
	}
	if err != nil {
		return err
	}
	return t.Skip(2 * n)
}

// texts passes over texts in turn, with lengths of so many bytes.
func (t *Tokens) texts(lengthBytes ...int) error {
	for _, n := range lengthBytes {
		if err := t.text(n); err != nil {
			return err
		}
	}
	return nil
}

// TypeInfo reads a TYPE_INFO.
func (t *Tokens) TypeInfo() (Column, error) {
	typ, err := t.U8()
	if err != nil {
		return Column{}, err
	}
	return t.TypeInfoOf(byte(typ))
}

// TypeInfoOf reads the rest of a TYPE_INFO whose type has been read.
func (t *Tokens) TypeInfoOf(typ byte) (col Column, err error) {
	col.Type = typ
	switch typ {
	case 0x1f, 0x30, 0x32, 0x34, 0x38, 0x7f, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x7a, 0x28:
		// of a fixed length, and date
	case 0x24, 0x26, 0x68, 0x6d, 0x6e, 0x6f, 0x2f, 0x27, 0x2d, 0x25: // a byte of length
		col.Size, err = t.U8()
	case 0x6a, 0x6c, 0x37, 0x3f: // decimal and numeric: length, precision, scale
		var b []byte
		if b, err = t.Bytes(3); err == nil {
			col.Size, col.Precision, col.Scale = int(b[0]), int(b[1]), int(b[2])
		}
	case 0x29, 0x2a, 0x2b: // time, datetime2, datetimeoffset: the scale
		col.Scale, err = t.U8()
	case 0xa5, 0xad, 0xa7, 0xaf, 0xe7, 0xef: // varbinary, binary, varchar, char, nvarchar, nchar
		if col.Size, err = t.U16(); err == nil {
			col.PLP = col.Size == 0xffff
			if typ != 0xa5 && typ != 0xad {
				err = t.Skip(5) // the collation
			}
		}
	case 0x23, 0x63: // text, ntext: length and collation
		err = t.Skip(9)
	case 0x22, 0x62: // image, sql_variant: length
		err = t.Skip(4)
	case 0xf1: // xml: an optional schema
		var present int
		if present, err = t.U8(); err == nil && present == 1 {
			err = t.texts(1, 1, 2)
		}
		col.PLP = true
	case 0xf0: // a CLR type: its length and names
		if err = t.Skip(2); err == nil {
			err = t.texts(1, 1, 1, 2)
		}
		col.PLP = true
	default:
		return col, protocolError("a column of TDS type 0x%02x that is not known", typ)
	}
	return col, err
}

// Value reads a value of the column's type as text, for the numbers and the text it reads (ok false
// for another type: Text reads every type). A NULL is empty.
func (t *Tokens) Value(col Column) (v string, ok bool, err error) {
	switch col.Type {
	case 0x30, 0x32, 0x34, 0x38, 0x7f, 0x3b, 0x3e: // tinyint, bit, smallint, int, bigint, real, float
		b, err := t.Bytes(fixedSize(col.Type))
		if err != nil {
			return "", false, err
		}
		return number(col.Type, b), true, nil
	case 0x26, 0x68, 0x6d: // intn, bitn, floatn: a byte of length, then the fixed type's value
		n, err := t.U8()
		if err != nil || n == 0 {
			return "", err == nil, err
		}
		typ := nullable(col.Type, n)
		if typ == 0 {
			return "", false, protocolError("a value of %d bytes for TDS type 0x%02x", n, col.Type)
		}
		b, err := t.Bytes(n)
		if err != nil {
			return "", false, err
		}
		return number(typ, b), true, nil
	case 0x6a, 0x6c: // decimal, numeric
		n, err := t.U8()
		if err != nil || n == 0 {
			return "", err == nil, err
		}
		b, err := t.Bytes(n)
		if err != nil {
			return "", false, err
		}
		return Decimal(b, col.Scale), true, nil
	case 0xa7, 0xaf, 0xe7, 0xef: // varchar, char, nvarchar, nchar
		b, err := t.chars(col.PLP)
		if err != nil {
			return "", false, err
		}
		if col.Type == 0xe7 || col.Type == 0xef {
			return FromUCS2(b), true, nil
		}
		return string(b), true, nil
	}
	return "", false, nil
}

// chars reads a value of two bytes of length (0xffff for NULL, which is nil), or with plp in chunks.
func (t *Tokens) chars(plp bool) ([]byte, error) {
	if !plp {
		n, err := t.U16()
		if err != nil || n == 0xffff {
			return nil, err
		}
		return t.Bytes(n)
	}
	head, err := t.Bytes(8)
	if err != nil || binary.LittleEndian.Uint64(head) == math.MaxUint64 { // NULL
		return nil, err
	}
	out := []byte{}
	for {
		n, err := t.Length()
		if err != nil || n == 0 {
			return out, err
		}
		b, err := t.Bytes(n)
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
	}
}

// fixedSize is the length of a fixed-length number.
func fixedSize(typ byte) int {
	switch typ {
	case 0x30, 0x32:
		return 1
	case 0x34:
		return 2
	case 0x38, 0x3b:
		return 4
	}
	return 8
}

// nullable is the fixed-length type of an intn, bitn or floatn value of n bytes; 0 for none.
func nullable(typ byte, n int) byte {
	switch {
	case typ == 0x26 && n == 1:
		return 0x30
	case typ == 0x26 && n == 2:
		return 0x34
	case typ == 0x26 && n == 4:
		return 0x38
	case typ == 0x26 && n == 8:
		return 0x7f
	case typ == 0x68 && n == 1:
		return 0x32
	case typ == 0x6d && n == 4:
		return 0x3b
	case typ == 0x6d && n == 8:
		return 0x3e
	}
	return 0
}

// number is a fixed-length number of the type as text.
func number(typ byte, b []byte) string {
	switch typ {
	case 0x30, 0x32:
		return strconv.Itoa(int(b[0]))
	case 0x34:
		return strconv.Itoa(int(int16(binary.LittleEndian.Uint16(b))))
	case 0x38:
		return strconv.Itoa(int(int32(binary.LittleEndian.Uint32(b))))
	case 0x7f:
		return strconv.FormatInt(int64(binary.LittleEndian.Uint64(b)), 10)
	case 0x3b:
		return strconv.FormatFloat(float64(math.Float32frombits(binary.LittleEndian.Uint32(b))), 'g', -1, 32)
	}
	return strconv.FormatFloat(math.Float64frombits(binary.LittleEndian.Uint64(b)), 'g', -1, 64)
}

// Decimal is a decimal's value as text: a sign byte (1 for positive), then the digits as a little-endian
// integer, scale of them after the point.
func Decimal(b []byte, scale int) string {
	mag := slices.Clone(b[1:])
	slices.Reverse(mag)
	s := new(big.Int).SetBytes(mag).String()
	if scale > 0 {
		if len(s) <= scale {
			s = strings.Repeat("0", scale+1-len(s)) + s
		}
		s = s[:len(s)-scale] + "." + s[len(s)-scale:]
	}
	if b[0] == 0 {
		s = "-" + s
	}
	return s
}

// TypeName names a type: int, nvarchar, datetime2, … (intn, floatn, moneyn and datetimen by the name
// of their usual length).
func TypeName(typ byte) string {
	// | and each type's byte, then its name
	const names = "|\x1fnull|\x30tinyint|\x32bit|\x34smallint|\x38int|\x7fbigint|\x3breal|\x3efloat|\x3asmalldatetime" +
		"|\x3ddatetime|\x3cmoney|\x7asmallmoney|\x68bit|\x24uniqueidentifier|\x28date|\x29time|\x2adatetime2" +
		"|\x2bdatetimeoffset|\x6adecimal|\x37decimal|\x6cnumeric|\x3fnumeric|\xa7varchar|\x27varchar|\xafchar|\x2fchar" +
		"|\xe7nvarchar|\xefnchar|\xa5varbinary|\x25varbinary|\xadbinary|\x2dbinary|\x23text|\x63ntext|\x22image" +
		"|\x62sql_variant|\xf1xml|\xf0clr|\x26int|\x6dfloat|\x6emoney|\x6fdatetime|"
	for i := 0; i+1 < len(names); i++ {
		if names[i] == '|' && names[i+1] == typ {
			return names[i+2 : i+2+strings.IndexByte(names[i+2:], '|')]
		}
	}
	return "0x" + strconv.FormatUint(uint64(typ), 16)
}
