package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"strings"
)

// The icons the server's pages draw, all from the design system's set (static/ol/icons.json, Lucide). Every
// page carries its own as one hidden sprite of symbols, so that an icon is <use href="#i-name"> and nothing
// is fetched for it; TestIcons checks that each exists in the set and is plain shapes.
var (
	iconNames   = []string{"download"}                                                                          // the pages a link opens
	statusIcons = []string{"chevron-down", "arrow-left", "arrow-right", "activity", "terminal", "shield-check"} // the status pages and the landing page

	sprite, statusSprite = spriteOf(iconNames), spriteOf(statusIcons)
)

// iconShape is what a symbol may hold: the plain shapes Lucide draws with, and their geometry.
var iconShape = regexp.MustCompile(`^(\s*<(path|circle|rect|line|polyline|polygon|ellipse)(\s+[a-z][a-z0-9-]*="[-0-9a-zA-Z .,]*")*\s*/>)*\s*$`)

// spriteOf is the hidden <svg> with a <symbol> for each icon named, from the vendored set.
func spriteOf(names []string) template.HTML {
	b, err := static.ReadFile("static/ol/icons.json")
	if err != nil {
		panic(err)
	}
	var set struct {
		ViewBox string            `json:"viewBox"`
		Icons   map[string]string `json:"icons"`
	}
	if err := json.Unmarshal(b, &set); err != nil {
		panic(err)
	}
	if !regexp.MustCompile(`^[0-9 ]+$`).MatchString(set.ViewBox) {
		panic("icons.json: an unexpected viewBox")
	}
	var sb strings.Builder
	sb.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" hidden aria-hidden="true">`)
	for _, name := range names {
		shape, ok := set.Icons[name]
		if !ok || !iconShape.MatchString(shape) {
			panic(fmt.Sprintf("icons.json: icon %q is missing or not plain shapes", name))
		}
		fmt.Fprintf(&sb, `<symbol id="i-%s" viewBox="%s">%s</symbol>`, name, set.ViewBox, shape)
	}
	sb.WriteString(`</svg>`)
	return template.HTML(sb.String()) //nolint:gosec // G203: built from the vendored icon set, checked above to be plain shapes
}

// iconFuncs are the templates' functions that draw an icon from the sprite of names: icon, and iconSm, smaller.
func iconFuncs(names []string) template.FuncMap {
	draw := func(class string) func(string) (template.HTML, error) {
		return func(name string) (template.HTML, error) {
			if !slices.Contains(names, name) {
				return "", fmt.Errorf("no icon %q in the page's sprite", name)
			}
			return template.HTML(`<svg class="` + class + `" aria-hidden="true"><use href="#i-` + name + `"/></svg>`), nil //nolint:gosec // G203: a known name and class
		}
	}
	return template.FuncMap{"icon": draw("ol-icon"), "iconSm": draw("ol-icon ol-icon-sm")}
}
