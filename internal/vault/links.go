package vault

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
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
//   - Apply without First writes nothing unless the mark is still LinkValue.Link and the destination and the
//     registration are those of the value: in the transaction, LinkValue.Fits(what is there now) says so.
//
// So a place that was moved, or has a typed value, gets nothing from the item, even when the move and a push
// come at the same moment.
//
// The write route takes FromItem (vault_item, vault_fields) in place of the typed secret and refuses both at
// once. It checks what it checks today, whoever may change the place included, and then calls
//
//	view, err := vlt.Link(ctx, p, via, vault.LinkInput{Kind: "database", Place: id, Name: name, Item: in.Item, Fields: in.Fields},
//		func(ctx context.Context, v vault.LinkValue) (vault.At, error) {
//			// the route's own save, with v.Fields for the typed values and v.Link as the mark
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

// LinkPlace is a kind of place whose credential may come from an item. The id is the place's own: one that is
// never given to another thing, or whose registration then differs, and that names one credential (a channel
// with two secrets has two places, CHANNEL/FIELD).
type LinkPlace interface {
	// Describe says what is at id now; ErrNoPlace when nothing is.
	Describe(id string) (At, error)
	// List says of every place of this kind that holds a credential, typed or linked, what Describe does.
	List() ([]At, error)
	// Takes says which of the item's fields go to which of the place's own (LinkFields helps). asked is what the
	// caller named, the item's field by the place's, or none for the usual ones; the error, best InvalidLink,
	// says what the place takes instead. id is "" for a place that is new.
	Takes(id, itemType string, asked map[string]string) ([]LinkField, error)
	// MayChange is nil when p may change what is at id, as the place's own route decides it, and otherwise what
	// that route refuses with: for who may not see it the same as when it is not there. It is asked again at
	// each push for whoever made the link, read afresh, whose console session or token's secret p then lacks.
	MayChange(p store.Principal, id string) error
	// Apply stores v at id with its mark, or nothing: ErrPlaceTaken, ErrPlaceMoved (LinkValue.Fits) or ErrNoPlace.
	// Any other error is one the vault tries again after.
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
	// itself the address (a webhook's), it is what kind of service that is.
	Destination string
	// Registration is whatever else makes it the same place, never shown: when it was registered, and a digest
	// of the settings that decide who receives the value and that Destination does not say.
	Registration string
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

// InvalidLink is a refusal of what a link was asked to be; msg says what to put right, and never holds a secret.
func InvalidLink(msg string) error { return inputErr(msg) }

// FromItem is what a place's write route takes in place of a typed secret.
type FromItem struct {
	Item string `json:"vault_item,omitempty"`
	// Fields names the item's field for each of the place's; none for the usual ones.
	Fields map[string]string `json:"vault_fields,omitempty"`
}

// LinkInput links a place to an item. Name is what the records call a place that is not there yet.
type LinkInput struct {
	Item   string            `json:"item_id"`
	Kind   string            `json:"kind"`
	Place  string            `json:"place"`
	Fields map[string]string `json:"fields,omitempty"`
	Name   string            `json:"-"`
}

// LinkValue is what a place stores for a link.
type LinkValue struct {
	Link string // the mark to keep beside the value
	// First is a link that is being made: it takes the place of whatever is there. Destination and Registration
	// are then those the place had as it was asked for, or empty when its own route stores it (Link's save).
	First                     bool
	Destination, Registration string
	Fields                    map[string]string // by the place's own names (LinkField.To)
	By                        string            // who gave the value: whoever made the link, or changed the item since
}

// String keeps the values out of whatever prints v.
func (v LinkValue) String() string { return "the value of link " + v.Link }

// GoString is String, for %#v.
func (v LinkValue) GoString() string { return v.String() }

// Fits says whether v may be stored where at is, read in the transaction that stores it.
func (v LinkValue) Fits(at At) error {
	switch {
	case !v.First && at.Link != v.Link:
		return ErrPlaceTaken
	case v.First && v.Destination == "" && v.Registration == "":
		return nil
	case at.Destination != v.Destination || at.Registration != v.Registration:
		return ErrPlaceMoved
	}
	return nil
}

var (
	// ErrNoPlace means that nothing is at a place's id.
	ErrNoPlace = errors.New("there is nothing at this place")
	// ErrPlaceTaken means that a place has another value than its link's: one was typed, or another item linked.
	ErrPlaceTaken = errors.New("this place has another value than the link's")
	// ErrPlaceMoved means that a place sends its value elsewhere than when it was linked.
	ErrPlaceMoved = errors.New("this place sends its credential elsewhere than when it was linked")
	// ErrLinked refuses to trash an item that places are linked to.
	ErrLinked = errors.New("this item is used by what it is linked to; unlink it there first")
)

// Why a place does not have the item's value (LinkView.Reason).
const (
	LinkMaker       = "maker"         // who made the link is gone or disabled, or the credential they made it with ended
	LinkMakerItem   = "maker_item"    // they may not read the item any more
	LinkMakerPlace  = "maker_place"   // they may not change the place any more
	LinkMoved       = "moved"         // the place sends the value elsewhere than when it was linked
	LinkReprompt    = "item_reprompt" // the item asks for its reader's password each time now
	LinkNoField     = "item_field"    // the item has no such field any more
	LinkItemGone    = "item_gone"     // the item is in the trash, or cannot be verified
	LinkRefused     = "refused"       // the place did not store it
	LinkUnavailable = "unavailable"   // the place could not be read
)

const (
	linkCurrent = "current" // LinkView.State
	linkBehind  = "behind"
	maxPlaceID  = 300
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
	case LinkItemGone:
		return i18n.T(lang, "the item is not available")
	case LinkRefused:
		return i18n.T(lang, "the value was not accepted there")
	case LinkUnavailable:
		return i18n.T(lang, "it could not be reached")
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

// LinkView is a link as whoever sees the item, or may change the place, sees it. It says nothing of the value.
type LinkView struct {
	ID string `json:"id"`
	// ItemID and ItemName are left out for who does not see the item.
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
	CreatedAt time.Time `json:"created_at"`
	CreatedBy string    `json:"created_by,omitempty"`
}

func (st *state) linkView(l *linkRow, sees bool) LinkView {
	v := LinkView{ID: l.ID, Kind: l.Kind, Place: l.Place, Name: l.Name, Destination: l.Destination, Fields: slices.Clone(l.Fields), State: linkCurrent,
		Reason: l.Reason, Message: reasonWords(i18n.EN, l.Reason), Revision: l.Revision, PushedAt: l.Pushed, CreatedAt: l.Created, CreatedBy: l.CreatedBy}
	it := st.item(l.Item)
	if l.Reason != "" || it != nil && it.Version != l.Revision {
		v.State = linkBehind
	}
	if sees && it != nil {
		v.ItemID, v.ItemName = it.ID, it.Name
	}
	if !sees { // a custom field's name is the item's own
		v.Fields = []LinkField{}
	}
	return v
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
		out = append(out, st.linkView(l, true))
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
	return Refusal{Kind: ErrLinked, Text: "this item is used by " + strings.Join(names, ", ") + more + ": unlink it there, or on the item's page, first"}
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
// whatever else it changes; without, the vault asks the place (MayChange) and has it store the value (Apply). The
// record is committed before the value is unsealed. A link the place had ends.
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
	var failed error // what Apply said, asked for by the vault itself
	if save == nil {
		if err := place.MayChange(p, in.Place); err != nil {
			return LinkView{}, notHere(err, in, Refusal{Kind: ErrDenied, Text: err.Error()})
		}
		at, err := place.Describe(in.Place)
		if err != nil {
			s.d.Log.ErrorContext(ctx, "could not read a place to link", "kind", in.Kind, "place", in.Place, "err", err)
			return LinkView{}, notHere(err, in, Refusal{Kind: ErrUpstream, Text: "this place could not be read; try again"})
		}
		in.Name = at.Name
		save = func(ctx context.Context, v LinkValue) (At, error) {
			if store.Rehearsing(ctx) {
				return at, nil
			}
			v.Destination, v.Registration = at.Destination, at.Registration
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
	unlock := func() {}
	if in.Place != "" {
		unlock = s.lockPlace(in.Kind, in.Place)
	}
	out, again, err := s.makeLink(ctx, p, via, in, fields, save)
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

// makeLink records the link, has save store the value, and confirms it. again says that the item has changed since.
func (s *Service) makeLink(ctx context.Context, p store.Principal, via string, in LinkInput, fields []LinkField, save SaveLinked) (out LinkView, again bool, err error) {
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
		row = *it
		l.ItemCreated, l.Created, l.CreatedBy = it.Created, st.now, w.name()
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
		if _, err := save(ctx, LinkValue{Link: l.ID, First: true, Fields: values, By: l.CreatedBy}); err != nil {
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
	at, err := save(ctx, LinkValue{Link: l.ID, First: true, Fields: values, By: l.CreatedBy})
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
		out = st.linkView(l, true)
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

// EndLink ends a link: whoever manages the item may, and whoever may change the place. The place keeps the value it
// has.
func (s *Service) EndLink(ctx context.Context, p store.Principal, via, id string) error {
	if s == nil {
		return ErrState
	}
	var l linkRow
	var manages bool
	var refused error
	err := s.read(p, func(st *state, w who) error {
		row := st.links[id]
		if row == nil || row.Pending {
			return ErrNotFound
		}
		l, refused = *row, w.notFound()
		if it := st.item(l.Item); it != nil {
			a := st.itemAccess(w, it)
			if manages = a.canManage(); a.sees() {
				refused = w.lacks(PermManage)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	place := s.placeOf(l.Kind)
	if !manages && (place == nil || place.MayChange(p, l.Place) != nil) {
		return refused
	}
	defer s.lockPlace(l.Kind, l.Place)()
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

// Links lists the links of the items p sees, and those of the places p may change: those without the item's name.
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
				out = append(out, st.linkView(l, true))
			} else if f.Item == "" { // that the item is there is not for them to know
				hidden = append(hidden, st.linkView(l, false))
			}
		}
		return nil
	})
	for _, v := range hidden {
		if place := s.placeOf(v.Kind); place != nil && place.MayChange(p, v.Place) == nil {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b LinkView) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out, err
}

// PlaceLinks are the links of the places of kind, by the place's id, for whoever its own route shows them to: the
// item is named only for who sees it. None without an open vault.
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
					out[l.Place] = st.linkView(l, it != nil && sees(st, it))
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
	SetBy       string    `json:"set_by,omitempty"` // left out where the place did not keep it then
	SetAt       time.Time `json:"set_at,omitzero"`
	Link        *LinkView `json:"link,omitempty"` // none for a typed one
}

// Credentials lists the credentials Beacon keeps for its own use, of every kind of place, in the places p may change:
// whoever may change nothing gets none. The item one is linked to is named only for who sees it.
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
			if places[kind].MayChange(p, at.ID) != nil {
				continue
			}
			c := Credential{Kind: kind, Place: at.ID, Name: cmp.Or(at.Name, at.ID), Destination: at.Destination, SetBy: at.SetBy, SetAt: at.SetAt}
			if l, ok := links[at.ID]; ok && l.ID == at.Link { // a typed value ended the link, which the sweep has not seen yet
				c.Link = &l
			}
			out = append(out, c)
		}
		slices.SortFunc(out[of:], func(a, b Credential) int {
			return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Place, b.Place))
		})
	}
	return out, nil
}
