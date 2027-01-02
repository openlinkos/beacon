package rules

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Beacon has no PromQL parser: VictoriaMetrics evaluates the expressions, and says what is wrong with one
// when a rule is saved or tested. What is read here is only what a scan of the text can tell: that
// brackets and quotes close, and which metrics the expression names, for the no-data alert and for the
// check of the built-in rules against what the collector emits.

// labelLists are the words followed by a list of label names in brackets, which are no metrics.
var labelLists = []string{"by", "without", "on", "ignoring", "group_left", "group_right"}

// words are the other words of the language that are no metrics.
var words = []string{"and", "or", "unless", "offset", "bool", "inf", "nan", "atan2", "default", "if", "ifnot", "keep_metric_names", "start", "end"}

func identStart(c byte) bool {
	return c == '_' || c == ':' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func identPart(c byte) bool { return identStart(c) || c >= '0' && c <= '9' || c == '.' }

// Scan reads an expression as far as a scan can: it returns the metrics it names by their names, in
// order, and whether some selector names its metric in another way (a selector without a name, or a
// match on __name__ by a regular expression), which named then cannot list. An expression whose brackets
// or quotes do not close is an error.
func Scan(expr string) (metrics []string, unnamed bool, err error) {
	var open []byte
	closes := map[byte]byte{')': '(', ']': '[', '}': '{'}
	seen := map[string]bool{}
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			metrics = append(metrics, name)
		}
	}
	skipString := func(i int) (int, error) {
		q := expr[i]
		for j := i + 1; j < len(expr); j++ {
			switch {
			case expr[j] == '\\' && q != '`':
				j++
			case expr[j] == q:
				return j + 1, nil
			}
		}
		return 0, fmt.Errorf("the string that opens at character %d does not close", i+1)
	}
	prevIdent := false // the token before a { was a metric's name
	skipList := false  // the next ( opens a list of label names
	for i := 0; i < len(expr); {
		c := expr[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
			continue
		case c == '#':
			for i < len(expr) && expr[i] != '\n' {
				i++
			}
			continue
		case c == '"' || c == '\'' || c == '`':
			j, err := skipString(i)
			if err != nil {
				return nil, false, err
			}
			i = j
		case c == '(' && skipList:
			depth := 0
			j := i
			for ; j < len(expr); j++ {
				if expr[j] == '(' {
					depth++
				} else if expr[j] == ')' {
					if depth--; depth == 0 {
						break
					}
				}
			}
			if j == len(expr) {
				return nil, false, errors.New("a list of labels does not close")
			}
			i = j + 1
		case c == '(' || c == '[':
			open = append(open, c)
			i++
			if c == '[' { // a range or a subquery: durations, no metrics
				j := strings.IndexByte(expr[i:], ']')
				if j < 0 {
					return nil, false, errors.New("a [ does not close")
				}
				i += j
			}
		case c == '{':
			named, j, err := selector(expr, i, skipString)
			if err != nil {
				return nil, false, err
			}
			switch {
			case named != "":
				add(named)
			case !prevIdent:
				unnamed = true
			}
			i = j
		case c == ')' || c == ']' || c == '}':
			if len(open) == 0 || open[len(open)-1] != closes[c] {
				return nil, false, fmt.Errorf("the %c at character %d closes nothing", c, i+1)
			}
			open = open[:len(open)-1]
			i++
		case identStart(c):
			j := i
			for j < len(expr) && identPart(expr[j]) {
				j++
			}
			word := expr[i:j]
			k := j
			for k < len(expr) && (expr[k] == ' ' || expr[k] == '\t' || expr[k] == '\n' || expr[k] == '\r') {
				k++
			}
			i = j
			lower := strings.ToLower(word)
			switch {
			case slices.Contains(labelLists, lower):
				skipList = k < len(expr) && expr[k] == '('
				prevIdent = false
				continue
			case slices.Contains(words, lower):
			case k < len(expr) && expr[k] == '(': // a function or an aggregation
			case aggregates(expr[k:]): // an aggregation with its labels first: sum by (host) (…)
			default:
				add(word)
				prevIdent, skipList = true, false
				continue
			}
		default: // operators, numbers, commas, @
			if c >= '0' && c <= '9' { // a number or a duration, which may end in letters (5m, 1e3, 0x1f)
				for i < len(expr) && (identPart(expr[i]) || expr[i] == '+' && i > 0 && (expr[i-1] == 'e' || expr[i-1] == 'E')) {
					i++
				}
			} else {
				i++
			}
		}
		prevIdent, skipList = false, false
	}
	if len(open) > 0 {
		return nil, false, fmt.Errorf("a %c does not close", open[len(open)-1])
	}
	return metrics, unnamed, nil
}

// aggregates reports whether rest begins with by or without, as after an aggregation's name.
func aggregates(rest string) bool {
	j := 0
	for j < len(rest) && identPart(rest[j]) {
		j++
	}
	w := strings.ToLower(rest[:j])
	return w == "by" || w == "without"
}

// selector reads the label matchers from the { at i: the metric they name with __name__="…", and where
// they end.
func selector(expr string, i int, skipString func(int) (int, error)) (named string, end int, err error) {
	j := i + 1
	for j < len(expr) {
		switch c := expr[j]; {
		case c == '}':
			return named, j + 1, nil
		case c == '"' || c == '\'' || c == '`':
			k, err := skipString(j)
			if err != nil {
				return "", 0, err
			}
			j = k
		case strings.HasPrefix(expr[j:], "__name__"):
			k := j + len("__name__")
			for k < len(expr) && (expr[k] == ' ' || expr[k] == '\t') {
				k++
			}
			if k+1 < len(expr) && expr[k] == '=' && expr[k+1] != '~' {
				k++
				for k < len(expr) && (expr[k] == ' ' || expr[k] == '\t') {
					k++
				}
				if k < len(expr) && (expr[k] == '"' || expr[k] == '\'' || expr[k] == '`') {
					e, err := skipString(k)
					if err != nil {
						return "", 0, err
					}
					named = expr[k+1 : e-1]
					j = e
					continue
				}
			}
			j = k
		default:
			j++
		}
	}
	return "", 0, errors.New("a { does not close")
}
