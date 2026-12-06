package bson

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// FromJSON turns a command, a JSON object, into a document in the object's own order: objects, arrays,
// strings, numbers (int32 when whole and in its range, then int64, then double), booleans and null, and
// Extended JSON's {"$numberLong": "…"}, as the probe's MongoDB monitors give a command. Its first key is
// the command's name, and its $db is the caller's to add: a command that names its own is refused.
func FromJSON(s string) ([]byte, error) {
	return fromJSON(s, nil)
}

func fromJSON(s string, wrap wrapReader) ([]byte, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New(`a JSON object, such as {"ping": 1}`)
	}
	p := jsonParser{dec: dec, wrap: wrap}
	doc, wrapped, err := p.object(1, false)
	switch {
	case err != nil:
		return nil, err
	case wrapped != nil:
		return nil, errors.New(`a JSON object of fields, such as {"ping": 1}, not a single value`)
	case len(doc) == 5:
		return nil, errors.New(`the command's name and value, such as {"ping": 1}`)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("more than one JSON object")
	}
	return doc, nil
}

type jsonParser struct {
	dec  *json.Decoder
	wrap wrapReader
}

// wrapReader reads the rest of an object whose first key is key, when key is a wrapper it reads (true),
// as the value the wrapper stands for, besides {"$numberLong": …}, which the parser reads itself. It
// reads nothing of another key (false).
type wrapReader func(p jsonParser, key string) (*element, bool, error)

// object reads an object's or an array's members, its opening already read, as a document; an object
// that is one of Extended JSON's wrappers is instead the element's type and value.
func (p jsonParser) object(depth int, array bool) (doc []byte, wrapped *element, err error) {
	if depth > MaxDepth {
		return nil, nil, fmt.Errorf("nested deeper than %d", MaxDepth)
	}
	var body []byte
	for i := 0; ; i++ {
		t, err := p.dec.Token()
		if err != nil {
			return nil, nil, errors.New("not JSON")
		}
		if t == json.Delim('}') || t == json.Delim(']') {
			break
		}
		name := strconv.Itoa(i)
		if !array {
			name = t.(string) // an object's keys are strings: the decoder sees to it
			switch {
			case strings.ContainsRune(name, 0):
				return nil, nil, errors.New("a key holds NUL")
			case depth == 1 && name == "$db":
				return nil, nil, errors.New("$db: give the database apart from the command")
			case depth == 1 && i == 0 && strings.HasPrefix(name, "$"):
				return nil, nil, fmt.Errorf("the first key is the command's name, not %q", name)
			}
			if i == 0 && name == "$numberLong" {
				return p.long()
			}
			if i == 0 && p.wrap != nil && strings.HasPrefix(name, "$") {
				e, ok, err := p.wrap(p, name)
				if err != nil || ok {
					return nil, e, err
				}
			}
			if t, err = p.dec.Token(); err != nil {
				return nil, nil, errors.New("not JSON")
			}
		}
		elem, err := p.value(t, name, depth)
		if err != nil {
			return nil, nil, err
		}
		body = append(body, elem...)
	}
	return Document(body), nil, nil
}

// element is a value an Extended JSON wrapper stands for.
type element struct {
	typ byte
	v   []byte
}

// value is the element name: t, reading the rest of t when it opens an object or array.
func (p jsonParser) value(t json.Token, name string, depth int) ([]byte, error) {
	switch v := t.(type) {
	case json.Delim:
		doc, wrapped, err := p.object(depth+1, v == '[')
		switch {
		case err != nil:
			return nil, err
		case wrapped != nil:
			return Elem(wrapped.typ, name, wrapped.v), nil
		case v == '[':
			return Elem(TypeArray, name, doc), nil
		}
		return Elem(TypeDocument, name, doc), nil
	case string:
		return String(name, v), nil
	case bool:
		return Bool(name, v), nil
	case nil:
		return Elem(TypeNull, name, nil), nil
	case json.Number:
		s := v.String()
		if !strings.ContainsAny(s, ".eE") {
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				if n >= math.MinInt32 && n <= math.MaxInt32 {
					return Int32(name, int32(n)), nil
				}
				return Int64(name, n), nil
			}
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("%s is beyond a double", s)
		}
		return Double(name, f), nil
	}
	return nil, errors.New("not JSON")
}

// long reads the rest of {"$numberLong": "…"}.
func (p jsonParser) long() ([]byte, *element, error) {
	t, err := p.dec.Token()
	s, isString := t.(string)
	if err != nil || !isString {
		return nil, nil, errors.New(`$numberLong is a string, such as {"$numberLong": "42"}`)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return nil, nil, fmt.Errorf("$numberLong %q is not a 64-bit integer", s)
	}
	if t, err := p.dec.Token(); err != nil || t != json.Delim('}') {
		return nil, nil, errors.New("$numberLong stands alone in its object")
	}
	return nil, &element{TypeInt64, binary.LittleEndian.AppendUint64(nil, uint64(n))}, nil
}
