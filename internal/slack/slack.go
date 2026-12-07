// Package slack is the small part of Slack's platform that Beacon needs for alerts people act on in the
// chat: a message with Block Kit buttons (chat.postMessage), changed once someone acts (chat.update), a
// word only the person who pressed sees (chat.postEphemeral), and the presses themselves over Socket
// Mode: a WebSocket that Beacon opens with an app-level token (apps.connections.open), so that it needs
// no public address. Each envelope that arrives on it is acknowledged at once. Written with the standard
// library and Beacon's own WebSocket client (internal/wsconn).
package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/version"
	"github.com/openlinkos/beacon/internal/wsconn"
)

// DefaultAPI is the Web API's address.
const DefaultAPI = "https://slack.com/api"

// Client calls the Web API with a token: a bot token (xoxb-) for messages, an app-level token (xapp-)
// to open a Socket Mode connection. No error it returns holds a token.
type Client struct {
	API   string // the Web API's address; empty: DefaultAPI
	Token string
	HTTP  *http.Client // nil: one without redirects; each call's context bounds it
}

// Error is the Web API's refusal of a call: the method and Slack's error, such as channel_not_found.
type Error struct {
	Method     string
	Code       string
	RetryAfter time.Duration // how long Slack asks to wait (HTTP 429)
}

func (e *Error) Error() string { return "slack " + e.Method + ": " + e.Code }

var plain = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// call posts in as JSON to method (in nil: an empty form) and reads the answer into out.
func (c *Client) call(ctx context.Context, method string, in, out any) error {
	api := c.API
	if api == "" {
		api = DefaultAPI
	}
	var body io.Reader = strings.NewReader("")
	contentType := "application/x-www-form-urlencoded"
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(raw), "application/json; charset=utf-8"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(api, "/")+"/"+method, body)
	if err != nil {
		return &Error{Method: method, Code: "invalid_address"}
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("User-Agent", version.UserAgent())
	hc := c.HTTP
	if hc == nil {
		hc = plain
	}
	resp, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("slack %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusTooManyRequests {
		secs, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
		return &Error{Method: method, Code: "ratelimited", RetryAfter: time.Duration(max(secs, 1)) * time.Second}
	}
	var env struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return &Error{Method: method, Code: "HTTP " + strconv.Itoa(resp.StatusCode)}
	}
	if !env.OK {
		code := env.Error
		if code == "" || len(code) > 80 || strings.ContainsAny(code, " \n") {
			code = "not ok"
		}
		return &Error{Method: method, Code: code}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// PostMessage posts a message with blocks to a channel; text is what notifications show. It returns the
// message's timestamp, which names it.
func (c *Client) PostMessage(ctx context.Context, channel, text string, blocks []any) (string, error) {
	var out struct {
		TS string `json:"ts"`
	}
	err := c.call(ctx, "chat.postMessage", map[string]any{"channel": channel, "text": text, "blocks": blocks,
		"unfurl_links": false, "unfurl_media": false}, &out)
	return out.TS, err
}

// Update changes the message ts in channel to text and blocks.
func (c *Client) Update(ctx context.Context, channel, ts, text string, blocks []any) error {
	return c.call(ctx, "chat.update", map[string]any{"channel": channel, "ts": ts, "text": text, "blocks": blocks}, nil)
}

// PostEphemeral shows text to user alone, in channel.
func (c *Client) PostEphemeral(ctx context.Context, channel, user, text string) error {
	return c.call(ctx, "chat.postEphemeral", map[string]any{"channel": channel, "user": user, "text": Escape(text)}, nil)
}

// Open asks for a Socket Mode connection's address, with an app-level token.
func (c *Client) Open(ctx context.Context) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	if err := c.call(ctx, "apps.connections.open", nil, &out); err != nil {
		return "", err
	}
	if !strings.HasPrefix(out.URL, "wss://") && !strings.HasPrefix(out.URL, "ws://") {
		return "", &Error{Method: "apps.connections.open", Code: "no_url"}
	}
	return out.URL, nil
}

