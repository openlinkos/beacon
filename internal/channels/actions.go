package channels

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/slack"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/telegram"
)

// Actions from the chat. A Telegram or Slack channel whose actions are on puts a card's buttons on its
// alert messages (acknowledge, silence for 1, 4 or 24 hours), and the recipients press them there.
// The presses come to Beacon without a public address: a Telegram bot's by long polling (getUpdates), a
// Slack app's over Socket Mode. Only the leading instance receives them, since only one process may
// poll a bot, and Slack would spread an app's presses among its connections: Run, which the leading
// instance alone runs, keeps one listener per bot and per app among the channels whose actions are on,
// started and stopped as channels change, and hands each press to the bridge (Bridge.ChatAction), which
// says who may act and does what is asked, as a card's click does. A channel whose actions are off sends
// as it always has.

// actionsField switches a channel's actions from the chat on.
var actionsField = Field{Name: "actions", Kind: "choice", Choices: []string{"off", "on"}, Default: "off"}

func actionsOn(all map[string]string) bool { return strings.TrimSpace(all["actions"]) == "on" }

// channelActionsOn reports whether a saved channel takes actions from the chat.
func channelActionsOn(c store.NotificationChannel) bool {
	return (c.Type == "telegram" || c.Type == "slack") && actionsOn(c.Settings)
}

// telegramAPI is the server a Telegram channel's bot is asked at.
func telegramAPI(settings map[string]string) string {
	return strings.TrimRight(get(settings, "api_url", telegram.DefaultAPI), "/")
}

// actionsElsewhere reports whether a channel takes its presses from a server other than its chat's own: a
// Telegram channel may name one. Slack's address is fixed.
func actionsElsewhere(typ string, settings map[string]string) bool {
	return typ == "telegram" && actionsOn(settings) && telegramAPI(settings) != telegram.DefaultAPI
}

var (
	slackChannelRe = regexp.MustCompile(`^[CGD][A-Z0-9]{2,20}$`)
	telegramChatRe = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

// checkActions checks a Slack or Telegram channel's fields for how it sends: Slack through its incoming
// webhook, or with actions on through a bot, which then needs its token, the channel and an app-level
// token for Socket Mode; Telegram with actions on needs a chat its presses can be matched to.
func checkActions(typ string, all map[string]string) error {
	v := func(name string) string { return strings.TrimSpace(all[name]) }
	switch {
	case typ == "slack" && !actionsOn(all):
		if v("webhook_url") == "" {
			return fmt.Errorf("%w: slack needs webhook_url, or with actions on a bot_token, a channel_id and an app_token", ErrBadInput)
		}
	case typ == "slack":
		switch {
		case v("bot_token") == "" || v("channel_id") == "" || v("app_token") == "":
			return fmt.Errorf("%w: slack with actions on needs a bot_token, a channel_id and an app_token", ErrBadInput)
		case !strings.HasPrefix(v("bot_token"), "xoxb-"):
			return fmt.Errorf("%w: bot_token is a Slack bot token (xoxb-…)", ErrBadInput)
		case !strings.HasPrefix(v("app_token"), "xapp-"):
			return fmt.Errorf("%w: app_token is a Slack app-level token (xapp-…) with connections:write", ErrBadInput)
		case !slackChannelRe.MatchString(v("channel_id")):
			return fmt.Errorf("%w: channel_id is a Slack channel's id, such as C0123ABCD", ErrBadInput)
		}
	case typ == "telegram" && actionsOn(all):
		if !telegramChatRe.MatchString(v("chat_id")) {
			return fmt.Errorf("%w: with actions on, chat_id is a chat's numeric id or a public @username", ErrBadInput)
		}
	}
	return nil
}

// ---- Sending with buttons

// sendError says why a chat did not take a message, as errSend does: the provider and its status, or
// Slack's own error code, never what else it answered or any address.
func sendError(provider string, err error) error {
	var te *telegram.Error
	var se *slack.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &te) && te.Code >= 100:
		return &errSend{provider: provider, status: te.Code, after: te.RetryAfter}
	case errors.As(err, &se) && se.RetryAfter > 0:
		return &errSend{provider: provider, status: http.StatusTooManyRequests, after: se.RetryAfter}
	case errors.As(err, &se):
		return &errSend{provider: provider, reason: se.Code}
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return &errSend{provider: provider, reason: "timed out"}
	}
	return &errSend{provider: provider, reason: "request failed"}
}

