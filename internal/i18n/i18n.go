// Package i18n localises what people read: status pages, alert cards and API errors.
//
// Code is written in English. A message is an English format string with its arguments, and the
// Chinese catalogue (zh.go) is keyed by that format string, gettext style, so a message without a
// translation falls back to English. Logs and CLI output stay in English and do not go through this
// package.
package i18n

import (
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
)

// Lang is an interface language.
type Lang string

const (
	EN Lang = "en"
	ZH Lang = "zh"
)

// Langs lists the supported languages in menu order.
var Langs = []Lang{ZH, EN}

// Parse accepts a language code such as "en", "zh" or "zh-CN".
func Parse(s string) (Lang, bool) {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(s)), "-")
	switch base {
	case "en":
		return EN, true
	case "zh":
		return ZH, true
	}
	return "", false
}

// HTML returns the value for the lang attribute of a page.
func (l Lang) HTML() string {
	if l == ZH {
		return "zh-CN"
	}
	return "en"
}

// Name returns the language's name written in that language, as language menus show it.
func (l Lang) Name() string {
	if l == ZH {
		return zhName
	}
	return "English"
}

// Preferred is the languages an Accept-Language header asks for that Beacon has, the most wanted first.
func Preferred(acceptLanguage string) []Lang {
	type pref struct {
		lang Lang
		q    float64
	}
	var prefs []pref
	for part := range strings.SplitSeq(acceptLanguage, ",") {
		tag, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				continue
			}
			q = f
		}
		if l, ok := Parse(tag); ok && q > 0 {
			prefs = append(prefs, pref{l, q})
		}
	}
	sort.SliceStable(prefs, func(i, j int) bool { return prefs[i].q > prefs[j].q })
	out := make([]Lang, 0, len(prefs))
	for _, p := range prefs {
		out = append(out, p.lang)
	}
	return out
}

// Catalogue is the translations into l, keyed by the English text, for the console to look its own text
// up in (GET /api/v1/i18n): a copy of the Chinese catalogue for Chinese, nothing for English.
func Catalogue(l Lang) map[string]string {
	if l != ZH {
		return map[string]string{}
	}
	return maps.Clone(zh)
}

// Text is text in l as the catalogue has it, without anything filled in: for what is no format string, such
// as the template of a built-in alert rule.
func Text(l Lang, text string) string {
	if l == ZH {
		if t, ok := zh[text]; ok {
			return t
		}
	}
	return text
}

// T renders a format string and its arguments in l.
func T(l Lang, format string, args ...any) string { return render(l, format, args) }

func render(l Lang, format string, args []any) string {
	f := format
	if l == ZH {
		if t, ok := zh[format]; ok {
			f = t
		}
	} else {
		f = one(f, args)
	}
	return fmt.Sprintf(strings.ReplaceAll(f, "%w", "%v"), args...)
}
