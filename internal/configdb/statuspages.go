package configdb

import (
	"encoding/json"
	"fmt"

	"github.com/openlinkos/beacon/internal/catalog"
)

// Status pages are part of the catalogue (catalog/*.yaml, under status_pages) and items of their own,
// stored as status_page/<name>, so that a page is changed, versioned and reverted like a monitor. The
// catalogue's checks say whether a page is well formed; the warnings here say what it names that no
// monitor has, which is no error: monitors are often added after the page that shows them.

// statusPage reads a status page given as JSON in the shape of its file, for the page called key.
func statusPage(raw json.RawMessage, key string) (catalog.StatusPage, error) {
	var p catalog.StatusPage
	if err := strict(raw, "status page {title, components: [{name, title, services}], ...}", &p); err != nil {
		return p, err
	}
	if p.Name == "" {
		p.Name = key
	}
	if p.Name != key {
		return p, fmt.Errorf("%w: the status page's name is %q, not %q as in the path", ErrBadInput, p.Name, key)
	}
	return p, nil
}

// PageServices are the monitors (by id, the service label) that back a status page's component: those
// it names, and those labelled with its page label, unless labelled visibility: internal.
func (st *State) PageServices(c catalog.StatusComponent) []string { return st.pageServices(c) }

// State is the configuration in force, for what reads more of it than the catalogue and the targets.
func (s *Service) State() *State { return s.state.Load() }

// pageWarnings lists the status page components that no monitor backs: a service no monitor has, or a
// page label no public monitor carries. Such a component shows "no data".
func pageWarnings(st *State) []string {
	var out []string
	for _, p := range st.Catalog.StatusPages {
		for _, c := range p.Components {
			for _, s := range c.Services {
				if _, ok := st.Monitor(s); !ok {
					out = append(out, fmt.Sprintf("status page %q: component %q names monitor %q, which does not exist; it shows no data until it does",
						p.Name, c.Name, s))
				}
			}
			if c.Page != "" && len(st.PageServices(catalog.StatusComponent{Page: c.Page})) == 0 {
				out = append(out, fmt.Sprintf("status page %q: component %q names page label %q, which no public monitor carries; it shows no data until one does",
					p.Name, c.Name, c.Page))
			}
		}
	}
	return out
}