// Escape makes text safe in a message's mrkdwn and in its notification text: it mentions nobody and
// links nowhere (Slack's own escaping of &, < and >).
func Escape(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

// ---- Block Kit

// Block ids of what Beacon adds to a message: its link, the state of the alert and its buttons, which a
// press replaces.
const (
	LinkBlock    = "beacon_link"
	StateBlock   = "beacon_state"
	ActionsBlock = "beacon_actions"
)

// Button is a button on a message: its text, the id of the action and the value it carries back.
type Button struct {
	Text     string
	ActionID string
	Value    string
	Primary  bool
}

func plainText(s string, n int) map[string]any {
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "") + "…"
	}
	return map[string]any{"type": "plain_text", "text": s, "emoji": true}
}

// Blocks are an alert's message: text as plain text (it may quote anything, and Slack shows it as it
// is), a link to the alert when there is one, and the state and the buttons (Tail).
func Blocks(text, link, linkLabel string, state []string, buttons []Button) []any {
	out := []any{map[string]any{"type": "section", "text": plainText(text, 2900)}}
	if link != "" && !strings.ContainsAny(link, "<>| \n") && (strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "http://")) {
		out = append(out, map[string]any{"type": "section", "block_id": LinkBlock,
			"text": map[string]any{"type": "mrkdwn", "text": "<" + link + "|" + Escape(linkLabel) + ">", "verbatim": true}})
	}
	return append(out, Tail(state, buttons)...)
}

// Tail are the state of an alert (in grey, under its text) and its buttons, each when there is one.
func Tail(state []string, buttons []Button) []any {
	var out []any
	if len(state) > 0 {
		out = append(out, map[string]any{"type": "context", "block_id": StateBlock,
			"elements": []any{plainText(strings.Join(state, "\n"), 1900)}})
	}
	if len(buttons) > 0 {
		els := make([]any, 0, len(buttons))
		for _, b := range buttons {
			el := map[string]any{"type": "button", "action_id": b.ActionID, "value": b.Value, "text": plainText(b.Text, 70)}
			if b.Primary {
				el["style"] = "primary"
			}
			els = append(els, el)
		}
		out = append(out, map[string]any{"type": "actions", "block_id": ActionsBlock, "elements": els})
	}
	return out
}

// Replace keeps a message's blocks but Beacon's state and buttons, and puts state and buttons in their
// place (Tail).
func Replace(blocks []json.RawMessage, state []string, buttons []Button) []any {
	out := make([]any, 0, len(blocks)+2)
	for _, raw := range blocks {
		var b struct {
			BlockID string `json:"block_id"`
		}
		if json.Unmarshal(raw, &b) == nil && (b.BlockID == StateBlock || b.BlockID == ActionsBlock) {
			continue
		}
		out = append(out, raw)
	}
	return append(out, Tail(state, buttons)...)
}

// ---- Socket Mode

// Interaction is a press of a button (a block_actions payload): who pressed, in which channel, on which
// message, and what.
type Interaction struct {
	Type string `json:"type"`
	User struct {
		ID string `json:"id"`
	} `json:"user"`
	Channel struct {
		ID string `json:"id"`
	} `json:"channel"`
	Container struct {
		ChannelID string `json:"channel_id"`
		MessageTS string `json:"message_ts"`
	} `json:"container"`
	Message struct {
		TS     string            `json:"ts"`
		Text   string            `json:"text"`
		Blocks []json.RawMessage `json:"blocks"`
	} `json:"message"`
	Actions []struct {
		ActionID string `json:"action_id"`
		BlockID  string `json:"block_id"`
		Value    string `json:"value"`
	} `json:"actions"`
}

// States of a socket.
const (
	Listening = "listening" // connected, waiting for presses
	Failing   = "failing"   // the token is refused, Socket Mode is off, or Slack cannot be reached
)

// Timings are how long a socket waits; a field left zero takes its default.
type Timings struct {
	RetryFirst time.Duration // the first pause after a failure, doubled up to RetryMax (2s)
	RetryMax   time.Duration // (2m)
	ReadIdle   time.Duration // how long a connection may stay quiet (90s); Beacon pings every 25 seconds
	AgainPause time.Duration // the pause before another connection when Slack asks for one (1s)
}

func (t Timings) withDefaults() Timings {
	set := func(d *time.Duration, def time.Duration) {
		if *d <= 0 {
			*d = def
		}
	}
	set(&t.RetryFirst, 2*time.Second)
	set(&t.RetryMax, 2*time.Minute)
	set(&t.ReadIdle, 90*time.Second)
	set(&t.AgainPause, time.Second)
	return t
}

