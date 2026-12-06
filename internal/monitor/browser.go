package monitor

import (
	"regexp"
	"slices"

	"github.com/openlinkos/beacon/internal/probe"
)

// TypeBrowser is a page loaded in a real Chromium at each location, scripts and all (the sixth probe
// protocol): its status, a keyword in its text once its scripts ran, and its load time; a screenshot of
// it is kept as evidence (probe.WithScreenshots, store.Screenshot).
const TypeBrowser = "browser"

// Browser is how a browser monitor judges its page: Accepted status codes and ranges of the main
// document (200-299 by default), Keyword in the page's text once its scripts ran (with KeywordAbsent,
// not in it; with KeywordRegex, a regular expression), IgnoreTLS, and the viewport's size (1280 by 720
// by default). Which browser loads it is each probe's operator's choice (beacon-probe -browser).
type Browser struct {
	Accepted       []string `json:"accepted_status,omitempty" yaml:"accepted_status,omitempty"`
	Keyword        string   `json:"keyword,omitempty" yaml:"keyword,omitempty"`
	KeywordAbsent  bool     `json:"keyword_absent,omitempty" yaml:"keyword_absent,omitempty"`
	KeywordRegex   bool     `json:"keyword_regex,omitempty" yaml:"keyword_regex,omitempty"`
	IgnoreTLS      bool     `json:"ignore_tls,omitempty" yaml:"ignore_tls,omitempty"`
	ViewportWidth  int      `json:"viewport_width,omitempty" yaml:"viewport_width,omitempty"`
	ViewportHeight int      `json:"viewport_height,omitempty" yaml:"viewport_height,omitempty"`
}

// normalizeBrowser drops a browser monitor's settings from a monitor of another type, and tidies them.
func (m *Monitor) normalizeBrowser() {
	if m.Type != TypeBrowser {
		m.Browser = nil
		return
	}
	m.IPVersion = "" // the browser resolves names itself
	if b := m.Browser; b != nil {
		if len(b.Accepted) == 1 && b.Accepted[0] == "200-299" {
			b.Accepted = nil
		}
		if b.Keyword == "" {
			b.KeywordAbsent, b.KeywordRegex = false, false
		}
		if b.ViewportWidth == probe.DefaultViewportWidth && b.ViewportHeight == probe.DefaultViewportHeight {
			b.ViewportWidth, b.ViewportHeight = 0, 0
		}
	}
}

// checkBrowser checks a browser monitor's settings, and that it names where it is checked from.
func (m *Monitor) checkBrowser(bad func(string, ...any)) {
	if m.Type != TypeBrowser {
		return
	}
	if len(m.Locations) == 0 && len(m.Regions) == 0 {
		bad("locations: name the probe locations, or the regions, whose probes have a browser (beacon-probe -browser); " +
			"a probe without one fails the check with the reason browser")
	}
	b := m.Browser
	if b == nil {
		return
	}
	for _, s := range b.Accepted {
		if _, _, ok := statusRange(s); !ok {
			bad("browser.accepted_status: %q is not a status code or a range such as 200-299", s)
		}
	}
	if len(b.Keyword) > 1000 {
		bad("browser.keyword: at most 1000 characters")
	}
	if b.KeywordRegex {
		if _, err := regexp.Compile(b.Keyword); err != nil {
			bad("browser.keyword: %v", err)
		}
	}
	if (b.ViewportWidth == 0) != (b.ViewportHeight == 0) {
		bad("browser.viewport_width and viewport_height: give both, or neither for %d by %d", probe.DefaultViewportWidth, probe.DefaultViewportHeight)
	}
	if _, err := m.Module(); err != nil {
		bad("%v", err)
	}
}

// browserModule is the probe module of a browser monitor.
func (m *Monitor) browserModule(mod *probe.Module) {
	b := orZero(m.Browser)
	bm := probe.BrowserModule{ViewportWidth: b.ViewportWidth, ViewportHeight: b.ViewportHeight}
	for _, s := range b.Accepted {
		lo, hi, _ := statusRange(s)
		for c := lo; c <= hi; c++ {
			if !slices.Contains(bm.ValidStatusCodes, c) {
				bm.ValidStatusCodes = append(bm.ValidStatusCodes, c)
			}
		}
	}
	slices.Sort(bm.ValidStatusCodes)
	if b.Keyword != "" {
		bm.Keyword, bm.KeywordAbsent = b.Keyword, b.KeywordAbsent
		if !b.KeywordRegex {
			bm.Keyword = regexp.QuoteMeta(b.Keyword)
		}
	}
	if b.IgnoreTLS {
		bm.TLSConfig = &probe.TLSConfig{InsecureSkipVerify: true}
	}
	mod.Browser = bm
}

// cloneBrowser deep-copies a browser monitor's settings into c.
func (m *Monitor) cloneBrowser(c *Monitor) {
	if m.Browser != nil {
		b := *m.Browser
		b.Accepted = slices.Clone(m.Browser.Accepted)
		c.Browser = &b
	}
}
