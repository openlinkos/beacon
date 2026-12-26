package i18n

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// English has one word for one and another for more, and the texts are written for more: "%d machines" of one is
// "1 machine", with the verb that follows, wherever a text counts something. Chinese has no such words, and a text
// whose one reads otherwise says so itself. frontend/src/lib/fill.ts does the same for the console's own.

var (
	verbRe    = regexp.MustCompile(`%(?:%|(?:\[(\d+)\])?[-+# 0-9.]*[a-zA-Z])`)
	countedRe = regexp.MustCompile(`^ ((?:[a-z-]*[a-rt-z] )?)([a-z][a-z-]*s)\b( (?:are|were|have)\b)?`)
	verbOfOne = map[string]string{"": "", " are": " is", " were": " was", " have": " has"}
	notNouns  = map[string]bool{"is": true, "was": true, "has": true, "its": true, "as": true, "this": true, "us": true, "less": true,
		"access": true, "status": true, "always": true, "does": true}
)

// one gives a format as it reads with its arguments: what it counts one of is said as one.
func one(format string, args []any) string {
	var out strings.Builder
	at, next := 0, 0
	for _, v := range verbRe.FindAllStringSubmatchIndex(format, -1) {
		if v[0] < at || format[v[0]:v[1]] == "%%" {
			continue
		}
		arg := next
		if v[2] >= 0 {
			n, _ := strconv.Atoi(format[v[2]:v[3]])
			arg = n - 1
		}
		next = arg + 1
		if format[v[1]-1] != 'd' || arg < 0 || arg >= len(args) || fmt.Sprint(args[arg]) != "1" {
			continue
		}
		m := countedRe.FindStringSubmatch(format[v[1]:])
		if m == nil || m[1] == "of " || notNouns[m[2]] || strings.HasPrefix(format[v[1]+len(m[0]):], "'") {
			continue
		}
		out.WriteString(format[at:v[1]] + " " + m[1] + noun(m[2]) + verbOfOne[m[3]])
		at = v[1] + len(m[0])
	}
	return out.String() + format[at:]
}

// noun is an English plural's word for one.
func noun(s string) string {
	if n, ok := strings.CutSuffix(s, "ies"); ok {
		return n + "y"
	}
	for _, end := range []string{"sses", "shes", "ches", "xes"} {
		if strings.HasSuffix(s, end) {
			return strings.TrimSuffix(s, "es")
		}
	}
	return strings.TrimSuffix(s, "s")
}
