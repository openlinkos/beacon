// Command trimcss writes the design system's stylesheet as Beacon's own pages need it: the rules that can
// match something the templates, the code or the scripts of internal/web put on a page, and no others.
// scripts/update-ui.sh runs it on the package's file:
//
//	go run ./internal/web/trimcss PACKAGE/ui.css internal/web
//
// It writes static/ol/ui.css, and beside itself dropped.txt, the names whose rules it left out, by which
// TestNoPageUsesWhatWasDropped tells that a page began to use one. The same input gives the same bytes.
//
// It leaves out a selector only when it asks for a class or a brand no page has. Everything else stays: the
// rules for elements, attributes and states, every variable (a status page's own stylesheet may read them)
// and the fonts. Animations and registered properties stay when a rule left, or another stylesheet, names them.
package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/catalog"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: trimcss PACKAGE/ui.css internal/web")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "trimcss:", err)
		os.Exit(1)
	}
}

func run(from, web string) error {
	src, err := os.ReadFile(from) //nolint:gosec // G304: the file the script names
	if err != nil {
		return err
	}
	u, err := scan(web)
	if err != nil {
		return err
	}
	out, dropped, err := trim(string(src), u)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(web, "static", "ol", "ui.css"), []byte(out), 0o644); err != nil { //nolint:gosec // G306: a source file
		return err
	}
	return os.WriteFile(filepath.Join(web, "trimcss", "dropped.txt"), []byte(strings.Join(dropped, "\n")+"\n"), 0o644) //nolint:gosec // G306: a source file
}

// used is what the pages can have on them.
type used struct {
	names  map[string]bool // the classes: ol-btn
	starts []string        // the starts of classes a template or the code completes: ol-badge-
	styles map[string]bool // every name in the stylesheets served beside this one
}

var (
	className = regexp.MustCompile(`\bol-[a-z0-9-]*`)
	cssName   = regexp.MustCompile(`[-_a-zA-Z][-\w]*`)
	brand     = regexp.MustCompile(`^\[data-brand="(.*)"\]$`)
)

// scan reads the templates, the code and the scripts of internal/web. It takes every word that could be a
// class, in a comment too: a word too many keeps a rule, one too few loses it.
func scan(web string) (used, error) {
	u := used{names: map[string]bool{}, styles: map[string]bool{}}
	err := filepath.WalkDir(web, func(path string, d fs.DirEntry, err error) error { //nolint:gosec // G703: the folder the script names
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch rel, _ := filepath.Rel(web, path); filepath.ToSlash(rel) {
			case "static/ol", "static/workspace", "trimcss": // the package's files, the console's, and this command
				return fs.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(path)
		if ext != ".html" && ext != ".js" && ext != ".css" && ext != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path) //nolint:gosec // G304, G122: a source file of the repository
		if err != nil {
			return err
		}
		if ext == ".css" {
			addNames(u.styles, stripComments(string(b)))
			return nil
		}
		for _, name := range className.FindAllString(string(b), -1) {
			if strings.HasSuffix(name, "-") {
				u.starts = append(u.starts, name)
			} else {
				u.names[name] = true
			}
		}
		return nil
	})
	return u, err
}

func addNames(to map[string]bool, css string) {
	for _, name := range cssName.FindAllString(css, -1) {
		to[name] = true
	}
}

// has reports whether a page can have what a line of dropped.txt names, as a stylesheet writes it: a class
// (.ol-btn) or a brand ([data-brand="beacon"]); or whether another stylesheet names an animation
// (@keyframes ol-spin) or a property (@property --ol-index).
func (u used) has(name string) bool {
	if m := brand.FindStringSubmatch(name); m != nil {
		return slices.Contains(catalog.StatusBrands, m[1])
	}
	if class, ok := strings.CutPrefix(name, "."); ok {
		return u.names[class] || slices.ContainsFunc(u.starts, func(s string) bool { return strings.HasPrefix(class, s) })
	}
	_, name, _ = strings.Cut(name, " ")
	return u.styles[name]
}

// node is a statement (@layer a, b;) or a block. The groups (@layer, @media and their like) hold more nodes;
// any other block is kept or left out whole.
type node struct {
	head  string
	block bool
	group bool
	nodes []node
	body  string
}

var groupHead = regexp.MustCompile(`^@(layer|media|supports|container|scope|starting-style)\b`)

// trim returns the stylesheet without what no page can use, and the names it asked for that no page has.
func trim(src string, u used) (string, []string, error) {
	banner, rest, ok := strings.Cut(src, "*/")
	if !ok || !strings.HasPrefix(banner, "/*!") {
		return "", nil, fmt.Errorf("the stylesheet does not begin with its /*! banner")
	}
	nodes, err := parse(stripComments(rest))
	if err != nil {
		return "", nil, err
	}
	dropped := map[string]bool{}
	nodes = filter(nodes, func(n node) (node, bool) {
		if strings.HasPrefix(n.head, "@") {
			return n, true
		}
		var kept []string
		for _, sel := range split(n.head) {
			if canMatch(sel, u, dropped) {
				kept = append(kept, sel)
			}
		}
		n.head = strings.Join(kept, ",\n")
		return n, len(kept) > 0
	})
	// What the rules left name, on top of the other stylesheets: animations first, which may name a property.
	styles := maps.Clone(u.styles)
	u.styles = styles
	each(nodes, func(n node) {
		if !strings.HasPrefix(n.head, "@") {
			addNames(styles, n.body)
		}
	})
	for _, kind := range []string{"@keyframes", "@property"} {
		nodes = filter(nodes, func(n node) (node, bool) {
			if !strings.HasPrefix(n.head, kind+" ") {
				return n, true
			}
			if !u.has(n.head) {
				dropped[n.head] = true
				return n, false
			}
			addNames(styles, n.body)
			return n, true
		})
	}
	var out bytes.Buffer
	out.WriteString(banner + "*/\n")
	out.WriteString("/* Generated from the package's dist/ui.css by scripts/update-ui.sh, and trimmed: only the rules the pages\n" +
		"   Beacon serves itself can use. Do not edit it by hand; NOTICE says more. */\n\n")
	write(&out, nodes, "")
	return out.String(), slices.Sorted(maps.Keys(dropped)), nil
}

