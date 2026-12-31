package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/openlinkos/beacon/internal/store"
)

// Notes are what people and agents leave on an alert group: what they found, what they did. The card shows the
// last one, the alert's page has them all, and the alert chat is told of each.

const (
	maxNote   = 2000 // characters in a note
	keepNotes = 100  // notes kept on a group; the audit log has every one
)

// PublicNote is what a note that begins with "public:" says on the public status pages; false for another.
func PublicNote(text string) (string, bool) {
	const prefix = "public:"
	text = strings.TrimSpace(text)
	if len(text) < len(prefix) || !strings.EqualFold(text[:len(prefix)], prefix) {
		return text, false
	}
	return strings.TrimSpace(text[len(prefix):]), true
}

// ErrPublicNote is a note for the status pages by whoever may only raise alerts.
var ErrPublicNote = errors.New("a note that begins with public: is shown on the status pages, which takes alerts:write; without it the note is for the team")

// AddNote leaves a note on an alert group, firing or resolved. The alert's page shows it; it is audited and
// echoed to the alert chat. A note does not acknowledge the group. The status pages publish none of whoever
// lacks alerts:write, even a page that publishes every note.
func (b *Bridge) AddNote(ctx context.Context, id string, who Actor, text string) (GroupView, error) {
	return b.addNote(ctx, id, who, text, nil)
}

func (b *Bridge) addNote(ctx context.Context, id string, who Actor, text string, episode *string) (GroupView, error) {
	text = clean(text, maxNote+1, true)
	switch {
	case text == "":
		return GroupView{}, fmt.Errorf("%w: the note is empty; say what was found or done", ErrBadInput)
	case utf8.RuneCountInString(text) > maxNote:
		return GroupView{}, fmt.Errorf("%w: a note has at most %d characters", ErrBadInput, maxNote)
	}
	private := false
	if who.Key != "" { // none: Beacon itself, for a person's press in the chat
		p, ok := b.caller(who)
		private = !ok || !p.Has("alerts:write")
	}
	if _, public := PublicNote(text); public && private {
		return GroupView{}, ErrPublicNote
	}
	b.mu.Lock()
	defer b.release(ctx)
	g, ok := b.d.Store.Group(id)
	if !ok {
		return GroupView{}, ErrNotFound
	}
	if episode != nil && g.Episode != *episode {
		return GroupView{}, ErrEpisodeChanged
	}
	now := b.now()
	g.Notes = append(g.Notes, store.Note{By: who.Name, Via: who.Via, Text: text, At: now, Run: who.Run, Reason: who.Reason, Private: private})
	recordParticipation(&g, who, "note", now)
	if len(g.Notes) > keepNotes {
		g.Notes = g.Notes[len(g.Notes)-keepNotes:]
	}
	b.showCard(&g) // which has the last note
	if err := b.saveGroup(g); err != nil {
		return GroupView{}, err
	}
	_ = b.d.Store.Audit(store.AuditEntry{Run: who.Run, Reason: who.Reason, Time: b.now(), Actor: who.Name, Via: who.Via, Action: "add_note", Target: g.ID, Detail: clean(text, 500, false)})
	b.echo(ctx, b.t("%s left a note on \"%s\" via %s: %s", who.Name, chatSafe(b.title(&g)), b.viaName(who.Via), chatSafe(text)))
	return b.view(who.Lang, &g), nil
}
