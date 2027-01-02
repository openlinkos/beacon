package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
)

func TestParseMatchers(t *testing.T) {
	m, err := parseMatchers(" alertname=ServiceDown, service=example.com ,note=a=b")
	if err != nil || strings.Join(m.Strings(), " ") != `alertname="ServiceDown" service="example.com" note="a=b"` {
		t.Fatalf("parseMatchers: %v %v", m, err)
	}
	// the four operators, as the API takes them; a value in quotes may have a comma
	m, err = parseMatchers(`alertname=DiskSpaceLow,machine=~"web-.*|db-1",severity!=info,service!~"test-.*",note="a, b",machine!=web-9`)
	if err != nil || strings.Join(m.Strings(), " ") != `alertname="DiskSpaceLow" machine=~"web-.*|db-1" severity!="info" service!~"test-.*" note="a, b" machine!="web-9"` {
		t.Fatalf("parseMatchers with operators: %v %v", m, err)
	}
	if !m.Matches(map[string]string{"alertname": "DiskSpaceLow", "machine": "web-3", "severity": "warning", "service": "shop", "note": "a, b"}) ||
		m.Matches(map[string]string{"alertname": "DiskSpaceLow", "machine": "web-9", "severity": "warning", "service": "shop", "note": "a, b"}) ||
		m.Matches(map[string]string{"alertname": "DiskSpaceLow", "machine": "web-33x", "severity": "info", "service": "shop", "note": "a, b"}) {
		t.Error("the matchers match otherwise than they say")
	}
	for _, bad := range []string{"", ",", "alertname", "=x", "bad-name=x", "service=", "a=1,a=2", `machine=~"("`, `machine=~".*"`, "severity!=info", `a="b`} {
		if _, err := parseMatchers(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	ms := []alertmanager.Matcher{{Name: "alertname", Value: "ServiceDown", IsEqual: true}, {Name: "service", Value: "a|b", IsRegex: true, IsEqual: true},
		{Name: "severity", Value: "info", IsEqual: false}}
	if got := matchersText(ms); got != "alertname=ServiceDown,service=~a|b,severity!=info" {
		t.Errorf("matchersText: %q", got)
	}
}

// A silence that ends with its alert is listed so, and one that has ended with its time.
func TestSilenceEnd(t *testing.T) {
	at := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	s := alertmanager.Silence{EndsAt: at, UntilResolved: "b34e8247df47"}
	s.Status.State = "active"
	if got := silenceEnd(s); got != "alert b34e8247df47 resolves" {
		t.Errorf("active: %q", got)
	}
	s.Status.State = "expired"
	if got := silenceEnd(s); got != "2026-11-29 10:00:00" {
		t.Errorf("ended: %q", got)
	}
}

func TestSilenceUsage(t *testing.T) {
	var out, errb bytes.Buffer
	for _, args := range [][]string{
		{"silence"},
		{"silence", "sideways"},
		{"silence", "create"},
		{"silence", "create", "-duration", "1h", "-comment", "x"},                                     // neither matchers nor alert
		{"silence", "create", "-matchers", "a=b", "-alert", "g1", "-duration", "1h", "-comment", "x"}, // both
		{"silence", "create", "-matchers", "a=b", "-duration", "1h"},                                  // no comment
		{"silence", "create", "-matchers", "a=b", "-comment", "x"},                                    // no duration
		{"silence", "create", "-matchers", "nonsense", "-duration", "1h", "-comment", "x"},            // bad matchers
		{"silence", "create", "-matchers", "a=b", "-duration", "1h", "-comment", "x", "extra"},        // a stray argument
		{"silence", "list", "extra"},
		{"silence", "expire"},
	} {
		errb.Reset()
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%v: exit %d, want 2 (%s)", args, code, errb.String())
		}
	}
	if !strings.Contains(errb.String(), "silence expire ID") {
		t.Errorf("usage: %s", errb.String())
	}
}
