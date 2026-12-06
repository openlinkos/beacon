package monitor

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/openlinkos/beacon/internal/probe"
)

// A browser monitor compiles to the browser prober's module, of the sixth probe protocol so that older
// probes neither get it nor fail it; it names where it is checked from, and leaves nothing behind when
// its type changes.
func TestBrowserMonitor(t *testing.T) {
	m := Monitor{ID: "shop", Type: TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-1"}, IPVersion: "ip6",
		Browser: &Browser{Accepted: []string{"200-201", "301"}, Keyword: "Welcome (back)?", KeywordRegex: true, IgnoreTLS: true,
			ViewportWidth: 390, ViewportHeight: 844}}
	m.Normalize()
	if err := m.Check(Known{}); err != nil {
		t.Fatal(err)
	}
	if m.IPVersion != "" {
		t.Errorf("ip_version kept: %q", m.IPVersion)
	}
	mod, err := m.Module()
	if err != nil {
		t.Fatal(err)
	}
	b := mod.Browser
	if mod.Prober != "browser" || mod.Protocol() != 6 || !slices.Equal(b.ValidStatusCodes, []int{200, 201, 301}) || b.Keyword != "Welcome (back)?" ||
		b.ViewportWidth != 390 || b.TLSConfig == nil || !b.TLSConfig.InsecureSkipVerify {
		t.Fatalf("module: %d %+v", mod.Protocol(), b)
	}
	// a keyword that is not a regular expression is looked for as it is written
	lit := Monitor{ID: "lit", Type: TypeBrowser, Target: "https://shop.example.com/", Regions: []string{"overseas"},
		Browser: &Browser{Keyword: "1+1 = 2", KeywordAbsent: true}}
	lit.Normalize()
	if mod, err := lit.Module(); err != nil || mod.Browser.Keyword != `1\+1 = 2` || !mod.Browser.KeywordAbsent {
		t.Fatalf("literal keyword: %v %+v", err, mod)
	}
	// the default viewport and status are left out, as the HTTP monitor's are
	def := Monitor{ID: "def", Type: TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-1"},
		Browser: &Browser{Accepted: []string{"200-299"}, ViewportWidth: 1280, ViewportHeight: 720, KeywordRegex: true}}
	def.Normalize()
	if def.Browser.Accepted != nil || def.Browser.ViewportWidth != 0 || def.Browser.KeywordRegex {
		t.Errorf("defaults kept: %+v", def.Browser)
	}
	// a clone has its own settings
	c := m.Clone()
	c.Browser.Accepted[0] = "500"
	if m.Browser.Accepted[0] != "200-201" {
		t.Error("a clone shares the accepted statuses")
	}
	// another type drops the settings
	h := m.Clone()
	h.Type = TypeHTTP
	h.Normalize()
	if h.Browser != nil {
		t.Error("an http monitor kept the browser's settings")
	}
	// the files take it as the API does
	out, err := yaml.Marshal(m)
	if err != nil || !strings.Contains(string(out), "browser:") || !strings.Contains(string(out), "viewport_width: 390") {
		t.Fatalf("yaml: %v\n%s", err, out)
	}

	for want, bad := range map[string]Monitor{
		"locations":        {ID: "a", Type: TypeBrowser, Target: "https://shop.example.com/"},
		"target":           {ID: "a", Type: TypeBrowser, Target: "shop.example.com", Locations: []string{"edge-1"}},
		"accepted_status":  {ID: "a", Type: TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-1"}, Browser: &Browser{Accepted: []string{"2xx"}}},
		"browser.keyword":  {ID: "a", Type: TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-1"}, Browser: &Browser{Keyword: "(", KeywordRegex: true}},
		"viewport":         {ID: "a", Type: TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-1"}, Browser: &Browser{ViewportWidth: 390}},
		"viewport_width":   {ID: "a", Type: TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-1"}, Browser: &Browser{ViewportWidth: 4000, ViewportHeight: 800}},
		"credentials":      {ID: "a", Type: TypeBrowser, Target: "https://u:p@shop.example.com/", Locations: []string{"edge-1"}},
		"shorter than the": {ID: "a", Type: TypeBrowser, Target: "https://shop.example.com/", Locations: []string{"edge-1"}, Interval: 30, Timeout: 30},
	} {
		bad.Normalize()
		if err := bad.Check(Known{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if !slices.Contains(probe.SixthProbers, mod.Prober) {
		t.Error("the browser prober is not of the sixth protocol")
	}
}
