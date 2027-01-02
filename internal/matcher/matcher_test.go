package matcher

import (
	"encoding/json"
	"testing"
)

func TestParseAndMatch(t *testing.T) {
	for _, c := range []struct {
		text         string
		name, value  string
		op           Op
		matches, not []string
	}{
		{`service=example.com`, "service", "example.com", Equal, []string{"example.com"}, []string{"", "example.comx", "xexample.com"}},
		{`service = "example.com"`, "service", "example.com", Equal, []string{"example.com"}, []string{"other"}},
		{`env!="prod"`, "env", "prod", NotEqual, []string{"", "stage"}, []string{"prod"}},
		{`env=~"prod|stage"`, "env", "prod|stage", Regexp, []string{"prod", "stage"}, []string{"", "production", "xprod", "prod|stage"}},
		{`env!~prod.*`, "env", "prod.*", NotRegexp, []string{"", "stage"}, []string{"prod", "production"}},
		{`machine=~""`, "machine", "", Regexp, []string{""}, []string{"a"}},
		{`note="a \"b\" \\ c\nd"`, "note", "a \"b\" \\ c\nd", Equal, []string{"a \"b\" \\ c\nd"}, nil},
		{`path="a,b=c"`, "path", "a,b=c", Equal, []string{"a,b=c"}, nil},
	} {
		m, err := Parse(c.text)
		if err != nil {
			t.Fatalf("%s: %v", c.text, err)
		}
		if m.Name != c.name || m.Value != c.value || m.Op != c.op {
			t.Fatalf("%s: got %q %q %q", c.text, m.Name, m.Op, m.Value)
		}
		for _, v := range c.matches {
			if !m.Matches(v) {
				t.Errorf("%s must match %q", c.text, v)
			}
		}
		for _, v := range c.not {
			if m.Matches(v) {
				t.Errorf("%s must not match %q", c.text, v)
			}
		}
		again, err := Parse(m.String())
		if err != nil || again.Name != m.Name || again.Op != m.Op || again.Value != m.Value {
			t.Errorf("%s: written as %s, read back as %+v (%v)", c.text, m, again, err)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for _, text := range []string{"", "service", "=x", "1a=b", "a-b=c", `a="b`, `a="b"c"`, `a=b"c`, `a=~"("`, `a="b\"`} {
		if m, err := Parse(text); err == nil {
			t.Errorf("%q was read as %s", text, m)
		}
	}
}

func TestSet(t *testing.T) {
	s, err := ParseList(`{alertname=ServiceDown, service=~"a,b|c", env!=test}`)
	if err != nil || len(s) != 3 {
		t.Fatalf("got %v, %v", s, err)
	}
	if !s.Matches(map[string]string{"alertname": "ServiceDown", "service": "a,b"}) {
		t.Error("the set must match")
	}
	if s.Matches(map[string]string{"alertname": "ServiceDown", "service": "c", "env": "test"}) {
		t.Error("env=test must not match")
	}
	if s.MatchesEmpty() {
		t.Error("alertname=ServiceDown does not match an alert without labels")
	}
	wide, _ := ParseList(`env!=test,service=~".*"`)
	if !wide.MatchesEmpty() {
		t.Error("a set of matchers that all match the empty value selects every alert")
	}
	if none, err := ParseList(""); err != nil || len(none) != 0 {
		t.Errorf("an empty list: %v, %v", none, err)
	}
	if _, err := ParseList("a=b,,c=d"); err == nil {
		t.Error("an empty matcher in a list must be refused")
	}
}

func TestJSON(t *testing.T) {
	var s Set
	if err := json.Unmarshal([]byte(`["service=\"a\"", {"name":"env","value":"prod|stage","isRegex":true}, {"name":"x","value":"y","isEqual":false}]`), &s); err != nil {
		t.Fatal(err)
	}
	if got := s.String(); got != `service="a",env=~"prod|stage",x!="y"` {
		t.Fatalf("got %s", got)
	}
	b, _ := json.Marshal(s)
	if string(b) != `["service=\"a\"","env=~\"prod|stage\"","x!=\"y\""]` {
		t.Fatalf("written as %s", b)
	}
	if err := json.Unmarshal([]byte(`["a=~\"(\""]`), &s); err == nil {
		t.Fatal("a bad regular expression must be refused")
	}
}

func TestFromLabels(t *testing.T) {
	s, err := FromLabels(map[string]string{"service": "a", "alertname": "X"})
	if err != nil || s.String() != `alertname="X",service="a"` {
		t.Fatalf("got %v, %v", s, err)
	}
}
