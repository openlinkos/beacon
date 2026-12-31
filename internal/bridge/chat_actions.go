package bridge

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
)

// Chat actions: the buttons on an alert's message in a chat besides the Feishu app's cards (the Telegram
// and Slack notification channels that accept actions), pressed by someone the chat names by its own
// user id. They are a card's buttons, and do what a card's do, for the same people: the recipients
// (config.OnCaller), each known to the chat by the id the settings give them there.

// ChatButton is a button on an alert's message in a chat: an action and, for a silence, how long.
type ChatButton struct {
	Label  string
	Action string        // ack or silence
	For    time.Duration // a silence's, or UntilResolved
}

// chatPrefix starts the data of every button Beacon puts on a message.
const chatPrefix = "beacon:"

// Data is what the button carries back when pressed: beacon:ack:<group>:<episode>, or
// beacon:silence:<group>:<episode>:1h, with resolved for the time of one until the alert resolves. It fits in
// Telegram's 64 bytes for a button's data.
func (c ChatButton) Data(group, episode string) string {
	out := chatPrefix + c.Action + ":" + group + ":" + episode
	switch {
	case c.Action != "silence":
	case c.For == UntilResolved:
		out += ":" + resolvedWord
	default:
		out += ":" + config.Duration(c.For).String()
	}
	return out
}

// ChatPress is a press of one of those buttons in the chat Via (telegram or slack), by the user that
// chat knows as UserID.
type ChatPress struct {
	Via     string
	UserID  string
	Action  string
	Group   string
	Episode string
	For     time.Duration
}

// ParseChatData reads a button's data (ChatButton.Data) back into a press, or reports that it is not
// one of Beacon's buttons.
func ParseChatData(data string) (ChatPress, bool) {
	rest, ok := strings.CutPrefix(data, chatPrefix)
	if !ok {
		return ChatPress{}, false
	}
	parts := strings.Split(rest, ":")
	p := ChatPress{}
	switch {
	case len(parts) == 3 && parts[0] == "ack":
	case len(parts) == 4 && parts[0] == "silence":
		d, err := SilenceTime(parts[3])
		if err != nil {
			return ChatPress{}, false
		}
		p.For = d
	default:
		return ChatPress{}, false
	}
	p.Action, p.Group, p.Episode = parts[0], parts[1], parts[2]
	if p.Group == "" || p.Episode == "" {
		return ChatPress{}, false
	}
	return p, true
}

// ChatAnswer is what a chat shows after a press: a few words for whoever pressed (Refused when nothing
// was done), and, with Update, what the alert's message now says of its handling and the buttons left on
// it.
type ChatAnswer struct {
	Text    string
	Refused bool
	Update  bool
	State   []string
	Buttons []ChatButton
}

// ChatButtons are the buttons an alert's message in a chat carries for the group as it is now, those a
// card offers: acknowledge while nobody has, and silence while none holds. None once
// it has resolved, nor for an episode other than the group's current one.
func (b *Bridge) ChatButtons(id, episode string) []ChatButton {
	g, ok := b.d.Store.Group(id)
	if !ok || episode == "" || g.Episode != episode {
		return nil
	}
	return b.chatButtons(&g)
}

func (b *Bridge) chatButtons(g *store.Group) []ChatButton {
	if !g.Firing() {
		return nil
	}
	var out []ChatButton
	if !g.Ack.StopsEscalation() {
		out = append(out, ChatButton{Label: b.t("Acknowledge"), Action: "ack"})
	}
	if !g.Silence.Pauses(b.now()) {
		out = append(out,
			ChatButton{Label: b.t("Silence 1h"), Action: "silence", For: time.Hour},
			ChatButton{Label: b.t("Silence 4h"), Action: "silence", For: 4 * time.Hour},
			ChatButton{Label: b.t("Silence 24h"), Action: "silence", For: 24 * time.Hour},
			ChatButton{Label: b.t("Silence until resolved"), Action: "silence", For: UntilResolved})
	}
	return out
}

// chatState is what an alert's message in a chat says of its handling: who acknowledged it and until
// when it is silenced, as a card does; once it has resolved, when.
func (b *Bridge) chatState(g *store.Group) []string {
	if !g.Firing() {
		return []string{b.t("Resolved at %s after %s", b.clock(g.ResolvedAt), b.dur(g.ResolvedAt.Sub(g.StartsAt)))}
	}
	return b.handling(g, b.now(), func(s string) string { return s })
}

// chatNames are the chats whose buttons ChatAction takes, by the name a silence's comment gives them.
var chatNames = map[string]string{"telegram": "Telegram", "slack": "Slack"}

// ChatAction answers a press of a button on an alert's message in a chat. Only the recipients may
// act; anyone else is answered so, and nothing is done. What a press does goes the way a card's click
// does (act): it is audited with the person and the chat (via telegram or slack), the Feishu card, when
// the alert has one, shows it, and the alert chat is told.
func (b *Bridge) ChatAction(ctx context.Context, p ChatPress) ChatAnswer {
	chat, known := chatNames[p.Via]
	person, ok := b.rt().Config.OnCallerIn(p.Via, p.UserID)
	if !known || !ok {
		return ChatAnswer{Text: b.t("Only recipients can act on alerts"), Refused: true}
	}
	b.mu.Lock()
	defer b.release(ctx)
	g, ok := b.d.Store.Group(p.Group)
	if !ok {
		return ChatAnswer{Text: b.t("Alert not found"), Refused: true}
	}
	if p.Episode == "" || p.Episode != g.Episode {
		return ChatAnswer{Text: b.t("This message is out of date: use the latest one."), Refused: true}
	}
	if !g.Firing() {
		return ChatAnswer{Text: b.t("This alert has already resolved"), Refused: true, Update: true, State: b.chatState(&g)}
	}
	who := Actor{Name: person.Name, Via: p.Via}
	text, takenFrom, err := b.act(ctx, &g, who, p.Action, "", p.For, "from the "+chat+" message")
	switch {
	case errors.Is(err, errUnknownAction):
		return ChatAnswer{Text: b.t("Unknown action"), Refused: true}
	case err != nil:
		b.d.Log.Error("silence failed", "group", g.ID, "via", p.Via, "err", err)
		return ChatAnswer{Text: b.t("Could not silence: %s", err.Error()), Refused: true}
	}
	b.showCard(&g)
	if err := b.d.Store.PutGroup(g); err != nil {
		b.d.Log.Error("save group", "err", err)
	} else {
		b.submitNewPushoverCancellation(&g)
	}
	b.auditAct(&g, who, p.Action, takenFrom)
	switch {
	case takenFrom != "":
		b.echo(ctx, b.t("%s took over \"%s\" from %s via %s", who.Name, b.title(&g), takenFrom, chat))
	case p.Action == "ack":
		b.echo(ctx, b.t("%s acknowledged \"%s\" via %s", who.Name, b.title(&g), chat))
	case p.For == UntilResolved:
		b.echo(ctx, b.t("%s silenced \"%s\" until resolved via %s", who.Name, b.title(&g), chat))
	default:
		b.echo(ctx, b.t("%s silenced \"%s\" for %s via %s", who.Name, b.title(&g), b.dur(p.For), chat))
	}
	return ChatAnswer{Text: text, Update: true, State: b.chatState(&g), Buttons: b.chatButtons(&g)}
}
