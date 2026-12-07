package targets

import (
	"strings"
	"testing"
)

var locations = []string{"centre-us1", "edge-a-us1", "edge-b-cn1"}

func TestForPicksFilesByName(t *testing.T) {
	s, err := Parse(map[string][]byte{
		"all-web.yaml":            []byte("- targets: [https://linkos.org/]\n  labels: {module: http_head, service: linkos.org}\n"),
		"overseas-cdn-nodes.yaml": []byte("- targets: ['203.0.113.1:443']\n  labels: {module: tcp_443, service: node-a}\n"),
		"edge-b-cn1-local.yaml":   []byte("- targets: [https://example.cn/]\n  labels: {module: http_head, service: cn-only}\n"),
	}, locations)
	if err != nil {
		t.Fatal(err)
	}
	if s.Count() != 3 || len(s.Files()) != 3 {
		t.Fatalf("loaded %v", s.Files())
	}
	svc := func(gs []Group) string {
		var out []string
		for _, g := range gs {
			out = append(out, g.Labels["service"])
		}
		return strings.Join(out, ",")
	}
	if got := svc(s.For("edge-a-us1", "overseas", locations)); got != "linkos.org,node-a" {
		t.Errorf("overseas location gets %q", got)
	}
	if got := svc(s.For("edge-b-cn1", "mainland", locations)); got != "linkos.org,cn-only" {
		t.Errorf("mainland location gets %q", got)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]string{
		"us-cdn-nodes.yaml":  "- targets: [a]\n  labels: {module: m, service: s}\n", // no such prefix any more
		"all-nomodule.yaml":  "- targets: [a]\n  labels: {service: s}\n",
		"all-notargets.yaml": "- targets: []\n  labels: {module: m, service: s}\n",
		"all-unknown.yaml":   "- targets: [a]\n  labels: {module: m, service: s}\n  extra: 1\n",
	}
	for name, body := range cases {
		if _, err := Parse(map[string][]byte{name: []byte(body)}, locations); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestLongestLocationPrefixWins(t *testing.T) {
	if got := scope("edge-a-us1-x.yaml", []string{"edge-x", "edge-a-us1"}); got != "edge-a-us1" {
		t.Errorf("scope = %q", got)
	}
}
