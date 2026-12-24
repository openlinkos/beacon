package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestNoPageUsesWhatWasDropped: a page that begins to use a class of the design system whose rules were
// left out would show without them.
func TestNoPageUsesWhatWasDropped(t *testing.T) {
	u, err := scan("..")
	if err != nil {
		t.Fatal(err)
	}
	if !u.has(".ol-panel") || !u.has(".ol-badge-danger") || u.has(".ol-no-such-class") {
		t.Fatal("the pages' classes are not read")
	}
	b, err := os.ReadFile("dropped.txt")
	if err != nil {
		t.Fatal(err)
	}
	for name := range strings.Lines(string(b)) {
		if name = strings.TrimSpace(name); u.has(name) {
			t.Errorf("%s is used, and static/ol/ui.css has no rules for it: run scripts/update-ui.sh", name)
		}
	}
}

// TestNotice: NOTICE names the stylesheet that is served, not another.
func TestNotice(t *testing.T) {
	css, err := os.ReadFile("../static/ol/ui.css")
	if err != nil {
		t.Fatal(err)
	}
	notice, err := os.ReadFile("../static/ol/NOTICE")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(css)
	if !strings.Contains(string(notice), "\n    ui.css\n      SHA-256 "+hex.EncodeToString(sum[:])+"\n") {
		t.Error("ui.css is not the file NOTICE names: it is written by scripts/update-ui.sh, not by hand")
	}
}

const sheet = `/*! kit 1.0 | MIT */

@layer kit.base, kit.parts;

@property --ol-turn { syntax: "<angle>"; inherits: false; initial-value: 0deg; }
@property --ol-index { syntax: "<integer>"; inherits: true; initial-value: 0; }

@layer kit.base {
  :root { --ol-free: 1px; }
  /* a { comment } with .ol-gone, */
  [data-brand="beacon"] { --ol-mark: red; }
  [data-brand="other"] { --ol-mark: blue; }
  :not(pre) > code,
  input[type="text"] { margin: 0; }
}

@layer kit.parts {
  .ol-btn,
  .ol-gone:is(.ol-btn, a),
  .ol-btn:not(.ol-gone):hover {
    /* kept } without its comment */
    content: "} /* text */ {";
    animation: ol-spin 1s;
  }
  .ol-gone > .ol-btn { color: red; }
  .ol-btn:is(.ol-gone, .ol-lost) { color: red; }
  .ol-btn:is(.ol-gone, [open]) { color: green; }
  .ol-btn:has(> .ol-gone) { color: red; }
  .ol-badge-info { color: blue; }
  @media (width < 10px) {
    @supports (display: grid) {
      .ol-gone { color: red; }
    }
    .ol-lost::before { content: "\"}"; }
  }
  @container (width > 10px) {
    .ol-gone { color: red; }
    .ol-btn { color: red; }
  }
}

@keyframes ol-spin { to { rotate: var(--ol-turn); } }
@keyframes ol-fade { to { opacity: var(--ol-index); } }
@keyframes ol-rise { to { opacity: 1; } }
`

func TestTrim(t *testing.T) {
	u := used{names: map[string]bool{"ol-btn": true}, starts: []string{"ol-badge-"}, styles: map[string]bool{"ol-rise": true}}
	got, dropped, err := trim(sheet, u)
	if err != nil {
		t.Fatal(err)
	}
	_, got, _ = strings.Cut(got, "NOTICE says more. */\n\n")
	want := `@layer kit.base, kit.parts;
@property --ol-turn { syntax: "<angle>"; inherits: false; initial-value: 0deg; }
@layer kit.base {
  :root { --ol-free: 1px; }
  [data-brand="beacon"] { --ol-mark: red; }
  :not(pre) > code,
  input[type="text"] { margin: 0; }
}
@layer kit.parts {
  .ol-btn,
  .ol-btn:not(.ol-gone):hover {
    content: "} /* text */ {";
    animation: ol-spin 1s;
  }
  .ol-btn:is(.ol-gone, [open]) { color: green; }
  .ol-badge-info { color: blue; }
  @container (width > 10px) {
    .ol-btn { color: red; }
  }
}
@keyframes ol-spin { to { rotate: var(--ol-turn); } }
@keyframes ol-rise { to { opacity: 1; } }
`
	if got != want {
		t.Errorf("trimmed:\n%s\nwant:\n%s", got, want)
	}
	if want := []string{".ol-gone", ".ol-lost", "@keyframes ol-fade", "@property --ol-index", `[data-brand="other"]`}; !slices.Equal(dropped, want) {
		t.Errorf("dropped %q, want %q", dropped, want)
	}
	for _, broken := range []string{"a { color: red; }", "/*! kit */ a { color: red;", "/*! kit */ a { color: red; } }", "/*! kit */ @media print { a }"} {
		if _, _, err := trim(broken, u); err == nil {
			t.Errorf("%q is taken for a stylesheet", broken)
		}
	}
}
