package bridge

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// What goes to the recipients' providers (the Feishu app, the group bot, Pushover, Bark) is decided under
// b.mu and sent outside it. Each provider has a lane: one message at a time, in the order of the alerts, so
// that one that does not answer holds up neither the alerts nor another provider. A message is made when
// its turn comes, from the alert as it is saved then, and what came of it is written on the alert as it is
// after. What is lost with the process, the next one finds out from the alert: it was not told.
//
// Until Run begins, whoever queues something sends it, before the call that queued it returns.

const (
	laneApp     = "app"
	laneBot     = "webhook"
	lanePhone   = "pushover"
	laneReceipt = "pushover-receipt" // reads, which a page does not wait behind
	laneBark    = "bark"
)

const (
	sendWithin   = 15 * time.Second // the longest that one message holds its lane
	upkeepWithin = 5 * time.Second
	// phoneAfter is how long the card of a critical alert waits, for its turn or for an answer, before the
	// phone rings as it does when Feishu refuses the card.
	phoneAfter = 10 * time.Second
	keepEchoes = 200 // what others did, waiting for the group bot
)

// delivery is one message on its way.
type delivery struct {
	lane string
	what string // one of a kind waits for an alert: a channel's name, "card", or what is changed or cancelled
	// group, episode, notified and telling are the alert and which time of telling people of it this is.
	group, episode, telling string
	notified                time.Time
	since                   time.Time
	within                  time.Duration
	later                   bool // it lets what tells people go first
	again                   bool // the alert changed while this was under way: the card is to be drawn again
	// make has b.mu and the alert, and returns the call; nil when there is nothing to send any more. done
	// has them again after the call, and reports whether the alert is to be saved.
	make func(ctx context.Context, d *delivery, g *store.Group) (call func(context.Context) error, done func(g *store.Group, err error) bool)
	text string // an echo, of no alert
}

type lanes struct {
	mu      sync.Mutex
	waiting []*delivery
	active  map[string]*delivery // by lane, what is under way
	running map[string]bool      // by lane, whether somebody works it off
	ctx     context.Context      // the lead's, from Run's beginning to its end
	work    sync.WaitGroup
	run     func(context.Context, *delivery)
}

// put queues d in its lane, in the place of one of its kind that waits already.
func (l *lanes) put(d *delivery) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if d.within == 0 {
		d.within = sendWithin
	}
	i := -1
	if d.group != "" {
		i = slices.IndexFunc(l.waiting, func(x *delivery) bool { return x.group == d.group && x.what == d.what })
	}
	switch {
	case i >= 0:
		l.waiting[i] = d
	case d.later:
		l.waiting = append(l.waiting, d)
	default:
		at := slices.IndexFunc(l.waiting, func(x *delivery) bool { return x.lane == d.lane && x.later })
		if at < 0 {
			at = len(l.waiting)
		}
		l.waiting = slices.Insert(l.waiting, at, d)
	}
	l.start(d.lane)
}

// start has somebody work the lane off while Run runs; l.mu is held.
func (l *lanes) start(lane string) {
	if l.ctx == nil || l.running[lane] {
		return
	}
	l.running[lane] = true
	ctx := l.ctx
	l.work.Go(func() {
		for {
			d := l.take(lane, true)
			if d == nil {
				return
			}
			l.run(ctx, d)
			l.end(d)
		}
	})
}

// take is the next message of a lane, or of any with ""; nil when none waits. A lane's worker ends then.
func (l *lanes) take(lane string, worker bool) *delivery {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := slices.IndexFunc(l.waiting, func(x *delivery) bool { return (lane == "" || x.lane == lane) && l.active[x.lane] == nil })
	if i < 0 || worker && l.ctx == nil {
		if worker {
			l.running[lane] = false
		}
		return nil
	}
	d := l.waiting[i]
	l.waiting = slices.Delete(l.waiting, i, i+1)
	l.active[d.lane] = d
	return d
}

func (l *lanes) end(d *delivery) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.active, d.lane)
	if slices.ContainsFunc(l.waiting, func(x *delivery) bool { return x.lane == d.lane }) {
		l.start(d.lane) // it came while a caller sent d, before Run began
	}
}

