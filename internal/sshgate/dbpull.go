package sshgate

import (
	"errors"
	"io"

	"github.com/openlinkos/beacon/internal/store"
)

// Readers of a database protocol written as code that reads (SQL Server's, MongoDB's and Redis's), each
// on a goroutine of its own and fed what passes through the forward. Feeding hands a reader one piece and
// waits until it has read all of it and wants more (or has ended), so that what it found is in the
// reading before the tap goes on, and the readers of the two directions never run at once: the reading
// (dbReading) is theirs alone while they run, and the tap's after.

// pullProtocol is a dbProtocol whose two directions are read by readers that pull: client and server
// read what the client and the server send (nil: that direction is not read).
type pullProtocol struct {
	r                      dbReading
	fromClient, fromServer *feed
}

// newPullProtocol starts reading a connection Beacon signed in on as user to database, with readers of
// the client's bytes and the server's (either nil).
func newPullProtocol(user, database string, client, server func(p *pullProtocol, in io.Reader) error) *pullProtocol {
	p := &pullProtocol{r: dbReading{server: true, answers: true}}
	p.r.signedIn(user, database)
	if client != nil {
		p.fromClient = newFeed(p, func(in io.Reader) error { return client(p, in) })
	}
	if server != nil {
		p.fromServer = newFeed(p, func(in io.Reader) error { return server(p, in) })
	}
	return p
}

func (p *pullProtocol) state() *dbReading { return &p.r }

func (p *pullProtocol) client(b []byte) {
	if p.fromClient != nil {
		p.fromClient.give(b)
	}
}

func (p *pullProtocol) server(b []byte) {
	if p.fromServer != nil {
		p.fromServer.give(b)
	}
}

// close ends both readers and waits for them.
func (p *pullProtocol) close() {
	for _, f := range []*feed{p.fromClient, p.fromServer} {
		if f != nil {
			f.close()
		}
	}
}

// feed is what a reader reads: the pieces it is given, in turn.
type feed struct {
	in   chan []byte
	need chan struct{}
	done chan struct{}
	cur  []byte
	over bool // the connection ended: what the reader was in the midst of never came whole
}

// newFeed starts read on a goroutine of its own, and waits until it wants bytes (or has ended). A read
// that ends with an error other than the feed's end, or panics, stops the reading (unknown_protocol, or
// too_large for a message over the reader's limit): what it found so far stands.
func newFeed(p *pullProtocol, read func(io.Reader) error) *feed {
	f := &feed{in: make(chan []byte), need: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(f.done)
		defer func() {
			if recover() != nil { // a reader must never panic: the reading stops, and nothing else
				p.r.stop(store.UnrecordedUnknown)
			}
		}()
		err := read(f)
		switch {
		case err == nil, f.over:
			p.r.stop("")
		case errors.Is(err, errTooLarge):
			p.r.stop(store.UnrecordedTooLarge)
		case errors.Is(err, errCompressed):
			p.r.stop(store.UnrecordedCompressed)
		default:
			p.r.stop(store.UnrecordedUnknown)
		}
	}()
	select {
	case <-f.need:
	case <-f.done:
	}
	return f
}

// errTooLarge is a message over what a reader reads whole.
var errTooLarge = errors.New("a message over the reader's limit")

func (f *feed) Read(b []byte) (int, error) {
	for len(f.cur) == 0 {
		f.need <- struct{}{}
		p, ok := <-f.in
		if !ok {
			f.over = true
			return 0, io.EOF
		}
		f.cur = p
	}
	n := copy(b, f.cur)
	f.cur = f.cur[n:]
	return n, nil
}

// give hands b to the reader, and waits until it has read it and wants more, or has ended.
func (f *feed) give(b []byte) {
	if len(b) == 0 {
		return
	}
	select {
	case f.in <- b:
	case <-f.done:
		return
	}
	select {
	case <-f.need:
	case <-f.done:
	}
}

// close ends the reader's input, and waits until it has ended.
func (f *feed) close() {
	select {
	case <-f.done:
	default:
		close(f.in)
		<-f.done
	}
}
