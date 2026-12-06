package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/openlinkos/beacon/internal/wsconn"
)

// The Chrome DevTools Protocol, as much of it as a browser check needs: JSON messages over a WebSocket,
// each command with an id that its answer carries, and events that carry none. The probe connects to
// the browser's own endpoint (ws://host:9222/devtools/browser/…) and drives one page through a session
// attached to its target, the session's commands and events marked with its id (Target.attachToTarget
// with flatten). A goroutine reads the messages as they come, so that a wait that ends (a page that does
// not load in time) never leaves half a message behind, and what is read next is whole.

// maxCDPMessage bounds one message from the browser: a screenshot is the largest the probe asks for.
const maxCDPMessage = 8 << 20

// cdpMessage is a message from the browser: an answer (ID, with Result or Error) or an event (Method).
type cdpMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
}

// cdpError is a command's error, as the browser says it.
type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

func (e *cdpError) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("%s (%d): %s", e.Message, e.Code, e.Data)
	}
	return fmt.Sprintf("%s (%d)", e.Message, e.Code)
}

// cdpCommand is a command as it is sent.
type cdpCommand struct {
	ID        int64  `json:"id"`
	Method    string `json:"method"`
	SessionID string `json:"sessionId,omitempty"`
	Params    any    `json:"params,omitempty"`
}

// cdp is one connection to a browser. One goroutine drives it (call, wait); event, when set, sees each
// event as it is read, in that goroutine.
type cdp struct {
	ws    *wsconn.Conn
	in    chan cdpMessage
	stop  chan struct{}
	once  sync.Once
	next  atomic.Int64
	event func(m *cdpMessage)

	mu  sync.Mutex
	err error // why the reading stopped
}

// dialCDP connects to the browser's DevTools WebSocket. Nothing on the connection outlasts until.
func dialCDP(ctx context.Context, wsURL string, tlsConf *tls.Config, until time.Time) (*cdp, error) {
	ws, err := wsconn.Dial(ctx, wsURL, wsconn.DialOptions{MaxMessage: maxCDPMessage, TLS: tlsConf})
	if err != nil {
		return nil, err
	}
	if !until.IsZero() {
		_ = ws.SetDeadline(until)
	}
	c := &cdp{ws: ws, in: make(chan cdpMessage, 32), stop: make(chan struct{})}
	go c.read()
	return c, nil
}

func (c *cdp) read() {
	defer close(c.in)
	for {
		_, b, err := c.ws.ReadMessage()
		if err != nil {
			c.fail(err)
			return
		}
		var m cdpMessage
		if err := json.Unmarshal(b, &m); err != nil {
			c.fail(fmt.Errorf("not a DevTools message: %w", err))
			return
		}
		select {
		case c.in <- m:
		case <-c.stop:
			return
		}
	}
}

func (c *cdp) fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		c.err = err
	}
}

// readErr is why the connection stopped.
func (c *cdp) readErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil || errors.Is(c.err, wsconn.ErrClosed) {
		return errors.New("the browser closed the connection")
	}
	return c.err
}

// close ends the connection.
func (c *cdp) close() {
	c.once.Do(func() {
		close(c.stop)
		_ = c.ws.Close(1000, "")
	})
}

// send sends a command without waiting for its answer, and returns its id.
func (c *cdp) send(session, method string, params any) (int64, error) {
	id := c.next.Add(1)
	b, err := json.Marshal(cdpCommand{ID: id, Method: method, SessionID: session, Params: params})
	if err != nil {
		return 0, err
	}
	return id, c.ws.WriteText(b)
}

// recv is the next message, within ctx; an event is handed to c.event first.
func (c *cdp) recv(ctx context.Context) (cdpMessage, error) {
	select {
	case m, ok := <-c.in:
		if !ok {
			return cdpMessage{}, c.readErr()
		}
		if m.Method != "" && c.event != nil {
			c.event(&m)
		}
		return m, nil
	case <-ctx.Done():
		return cdpMessage{}, ctx.Err()
	}
}

// call sends a command and waits for its answer within ctx; with result, the answer's result is read
// into it.
func (c *cdp) call(ctx context.Context, session, method string, params, result any) error {
	id, err := c.send(session, method, params)
	if err != nil {
		return err
	}
	for {
		m, err := c.recv(ctx)
		if err != nil {
			return err
		}
		if m.ID != id {
			continue
		}
		if m.Error != nil {
			return fmt.Errorf("%s: %w", method, m.Error)
		}
		if result != nil {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	}
}

// cdpCall is a command among several sent at once.
type cdpCall struct {
	method string
	params any
}

// callAll sends commands to the session at once and waits for every answer, so that they cost one
// round trip to a browser far away rather than one each.
func (c *cdp) callAll(ctx context.Context, session string, calls ...cdpCall) error {
	waiting := map[int64]string{}
	for _, x := range calls {
		id, err := c.send(session, x.method, x.params)
		if err != nil {
			return err
		}
		waiting[id] = x.method
	}
	for len(waiting) > 0 {
		m, err := c.recv(ctx)
		if err != nil {
			return err
		}
		method, ok := waiting[m.ID]
		if !ok {
			continue
		}
		if m.Error != nil {
			return fmt.Errorf("%s: %w", method, m.Error)
		}
		delete(waiting, m.ID)
	}
	return nil
}

// wait reads messages until done reports true, within ctx.
func (c *cdp) wait(ctx context.Context, done func() bool) error {
	for !done() {
		if _, err := c.recv(ctx); err != nil {
			return err
		}
	}
	return nil
}