// begin has the lanes worked off on their own from now on, and stop ends that: calls under way are given up,
// and what waits is forgotten.
func (l *lanes) begin(ctx context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ctx = ctx
	for _, d := range l.waiting {
		l.start(d.lane)
	}
}

func (l *lanes) stop() {
	l.mu.Lock()
	l.ctx, l.waiting = nil, nil
	l.mu.Unlock()
	l.work.Wait()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.waiting = nil // what came of the last calls
}

// find is the message of one of the kinds that is on its way, waiting or being sent.
func (l *lanes) find(match func(*delivery) bool) *delivery {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, d := range l.active {
		if match(d) {
			return d
		}
	}
	if i := slices.IndexFunc(l.waiting, match); i >= 0 {
		return l.waiting[i]
	}
	return nil
}

// sending is what the lane sends now.
func (l *lanes) sending(lane string) *delivery {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active[lane]
}

// release gives b.mu back, and before Run began sends what was queued under it.
func (b *Bridge) release(ctx context.Context) {
	b.mu.Unlock()
	b.lanes.mu.Lock()
	inline := b.lanes.ctx == nil
	b.lanes.mu.Unlock()
	for inline {
		d := b.lanes.take("", false)
		if d == nil {
			return
		}
		b.deliver(ctx, d)
		b.lanes.end(d)
	}
}

// dispatch queues a message about g; b.mu is held.
func (b *Bridge) dispatch(g *store.Group, d delivery) {
	d.group, d.episode, d.notified, d.telling, d.since = g.ID, g.Episode, g.NotifiedAt, g.Telling, b.now()
	b.lanes.put(&d)
}

// onItsWay is the message of the kind that tells people of g as they are told now, if one waits or is being
// sent; nil when none does.
func (b *Bridge) onItsWay(g *store.Group, what string) *delivery {
	return b.lanes.find(func(d *delivery) bool { return d.what == what && d.tells(g) })
}

// tells reports whether d is of this time of telling people of g: not of an earlier episode, nor of what
// they were told before its severity rose or another alert joined.
func (d *delivery) tells(g *store.Group) bool {
	return d.group == g.ID && d.episode == g.Episode && d.notified.Equal(g.NotifiedAt)
}

// deliver makes a message, sends it, and writes down what came of it.
func (b *Bridge) deliver(ctx context.Context, d *delivery) {
	if ctx.Err() != nil {
		return
	}
	if d.group == "" {
		b.sendEcho(ctx, d.text)
		return
	}
	if d.what == "app" || d.what == "card" {
		ctx = b.withLocations(ctx, d.group)
	}
	b.mu.Lock()
	g, ok := b.d.Store.Group(d.group)
	if !ok {
		b.mu.Unlock()
		return
	}
	call, done := d.make(ctx, d, &g)
	b.mu.Unlock()
	if call == nil {
		return
	}
	calling, cancel := context.WithTimeout(ctx, d.within)
	err := call(calling)
	cancel()

	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil && ctx.Err() != nil { // the lead ended: the next one sends it again
		return
	}
	if g, ok = b.d.Store.Group(d.group); ok && done(&g, err) {
		if err := b.keep(g, nil); err != nil {
			b.d.Log.Error("save what came of a message", "group", g.ID, "message", d.what, "err", err)
		}
	}
}

func (b *Bridge) sendEcho(ctx context.Context, text string) {
	bot := b.rt().Bot
	if bot == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sendWithin)
	defer cancel()
	if err := bot.Send(ctx, text); err != nil {
		b.d.Log.Warn("echo to the alert chat failed", "err", err)
	}
}

// queueEcho leaves an echo for the group bot's lane; it reports false before Run began.
func (b *Bridge) queueEcho(text string) bool {
	l := &b.lanes
	l.mu.Lock()
	if l.ctx == nil {
		l.mu.Unlock()
		return false
	}
	n := 0
	for _, d := range l.waiting {
		if d.group == "" {
			n++
		}
	}
	if n >= keepEchoes {
		i := slices.IndexFunc(l.waiting, func(d *delivery) bool { return d.group == "" })
		l.waiting = slices.Delete(l.waiting, i, i+1)
		b.d.Log.Warn("an echo to the alert chat was given up: too many wait")
	}
	l.mu.Unlock()
	b.lanes.put(&delivery{lane: laneBot, what: "echo", later: true, text: text})
	return true
}
