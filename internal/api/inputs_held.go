package api

import (
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// The version a filled call is held to is the one of what the person was shown, kept here with it. Whoever asks says
// none: a version of its own in the body would have the value go to what it makes of the object after the person
// looked. From the check of the fill until the call has answered, the object is held (store.Hold), or the call is
// refused by the version it was shown at, in the transaction that would write.

// shownTargets are what people were shown of what requests change, by the request.
type shownTargets struct {
	mu sync.Mutex
	of map[string][]shownTarget
}

type shownTarget struct {
	target *InputTarget
	at     time.Time
}

// shownKept is how many looks at one request are kept: a person may have it open in several places.
const shownKept = 8

// show keeps t, which is shown to a person of the request id now, and answers it.
func (x *shownTargets) show(id string, t *InputTarget, now time.Time) *InputTarget {
	if t == nil {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.of == nil {
		x.of = map[string][]shownTarget{}
	}
	for other, looks := range x.of { // a request is open no longer than that
		if now.Sub(looks[len(looks)-1].at) > store.InputTTL {
			delete(x.of, other)
		}
	}
	looks := slices.DeleteFunc(x.of[id], func(s shownTarget) bool { return s.target.Version == t.Version })
	looks = append(looks, shownTarget{t, now})
	x.of[id] = looks[max(0, len(looks)-shownKept):]
	return t
}

// seen is what a person was shown of the request id at a version of it; nil for one nobody was shown.
func (x *shownTargets) seen(id, version string) *InputTarget {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, s := range x.of[id] {
		if s.target.Version == version {
			return s.target
		}
	}
	return nil
}

// heldWhole are the routes that have what the value is given to held whole meanwhile: those that take no version of it,
// and those of a login, which goes by way of machines that the version says nothing of.
var heldWhole = map[string]bool{
	"PUT " + prefix + "databases/{name}/accounts/{account}/login": true,
	"PUT " + prefix + "machines/{name}/accounts/{account}/login":  true,
	"POST " + prefix + "machines/{name}/setup":                    true,
	"POST " + prefix + "notification-channels/test":               true,
}

// keep has what is called object stay as it was shown while the call is made: whole (heldWhole), or by its version where
// the route takes that.
func (t *InputTarget) keep(c inputCall, object, field string, version int64) {
	if takesField(c.route, field) && !heldWhole[c.route.Name()] {
		t.pin, object = map[string]any{field: version}, store.Versioned(object)
	}
	t.hold = append(t.hold, object)
}

// versionFields are the fields that say which version of an object a change is made from.
var versionFields = []string{"if_version", "revision"}

// takesField reports whether o takes the field name, in its body or in its query.
func takesField(o *Operation, name string) bool {
	return len(fieldOf(formsOf(o.Body), name)) > 0 || inQuery(o, name)
}

func inQuery(o *Operation, name string) bool {
	return slices.ContainsFunc(o.Parameters, func(p map[string]any) bool { return p["name"] == name && p["in"] == "query" })
}

// unpinned takes the versions whoever asks has written out of a call to o, in its body and in its path, which it
// answers, where the call will be held to what the person is shown.
func unpinned(o *Operation, at string, body map[string]any) string {
	if describesTarget(o) == nil {
		return at
	}
	for _, name := range versionFields {
		if !takesField(o, name) {
			continue
		}
		delete(body, name)
		path, raw, _ := strings.Cut(at, "?")
		if query, err := url.ParseQuery(raw); err == nil && inQuery(o, name) && query.Has(name) {
			query.Del(name)
			at = strings.TrimSuffix(path+"?"+query.Encode(), "?")
		}
	}
	return at
}