// Socket keeps a Socket Mode connection with an app-level token until its context ends, opening another
// when Slack asks it to or the connection drops, with growing pauses after failures. Slack spreads an
// app's events among its connections; Beacon's leading instance alone keeps one.
type Socket struct {
	Client *Client // with the app-level token
	// Press handles a press, after its envelope is acknowledged. Presses are handled one at a time.
	Press func(ctx context.Context, in Interaction)
	// State is told how the connection goes whenever that changes: one of the states, and the error
	// behind a failure.
	State   func(state string, err error)
	Timings Timings

	mu   sync.Mutex
	last string
}

func (s *Socket) state(st string, err error) {
	s.mu.Lock()
	changed := st != s.last || err != nil
	s.last = st
	s.mu.Unlock()
	if changed && s.State != nil {
		s.State(st, err)
	}
}

// errAgain is Slack asking for another connection: the one it had is about to be refreshed.
var errAgain = errors.New("slack asked for another connection")

// Run keeps the connection until ctx ends, and returns once the press in hand, if any, is handled.
func (s *Socket) Run(ctx context.Context) {
	presses := make(chan Interaction, 32)
	var worker sync.WaitGroup
	defer worker.Wait()
	worker.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case in := <-presses:
				if s.Press != nil {
					s.Press(ctx, in)
				}
			}
		}
	})
	tm := s.Timings.withDefaults()
	pause := tm.RetryFirst
	for ctx.Err() == nil {
		u, err := s.Client.Open(ctx)
		greeted := false
		if err == nil {
			greeted, err = s.serve(ctx, u, presses, tm.ReadIdle)
		}
		if ctx.Err() != nil {
			return
		}
		if greeted { // a connection that was up: another at once, but never in a tight loop
			pause = tm.RetryFirst
			if errors.Is(err, errAgain) {
				if !sleep(ctx, tm.AgainPause) {
					return
				}
				continue
			}
		}
		s.state(Failing, err)
		wait := pause
		var e *Error
		if errors.As(err, &e) && e.RetryAfter > wait {
			wait = e.RetryAfter
		}
		pause = min(pause*2, tm.RetryMax)
		if !sleep(ctx, wait) {
			return
		}
	}
}

// serve reads one connection's envelopes until it ends, acknowledging each at once. It reports whether
// Slack greeted the connection (hello), and why it ended.
func (s *Socket) serve(ctx context.Context, u string, presses chan<- Interaction, idle time.Duration) (greeted bool, err error) {
	conn, err := wsconn.Dial(ctx, u, wsconn.DialOptions{MaxMessage: 1 << 20, ReadTimeout: idle})
	if err != nil {
		var he *wsconn.HandshakeError
		if errors.As(err, &he) {
			return false, fmt.Errorf("slack socket: the server answered %d", he.Status)
		}
		return false, fmt.Errorf("slack socket: %w", stripURL(err))
	}
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(cctx, func() { _ = conn.Close(1000, "") })
	defer stop()
	defer func() { _ = conn.Close(1000, "") }()
	go conn.PingLoop(cctx, cancel)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			if errors.Is(err, wsconn.ErrClosed) {
				return greeted, errAgain
			}
			return greeted, fmt.Errorf("slack socket: %w", err)
		}
		var env struct {
			Type       string          `json:"type"`
			EnvelopeID string          `json:"envelope_id"`
			Reason     string          `json:"reason"`
			Payload    json.RawMessage `json:"payload"`
		}
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		switch {
		case env.EnvelopeID != "":
			if err := conn.WriteJSON(map[string]string{"envelope_id": env.EnvelopeID}); err != nil {
				return greeted, fmt.Errorf("slack socket: %w", err)
			}
			var in Interaction
			if env.Type != "interactive" || json.Unmarshal(env.Payload, &in) != nil || in.Type != "block_actions" {
				continue
			}
			select {
			case presses <- in:
			default: // more presses at once than anyone makes: this one is dropped
			}
		case env.Type == "hello":
			greeted = true
			s.state(Listening, nil)
		case env.Type == "disconnect":
			if env.Reason == "link_disabled" {
				return false, errors.New("slack socket: Socket Mode is off for the app")
			}
			return greeted, errAgain
		}
	}
}

// stripURL leaves out of a dial's error the address, whose ticket opens the connection.
func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
