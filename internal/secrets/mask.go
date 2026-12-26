package secrets

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Values a person gave for a call an agent prepared (package api, inputs.go) are for that call alone: what
// is written or answered while it is made has them masked. A Mask takes them out of a text, in every form
// Beacon writes a value in; a Veil holds the masks of the calls being made now, for the logs that several
// calls share.

// Mask takes named values out of texts. The zero Mask takes out nothing.
type Mask struct{ forms []form }

// form is one way a value may be written, and what stands in its place.
type form struct {
	text  string
	least int // the bytes from its start that count as the value, where a text was cut short
	mark  string
}

// leastCut is how many bytes from the start of a longer value are masked where a text was cut short.
const leastCut = 12

// leastPart is how long a line of a value is to be masked by itself.
const leastPart = 8

// NewMask masks each of values, given by name: as it is, without the space around it, in lower case, quoted,
// inside JSON, inside an address, and in base64 and hexadecimal; each line of a value of several; and the
// start of a value that was cut short.
func NewMask(values map[string]string) Mask {
	var m Mask
	seen := map[string]bool{}
	add := func(name, text string) {
		if text == "" || seen[text] {
			return
		}
		seen[text] = true
		m.forms = append(m.forms, form{text: text, least: min(len(text), leastCut), mark: "[" + name + "]"})
	}
	for name, v := range values {
		plain := []string{v, strings.TrimSpace(v)}
		for _, line := range strings.Split(v, "\n") {
			if line = strings.TrimSpace(line); len(line) >= leastPart {
				plain = append(plain, line)
			}
		}
		for _, p := range plain {
			for _, text := range []string{p, strings.ToLower(p), unquoted(strconv.Quote(p)), inJSON(p, true), inJSON(p, false), url.QueryEscape(p), url.PathEscape(p)} {
				add(name, text)
			}
			if len(p) < 4 { // the code of so little is found in anything
				continue
			}
			for _, e := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
				add(name, e.EncodeToString([]byte(p)))
			}
			add(name, hex.EncodeToString([]byte(p)))
		}
	}
	return m
}

func unquoted(s string) string { return s[1 : len(s)-1] }

func inJSON(s string, html bool) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(html)
	_ = enc.Encode(s)
	return unquoted(strings.TrimSuffix(b.String(), "\n"))
}

// Empty reports whether m masks nothing.
func (m Mask) Empty() bool { return len(m.forms) == 0 }

// Text is s with each value replaced by its name in brackets. The longest value found at a place goes, and
// what is put in its place is not looked at again.
func (m Mask) Text(s string) string {
	if m.Empty() || s == "" {
		return s
	}
	var b strings.Builder
	from := 0
	for i := 0; i < len(s); {
		n, mark := 0, ""
		for _, f := range m.forms {
			if s[i] != f.text[0] {
				continue
			}
			if k := common(s[i:], f.text); k >= f.least && k > n {
				n, mark = k, f.mark
			}
		}
		if n == 0 {
			i++
			continue
		}
		b.WriteString(s[from:i])
		b.WriteString(mark)
		i += n
		from = i
	}
	if from == 0 {
		return s
	}
	b.WriteString(s[from:])
	return b.String()
}

// common is how many bytes a and b start with in common, ending between two characters of a.
func common(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	for n > 0 && n < len(a) && !utf8.RuneStart(a[n]) {
		n--
	}
	return n
}

// JSON is raw with the values masked in every string and key of it, and a number that is a value replaced by
// its mark. What is no JSON is masked as text, and given back as a JSON string.
func (m Mask) JSON(raw []byte) json.RawMessage {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		v = string(raw)
	}
	out, err := json.Marshal(m.value(v))
	if err != nil {
		return json.RawMessage(`null`)
	}
	return out
}

func (m Mask) value(v any) any {
	switch v := v.(type) {
	case string:
		return m.Text(v)
	case json.Number:
		for _, f := range m.forms {
			if f.text == v.String() {
				return f.mark
			}
		}
		return v
	case []any:
		for i := range v {
			v[i] = m.value(v[i])
		}
		return v
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[m.Text(k)] = m.value(x)
		}
		return out
	}
	return v
}

// Veil holds the masks of the calls being made now, by who makes them. The zero Veil is ready to use.
type Veil struct {
	mu    sync.RWMutex
	masks []*cover
}

type cover struct {
	actor string
	mask  Mask
}

// Cover has m's values masked in what the veil's logs write of actor's call until the function it returns is
// called.
func (v *Veil) Cover(actor string, m Mask) (lift func()) {
	held := &cover{actor, m}
	v.mu.Lock()
	v.masks = append(v.masks, held)
	v.mu.Unlock()
	return func() {
		v.mu.Lock()
		v.masks = slices.DeleteFunc(v.masks, func(x *cover) bool { return x == held })
		v.mu.Unlock()
	}
}

// Of is s, of what actor did, without the values of the calls actor makes now.
func (v *Veil) Of(actor, s string) string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for _, c := range v.masks {
		if c.actor == actor {
			s = c.mask.Text(s)
		}
	}
	return s
}

// Idle reports whether no value is covered now.
func (v *Veil) Idle() bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return len(v.masks) == 0
}

// Text is s without the values covered now.
func (v *Veil) Text(s string) string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for _, c := range v.masks {
		s = c.mask.Text(s)
	}
	return s
}

// Handler gives h its records without the values covered at the time.
func (v *Veil) Handler(h slog.Handler) slog.Handler { return veiled{h, v} }

type veiled struct {
	slog.Handler
	veil *Veil
}

func (h veiled) Handle(ctx context.Context, r slog.Record) error {
	if h.veil.Idle() {
		return h.Handler.Handle(ctx, r)
	}
	out := slog.NewRecord(r.Time, r.Level, h.veil.Text(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(h.attr(a))
		return true
	})
	return h.Handler.Handle(ctx, out)
}

func (h veiled) attr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindGroup:
		var in []slog.Attr
		for _, x := range v.Group() {
			in = append(in, h.attr(x))
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(in...)}
	case slog.KindString, slog.KindAny:
		if s := v.String(); h.veil.Text(s) != s {
			return slog.String(a.Key, h.veil.Text(s))
		}
	}
	return slog.Attr{Key: a.Key, Value: v}
}

func (h veiled) WithAttrs(as []slog.Attr) slog.Handler {
	return veiled{h.Handler.WithAttrs(as), h.veil}
}
func (h veiled) WithGroup(name string) slog.Handler {
	return veiled{h.Handler.WithGroup(name), h.veil}
}

type maskKey struct{}

// WithMask is ctx for a call made with values that m masks, for what tells others of the call (Masked).
func WithMask(ctx context.Context, m Mask) context.Context {
	return context.WithValue(ctx, maskKey{}, m)
}

// Masked is s without the values ctx's call was made with.
func Masked(ctx context.Context, s string) string {
	m, _ := ctx.Value(maskKey{}).(Mask)
	return m.Text(s)
}
