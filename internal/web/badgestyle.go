package web

import (
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A badge's look, from its address, as shields.io and Uptime Kuma's badges take it: style (flat, the
// default, flat-square, plastic or for-the-badge), label (the text on the left, in place of the page's,
// component's or monitor's name; empty for none), labelColor and color (the left's and the value's
// background: #rrggbb, #rgb, or one of shields.io's names such as brightgreen). What cannot be read is
// left as it would be, so that a badge in someone's README always draws.

// BadgeStyles are the styles a badge may be drawn in, the default first.
var BadgeStyles = []string{"flat", "flat-square", "plastic", "for-the-badge"}

// badgeLook is what a badge's address asks of its look.
type badgeLook struct {
	style       string
	label       *string // nil: the badge's own
	labelColour string  // #rrggbb, or "" for the default
	colour      string
}

// badgeNamedColours are shields.io's colour names.
var badgeNamedColours = map[string]string{
	"brightgreen": "#44cc11", "green": "#97ca00", "yellowgreen": "#a4a61d", "yellow": "#dfb317", "orange": "#fe7d37",
	"red": "#e05d44", "blue": "#007ec6", "grey": "#555555", "gray": "#555555", "lightgrey": "#9f9f9f", "lightgray": "#9f9f9f",
	"success": "#44cc11", "important": "#fe7d37", "critical": "#e05d44", "informational": "#007ec6", "inactive": "#9f9f9f",
}

var hexColour = regexp.MustCompile(`^#?([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// badgeColour reads a colour: a name of shields.io's, or hexadecimal with or without #. "" when it is
// neither.
func badgeColour(s string) string {
	s = strings.TrimSpace(s)
	if c, ok := badgeNamedColours[strings.ToLower(s)]; ok {
		return c
	}
	m := hexColour.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	h := strings.ToLower(m[1])
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	return "#" + h
}

// textOn is the text colour that reads on the background bg (#rrggbb): dark on light colours, white on
// the rest.
func textOn(bg string) string {
	v, err := strconv.ParseUint(strings.TrimPrefix(bg, "#"), 16, 32)
	if err != nil {
		return "#ffffff"
	}
	r, g, b := float64(v>>16&0xff), float64(v>>8&0xff), float64(v&0xff)
	if 0.299*r+0.587*g+0.114*b > 160 {
		return "#1f2328"
	}
	return "#ffffff"
}

// badgeLookOf reads a badge's look from its address's query.
func badgeLookOf(q url.Values) badgeLook {
	l := badgeLook{style: "flat"}
	if s := q.Get("style"); slices.Contains(BadgeStyles, s) {
		l.style = s
	}
	if q.Has("label") {
		label := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, strings.TrimSpace(q.Get("label")))
		if utf8.RuneCountInString(label) > 40 {
			label = string([]rune(label)[:39]) + "…"
		}
		l.label = &label
	}
	l.labelColour = badgeColour(q.Get("labelColor"))
	l.colour = badgeColour(q.Get("color"))
	return l
}

// svg draws a badge of label and value, value on the colour col (background, text), in the look asked.
func (l badgeLook) svg(label, value string, col [2]string) string {
	if l.label != nil {
		label = *l.label
	}
	labelBG, labelFG := "#3f4049", "#ffffff"
	if l.labelColour != "" {
		labelBG, labelFG = l.labelColour, textOn(l.labelColour)
	}
	if l.colour != "" {
		col = [2]string{l.colour, textOn(l.colour)}
	}
	return drawBadge(l.style, label, value, labelBG, labelFG, col[0], col[1])
}

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// drawBadge draws a badge in style: the label (none when empty) on labelBG, the value on valueBG. The
// colours are #rrggbb, never what a reader typed.
func drawBadge(style, label, value, labelBG, labelFG, valueBG, valueFG string) string {
	height, radius, fontSize, baseline, pad := 20, 4, 11, 14, 12
	width := textWidth
	switch style {
	case "flat-square":
		radius = 0
	case "plastic":
		height, baseline = 18, 13
	case "for-the-badge":
		height, radius, fontSize, baseline, pad = 28, 0, 10, 18, 20
		label, value = strings.ToUpper(label), strings.ToUpper(value)
		width = func(s string) int { return textWidth(s)*10/11 + utf8.RuneCountInString(s)*3/2 }
	}
	lw := 0
	if label != "" {
		lw = width(label) + pad
	}
	vw := width(value) + pad
	w := lw + vw
	aria := xmlText(value)
	if label != "" {
		aria = xmlText(label) + ": " + aria
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" role="img" aria-label="%s">`, w, height, aria)
	fmt.Fprintf(&b, `<title>%s</title>`, aria)
	if style == "plastic" {
		b.WriteString(`<linearGradient id="s" x2="0" y2="100%"><stop offset="0" stop-color="#fff" stop-opacity=".7"/>` +
			`<stop offset=".1" stop-color="#aaa" stop-opacity=".1"/><stop offset=".9" stop-color="#000" stop-opacity=".3"/>` +
			`<stop offset="1" stop-color="#000" stop-opacity=".5"/></linearGradient>`)
	}
	if radius > 0 {
		fmt.Fprintf(&b, `<clipPath id="r"><rect width="%d" height="%d" rx="%d"/></clipPath><g clip-path="url(#r)">`, w, height, radius)
	} else {
		b.WriteString(`<g>`)
	}
	if label != "" {
		fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="%s"/>`, lw, height, labelBG)
	}
	fmt.Fprintf(&b, `<rect x="%d" width="%d" height="%d" fill="%s"/>`, lw, vw, height, valueBG)
	if style == "plastic" {
		fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="url(#s)"/>`, w, height)
	}
	b.WriteString(`</g>`)
	fmt.Fprintf(&b, `<g font-family="Geist,Verdana,DejaVu Sans,sans-serif" font-size="%d" text-anchor="middle"`, fontSize)
	if style == "for-the-badge" {
		b.WriteString(` letter-spacing="1.2"`)
	}
	b.WriteString(`>`)
	if label != "" {
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="%s">%s</text>`, lw/2, baseline, labelFG, xmlText(label))
	}
	weight := ""
	if style == "for-the-badge" {
		weight = ` font-weight="bold"`
	}
	fmt.Fprintf(&b, `<text x="%d" y="%d" fill="%s"%s>%s</text></g></svg>`, lw+vw/2, baseline, valueFG, weight, xmlText(value))
	return b.String()
}
