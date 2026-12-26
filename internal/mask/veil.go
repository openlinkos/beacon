package mask

import (
	"context"
	"log/slog"
	"slices"
	"sync"
)

// Values a person gave for a call an agent prepared (package api, inputs.go) are for that call alone: what is
// written or answered while it is made has them taken out. Where the call's context goes, its masker goes
// along (NewContext); a Veil holds the maskers of the calls being made now, for the logs that all calls share.

type contextKey struct{}

// NewContext is ctx for a call made with values that m finds, for what tells others of the call (Text).
func NewContext(ctx context.Context, m *Masker) context.Context {
	return context.WithValue(ctx, contextKey{}, m)
}

// Text is s without the values ctx's call was made with.
func Text(ctx context.Context, s string) string {
	m, _ := ctx.Value(contextKey{}).(*Masker)
	return m.String(s)
}

// Veil holds the maskers of the calls being made now, by who makes them. The zero Veil is ready to use.
type Veil struct {
	mu     sync.RWMutex
	covers []*cover
}

type cover struct {
	actor string
	m     *Masker
}

// Cover has m's values taken out of what the veil's logs write of actor's call until the function it returns
// is called.
func (v *Veil) Cover(actor string, m *Masker) (lift func()) {
	held := &cover{actor, m}
	v.mu.Lock()
	v.covers = append(v.covers, held)
	v.mu.Unlock()
	return func() {
		v.mu.Lock()
		v.covers = slices.DeleteFunc(v.covers, func(x *cover) bool { return x == held })
		v.mu.Unlock()
	}
}

// Of is s, of what actor did, without the values of the calls actor makes now.
func (v *Veil) Of(actor, s string) string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for _, c := range v.covers {
		if c.actor == actor {
			s = c.m.String(s)
		}
	}
	return s
}

// Idle reports whether no value is covered now.
func (v *Veil) Idle() bool {
	v.mu.RLock()
	defer v.mu.RUnlock()
	return len(v.covers) == 0
}

// Text is s without the values covered now.
func (v *Veil) Text(s string) string {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for _, c := range v.covers {
		s = c.m.String(s)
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
