package vault

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Emergency access follows Bitwarden's. A person (the grantor) names another person of the team as a
// trusted emergency contact, with a level and a wait time of 1 to 90 days. The contact accepts. Later
// the contact may ask for access; the grantor is told and may approve or reject, and if they do neither
// within the wait time, access is granted by itself. Granted access lets the contact read the grantor's
// personal items, and with the takeover level also move all of them into the contact's own vault or a
// collection the contact may edit, after which they are the contact's or the collection's. The grantor
// may reject or revoke at any time before a takeover, and remove the contact altogether. Shared items
// are the collections' and are never reached this way, nor are agents ever given anything by it.
//
// The relationships sit under the vault's signed head with the grants, because they widen who may read
// what. Each names both people with when their accounts were made: an account made again under the same
// name inherits nothing. Owners see every relationship, but are given nothing by seeing it.

// Emergency access levels.
const (
	EmergencyView     = "view"     // read the grantor's personal items
	EmergencyTakeover = "takeover" // also take them over
)

// Emergency access states.
const (
	EmergencyInvited   = "invited"   // waiting for the contact to accept
	EmergencyAccepted  = "accepted"  // ready: the contact may ask for access
	EmergencyRequested = "requested" // the contact asked; the wait runs
	EmergencyApproved  = "approved"  // access is granted
)

const (
	maxWaitDays     = 90
	maxContacts     = 20
	defaultWaitDays = 7
)

type emergencyRow struct {
	ID             string    `json:"id"`
	Grantor        string    `json:"grantor"`
	GrantorCreated time.Time `json:"grantor_created"`
	Grantee        string    `json:"grantee"`
	GranteeCreated time.Time `json:"grantee_created"`
	Level          string    `json:"level"`
	WaitDays       int       `json:"wait_days"`
	Status         string    `json:"status"`
	Version        int64     `json:"version"`
	Created        time.Time `json:"created"`
	Updated        time.Time `json:"updated"`
	Accepted       time.Time `json:"accepted,omitzero"`
	Requested      time.Time `json:"requested,omitzero"`
	Approved       time.Time `json:"approved,omitzero"`
	ApprovedBy     string    `json:"approved_by,omitempty"` // the grantor; none when the wait ran out
	TakenOver      time.Time `json:"taken_over,omitzero"`
	TakenOverItems int       `json:"taken_over_items,omitempty"`
}

func (r *emergencyRow) grantsAt() time.Time {
	return r.Requested.Add(time.Duration(r.WaitDays) * 24 * time.Hour)
}

// status is the state now: a request whose wait has run out is granted.
func (r *emergencyRow) status(now time.Time) string {
	if r.Status == EmergencyRequested && !now.Before(r.grantsAt()) {
		return EmergencyApproved
	}
	return r.Status
}

