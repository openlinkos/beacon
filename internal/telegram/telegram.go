// Package telegram is the small part of Telegram's Bot API that Beacon needs for alerts people act on in
// the chat: a message with inline buttons, changed once someone acts, the answer to a press, and the
// presses themselves, received by long polling (getUpdates) so that Beacon needs no public address. A bot
// with a webhook set delivers nothing to getUpdates: the poller says so, and leaves the webhook alone,
// since it may be someone else's. Written with the standard library alone, as Beacon's other protocols
// are.
package telegram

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
)

// DefaultAPI is the Bot API's address.
const DefaultAPI = "https://api.telegram.org"

// Client calls the Bot API as one bot. Its token is in every address it calls, so no error it returns
// holds an address.
type Client struct {
	API   string // the Bot API's address; empty: DefaultAPI
	Token string
	HTTP  *http.Client // nil: one without redirects; each call's context bounds it
}

// Error is the Bot API's refusal of a call: the method, its error code and its description.
type Error struct {
	Method      string
	Code        int
	Description string
	RetryAfter  time.Duration // how long Telegram asks the bot to wait (code 429)
}

func (e *Error) Error() string {
	return "telegram " + e.Method + ": " + strconv.Itoa(e.Code) + " " + e.Description
}

var plain = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// call posts in as JSON to method and reads the answer's result into out.
func (c *Client) call(ctx context.Context, method string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	api := c.API
	if api == "" {
		api = DefaultAPI
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(api, "/")+"/bot"+c.Token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return &Error{Method: method, Description: "the Bot API's address is not one"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", version.UserAgent())
	hc := c.HTTP
	if hc == nil {
		hc = plain
	}
	resp, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) { // its text holds the address, and so the token
			err = ue.Err
		}
		return fmt.Errorf("telegram %s: %w", method, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return &Error{Method: method, Code: resp.StatusCode, Description: "the answer is not the Bot API's"}
	}
	if !env.OK {
		e := &Error{Method: method, Code: env.ErrorCode, Description: clip(env.Description, 200), RetryAfter: time.Duration(env.Parameters.RetryAfter) * time.Second}
		if e.Code == 0 {
			e.Code = resp.StatusCode
		}
		return e
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(env.Result, out); err != nil {
		return &Error{Method: method, Code: resp.StatusCode, Description: "the answer's result is not what the Bot API documents"}
	}
	return nil
}

// clip cuts s to at most n bytes, on a character's boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// Button is an inline button: its text, and the data it carries back when pressed (at most 64 bytes).
type Button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

// markup is an inline keyboard; with no rows, it removes the one a message had.
func markup(rows [][]Button) map[string]any {
	if rows == nil {
		rows = [][]Button{}
	}
	return map[string]any{"inline_keyboard": rows}
}

// Chat is the chat a message is in.
type Chat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Username string `json:"username,omitempty"`
}

// Message is a message the bot sent.
type Message struct {
	MessageID int64  `json:"message_id"`
	Chat      Chat   `json:"chat"`
	Text      string `json:"text"`
}

// User is who pressed a button.
type User struct {
	ID       int64  `json:"id"`
	IsBot    bool   `json:"is_bot"`
	Username string `json:"username,omitempty"`
}

// CallbackQuery is a press of an inline button: who pressed, on which message, and the button's data.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Message *Message `json:"message,omitempty"`
	Data    string   `json:"data"`
}

// Update is one of the bot's updates; Beacon asks only for presses.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	CallbackQuery *CallbackQuery `json:"callback_query,omitempty"`
}

// SendMessage sends text, as plain text without link previews, with rows of buttons under it.
func (c *Client) SendMessage(ctx context.Context, chatID, text string, rows [][]Button) (Message, error) {
	in := map[string]any{"chat_id": chatID, "text": text, "disable_web_page_preview": true}
	if len(rows) > 0 {
		in["reply_markup"] = markup(rows)
	}
	var m Message
	return m, c.call(ctx, "sendMessage", in, &m)
}

// EditMessageText changes a message the bot sent to text with rows of buttons, none to remove them. A
// change to what the message already says is no error.
func (c *Client) EditMessageText(ctx context.Context, chatID int64, messageID int64, text string, rows [][]Button) error {
	err := c.call(ctx, "editMessageText", map[string]any{"chat_id": chatID, "message_id": messageID, "text": text,
		"disable_web_page_preview": true, "reply_markup": markup(rows)}, nil)
	var e *Error
	if errors.As(err, &e) && strings.Contains(e.Description, "message is not modified") {
		return nil
	}
	return err
}