func telegramClient(all map[string]string) *telegram.Client {
	return &telegram.Client{API: get(all, "api_url", telegram.DefaultAPI), Token: all["bot_token"], HTTP: client}
}

func sendTelegramButtons(ctx context.Context, all map[string]string, text string, m Message) error {
	_, err := telegramClient(all).SendMessage(ctx, all["chat_id"], trunc(text, 4000), telegramRows(m.Buttons, m.Alert, m.Episode))
	return sendError("telegram", err)
}

// telegramRows lay an alert's buttons out: acknowledge on a row of its own, the timed silences under it, and the
// one until the alert resolves, whose label is longer, under those.
func telegramRows(buttons []bridge.ChatButton, group, episode string) [][]telegram.Button {
	var ack, timed, last []telegram.Button
	for _, b := range buttons {
		tb := telegram.Button{Text: b.Label, Data: b.Data(group, episode)}
		switch {
		case b.Action == "ack":
			ack = append(ack, tb)
		case b.For == bridge.UntilResolved:
			last = append(last, tb)
		default:
			timed = append(timed, tb)
		}
	}
	var rows [][]telegram.Button
	for _, row := range [][]telegram.Button{ack, timed, last} {
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	return rows
}

// stateMark starts what Beacon adds under an alert's Telegram message once someone acts.
const stateMark = "\n\n— "

// withState is a Telegram message's text with the alert's state under it, in place of what was there.
func withState(text string, state []string) string {
	if i := strings.LastIndex(text, stateMark); i >= 0 {
		text = text[:i]
	}
	if len(state) == 0 {
		return text
	}
	tail := stateMark + strings.Join(state, "\n— ")
	return trunc(text, 4000-min(len(tail), 1000)) + trunc(tail, 1000)
}

func slackClient(token string) *slack.Client {
	return &slack.Client{API: apiURLs["slack"], Token: token, HTTP: client}
}

// sendSlackBot posts an alert's message as the channel's bot, with its buttons.
func sendSlackBot(ctx context.Context, all map[string]string, m Message) error {
	heading := m.Title
	if m.Text != "" {
		heading += "\n" + m.Text
	}
	blocks := slack.Blocks(heading, m.URL, "Open", nil, slackButtons(m.Buttons, m.Alert, m.Episode))
	_, err := slackClient(all["bot_token"]).PostMessage(ctx, all["channel_id"], trunc(slack.Escape(heading), 3000), blocks)
	return sendError("slack", err)
}

func slackButtons(buttons []bridge.ChatButton, group, episode string) []slack.Button {
	out := make([]slack.Button, 0, len(buttons))
	for _, b := range buttons {
		id := "beacon_" + b.Action
		switch {
		case b.For == bridge.UntilResolved:
			id += "_resolved"
		case b.For > 0:
			id += "_" + strconv.Itoa(int(b.For/time.Hour)) + "h"
		}
		out = append(out, slack.Button{Text: b.Label, ActionID: id, Value: b.Data(group, episode), Primary: b.Action == "ack"})
	}
	return out
}

// testActions checks, after a test message went out, that the chat's presses can come back: a Telegram
// bot must have no webhook set, and a Slack app-level token must open a Socket Mode connection.
func testActions(ctx context.Context, typ string, all map[string]string) error {
	if !actionsOn(all) {
		return nil
	}
	switch typ {
	case "telegram":
		hooked, err := telegramClient(all).WebhookSet(ctx)
		if err != nil {
			return sendError("telegram", err)
		}
		if hooked {
			return &errSend{provider: "telegram", reason: webhookSetWords}
		}
	case "slack":
		if _, err := slackClient(all["app_token"]).Open(ctx); err != nil {
			why := "request failed"
			if se := (*slack.Error)(nil); errors.As(err, &se) {
				why = se.Code
			}
			return &errSend{provider: "slack", reason: "the message was sent, but the app-level token opens no Socket Mode connection: " + why}
		}
	}
	return nil
}

// webhookSetWords say why a Telegram bot's presses do not reach Beacon.
const webhookSetWords = "the bot has a webhook set, so Telegram delivers its button presses there and none to Beacon; " +
	"Beacon leaves the webhook alone: delete it (deleteWebhook) or give Beacon a bot of its own"

// ---- Receiving presses

// listener is the one poll of a Telegram bot, or the one Socket Mode connection of a Slack app, that the
// channels whose actions are on share.
type listener struct {
	typ, api, token string
	channels        []string // the ids of the channels it serves
	cancel          context.CancelFunc
	state, err      string
}

// listeners are the running listeners, by type and a digest of the address and the token, and how long
// they wait (zero: their defaults; tests shorten them).
type listeners struct {
	mu       sync.Mutex
	running  map[string]*listener
	wg       sync.WaitGroup // every listener started, until it has stopped
	telegram telegram.Timings
	slack    slack.Timings
}

func listenerKey(typ, api, token string) string {
	sum := sha256.Sum256([]byte(typ + "\x00" + api + "\x00" + token))
	return typ + ":" + hex.EncodeToString(sum[:8])
}

// wanted are the listeners the channels whose actions are on need now, with the channels each serves.
// A channel that is off needs none.
func (s *Service) wanted() map[string]*listener {
	out := map[string]*listener{}
	for _, c := range s.d.Store.Channels() {
		if c.Disabled || !channelActionsOn(c) {
			continue
		}
		sec, err := s.unseal(c)
		if err != nil {
			continue
		}
		l := &listener{typ: c.Type}
		switch c.Type {
		case "telegram":
			l.api, l.token = get(c.Settings, "api_url", telegram.DefaultAPI), sec["bot_token"]
		case "slack":
			l.api, l.token = apiURLs["slack"], sec["app_token"]
		}
		if l.token == "" {
			continue
		}
		key := listenerKey(l.typ, l.api, l.token)
		if have, ok := out[key]; ok {
			l = have
		} else {
			out[key] = l
		}
		l.channels = append(l.channels, c.ID)
	}
	return out
}

// listen starts the listeners the channels need and stops those they no longer do. Run calls it each
// round, with the leading instance's context.
func (s *Service) listen(ctx context.Context) {
	want := s.wanted()
	s.act.mu.Lock()
	defer s.act.mu.Unlock()
	if s.act.running == nil {
		s.act.running = map[string]*listener{}
	}
	for key, l := range s.act.running {
		if want[key] == nil {
			l.cancel()
			delete(s.act.running, key)
			s.d.Log.Info("stopped receiving actions from the chat", "type", l.typ, "channels", strings.Join(l.channels, ","))
		}
	}
	for key, l := range want {
		if have, ok := s.act.running[key]; ok {
			have.channels = l.channels
			continue
		}
		lctx, cancel := context.WithCancel(ctx)
		l.cancel, l.state = cancel, "connecting"
		s.act.running[key] = l
		switch l.typ {
		case "telegram":
			cl := &telegram.Client{API: l.api, Token: l.token}
			p := &telegram.Poller{Client: cl, State: func(st string, err error) { s.listenerState(key, st, err) },
				Press: func(ctx context.Context, q telegram.CallbackQuery) { s.telegramPress(ctx, key, cl, q) }, Timings: s.act.telegram}
			s.act.wg.Go(func() { p.Run(lctx) })
		case "slack":
			sock := &slack.Socket{Client: &slack.Client{API: l.api, Token: l.token}, State: func(st string, err error) { s.listenerState(key, st, err) },
				Press: func(ctx context.Context, in slack.Interaction) { s.slackPress(ctx, key, in) }, Timings: s.act.slack}
			s.act.wg.Go(func() { sock.Run(lctx) })
		}
	}
}

// stopListening stops every listener, and waits for them: the instance no longer leads.
func (s *Service) stopListening() {
	s.act.mu.Lock()
	for key, l := range s.act.running {
		l.cancel()
		delete(s.act.running, key)
	}
	s.act.mu.Unlock()
	s.act.wg.Wait()
}

// listenerState records how a listener goes, and says so in the log when that changes; never a token.
func (s *Service) listenerState(key, state string, err error) {
	s.act.mu.Lock()
	l, ok := s.act.running[key]
	if !ok {
		s.act.mu.Unlock()
		return
	}
	words := ""
	switch {
	case state == telegram.WebhookSet:
		words = webhookSetWords
	case state == telegram.Conflict:
		words = "another program takes this bot's updates with getUpdates; only one may"
	case err != nil:
		words = err.Error()
	}
	changed := l.state != state || l.err != words
	l.state, l.err = state, words
	typ, chans := l.typ, strings.Join(l.channels, ",")
	s.act.mu.Unlock()
	if !changed {
		return
	}
	if state == telegram.Listening {
		s.d.Log.Info("receiving actions from the chat", "type", typ, "channels", chans)
		return
	}
	s.d.Log.Warn("actions from the chat cannot be received; trying again", "type", typ, "channels", chans, "state", state, "why", words)
}

// actionState is how receiving a channel's actions goes on this instance: empty when it receives none
// (its actions are off, or another instance leads).
func (s *Service) actionState(id string) (state, why string) {
	s.act.mu.Lock()
	defer s.act.mu.Unlock()
	for _, l := range s.act.running {
		if slices.Contains(l.channels, id) {
			return l.state, l.err
		}
	}
	return "", ""
}

// served is a channel whose actions are on, with its secrets.
type served struct {
	c   store.NotificationChannel
	sec map[string]string
}

// servingChannels are the channels whose actions are on that the listener key serves now.
func (s *Service) servingChannels(key string) []served {
	var out []served
	for _, c := range s.d.Store.Channels() {
		if c.Disabled || !channelActionsOn(c) {
			continue
		}
		sec, err := s.unseal(c)
		if err != nil {
			continue
		}
		api, token := get(c.Settings, "api_url", telegram.DefaultAPI), sec["bot_token"]
		if c.Type == "slack" {
			api, token = apiURLs["slack"], sec["app_token"]
		}
		if listenerKey(c.Type, api, token) == key {
			out = append(out, served{c, sec})
		}
	}
	return out
}

// telegramPress answers a press of a button on a bot's message: in a chat one of the bot's channels
// names, the bridge acts as the recipient who pressed asks; the message then says what was done
// and keeps the buttons left. A press of something not Beacon's is left alone.
func (s *Service) telegramPress(ctx context.Context, key string, cl *telegram.Client, q telegram.CallbackQuery) {
	p, ok := bridge.ParseChatData(q.Data)
	if !ok || q.Message == nil || s.d.Bridge == nil {
		return
	}
	actx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	chat := q.Message.Chat
	named := slices.ContainsFunc(s.servingChannels(key), func(x served) bool {
		id := strings.TrimSpace(x.c.Settings["chat_id"])
		return id == strconv.FormatInt(chat.ID, 10) || chat.Username != "" && strings.EqualFold(id, "@"+chat.Username)
	})
	if !named {
		_ = cl.AnswerCallbackQuery(actx, q.ID, i18n.T(s.lang(), "Unknown action"), true)
		return
	}
	p.Via, p.UserID = "telegram", strconv.FormatInt(q.From.ID, 10)
	a := s.d.Bridge.ChatAction(actx, p)
	if err := cl.AnswerCallbackQuery(actx, q.ID, a.Text, a.Refused); err != nil {
		s.d.Log.Warn("a press in Telegram could not be answered", "err", err)
	}
	if !a.Update {
		return
	}
	if err := cl.EditMessageText(actx, chat.ID, q.Message.MessageID, withState(q.Message.Text, a.State), telegramRows(a.Buttons, p.Group, p.Episode)); err != nil {
		s.d.Log.Warn("an alert's Telegram message could not be changed", "group", p.Group, "err", err)
	}
}

// slackPress answers a press of a button on an app's message: in the channel one of the app's channels
// names, the bridge acts as the recipient who pressed asks; the message then says what was done
// and keeps the buttons left, and anything else is said to the person who pressed alone.
func (s *Service) slackPress(ctx context.Context, key string, in slack.Interaction) {
	if s.d.Bridge == nil {
		return
	}
	channel := cmp.Or(in.Channel.ID, in.Container.ChannelID)
	ts := cmp.Or(in.Container.MessageTS, in.Message.TS)
	var bot string
	for _, x := range s.servingChannels(key) {
		if x.c.Type == "slack" && strings.TrimSpace(x.c.Settings["channel_id"]) == channel {
			bot = x.sec["bot_token"]
			break
		}
	}
	if bot == "" || ts == "" {
		return // not a channel of Beacon's: nobody to answer as
	}
	cl := slackClient(bot)
	actx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for _, act := range in.Actions {
		p, ok := bridge.ParseChatData(act.Value)
		if !ok {
			continue
		}
		p.Via, p.UserID = "slack", in.User.ID
		a := s.d.Bridge.ChatAction(actx, p)
		if a.Update {
			if err := cl.Update(actx, channel, ts, in.Message.Text, slack.Replace(in.Message.Blocks, a.State, slackButtons(a.Buttons, p.Group, p.Episode))); err != nil {
				s.d.Log.Warn("an alert's Slack message could not be changed", "group", p.Group, "err", err)
			}
		}
		if a.Refused {
			if err := cl.PostEphemeral(actx, channel, in.User.ID, a.Text); err != nil {
				s.d.Log.Warn("a press in Slack could not be answered", "err", err)
			}
		}
	}
}