// filter applies keep to every node that is not a group, and leaves out the groups that end up empty.
func filter(nodes []node, keep func(node) (node, bool)) []node {
	var out []node
	for _, n := range nodes {
		var ok bool
		if n.group {
			n.nodes = filter(n.nodes, keep)
			ok = len(n.nodes) > 0
		} else {
			n, ok = keep(n)
		}
		if ok {
			out = append(out, n)
		}
	}
	return out
}

func each(nodes []node, f func(node)) {
	for _, n := range nodes {
		if n.group {
			each(n.nodes, f)
		} else {
			f(n)
		}
	}
}

func write(out *bytes.Buffer, nodes []node, indent string) {
	for _, n := range nodes {
		out.WriteString(indent + strings.ReplaceAll(n.head, ",\n", ",\n"+indent))
		switch {
		case !n.block:
			out.WriteString(";\n")
			continue
		case n.group:
			out.WriteString(" {\n")
			write(out, n.nodes, indent+"  ")
		case !strings.Contains(n.body, "\n"):
			out.WriteString(" {" + n.body + "}\n")
			continue
		default:
			out.WriteString(" {\n")
			for line := range strings.Lines(n.body) {
				if strings.TrimSpace(line) != "" {
					out.WriteString(strings.TrimRight(line, " \n") + "\n")
				}
			}
		}
		out.WriteString(indent + "}\n")
	}
}

// parse reads a stylesheet without comments.
func parse(s string) ([]node, error) {
	var nodes []node
	for {
		s = strings.TrimSpace(s)
		if s == "" {
			return nodes, nil
		}
		end := find(s, ";{}")
		if end == len(s) || s[end] == '}' {
			return nil, fmt.Errorf("no block after %.60q", s)
		}
		n := node{head: strings.TrimSpace(s[:end]), block: s[end] == '{'}
		s = s[end+1:]
		if n.block {
			end = find(s, "}")
			if end == len(s) {
				return nil, fmt.Errorf("the block of %.60q does not end", n.head)
			}
			n.body, s = s[:end], s[end+1:]
			if n.group = groupHead.MatchString(n.head); n.group {
				var err error
				if n.nodes, err = parse(n.body); err != nil {
					return nil, err
				}
			}
		}
		nodes = append(nodes, n)
	}
}

// find returns the index of the first of the characters in stop that lies outside strings, parentheses,
// brackets and blocks, or len(s).
func find(s, stop string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case depth == 0 && strings.IndexByte(stop, c) >= 0:
			return i
		case c == '\\':
			i++
		case c == '"' || c == '\'':
			i += quoted(s[i:]) - 1
		case strings.IndexByte("([{", c) >= 0:
			depth++
		case strings.IndexByte(")]}", c) >= 0:
			depth--
		}
	}
	return len(s)
}

// quoted returns the length of the string s begins with, its quotes included.
func quoted(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case s[0]:
			return i + 1
		}
	}
	return len(s)
}

func stripComments(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		n := 1
		switch {
		case strings.HasPrefix(s[i:], "/*"):
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return out.String()
			}
			i += end + 4
			continue
		case s[i] == '\\':
			n = 2
		case s[i] == '"' || s[i] == '\'':
			n = quoted(s[i:])
		}
		n = min(n, len(s)-i)
		out.WriteString(s[i : i+n])
		i += n
	}
	return out.String()
}

// split cuts a selector list at its commas.
func split(list string) []string {
	var out []string
	for {
		end := find(list, ",")
		out = append(out, strings.TrimSpace(list[:end]))
		if end == len(list) {
			return out
		}
		list = list[end+1:]
	}
}

var selectorName = regexp.MustCompile(`^[-\w]+`)

// canMatch reports whether every class and brand a selector asks for can be on a page, and adds those that
// cannot to missing. What :not() excludes is not asked for.
func canMatch(sel string, u used, missing map[string]bool) bool {
	ok := true
	need := func(name string) {
		if !u.has(name) {
			missing[name] = true
			ok = false
		}
	}
	for i := 0; i < len(sel); i++ {
		switch sel[i] {
		case '\\':
			i++
		case '.':
			name := selectorName.FindString(sel[i+1:])
			need("." + name)
			i += len(name)
		case '[':
			end := i + 1 + find(sel[i+1:], "]")
			if attr := sel[i:min(end+1, len(sel))]; brand.MatchString(attr) {
				need(attr)
			}
			i = end
		case ':':
			name := selectorName.FindString(sel[i+1:])
			i += len(name)
			if !strings.HasPrefix(sel[i+1:], "(") {
				continue
			}
			end := i + 2 + find(sel[i+2:], ")")
			switch name {
			case "is", "where", "has":
				some := false
				for _, one := range split(sel[i+2 : end]) {
					some = canMatch(one, u, missing) || some
				}
				ok = ok && some
			}
			i = end
		}
	}
	return ok
}