// AnswerCallbackQuery answers a press with text, shown briefly, or in a box the person closes with alert.
func (c *Client) AnswerCallbackQuery(ctx context.Context, id, text string, alert bool) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": clip(text, 190), "show_alert": alert}, nil)
}

// WebhookSet reports whether the bot has a webhook set, through which Telegram then delivers its updates
// instead of to getUpdates. The address itself, which may hold a secret, is not returned.
func (c *Client) WebhookSet(ctx context.Context) (bool, error) {
	var info struct {
		URL string `json:"url"`
	}
	if err := c.call(ctx, "getWebhookInfo", map[string]any{}, &info); err != nil {
		return false, err
	}
	return info.URL != "", nil
}

// GetUpdates waits up to wait for the bot's presses from offset on; asking from an offset confirms
// every update before it, which Telegram then forgets.
func (c *Client) GetUpdates(ctx context.Context, offset int64, wait time.Duration) ([]Update, error) {
	ctx, cancel := context.WithTimeout(ctx, wait+15*time.Second)
	defer cancel()
	var ups []Update
	err := c.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": int(wait / time.Second), "allowed_updates": []string{"callback_query"}}, &ups)
	return ups, err
}

// States of a poller.
const (
	Listening  = "listening"   // waiting for presses
	WebhookSet = "webhook_set" // the bot has a webhook: presses go there, and Beacon gets none
	Conflict   = "conflict"    // something else takes the bot's updates with getUpdates too
	Failing    = "failing"     // the Bot API could not be reached, or refused the token
)

// Timings are how long a poller waits; a field left zero takes its default.
type Timings struct {
	Wait           time.Duration // how long one getUpdates waits for a press (50s)
	RetryFirst     time.Duration // the first pause after a failure, doubled up to RetryMax (2s)
	RetryMax       time.Duration // (2m)
	WebhookRecheck time.Duration // how often a bot with a webhook is looked at again (5m)
}

func (t Timings) withDefaults() Timings {
	set := func(d *time.Duration, def time.Duration) {
		if *d <= 0 {
			*d = def
		}
	}
	set(&t.Wait, 50*time.Second)
	set(&t.RetryFirst, 2*time.Second)
	set(&t.RetryMax, 2*time.Minute)
	set(&t.WebhookRecheck, 5*time.Minute)
	return t
}

// Poller receives a bot's presses by long polling until its context ends, coming back after failures
// with growing pauses. Only one process may poll a bot at a time; Beacon's leading instance does.
type Poller struct {
	Client *Client
	// Press handles a press: it answers it and does what it asks. Presses are handled one at a time.
	Press func(ctx context.Context, q CallbackQuery)
	// State is told how receiving goes whenever that changes: one of the states, and the error behind
	// a failure.
	State   func(state string, err error)
	Timings Timings

	mu   sync.Mutex
	last string
}

func (p *Poller) state(s string, err error) {
	p.mu.Lock()
	changed := s != p.last || err != nil
	p.last = s
	p.mu.Unlock()
	if changed && p.State != nil {
		p.State(s, err)
	}
}

// Run polls until ctx ends.
func (p *Poller) Run(ctx context.Context) {
	tm := p.Timings.withDefaults()
	pause := tm.RetryFirst
	failed := func(state string, err error) bool {
		p.state(state, err)
		wait := pause
		var e *Error
		if errors.As(err, &e) && e.RetryAfter > wait {
			wait = e.RetryAfter
		}
		pause = min(pause*2, tm.RetryMax)
		return sleep(ctx, wait)
	}
	var offset int64
	for ctx.Err() == nil {
		hooked, err := p.Client.WebhookSet(ctx)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			if !failed(Failing, err) {
				return
			}
			continue
		case hooked:
			p.state(WebhookSet, nil)
			if !sleep(ctx, tm.WebhookRecheck) {
				return
			}
			continue
		}
		for ctx.Err() == nil {
			ups, err := p.Client.GetUpdates(ctx, offset, tm.Wait)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				state := Failing
				var e *Error
				if errors.As(err, &e) && e.Code == http.StatusConflict {
					state = Conflict
				}
				if !failed(state, err) {
					return
				}
				break // look at the webhook again
			}
			pause = tm.RetryFirst
			p.state(Listening, nil)
			for _, u := range ups {
				offset = max(offset, u.UpdateID+1)
				if u.CallbackQuery != nil && p.Press != nil {
					p.Press(ctx, *u.CallbackQuery)
				}
			}
		}
	}
}

// sleep waits for d, or until ctx ends, which it reports as false.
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
