package vault

import (
	"cmp"
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Links: a credential Beacon keeps for its own use (a database's login, a cluster's token, a notification
// channel's secret) that comes from a vault item, so that it is changed once.
//
// The place that uses the credential keeps a copy, sealed in its own store, and never asks the vault when it
// uses it: an alert goes out while the vault is closed. The vault pushes: when a linked item changes, its new
// value goes to every place linked to it, and a sweep (SweepLinks) retries what did not arrive. A link is a row
// under the vault's signed head: the item and which of its fields, the place with the destination and the
// registration it had, who made it and with which credential, and what became of the last push.
//
// # For a package that has such a place
//
// Implement LinkPlace, one value for each kind of place, and register it before Beacon serves anyone:
//
//	vlt.RegisterPlace("database", bastion.databasePlace())
//
// vlt may be nil (a standby has no open vault): every method here takes that, Link with ErrState.
//
// Keep LinkValue.Link beside the sealed value, in the same record: the link's mark. It is what makes the rest
// safe, whatever fails in between:
//
//   - Link and Apply write the value and the mark in one transaction of the place's own.
//   - Whatever types a value, changes where the value is sent or how it gets there (the address, the server, the
//     machine it goes through, TLS checks switched off), or removes the place writes the record WITHOUT the
//     mark, in that same transaction. A place that keeps its value over such a change has the person type it
//     again or link it again, as it does today.
//   - Whatever stores a value of a link, the save of Link as much as Apply, writes nothing unless LinkValue.Fits
//     takes what is there, read in that same transaction before anything of it changes: the destination and the
//     registration are those of the value and, but for a link that is being made (First), the mark is still
//     LinkValue.Link. A place that this save adds has nothing there to ask about.
//   - Apply without First changes the value alone, never where it goes. When the value is an address itself, or
//     holds one (a webhook's), the registration has its scheme, host and port, and a new value that would change
//     them is ErrOtherAddress: whoever may change the place links it again.
//
// So a place that was moved, or has a typed value, gets nothing from the item, even when the move comes at the same
// moment as a push or as the link itself; and whoever changes an item sends nothing to a server of their own.
//
// Who links a place says where they saw it send the credential (LinkInput.Destination), so every GET of a place
// answers At.Destination, for its secret fields without a value too. Link refuses with ErrPlaceMoved when that is
// not where it sends now.
//
// A field the place keeps sealed and never shows again is marked in what Takes answers (LinkField.Sealed). Only
// such a one gets what the item keeps secret, which the vault itself sees to, at the link and at every push.
//
// The write route takes FromItem (vault_item, vault_fields, destination) in place of the typed secret and refuses
// both at once. It checks what it checks today, whoever may change the place included, and then calls
//
//	view, err := vlt.Link(ctx, p, via, in.FromItem.Input("database", id, name),
//		func(ctx context.Context, v vault.LinkValue) (vault.At, error) {
//			// the route's own save, with v.Fields for the typed values and v.Link as the mark, and v.Fits(what was
//			// there) in its transaction
//			return at, err // the place as it is now, At.Link the mark
//		})
//
// so one request adds a database or a channel with its credential, or none of it. For a place that is new and
// gets its id in the save, Place is "" and At.ID says it. The save's own errors come back as they are, unless
// one holds a secret of the item. Under store.Rehearsal the save is called too, so that the route's checks run
// with the values, and must stop where it stops today: nothing is linked and nothing recorded. A request that
// links several places (two secrets of one channel) calls Link for the next inside the save of the one before,
// in the order of their ids.
//
// After every other change of a place that may have taken its mark away (a value typed, the destination changed,
// the place removed), once it is stored, call
//
//	vlt.LinkEnded(ctx, p, via, "database", id)
//
// It looks for itself whether the mark is gone, so a call too many does nothing, and a missed one is made up for
// by the sweep. To show where a place's value comes from, PlaceLinks has the links of a kind by their place.
//
// Locks: the vault calls a place with none of its own locks held and outside any transaction. A place calls
// Link, LinkEnded, EndLink and PlaceLinks the same way: with no lock of its own held, and never from inside a
// transaction, a save or Apply (Link in a save, as above, is the one exception). Otherwise each waits for the
// other for ever. Apply and Clear do nothing but store: they reach no network, and end when their context does.
// The vault waits placeTime for a place and goes on without it.

// LinkPlace is a kind of place whose credential may come from an item. The id is the place's own: one that is
// never given to another thing, or whose registration then differs, and that names one credential (a channel
// with two secrets has two places, CHANNEL/FIELD).
type LinkPlace interface {
	// Describe says what is at id now; ErrNoPlace when nothing is, and only then: a link whose place is not there
	// ends, so what could not be read is any other error.
	Describe(id string) (At, error)
	// List says of every place of this kind that holds a credential, typed or linked, what Describe does.
	List() ([]At, error)
	// Takes says which of the item's fields go to which of the place's own (LinkFields helps). asked is what the
	// caller named, the item's field by the place's, or none for the usual ones; the error, best InvalidLink,
	// says what the place takes instead. id is "" for a place that is new. Those the place never shows are Sealed.
	Takes(id, itemType string, asked map[string]string) ([]LinkField, error)
	// MayChange is nil when p may change what is at id, as the place's own route decides it, and otherwise what
	// that route refuses with: for who may not see it the same as when it is not there. It is asked again at
	// each push for whoever made the link, read afresh, whose console session or token's secret p then lacks. What
	// could not be read is ErrPlaceUnread, which refuses nobody.
	MayChange(p store.Principal, id string) error
	// Apply stores v at id with its mark, or nothing: ErrPlaceTaken, ErrPlaceMoved (LinkValue.Fits), ErrOtherAddress
	// or ErrNoPlace. Any other error is one the vault tries again after.
	Apply(ctx context.Context, id string, v LinkValue) error
	// Clear takes the mark link off what is at id, if it is still there. The value stays and works on, as a
	// typed one: a link that is ended takes nothing out of service.
	Clear(ctx context.Context, id, link string) error
}

// PlaceWords is a LinkPlace that names its places in words of Beacon's own, as the settings do. At.Name then has them
// in English, for the records and the API, and Words says such a name in the reader's language. It looks nothing up.
type PlaceWords interface {
	Words(lang i18n.Lang, name string) string
}

// At is what is at a place's id now. None of it is a secret: it is kept in the clear, recorded and shown to
// whoever sees the item.
type At struct {
	ID   string
	Name string // as people know it: "orders / app"
	// Destination is where the value is sent, as people read it: "db.example.com:5432". When the value is
	// itself the address (a webhook's), it is what kind of service that is. Whoever sees the place is shown it.
	Destination string
	// Registration is whatever else makes it the same place, never shown: when it was registered, and a digest
	// of the settings that decide who receives the value and that Destination does not say, a keyed one of the
	// server when that is a secret itself.
	Registration string
	Version      int64  // of the place, as its own route takes it in if_version; 0 where it has none
	Link         string // the mark of the link its value came by; "" for a typed one
	SetBy        string // who gave the value, or whose change of the item did
	SetAt        time.Time
}

// LinkField is a field of an item that a place takes as one of its own.
type LinkField struct {
	To string `json:"to"` // the place's
	// From is the item's: password, username, secret, private_key or a custom field's name; "" for the item's
	// own secret, as in SecretField.
	From string `json:"from"`
	// Optional fields are left out of LinkValue.Fields when the item has none.
	Optional bool `json:"optional,omitempty"`
	// Sealed is a field the place keeps sealed and never shows again: a password, a token. Any other (a user name,
	// a host) is shown to whoever sees the place, so it gets no more than whoever sees the item is shown.
	Sealed bool `json:"sealed,omitempty"`
}

// LinkFields answers Takes for a place that takes want: each from the field asked for it, or its own From. Those
// that are not Optional and have no From are to be asked for.
func LinkFields(asked map[string]string, want ...LinkField) ([]LinkField, error) {
	names := make([]string, 0, len(want))
	out := slices.Clone(want)
	for i := range out {
		names = append(names, out[i].To)
		if from, ok := asked[out[i].To]; ok {
			out[i].From, out[i].Optional = strings.TrimSpace(from), false
		}
	}
	for to := range asked {
		if !slices.Contains(names, to) {
			return nil, inputErr("vault_fields has no " + quoteName(to) + " here: it names the item's field for " + strings.Join(names, ", "))
		}
	}
	return out, nil
}

// Unread is err, for which a place could not be read, as MayChange answers it.
func Unread(err error) error { return fmt.Errorf("%w: %w", ErrPlaceUnread, err) }

// InvalidLink is a refusal of what a link was asked to be; msg says what to put right, and never holds a secret.
func InvalidLink(msg string) error { return inputErr(msg) }

// FromItem is what a place's write route takes in place of a typed secret.
type FromItem struct {
	Item string `json:"vault_item,omitempty"`
	// Fields names the item's field for each of the place's; none for the usual ones.
	Fields map[string]string `json:"vault_fields,omitempty"`
	// Destination is LinkInput's.
	Destination string `json:"destination,omitempty"`
}

// Set reports whether anything of f was given.
func (f FromItem) Set() bool { return f.Item != "" || len(f.Fields) > 0 || f.Destination != "" }

// Input is the link f asks for, of the place id, which people call name.
func (f FromItem) Input(kind, id, name string) LinkInput {
	return LinkInput{Item: f.Item, Kind: kind, Place: id, Fields: f.Fields, Destination: f.Destination, Name: name}
}

// LinkInput links a place to an item.
type LinkInput struct {
	Item   string            `json:"item_id"`
	Kind   string            `json:"kind"`
	Place  string            `json:"place"`
	Fields map[string]string `json:"fields,omitempty"`
	// Destination is where the place sends its credential as whoever links it was shown (At.Destination). When it
	// sends it elsewhere by now, nothing is linked. A place that is not there yet has none.
	Destination string `json:"destination,omitempty"`
	// IfVersion is the version (At.Version) they were shown, if it matters. A place's own route checks its own.
	IfVersion int64 `json:"if_version,omitempty"`
	// Name is what the records call a place that is not there yet.
	Name string `json:"-"`
	// New is a place the request adds, in place of what may be there under its id: the request says itself where it
	// sends the credential.
	New bool `json:"-"`
}

// LinkValue is what a place stores for a link.
type LinkValue struct {
	Link string // the mark to keep beside the value
	// First is a link that is being made: it takes the place of whatever is there.
	First bool
	// Destination and Registration are those the place had when it was linked or, for First, when whoever links it
	// was asked where they saw it send the credential; empty for a place there was not.
	Destination, Registration string
	Fields                    map[string]string // by the place's own names (LinkField.To)
	By                        string            // who gave the value: whoever made the link, or changed the item since
	As                        store.Principal   // for First, whoever makes the link
}

// String keeps the values out of whatever prints v.
func (v LinkValue) String() string { return "the value of link " + v.Link }

// GoString is String, for %#v.
func (v LinkValue) GoString() string { return v.String() }

// Fits says whether v may be stored where at is, as it was before: read in the transaction that stores v.
func (v LinkValue) Fits(at At) error {
	switch {
	case !v.First && at.Link != v.Link:
		return ErrPlaceTaken
	case at.Destination != v.Destination || at.Registration != v.Registration:
		return ErrPlaceMoved
	}
	return nil
}

// Stays says whether at, the place as it would be with v, still sends its credential where it was linked. Only
// whoever links a place gives it a value that is another address.
func (v LinkValue) Stays(at At) error {
	if !v.First && (at.Destination != v.Destination || at.Registration != v.Registration) {
		return ErrOtherAddress
	}
	return nil
}

var (
	// ErrNoPlace means that nothing is at a place's id.
	ErrNoPlace = errors.New("there is nothing at this place")
	// ErrPlaceTaken means that a place has another value than its link's: one was typed, or another item linked.
	ErrPlaceTaken = errors.New("this place has another value than the link's")
	// ErrPlaceMoved means that a place sends its value elsewhere than when it was linked, or than whoever links it
	// was shown.
	ErrPlaceMoved = errors.New("this place sends its credential elsewhere now; read it again, and link it if the item's value may go there")
	// ErrPlaceUnread means that what is at a place could not be read now, which says nothing of what is there.
	ErrPlaceUnread = errors.New("this place could not be read")
	// ErrOtherAddress means that the item's new value would have a place send to another server.
	ErrOtherAddress = errors.New("the item's value is another address now than the one that was linked")
	// ErrLinked refuses to trash an item that places are linked to.
	ErrLinked = errors.New("this item is used by what it is linked to; unlink it there first")
	// ErrTooManyLinks refuses one more link of an item.
	ErrTooManyLinks = errors.New("an item is linked to 50 places at most; unlink one of them, or keep the credential in another item too")
)

// Why a place does not have the item's value (LinkView.Reason).
const (
	LinkMaker       = "maker"         // who made the link is gone or disabled, or the credential they made it with ended
	LinkMakerItem   = "maker_item"    // they may not read the item any more
	LinkMakerPlace  = "maker_place"   // they may not change the place any more
	LinkMoved       = "moved"         // the place sends the value elsewhere than when it was linked
	LinkReprompt    = "item_reprompt" // the item asks for its reader's password each time now
	LinkNoField     = "item_field"    // the item has no such field any more
	LinkHidden      = "item_hidden"   // the item keeps the field secret now, and the place shows it
	LinkAddress     = "address"       // the item's value is another address now
	LinkItemGone    = "item_gone"     // the item is in the trash, or cannot be verified
	LinkRefused     = "refused"       // the place did not store it
	LinkUnavailable = "unavailable"   // the place could not be read
	LinkAgain       = "relink"        // any that is about the item, for who may not see it
)

const (
	linkCurrent = "current" // LinkView.State
	linkBehind  = "behind"
	maxPlaceID  = 300
	maxLinks    = 50            // of an item: a change of it goes to each of them
	auditScope  = "status:read" // reads the operation log, which says who changed what
)

// reasonWords is a reason as people read it.
func reasonWords(lang i18n.Lang, reason string) string {
	switch reason {
	case LinkMaker:
		return i18n.T(lang, "whoever linked it has no working account or credential any more")
	case LinkMakerItem:
		return i18n.T(lang, "whoever linked it may not read the item any more")
	case LinkMakerPlace:
		return i18n.T(lang, "whoever linked it may not change this place any more")
	case LinkMoved:
		return i18n.T(lang, "its address is not the one that was linked")
	case LinkReprompt:
		return i18n.T(lang, "the item asks for a password each time")
	case LinkNoField:
		return i18n.T(lang, "the item has no such field any more")
	case LinkHidden:
		return i18n.T(lang, "the item keeps this field hidden now")
	case LinkAddress:
		return i18n.T(lang, "the address in the item is another one now")
	case LinkItemGone:
		return i18n.T(lang, "the item is not available")
	case LinkRefused:
		return i18n.T(lang, "the value was not accepted there")
	case LinkUnavailable:
		return i18n.T(lang, "it could not be reached")
	case LinkAgain:
		return i18n.T(lang, "it has to be linked again")
	}
	return ""
}

// linkRow is a link as stored, under the signed head.
type linkRow struct {
	ID           string      `json:"id"`
	Item         string      `json:"item"`
	ItemCreated  time.Time   `json:"item_created"` // so another item under the id gets no link
	Fields       []LinkField `json:"fields"`
	Kind         string      `json:"kind"`
	Place        string      `json:"place"`
	Name         string      `json:"name"`
	Destination  string      `json:"destination,omitempty"`
	Registration string      `json:"registration,omitempty"`
	// Maker and Cred are who made it (store.Principal.Key and Cred); no Maker once they were removed.
	Maker     string    `json:"maker,omitempty"`
	Cred      string    `json:"cred,omitempty"`
	CreatedBy string    `json:"created_by"`
	Created   time.Time `json:"created"`
	// Pending is a link that is being made: the place has not said yet that it has the value.
	Pending bool `json:"pending,omitempty"`
	// Revision is the item's that the place has the value of, Digest a keyed digest of that value, and Pushed when
	// it got it.
	Revision int64     `json:"revision,omitempty"`
	Digest   []byte    `json:"digest,omitempty"`
	Pushed   time.Time `json:"pushed,omitzero"`
	// Reason is why the place does not have the value of the item's revision Tried, "" when it has; Tries counts
	// how often the place did not take it, and Next is when it is asked again.
	Reason string    `json:"reason,omitempty"`
	Tried  int64     `json:"tried,omitempty"`
	Tries  int       `json:"tries,omitempty"`
	Next   time.Time `json:"next,omitzero"`
}

// at is the place as the vault's records name it: "database orders / app (db.example.com:5432)".
func (l *linkRow) at() string {
	name := l.Kind + " " + cmp.Or(l.Name, l.Place, "(new)")
	if l.Destination != "" {
		name += " (" + l.Destination + ")"
	}
	return name
}

// nameOf is the name of l's place in the language of the chat.
func (st *state) nameOf(l *linkRow) string {
	if p, ok := st.s.placeOf(l.Kind).(PlaceWords); ok {
		return p.Words(st.lang, l.Name)
	}
	return l.Name
}

// fieldNames are the item's fields the link takes.
func (l *linkRow) fieldNames() string {
	var names []string
	for _, f := range l.Fields {
		names = append(names, f.From)
	}
	return strings.Join(names, ", ")
}

// LinkView is a link as whoever sees the item, or the place, sees it. It says nothing of the value. For who does not
// see the item it says nothing of that either: that the place's value comes from one, and whether it is up to date.
type LinkView struct {
	ID string `json:"id"`
	// ItemID, ItemName, Revision, PushedAt and CreatedAt are left out for who does not see the item.
	ItemID      string      `json:"item_id,omitempty"`
	ItemName    string      `json:"item_name,omitempty"`
	Kind        string      `json:"kind"`
	Place       string      `json:"place"`
	Name        string      `json:"name"`
	Destination string      `json:"destination,omitempty"`
	Fields      []LinkField `json:"fields"`
	// State is current when the place has the item's value, and behind when it does not: Reason and Message say
	// why, or nothing while the value is on its way.
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message,omitempty"`
	Revision  int64     `json:"revision,omitempty"` // of the item, that the place has the value of
	PushedAt  time.Time `json:"pushed_at,omitzero"`
	CreatedAt time.Time `json:"created_at,omitzero"`
	// CreatedBy is left out for who sees neither the item nor who changes what in the operation log.
	CreatedBy string `json:"created_by,omitempty"`
}

// linkView is l for who sees its item.
func (st *state) linkView(l *linkRow) LinkView {
	v := LinkView{ID: l.ID, Kind: l.Kind, Place: l.Place, Name: l.Name, Destination: l.Destination, Fields: slices.Clone(l.Fields), State: linkCurrent,
		Reason: l.Reason, Message: reasonWords(i18n.EN, l.Reason), Revision: l.Revision, PushedAt: l.Pushed, CreatedAt: l.Created, CreatedBy: l.CreatedBy}
	it := st.item(l.Item)
	if l.Reason != "" || it != nil && it.Version != l.Revision {
		v.State = linkBehind
	}
	if it != nil {
		v.ItemID, v.ItemName = it.ID, it.Name
	}
	return v
}

// placeLink is l for p, who sees its place and not its item. A change of the item that leaves the value as it was does
// not show, nor does what the item has against a push.
func (st *state) placeLink(l *linkRow, p store.Principal) LinkView {
	v := LinkView{ID: l.ID, Kind: l.Kind, Place: l.Place, Name: l.Name, Destination: l.Destination, Fields: []LinkField{}, State: linkCurrent, Reason: l.Reason}
	switch l.Reason {
	case "":
		if it := st.item(l.Item); it != nil && it.Version != l.Revision {
			if values, _, err := st.s.linkValues(it, l.Fields); err != nil || !hmac.Equal(st.s.linkDigest(l.ID, values), l.Digest) {
				v.State = linkBehind
			}
		}
	case LinkMoved, LinkRefused, LinkUnavailable: // of the place
		v.State = linkBehind
	default:
		v.State, v.Reason = linkBehind, LinkAgain
	}
	v.Message = reasonWords(i18n.EN, v.Reason)
	if seesWho(p) {
		v.CreatedBy = l.CreatedBy
	}
	return v
}

// seesWho reports whether p may see who changes the places, as the operation log shows it.
func seesWho(p store.Principal) bool { return p.Has(auditScope) || p.ReadsEveryRecord() }

// ShowsWho reports whether p may be told who gave a place its value, and when: of a value that came by a link (mark),
// which p sees as l (nil: not at all), that is who changed the item.
func ShowsWho(p store.Principal, mark string, l *LinkView) bool {
	return mark == "" || l != nil && l.ItemID != "" || seesWho(p)
}

// linksOf are the links to item, the oldest first; with those that are being made when pending.
func (st *state) linksOf(item string, pending bool) []*linkRow {
	var out []*linkRow
	for _, l := range st.links {
		if l.Item == item && (pending || !l.Pending) {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b *linkRow) int { return cmp.Or(a.Created.Compare(b.Created), strings.Compare(a.ID, b.ID)) })
	return out
}

// itemLinks are an item's links as whoever sees it sees them.
func (st *state) itemLinks(it *itemRow) []LinkView {
	var out []LinkView
	for _, l := range st.linksOf(it.ID, false) {
		out = append(out, st.linkView(l))
	}
	return out
}

// unlinked refuses to trash an item that is linked.
func (st *state) unlinked(it *itemRow) error {
	links := st.linksOf(it.ID, true)
	if len(links) == 0 {
		return nil
	}
	var names []string
	for _, l := range links {
		names = append(names, cmp.Or(l.Name, l.Place, l.Kind))
	}
	more := ""
	if len(names) > 5 {
		names, more = names[:5], " and others"
	}
	return Refusal{Kind: ErrLinked, Text: "this item is used by " + strings.Join(names, ", ") + more + ": unlink it first, which whoever may edit the item can do"}
}

// behind are the links of the items this change saved whose places may not have their values, and who made it.
func (st *state) behind() (links []string, by doer) {
	for _, id := range slices.Compact(slices.Sorted(slices.Values(st.saved))) {
		for _, l := range st.linksOf(id, false) {
			if it := st.items[id]; it != nil && (l.Revision != it.Version || l.Reason != "") {
				links = append(links, l.ID)
			}
		}
	}
	if by = beaconItself; len(st.audit) > 0 {
		by = doer{st.audit[0].Actor, st.audit[0].OnBehalf, st.audit[0].Via}
	}
	return links, by
}

// doer is who the records of a link name: whoever made the change that a push follows, or Beacon itself.
type doer struct{ actor, onBehalf, via string }

var beaconItself = doer{actor: "beacon", via: "system"}

func doerOf(p store.Principal, via string) doer {
	d := doer{actor: p.Name(), via: via}
	if p.Agent != "" {
		d.onBehalf = p.User
	}
	return d
}

// did is a record of what d did, or caused, with the link l, for whoever sees its item.
func (d doer) did(action string, l *linkRow, what string) events.Event {
	return marked(events.Event{Actor: d.actor, OnBehalf: d.onBehalf, Via: d.via, Action: action, Object: l.Item, Detail: what}, store.VaultShared)
}

func (st *state) saveLink(l *linkRow) error {
	st.links[l.ID] = l
	return st.save(linkKey+l.ID, l)
}

func (st *state) dropLink(id string) {
	delete(st.links, id)
	st.drop(linkKey + id)
}

// linkable is nil when w may link it: whoever says where a value goes receives it, so a link takes what reading the
// item does. A personal vault's items are its person's alone, and one that asks for a password each time gives no
// value to what has no password to enter.
func (st *state) linkable(w who, it *itemRow) error {
	switch {
	case it == nil || !st.visible(w, it) || !it.Deleted.IsZero():
		return w.notFound()
	case it.Owner != "":
		return inputErr("only an item in a collection can be linked; share this one with a collection first")
	case !st.itemAccess(w, it).canSecrets():
		return st.unreadable(w, it)
	case it.Reprompt:
		return inputErr("this item asks for a password each time, so it cannot be linked")
	}
	return nil
}

// RegisterPlace has the vault push to places of kind through p. It is called before the service serves anyone.
func (s *Service) RegisterPlace(kind string, p LinkPlace) {
	if s == nil {
		return
	}
	s.smu.Lock()
	defer s.smu.Unlock()
	if s.places == nil {
		s.places = map[string]LinkPlace{}
	}
	s.places[kind] = p
}

func (s *Service) placeOf(kind string) LinkPlace {
	s.smu.RLock()
	defer s.smu.RUnlock()
	return s.places[kind]
}

// SaveLinked is a place's own save with an item's values in place of typed ones. It returns the place as it is
// then.
type SaveLinked func(ctx context.Context, v LinkValue) (At, error)

// Link links a place to an item and gives it the item's value. It needs what linkable asks of the item, and the
// right to change the place: with save, the place's own route has checked that and stores the value itself, with
// whatever else it changes; without, the vault asks the place (MayChange) and has it store the value (Apply). A place
// that is there gets it only while it sends its credential where in says that p saw it (seen), and in the transaction
// that stores it again (LinkValue.Fits). The record is committed before the value is unsealed. A link the place had
// ends.
func (s *Service) Link(ctx context.Context, p store.Principal, via string, in LinkInput, save SaveLinked) (LinkView, error) {
	if s == nil {
		return LinkView{}, ErrState
	}
	place := s.placeOf(in.Kind)
	switch {
	case p.Device():
		return LinkView{}, ErrDenied
	case place == nil:
		return LinkView{}, inputErr("nothing of the kind " + quoteName(in.Kind) + " can be linked")
	case in.Place == "" && save == nil || !lineOK(in.Place, maxPlaceID):
		return LinkView{}, inputErr("name the place to link")
	}
	if err := s.limits.take("link:"+p.Key(), 60, 10*time.Minute); err != nil {
		return LinkView{}, err
	}
	if save == nil {
		if err := place.MayChange(p, in.Place); err != nil {
			if errors.Is(err, ErrPlaceUnread) {
				return LinkView{}, s.unread(ctx, in, err)
			}
			return LinkView{}, notHere(err, in, Refusal{Kind: ErrDenied, Text: err.Error()})
		}
	}
	var at At // as it is, where there is one
	if in.Place != "" && !in.New {
		var err error
		switch at, err = place.Describe(in.Place); {
		case err == nil:
			if err := seen(in, at, save == nil); err != nil {
				return LinkView{}, err
			}
		case !errors.Is(err, ErrNoPlace):
			return LinkView{}, s.unread(ctx, in, err)
		case save == nil:
			return LinkView{}, notHere(err, in, Refusal{})
		}
	}
	var failed error // what Apply said, asked for by the vault itself
	if save == nil {
		in.Name = at.Name
		save = func(ctx context.Context, v LinkValue) (At, error) {
			if store.Rehearsing(ctx) {
				return at, nil
			}
			if failed = place.Apply(ctx, in.Place, v); failed != nil {
				return At{}, failed
			}
			return place.Describe(in.Place)
		}
	}
	var typ string
	err := s.read(p, func(st *state, w who) error {
		it := st.item(in.Item)
		if err := st.linkable(w, it); err != nil {
			return err
		}
		typ = it.Type
		return nil
	})
	if err != nil {
		return LinkView{}, err
	}
	fields, err := place.Takes(in.Place, typ, in.Fields)
	if err != nil {
		if !errors.Is(err, ErrInput) {
			err = InvalidLink(err.Error())
		}
		return LinkView{}, err
	}
	if fields, err = tidyLinkFields(typ, fields); err != nil {
		return LinkView{}, err
	}
	ctx, tell := s.holdTells(ctx)
	defer tell()
	unlock := func() {}
	if in.Place != "" {
		if unlock, err = s.lockPlace(ctx, in.Kind, in.Place); err != nil {
			return LinkView{}, errBusy
		}
	}
	out, again, err := s.makeLink(ctx, p, via, in, LinkValue{First: true, Destination: at.Destination, Registration: at.Registration, As: p}, fields, save)
	unlock()
	if again { // the item changed while the place stored the value it had
		s.push(ctx, out.ID, beaconItself, false)
	}
	if failed != nil && err != nil {
		s.d.Log.ErrorContext(ctx, "a place did not store the value of an item", "kind", in.Kind, "place", in.Place, "err", err)
		err = notHere(err, in, Refusal{Kind: ErrUpstream, Text: "the item's value was not stored there; try again"})
	}
	return out, err
}

// seen refuses a link of the place at when whoever asks for it was shown that it sends its credential elsewhere, or did
// not say. Without a route of its own, the vault holds it to the version too.
func seen(in LinkInput, at At, version bool) error {
	switch was := strings.TrimSpace(in.Destination); {
	case was == "" && at.Destination != "":
		return inputErr("give destination: where this place sends its credential, as its own GET and GET /vault/credentials answer it")
	case was != at.Destination:
		return ErrPlaceMoved
	case version && in.IfVersion != 0 && in.IfVersion != at.Version:
		return Refusal{Kind: ErrPlaceMoved, Text: "this place was changed since version " + strconv.FormatInt(in.IfVersion, 10) + "; read it again before you link it"}
	}
	return nil
}

// unread says that a place to link could not be read.
func (s *Service) unread(ctx context.Context, in LinkInput, err error) error {
	s.d.Log.ErrorContext(ctx, "could not read a place to link", "kind", in.Kind, "place", in.Place, "err", err)
	return Refusal{Kind: ErrUpstream, Text: "this place could not be read; try again"}
}

// errBusy refuses what would touch a place that is given a value already, and is slow to take it.
var errBusy = Refusal{Kind: ErrUpstream, Text: "this place is being brought up to date; try again"}

// notHere is a place's error for whoever asked the vault, not the place's own route: what the vault has an answer
// for as it is, and any other as other says it.
func notHere(err error, in LinkInput, other Refusal) error {
	if errors.Is(err, ErrNoPlace) {
		return inputErr("there is no " + in.Kind + " " + quoteName(in.Place) + ", or you may not change it")
	}
	for _, own := range []error{ErrInput, ErrDenied, store.ErrPersonOnly, ErrPlaceTaken, ErrPlaceMoved} {
		if errors.Is(err, own) {
			return err
		}
	}
	return other
}

func tidyLinkFields(typ string, fields []LinkField) ([]LinkField, error) {
	if len(fields) == 0 || len(fields) > maxLent {
		return nil, inputErr("a link takes 1 to 20 fields")
	}
	seen := map[string]bool{}
	fields = slices.Clone(fields)
	for i := range fields {
		f := &fields[i]
		if f.From = fieldName(typ, f.From); f.From == "" || f.To == "" || !lineOK(f.From, 200) || !lineOK(f.To, 200) || seen[f.To] {
			return nil, inputErr("name the item's field for " + quoteName(f.To) + " in vault_fields")
		}
		seen[f.To] = true
	}
	return fields, nil
}

// makeLink records the link, has save store the value, which v has the rest of, and confirms it. again says that the
// item has changed since.
func (s *Service) makeLink(ctx context.Context, p store.Principal, via string, in LinkInput, v LinkValue, fields []LinkField, save SaveLinked) (out LinkView, again bool, err error) {
	l := &linkRow{ID: newID(), Item: in.Item, Fields: fields, Kind: in.Kind, Place: in.Place, Name: in.Name, Maker: p.Key(), Cred: p.Cred(), Pending: true}
	var row itemRow
	by := doerOf(p, via)
	begin := func(st *state, w who) error {
		it := st.item(in.Item)
		if err := st.linkable(w, it); err != nil {
			return err
		}
		if _, _, err := s.linkValues(it, fields); err != nil {
			return err
		}
		others := 0
		for _, old := range st.linksOf(it.ID, true) {
			if in.Place == "" || old.Kind != in.Kind || old.Place != in.Place {
				others++
			}
		}
		if others >= maxLinks {
			return ErrTooManyLinks
		}
		row = *it
		l.ItemCreated, l.Created, l.CreatedBy = it.Created, st.now, w.name()
		v.Link, v.By = l.ID, l.CreatedBy
		return nil
	}
	if store.Rehearsing(ctx) {
		if err := s.read(p, begin); err != nil {
			return LinkView{}, false, err
		}
		values, secret, err := s.linkValues(&row, fields)
		if err != nil {
			return LinkView{}, false, err
		}
		v.Fields = values
		if _, err := save(ctx, v); err != nil {
			return LinkView{}, false, withoutValue(err, secret)
		}
		return LinkView{Kind: in.Kind, Place: in.Place, Name: in.Name, ItemID: row.ID, ItemName: row.Name, Fields: fields, State: linkBehind}, false, nil
	}
	err = s.write(ctx, &p, func(st *state, w who) error {
		if err := begin(st, w); err != nil {
			return err
		}
		st.uses = true
		st.record(w.innerEvent(via, "vault.item.link", &row, l.fieldNames()+" to "+l.at()))
		return st.saveLink(l)
	})
	if err != nil {
		return LinkView{}, false, err
	}
	// from here on the place may have the value: whoever gives up waiting leaves nothing half done
	own := s.pushContext(ctx)
	undo := func(why error, secret []string) error {
		s.unmake(own, l.ID, by)
		return withoutValue(why, secret)
	}
	values, secret, err := s.linkValues(&row, fields)
	if err != nil {
		return LinkView{}, false, undo(err, nil)
	}
	v.Fields = values
	at, err := save(ctx, v)
	if err != nil {
		return LinkView{}, false, undo(err, secret)
	}
	if at.ID = cmp.Or(at.ID, in.Place); at.Link != l.ID || at.ID == "" || in.Place != "" && at.ID != in.Place {
		s.d.Log.ErrorContext(ctx, "a place did not keep the mark of the link it was given", "kind", in.Kind, "place", at.ID)
		return LinkView{}, false, undo(ErrPlaceTaken, secret)
	}
	id := l.ID
	err = s.write(own, nil, func(st *state, _ who) error {
		l := st.links[id]
		if l == nil {
			return ErrConflict
		}
		for _, old := range st.links {
			if old.ID != l.ID && old.Kind == in.Kind && old.Place == at.ID && !old.Pending {
				st.endLink(old, by, "another item was linked there")
			}
		}
		l.Pending, l.Place, l.Name, l.Destination, l.Registration = false, at.ID, at.Name, at.Destination, at.Registration
		l.Revision, l.Digest, l.Pushed = row.Version, s.linkDigest(l.ID, values), st.now
		st.record(by.did("vault.item.push_result", l, l.at()+": updated"))
		if it := st.item(l.Item); it != nil {
			again = it.Version != row.Version
			st.tell(i18n.T(st.lang, "%s linked %s to vault item %s via %s", by.actor, st.nameOf(l), it.Name, via))
		}
		out = st.linkView(l)
		return st.saveLink(l)
	})
	return out, again, err
}

// unmake forgets a link whose place did not take the value.
func (s *Service) unmake(ctx context.Context, id string, by doer) {
	err := s.write(ctx, nil, func(st *state, _ who) error {
		l := st.links[id]
		if l == nil || !l.Pending {
			return nil
		}
		st.dropLink(id)
		st.record(by.did("vault.item.push_result", l, l.at()+": not linked"))
		return nil
	})
	if err != nil { // the sweep does
		s.d.Log.WarnContext(ctx, "could not take back a link that was not made", "err", err)
	}
}

// endLink forgets a link, with its record.
func (st *state) endLink(l *linkRow, by doer, why string) {
	st.dropLink(l.ID)
	st.record(by.did("vault.item.unlink", l, l.at()+": "+why))
}

// EndLink ends a link: whoever may edit the item may, and whoever may change the place. It stops the updates and no
// more, since the place keeps the value it has; and who may trash the item is not held off by what others linked.
func (s *Service) EndLink(ctx context.Context, p store.Principal, via, id string) error {
	if s == nil {
		return ErrState
	}
	var l linkRow
	var edits bool
	var refused error
	err := s.read(p, func(st *state, w who) error {
		row := st.links[id]
		if row == nil || row.Pending {
			return ErrNotFound
		}
		l, refused = *row, w.notFound()
		if it := st.item(l.Item); it != nil {
			a := st.itemAccess(w, it)
			if edits = a.canEdit(); a.sees() {
				refused = w.lacks(PermEdit)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	place := s.placeOf(l.Kind)
	if !edits {
		if place == nil {
			return refused
		}
		if err := place.MayChange(p, l.Place); errors.Is(err, ErrPlaceUnread) {
			return s.unread(ctx, LinkInput{Kind: l.Kind, Place: l.Place}, err)
		} else if err != nil {
			return refused
		}
	}
	ctx, tell := s.holdTells(ctx)
	defer tell() // once the lock is let go of
	unlock, err := s.lockPlace(ctx, l.Kind, l.Place)
	if err != nil {
		return errBusy
	}
	defer unlock()
	if place != nil {
		if err := place.Clear(s.pushContext(ctx), l.Place, l.ID); err != nil && !errors.Is(err, ErrNoPlace) {
			// a mark no link has any more does nothing
			s.d.Log.WarnContext(ctx, "a place kept the mark of a link that is ended", "kind", l.Kind, "place", l.Place, "err", err)
		}
	}
	return s.write(ctx, &p, func(st *state, w who) error {
		l := st.links[id]
		if l == nil {
			return ErrNotFound
		}
		st.endLink(l, doerOf(p, via), "unlinked")
		if it := st.item(l.Item); it != nil {
			st.tell(i18n.T(st.lang, "%s unlinked %s from vault item %s via %s", w.name(), st.nameOf(l), it.Name, via))
		}
		return nil
	})
}

// LinkFilter narrows a list of links.
type LinkFilter struct{ Item, Kind, Place string }

// Links lists the links of the items p sees, and those of the places p may change: those without a word of the item.
func (s *Service) Links(p store.Principal, f LinkFilter) ([]LinkView, error) {
	if s == nil {
		return nil, ErrState
	}
	out, hidden := []LinkView{}, []LinkView{}
	err := s.read(p, func(st *state, w who) error {
		for _, l := range st.links {
			if l.Pending || f.Item != "" && l.Item != f.Item || f.Kind != "" && l.Kind != f.Kind || f.Place != "" && l.Place != f.Place {
				continue
			}
			if it := st.item(l.Item); it != nil && st.visible(w, it) {
				out = append(out, st.linkView(l))
			} else if f.Item == "" { // that the item is there is not for them to know
				hidden = append(hidden, st.placeLink(l, p))
			}
		}
		return nil
	})
	for _, v := range hidden {
		place := s.placeOf(v.Kind)
		if place == nil {
			continue
		}
		switch refused := place.MayChange(p, v.Place); {
		case refused == nil:
			out = append(out, v)
		case errors.Is(refused, ErrPlaceUnread): // a list without it would say that there is no link
			return nil, s.unread(context.Background(), LinkInput{Kind: v.Kind, Place: v.Place}, refused)
		}
	}
	slices.SortFunc(out, func(a, b LinkView) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out, err
}

// PlaceLinks are the links of the places of kind, by the place's id, for whoever its own route shows them to: only who
// sees the item is told anything of it. None without an open vault.
func (s *Service) PlaceLinks(p store.Principal, kind string) map[string]LinkView {
	out := map[string]LinkView{}
	if s == nil {
		return out
	}
	list := func(sees func(st *state, it *itemRow) bool) func(st *state) {
		return func(st *state) {
			for _, l := range st.links {
				if l.Kind == kind && !l.Pending {
					it := st.item(l.Item)
					if it != nil && sees(st, it) {
						out[l.Place] = st.linkView(l)
					} else {
						out[l.Place] = st.placeLink(l, p)
					}
				}
			}
		}
	}
	err := s.read(p, func(st *state, w who) error {
		list(func(st *state, it *itemRow) bool { return st.visible(w, it) })(st)
		return nil
	})
	if err != nil { // a token of its own, say, which has no vault
		_ = s.peek(func(st *state) error {
			list(func(*state, *itemRow) bool { return false })(st)
			return nil
		})
	}
	return out
}

// Credential is a credential Beacon keeps for its own use, typed or linked to an item: where it is, who gave it and
// when, never what it is.
type Credential struct {
	Kind        string    `json:"kind"`
	Place       string    `json:"place"`
	Name        string    `json:"name"`
	Destination string    `json:"destination,omitempty"`
	Version     int64     `json:"version,omitempty"` // of the place, for LinkInput.IfVersion; none where it has none
	SetBy       string    `json:"set_by,omitempty"`  // left out where the place did not keep it then
	SetAt       time.Time `json:"set_at,omitzero"`
	Link        *LinkView `json:"link,omitempty"` // none for a typed one
}

// Credentials lists the credentials Beacon keeps for its own use, of every kind of place, in the places p may change:
// whoever may change nothing gets none. Only who sees the item one is linked to is told anything of it, whoever changed
// it last among that, unless p may see who changes the place.
func (s *Service) Credentials(p store.Principal) ([]Credential, error) {
	if s == nil {
		return nil, ErrState
	}
	if p.Device() {
		return nil, ErrDenied
	}
	s.smu.RLock()
	places := maps.Clone(s.places)
	s.smu.RUnlock()
	out := []Credential{}
	for _, kind := range slices.Sorted(maps.Keys(places)) {
		all, err := places[kind].List()
		if err != nil { // a list that leaves some out would say that there are none
			s.d.Log.Error("could not list the credentials of a kind of place", "kind", kind, "err", err)
			return nil, ErrState
		}
		links := s.PlaceLinks(p, kind)
		of := len(out)
		for _, at := range all {
			if err := places[kind].MayChange(p, at.ID); errors.Is(err, ErrPlaceUnread) {
				s.d.Log.Error("could not list the credentials of a kind of place", "kind", kind, "err", err)
				return nil, ErrState
			} else if err != nil {
				continue
			}
			c := Credential{Kind: kind, Place: at.ID, Name: cmp.Or(at.Name, at.ID), Destination: at.Destination, Version: at.Version, SetBy: at.SetBy, SetAt: at.SetAt}
			if l, ok := links[at.ID]; ok && l.ID == at.Link { // a typed value ended the link, which the sweep has not seen yet
				c.Link = &l
			}
			if !ShowsWho(p, at.Link, c.Link) {
				c.SetBy, c.SetAt = "", time.Time{}
			}
			out = append(out, c)
		}
		slices.SortFunc(out[of:], func(a, b Credential) int {
			return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Place, b.Place))
		})
	}
	return out, nil
}
