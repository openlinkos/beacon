package vault

import (
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/store"
)

// The directory names the items an agent's person sees and the agent holds no grant on, so that the agent finds what
// to ask for (asked.go) instead of asking its person in chat. A person shows it to an agent of theirs
// (store.Agent.Directory), and it is off from the start: names and addresses tell which services a person uses.
//
// It has less than the view without secrets: an item's id, type, name, the sites it is for and its collections, and
// nothing else, as DirectoryEntry lists. No username, which is half of a sign-in and often an email address, no note,
// custom field, attachment's name or card's last digits; and of an address only its scheme and host, since a path or a
// query may hold an account's name or a token. A search, for a page's address too, looks at nothing more than is
// shown, so that nobody finds out by it what is not. Reading it opens nothing and is recorded as little as a list of items is.

// ErrDirectoryOff refuses an agent the directory its person does not show it.
var ErrDirectoryOff = errors.New("the directory is not shown to this agent")

// DirectoryEntry is an item an agent may ask for: with its ID, in a request for access.
type DirectoryEntry struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Addresses   []string `json:"addresses,omitempty"`   // the sites it is for, each as scheme and host
	Collections []string `json:"collections,omitempty"` // by name, those its person sees; none: it is in their own vault
}

// Directory lists the items p, an agent, may ask for, by name: with search in a name, an address or a collection's
// name, of a type, and for a web page's address (List). It is as its person sees them now: nothing they no longer
// see, nothing in the trash or their archive, and nothing of a vault that is open to them by emergency access.
func (s *Service) Directory(p store.Principal, f Filter) ([]DirectoryEntry, error) {
	if f.Folder != "" || f.Collection != "" || f.Nested || f.Favourite || f.Archived || f.Trash || f.RPID != "" {
		return nil, inputErr("the directory takes search, type and uri")
	}
	var pg page
	if f.URI != "" {
		var ok bool
		if pg, ok = parsePage(f.URI); !ok {
			return nil, errPageURI
		}
	}
	out := []DirectoryEntry{}
	err := s.read(p, func(st *state, w who) error {
		if w.agent == nil {
			return inputErr("the directory is an agent's; a person sees their items in the list")
		}
		if !w.agent.Directory {
			return Refusal{Kind: ErrDirectoryOff, Text: store.DirectoryHint(w.user)}
		}
		q := strings.ToLower(strings.TrimSpace(f.Search))
		st.eachItem(func(it *itemRow) {
			if f.Type != "" && it.Type != f.Type || f.URI != "" && (it.Type != TypeLogin || !matchesAny(sitesOf(it), pg)) || !st.inDirectory(w, it) || st.visible(w, it) {
				return
			}
			e := st.directoryEntry(w, it)
			if strings.Contains(strings.ToLower(strings.Join(slices.Concat([]string{e.Name}, e.Addresses, e.Collections), "\x00")), q) {
				out = append(out, e)
			}
		})
		return nil
	})
	slices.SortFunc(out, func(a, b DirectoryEntry) int {
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, err
}

// inDirectory reports whether agent w is shown it by name: its person shows it the directory, and sees the item in
// their own lists now. An agent's person is measured as a person who is not there (personWho), so no emergency access
// opens anything.
func (st *state) inDirectory(w who, it *itemRow) bool {
	if w.agent == nil || !w.agent.Directory || !it.Deleted.IsZero() {
		return false
	}
	owner := st.ownerOf(w.agent)
	return owner != nil && st.visible(*owner, it) && st.prefs(owner.user, it.ID).Archived.IsZero()
}

func (st *state) directoryEntry(w who, it *itemRow) DirectoryEntry {
	e := DirectoryEntry{ID: it.ID, Type: it.Type, Name: it.Name}
	for _, u := range sitesOf(it) {
		if !slices.Contains(e.Addresses, u.URI) {
			e.Addresses = append(e.Addresses, u.URI)
		}
	}
	owner := st.ownerOf(w.agent)
	for _, id := range it.Collections {
		if c := st.colls[id]; c != nil && st.collAccess(*owner, id).sees() {
			e.Collections = append(e.Collections, c.Name)
		}
	}
	slices.Sort(e.Collections)
	return e
}

// sitesOf are the sites an item is for, as the directory shows them: a login's addresses and an API credential's
// endpoint. What a page is matched by goes no further than the host.
func sitesOf(it *itemRow) (out []URI) {
	for _, u := range append(slices.Clone(it.Summary.URIs), URI{URI: it.Summary.Endpoint}) {
		if u.Match == "regex" { // an expression is no address
			continue
		}
		if u.Match == "starts_with" || u.Match == "exact" {
			u.Match = "host"
		}
		if u.URI = siteOf(u.URI); u.URI != "" {
			out = append(out, u)
		}
	}
	return out
}

// siteOf is an address's scheme and host, with its port; the host alone when it was written without a scheme, and ""
// for what is no address. The rest, a sign-in before the host, a path, a query, is left out.
func siteOf(address string) string {
	bare := !strings.Contains(address, "://")
	if bare {
		address = "http://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return ""
	}
	if bare {
		return strings.ToLower(u.Host)
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}