// EmergencyAccess is a relationship as the grantor, the contact and owners see it.
type EmergencyAccess struct {
	ID             string    `json:"id"`
	Grantor        string    `json:"grantor"`
	Grantee        string    `json:"grantee"`
	Level          string    `json:"level"`
	WaitDays       int       `json:"wait_days"`
	Status         string    `json:"status"`
	Valid          bool      `json:"valid"` // false: an account it names was removed or made again; it gives nothing
	Revision       int64     `json:"revision"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	AcceptedAt     time.Time `json:"accepted_at,omitzero"`
	RequestedAt    time.Time `json:"requested_at,omitzero"`
	GrantsAt       time.Time `json:"grants_at,omitzero"` // when a pending request is granted by itself
	ApprovedAt     time.Time `json:"approved_at,omitzero"`
	ApprovedBy     string    `json:"approved_by,omitempty"`
	Automatic      bool      `json:"automatic,omitempty"` // granted because the wait ran out
	TakenOverAt    time.Time `json:"taken_over_at,omitzero"`
	TakenOverItems int       `json:"taken_over_items,omitempty"`
}

// EmergencyLists are the relationships a person is in: the contacts they named, and the people who
// named them; an owner also gets every relationship in the team.
type EmergencyLists struct {
	Trusted    []EmergencyAccess `json:"trusted"`
	Designated []EmergencyAccess `json:"designated"`
	All        []EmergencyAccess `json:"all,omitempty"`
}

// EmergencyInput names a contact, or changes the level and wait time.
type EmergencyInput struct {
	Grantee  string `json:"grantee,omitempty"`
	Level    string `json:"level,omitempty"`
	WaitDays int    `json:"wait_days,omitempty"`
	Revision int64  `json:"revision,omitempty"`
}

// TakeoverInput says where the grantor's items go: a collection the contact may edit, or (none) the
// contact's own vault. The contact gives their password.
type TakeoverInput struct {
	CollectionID string `json:"collection_id,omitempty"`
	Password     string `json:"password"`
}

// The steps of emergency access the people in it are told of by email (EmergencyEvent.Kind).
const (
	EmergencyAsked   = "requested" // the contact asked: the grantor is told
	EmergencyAllowed = "approved"  // the grantor approved: the contact is told
	EmergencyLapsed  = "granted"   // the wait ran out: both are told
)

// EmergencyEvent is a step of emergency access, for Deps.OnEmergency: what happened, between whom, at
// which level, the wait and when a pending request is granted by itself.
type EmergencyEvent struct {
	Kind     string
	Grantor  string
	Grantee  string
	Level    string
	WaitDays int
	GrantsAt time.Time
	At       time.Time
}

// note keeps a step of r for Deps.OnEmergency, told once the transaction has committed.
func (st *state) note(kind string, r *emergencyRow) {
	st.notes = append(st.notes, EmergencyEvent{Kind: kind, Grantor: r.Grantor, Grantee: r.Grantee, Level: r.Level, WaitDays: r.WaitDays,
		GrantsAt: r.grantsAt(), At: st.now})
}

// Takeover is what a takeover moved.
type Takeover struct {
	Items        int    `json:"items"`
	CollectionID string `json:"collection_id,omitempty"`
}

// account is username's account as this transaction sees it.
func (st *state) account(username string) *store.Account {
	if a, ok := st.people[username]; ok {
		return a
	}
	var out *store.Account
	if a, ok := st.s.d.Store.TeamAccount(st.tx, username); ok {
		out = &a
	}
	st.people[username] = out
	return out
}

// valid reports whether r still names the people it was made for: the contact's account as it was,
// and the grantor's, unless that is gone: an earlier version removed it and left the items, which the
// contact still reaches until the name is given again.
func (st *state) valid(r *emergencyRow) bool {
	grantee := st.account(r.Grantee)
	if grantee == nil || grantee.Disabled || !grantee.Created.Equal(r.GranteeCreated) {
		return false
	}
	grantor := st.account(r.Grantor)
	return grantor == nil || grantor.Created.Equal(r.GrantorCreated)
}

// emergencyFor is the granted relationship that lets grantee read grantor's personal items.
func (st *state) emergencyFor(grantee, grantor string) *emergencyRow {
	if grantee == "" || grantor == "" {
		return nil
	}
	for _, r := range st.emerg {
		if r.Grantee == grantee && r.Grantor == grantor && r.status(st.now) == EmergencyApproved && st.valid(r) {
			return r
		}
	}
	return nil
}

func (st *state) emergencyView(r *emergencyRow) EmergencyAccess {
	v := EmergencyAccess{ID: r.ID, Grantor: r.Grantor, Grantee: r.Grantee, Level: r.Level, WaitDays: r.WaitDays,
		Status: r.status(st.now), Valid: st.valid(r), Revision: r.Version, CreatedAt: r.Created, UpdatedAt: r.Updated,
		AcceptedAt: r.Accepted, RequestedAt: r.Requested, ApprovedAt: r.Approved, ApprovedBy: r.ApprovedBy,
		TakenOverAt: r.TakenOver, TakenOverItems: r.TakenOverItems}
	switch {
	case r.Status == EmergencyRequested && v.Status == EmergencyRequested:
		v.GrantsAt = r.grantsAt()
	case r.Status == EmergencyRequested:
		v.ApprovedAt, v.Automatic = r.grantsAt(), true
	case r.Status == EmergencyApproved && r.ApprovedBy == "":
		v.Automatic = true
	}
	return v
}

func sortEmergency(xs []EmergencyAccess) {
	slices.SortFunc(xs, func(a, b EmergencyAccess) int {
		if n := strings.Compare(a.Grantor, b.Grantor); n != 0 {
			return n
		}
		return strings.Compare(a.Grantee, b.Grantee)
	})
}

// EmergencyAccessList lists the relationships p is in, and for an owner every one.
func (s *Service) EmergencyAccessList(p store.Principal) (EmergencyLists, error) {
	out := EmergencyLists{Trusted: []EmergencyAccess{}, Designated: []EmergencyAccess{}}
	if err := personOnly(p); err != nil {
		return out, err
	}
	err := s.read(p, func(st *state, w who) error {
		a := st.account(w.user)
		for _, r := range st.emerg {
			v := st.emergencyView(r)
			switch { // one of an earlier account of the same name is not theirs
			case a == nil:
			case r.Grantor == w.user && a.Created.Equal(r.GrantorCreated):
				out.Trusted = append(out.Trusted, v)
			case r.Grantee == w.user && a.Created.Equal(r.GranteeCreated):
				out.Designated = append(out.Designated, v)
			}
			if w.p.Owner() { // Beacon's owners, not the vault's admins: emergency access is personal
				out.All = append(out.All, v)
			}
		}
		if w.p.Owner() && out.All == nil {
			out.All = []EmergencyAccess{}
		}
		return nil
	})
	sortEmergency(out.Trusted)
	sortEmergency(out.Designated)
	sortEmergency(out.All)
	return out, err
}

func checkLevel(level string, wait int) error {
	if level != EmergencyView && level != EmergencyTakeover {
		return inputErr("the level is view or takeover")
	}
	if wait < 1 || wait > maxWaitDays {
		return inputErr("the wait time is 1 to 90 days")
	}
	return nil
}

func levelWords(r *emergencyRow) string {
	return r.Level + ", " + strconv.Itoa(r.WaitDays) + " days"
}

// emergencyWrite runs fn for a person, on relationship id as the transaction sees it.
func (s *Service) emergencyWrite(ctx context.Context, p store.Principal, id string, fn func(*state, who, *emergencyRow) error) error {
	if err := personOnly(p); err != nil {
		return err
	}
	return s.write(ctx, &p, func(st *state, w who) error {
		r := st.emerg[id]
		if !w.person() || r == nil || r.Grantor != w.user && r.Grantee != w.user {
			return ErrNotFound
		}
		st.settle(r)
		return fn(st, w, r)
	})
}

func (st *state) saveEmergency(r *emergencyRow) error {
	st.emerg[r.ID] = r
	return st.save(emergencyKey+r.ID, r)
}

// settle records a request whose wait has run out as granted, telling the grantor.
func (st *state) settle(r *emergencyRow) {
	if r.Status != EmergencyRequested || r.status(st.now) != EmergencyApproved {
		return
	}
	next := *r
	next.Status, next.Approved, next.ApprovedBy, next.Updated = EmergencyApproved, r.grantsAt(), "", st.now
	next.Version++
	if st.saveEmergency(&next) != nil {
		return
	}
	*r = next
	st.record(events.Event{Actor: "beacon", Via: "system", Action: "vault.emergency.auto_approve", Object: r.ID,
		Detail: r.Grantee + " to " + r.Grantor + "'s vault (" + levelWords(r) + ")"})
	st.tell(i18n.T(st.lang, "%s's emergency access to the vault of %s is granted: the wait of %d days ran out", r.Grantee, r.Grantor, r.WaitDays))
	st.note(EmergencyLapsed, r)
}

// settleEmergencies settles every relationship, for the hourly sweep.
func (st *state) settleEmergencies() {
	for _, r := range st.emerg {
		st.settle(r)
	}
}

// InviteEmergencyContact names another person of the team as p's emergency contact. It needs a recent
// sign-in.
func (s *Service) InviteEmergencyContact(ctx context.Context, p store.Principal, via string, in EmergencyInput) (EmergencyAccess, error) {
	in.Grantee = strings.TrimSpace(in.Grantee)
	if in.Level == "" {
		in.Level = EmergencyView
	}
	if in.WaitDays == 0 {
		in.WaitDays = defaultWaitDays
	}
	if err := checkLevel(in.Level, in.WaitDays); err != nil {
		return EmergencyAccess{}, err
	}
	if err := personOnly(p); err != nil {
		return EmergencyAccess{}, err
	}
	if !s.recent(p) {
		return EmergencyAccess{}, ErrReauth
	}
	var out EmergencyAccess
	err := s.write(ctx, &p, func(st *state, w who) error {
		if !w.person() {
			return ErrDenied
		}
		if in.Grantee == w.user {
			return inputErr("name someone else: your emergency contact reaches your vault when you cannot")
		}
		grantee, grantor := st.account(in.Grantee), st.account(w.user)
		if grantee == nil || grantee.Disabled || grantor == nil {
			return inputErr("there is no person called " + quoteName(in.Grantee))
		}
		n := 0
		for _, r := range st.emerg {
			if r.Grantor != w.user || !st.valid(r) { // one for an earlier account of the name stays until removed
				continue
			}
			if r.Grantee == in.Grantee {
				return inputErr(quoteName(in.Grantee) + " is already your emergency contact; change or remove that one")
			}
			n++
		}
		if n >= maxContacts {
			return inputErr("a person names at most 20 emergency contacts")
		}
		r := &emergencyRow{ID: newID(), Grantor: w.user, GrantorCreated: grantor.Created, Grantee: grantee.Username,
			GranteeCreated: grantee.Created, Level: in.Level, WaitDays: in.WaitDays, Status: EmergencyInvited, Version: 1,
			Created: st.now, Updated: st.now}
		if err := st.saveEmergency(r); err != nil {
			return err
		}
		st.record(w.event(via, "vault.emergency.invite", r.ID, r.Grantee+" ("+levelWords(r)+")"))
		if r.Level == EmergencyTakeover {
			st.tell(i18n.T(st.lang, "%s named %s as an emergency contact who may take over their vault after a wait of %d days, via %s", w.name(), r.Grantee, r.WaitDays, via))
		} else {
			st.tell(i18n.T(st.lang, "%s named %s as an emergency contact who may view their vault after a wait of %d days, via %s", w.name(), r.Grantee, r.WaitDays, via))
		}
		out = st.emergencyView(r)
		return nil
	})
	return out, err
}

// UpdateEmergencyContact changes the level or the wait time of a contact who has not asked for
// access: only the grantor may, with a recent sign-in.
func (s *Service) UpdateEmergencyContact(ctx context.Context, p store.Principal, via, id string, in EmergencyInput) (EmergencyAccess, error) {
	if err := personOnly(p); err != nil {
		return EmergencyAccess{}, err
	}
	if !s.recent(p) {
		return EmergencyAccess{}, ErrReauth
	}
	var out EmergencyAccess
	err := s.emergencyWrite(ctx, p, id, func(st *state, w who, r *emergencyRow) error {
		switch {
		case r.Grantor != w.user:
			return ErrDenied
		case in.Grantee != "" && in.Grantee != r.Grantee:
			return inputErr("a contact cannot change; name the new one and remove this one")
		case in.Revision != r.Version:
			return ErrConflict
		case r.Status != EmergencyInvited && r.Status != EmergencyAccepted:
			return ErrEmergency
		}
		next := *r
		if in.Level != "" {
			next.Level = in.Level
		}
		if in.WaitDays != 0 {
			next.WaitDays = in.WaitDays
		}
		if err := checkLevel(next.Level, next.WaitDays); err != nil {
			return err
		}
		next.Version++
		next.Updated = st.now
		if err := st.saveEmergency(&next); err != nil {
			return err
		}
		st.record(w.event(via, "vault.emergency.update", r.ID, r.Grantee+" ("+levelWords(&next)+")"))
		out = st.emergencyView(&next)
		return nil
	})
	return out, err
}

// RemoveEmergencyContact ends a relationship at once: the grantor or the contact may, in any state.
func (s *Service) RemoveEmergencyContact(ctx context.Context, p store.Principal, via, id string) error {
	return s.emergencyWrite(ctx, p, id, func(st *state, w who, r *emergencyRow) error {
		delete(st.emerg, r.ID)
		st.drop(emergencyKey + r.ID)
		st.record(w.event(via, "vault.emergency.remove", r.ID, r.Grantee+" for "+r.Grantor+"'s vault"))
		st.tell(i18n.T(st.lang, "%s ended %s's emergency access to the vault of %s via %s", w.name(), r.Grantee, r.Grantor, via))
		return nil
	})
}

// AcceptEmergencyInvitation is the contact agreeing to be one.
func (s *Service) AcceptEmergencyInvitation(ctx context.Context, p store.Principal, via, id string) (EmergencyAccess, error) {
	var out EmergencyAccess
	err := s.emergencyWrite(ctx, p, id, func(st *state, w who, r *emergencyRow) error {
		if r.Grantee != w.user || !st.valid(r) {
			return ErrNotFound
		}
		if r.Status != EmergencyInvited {
			return ErrEmergency
		}
		next := *r
		next.Status, next.Accepted, next.Updated = EmergencyAccepted, st.now, st.now
		next.Version++
		if err := st.saveEmergency(&next); err != nil {
			return err
		}
		st.record(w.event(via, "vault.emergency.accept", r.ID, "for "+r.Grantor+"'s vault ("+levelWords(r)+")"))
		st.tell(i18n.T(st.lang, "%s accepted being the emergency contact for the vault of %s via %s", w.name(), r.Grantor, via))
		out = st.emergencyView(&next)
		return nil
	})
	return out, err
}

// RequestEmergencyAccess is the contact asking for access, which the grantor is told of: it is
// granted when the grantor approves, or by itself once the wait time has run out. It needs a recent
// sign-in.
func (s *Service) RequestEmergencyAccess(ctx context.Context, p store.Principal, via, id string) (EmergencyAccess, error) {
	if p.Person() && !s.recent(p) {
		return EmergencyAccess{}, ErrReauth
	}
	var out EmergencyAccess
	err := s.emergencyWrite(ctx, p, id, func(st *state, w who, r *emergencyRow) error {
		if r.Grantee != w.user || !st.valid(r) {
			return ErrNotFound
		}
		if r.Status != EmergencyAccepted {
			return ErrEmergency
		}
		next := *r
		next.Status, next.Requested, next.Updated = EmergencyRequested, st.now, st.now
		next.Approved, next.ApprovedBy = time.Time{}, ""
		next.Version++
		if err := st.saveEmergency(&next); err != nil {
			return err
		}
		at := next.grantsAt().Format(time.RFC3339)
		st.record(w.event(via, "vault.emergency.request", r.ID, "to "+r.Grantor+"'s vault ("+levelWords(r)+"), granted at "+at+" unless rejected"))
		st.tell(i18n.T(st.lang, "%s asked for emergency access to the vault of %s via %s; it is granted at %s unless %s rejects it", w.name(), r.Grantor, via, at, r.Grantor))
		st.note(EmergencyAsked, &next)
		out = st.emergencyView(&next)
		return nil
	})
	return out, err
}

// ApproveEmergencyAccess is the grantor granting a pending request before its wait runs out. It needs
// a recent sign-in.
func (s *Service) ApproveEmergencyAccess(ctx context.Context, p store.Principal, via, id string) (EmergencyAccess, error) {
	if p.Person() && !s.recent(p) {
		return EmergencyAccess{}, ErrReauth
	}
	var out EmergencyAccess
	err := s.emergencyWrite(ctx, p, id, func(st *state, w who, r *emergencyRow) error {
		if r.Grantor != w.user {
			return ErrDenied
		}
		if r.Status != EmergencyRequested {
			return ErrEmergency
		}
		next := *r
		next.Status, next.Approved, next.ApprovedBy, next.Updated = EmergencyApproved, st.now, w.user, st.now
		next.Version++
		if err := st.saveEmergency(&next); err != nil {
			return err
		}
		st.record(w.event(via, "vault.emergency.approve", r.ID, r.Grantee+" ("+levelWords(r)+")"))
		st.tell(i18n.T(st.lang, "%s granted %s emergency access to their vault via %s", w.name(), r.Grantee, via))
		st.note(EmergencyAllowed, &next)
		out = st.emergencyView(&next)
		return nil
	})
	return out, err
}

// RejectEmergencyAccess is the grantor refusing a pending request, or taking back access granted: the
// contact stays one and may ask again. Nothing more is needed to take access away.
func (s *Service) RejectEmergencyAccess(ctx context.Context, p store.Principal, via, id string) (EmergencyAccess, error) {
	var out EmergencyAccess
	err := s.emergencyWrite(ctx, p, id, func(st *state, w who, r *emergencyRow) error {
		if r.Grantor != w.user {
			return ErrDenied
		}
		var action, line string
		switch r.Status {
		case EmergencyRequested:
			action, line = "vault.emergency.reject", i18n.T(st.lang, "%s rejected %s's request for emergency access to their vault via %s", w.name(), r.Grantee, via)
		case EmergencyApproved:
			action, line = "vault.emergency.revoke", i18n.T(st.lang, "%s revoked %s's emergency access to their vault via %s", w.name(), r.Grantee, via)
		default:
			return ErrEmergency
		}
		next := *r
		next.Status, next.Requested, next.Approved, next.ApprovedBy, next.Updated = EmergencyAccepted, time.Time{}, time.Time{}, "", st.now
		next.Version++
		if err := st.saveEmergency(&next); err != nil {
			return err
		}
		st.record(w.event(via, action, r.ID, r.Grantee))
		st.tell(line)
		out = st.emergencyView(&next)
		return nil
	})
	return out, err
}

// granted is relationship id for its contact w with access granted now, settled.
func (st *state) granted(w who, id string) (*emergencyRow, error) {
	r := st.emerg[id]
	if !w.person() || r == nil || r.Grantee != w.user || !st.valid(r) {
		return nil, ErrNotFound
	}
	st.settle(r)
	if r.Status != EmergencyApproved {
		return nil, ErrEmergency
	}
	return r, nil
}

// EmergencyItems lists the grantor's personal items, outside the trash, for a contact whose access is
// granted: read-only, with each item's own routes to reveal, download and see what was done with it.
// A contact's looks are recorded, at most once every ten minutes.
func (s *Service) EmergencyItems(ctx context.Context, p store.Principal, via, id string) ([]Item, error) {
	if err := personOnly(p); err != nil {
		return nil, err
	}
	out := []Item{}
	seen := p.Key() + "\x00" + id
	var looked time.Time
	err := s.write(ctx, &p, func(st *state, w who) error {
		r, err := st.granted(w, id)
		if err != nil {
			return err
		}
		st.eachItem(func(it *itemRow) {
			if it.Owner == r.Grantor && it.Deleted.IsZero() {
				out = append(out, st.view(w, it))
			}
		})
		if last, ok := s.emergSeen.Load(seen); !ok || st.now.Sub(last.(time.Time)) >= 10*time.Minute {
			st.record(w.event(via, "vault.emergency.view", r.ID, r.Grantor+"'s vault: "+itoa(len(out))+" items"))
			looked = st.now
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrAnchorPending) {
		return nil, err
	}
	if !looked.IsZero() {
		s.emergSeen.Store(seen, looked) // only once the look is on record
	}
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b Item) int {
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

// TakeOver moves every personal item of the grantor, those in the trash too, into the contact's own
// vault or a collection the contact may edit, for a contact with takeover access granted, who gives
// their password. The items keep their ids, content, history and attachments; agents' grants on them
// end, since they were the grantor's to give. Each item's move is recorded.
func (s *Service) TakeOver(ctx context.Context, p store.Principal, via, id string, in TakeoverInput) (Takeover, error) {
	if err := personOnly(p); err != nil {
		return Takeover{}, err
	}
	if _, err := s.checkPassword(p, in.Password); err != nil {
		return Takeover{}, err
	}
	out := Takeover{CollectionID: in.CollectionID}
	err := s.write(ctx, &p, func(st *state, w who) error {
		r, err := st.granted(w, id)
		if err != nil {
			return err
		}
		if r.Level != EmergencyTakeover {
			return ErrDenied
		}
		dest := "their own vault"
		if in.CollectionID != "" {
			c := st.colls[in.CollectionID]
			if c == nil || !st.collAccess(w, c.ID).sees() {
				return ErrNotFound
			}
			if !st.collAccess(w, c.ID).canEdit() {
				return ErrDenied
			}
			dest = "collection " + c.Name
		}
		var moved []*itemRow
		st.eachItem(func(it *itemRow) {
			if it.Owner == r.Grantor {
				moved = append(moved, it)
			}
		})
		ended := 0
		for _, it := range moved {
			next := *it
			if in.CollectionID != "" {
				next.Owner, next.Collections = "", []string{in.CollectionID}
			} else {
				next.Owner, next.Collections = w.user, nil
			}
			next.Version++
			next.Updated, next.UpdatedBy = st.now, w.name()
			if err := st.saveItem(&next); err != nil {
				return err
			}
			for gid, g := range st.grants {
				if g.Item == it.ID {
					st.drop(grantKey + gid)
					delete(st.grants, gid)
					ended++
				}
			}
			from := "from " + r.Grantor + "'s vault to "
			st.record(w.itemEvent(via, "vault.item.takeover", &next, from+dest, from+dest))
		}
		next := *r
		next.TakenOver, next.TakenOverItems, next.Updated = st.now, len(moved), st.now
		next.Version++
		if err := st.saveEmergency(&next); err != nil {
			return err
		}
		if in.CollectionID != "" {
			dest = "a collection" // which one, each item's own entry says, to whoever sees it
		}
		detail := itoa(len(moved)) + " items of " + r.Grantor + "'s vault to " + dest
		if ended > 0 {
			detail += "; " + itoa(ended) + " agents' grants on them ended"
		}
		st.record(marked(w.event(via, "vault.emergency.takeover", r.ID, detail), store.VaultOpen))
		st.tell(i18n.T(st.lang, "%s took over %d items of the vault of %s through emergency access via %s", w.name(), len(moved), r.Grantor, via))
		out.Items = len(moved)
		return nil
	})
	return out, err
}
