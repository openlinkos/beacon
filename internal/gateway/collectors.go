package gateway

import (
	"github.com/openlinkos/beacon/internal/collectors"
	"github.com/openlinkos/beacon/internal/store"
)

// A machine's collector writes with a host token, whose subject is the machine's name. The gateway reads a
// few figures from each of its pushes as it judges them (package collectors): its version, and the CPU,
// memory, load and root filesystem the machines' list shows, whether or not VictoriaMetrics takes the
// push. A probe location's token is no machine's, and nothing is kept for it.

// hostToken reports whether t is a machine's host token.
func hostToken(t store.Token) bool {
	return t.Has("host:write") && !t.Has("probe:write") && t.Subject != ""
}

// hostPush starts reading a push of a machine's collector, and tells that the machine wrote; nil for a
// token that is no machine's.
func (g *gateway) hostPush(t store.Token) *collectors.Push {
	if !hostToken(t) {
		return nil
	}
	now := g.Now()
	if g.HeardMachine != nil {
		g.HeardMachine(t.Subject, now)
	}
	return g.Collectors.Begin(t.Subject, now)
}

// hostWrote takes that a machine wrote in a form whose samples are not read (remote write).
func (g *gateway) hostWrote(t store.Token) {
	if !hostToken(t) {
		return
	}
	now := g.Now()
	if g.HeardMachine != nil {
		g.HeardMachine(t.Subject, now)
	}
	g.Collectors.Heard(t.Subject, now)
}
