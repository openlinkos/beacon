package mask

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
)

func TestWhatBeaconWritesOfAValue(t *testing.T) {
	const v = `Pa"ss<wörd>/9+& 77`
	m := New(Secret{v, "[password]", true}, Secret{"42", "[pin]", true}, Secret{"-----BEGIN KEY-----\nQUJDREVGR0hJSktM\n-----END KEY-----\n", "[key]", true})
	quoted, _ := json.Marshal(v)
	for _, text := range []string{
		v, "x " + v + " y", v + v, strings.ToLower(v), strings.Trim(string(quoted), `"`),
		"q=" + url.QueryEscape(v), "/" + url.PathEscape(v), base64.StdEncoding.EncodeToString([]byte(v)), hex.EncodeToString([]byte(v)),
		"line: QUJDREVGR0hJSktM", "the pin is 42.",
	} {
		got := m.String(text)
		if !strings.Contains(got, "[p") && !strings.Contains(got, "[key]") || strings.Contains(got, `Pa"ss`) || strings.Contains(got, "QUJD") || strings.Contains(got, "42") {
			t.Errorf("%q: %q", text, got)
		}
	}
	for _, text := range []string{"", "nothing here", "Pa\"ss alone is too little", v[:14], "QUJDREVGR0hJ and no more", "4 2"} {
		if got := m.String(text); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
	if got := New().String(v); got != v || New() != nil || m == nil {
		t.Errorf("no values: %q", got)
	}

	got := string(m.JSON([]byte(`{"a": ` + string(quoted) + `, "n": 42, "m": 420, "x": [{"text": "pin 42", "42": true}]}`)))
	if got != `{"a":"[password]","m":420,"n":"[pin]","x":[{"[pin]":true,"text":"pin [pin]"}]}` {
		t.Errorf("JSON: %s", got)
	}
	if got := string(m.JSON([]byte("plain " + v))); got != `"plain [password]"` {
		t.Errorf("no JSON: %s", got)
	}
}

func TestVeil(t *testing.T) {
	var v Veil
	var out bytes.Buffer
	log := slog.New(v.Handler(slog.NewTextHandler(&out, nil))).With("part", "test")
	log.Info("before hunter2-hunter2")
	lift := v.Cover("bob / codex", New(Secret{"hunter2-hunter2", "[password]", true}))
	if got := v.Of("bob / codex", "set hunter2-hunter2"); got != "set [password]" {
		t.Errorf("the actor's own: %q", got)
	}
	if got := v.Of("alice", "set hunter2-hunter2"); got != "set hunter2-hunter2" {
		t.Errorf("someone else's: %q", got)
	}
	out.Reset()
	log.Error("failed for hunter2-hunter2", "err", errors.New("bad hunter2-hunter2"), slog.Group("in", "v", "hunter2-hunter2"), "n", 3)
	if s := out.String(); strings.Contains(s, "hunter2") || strings.Count(s, "[password]") != 3 || !strings.Contains(s, "n=3") || !strings.Contains(s, "part=test") {
		t.Errorf("the log: %s", s)
	}
	lift()
	if !v.Idle() || v.Text("hunter2-hunter2") != "hunter2-hunter2" {
		t.Error("the veil stays")
	}
}

// TestCutShort: where Beacon cut a text short, what stands before the cut stays out as far as the value could
// reach, whatever is written there: of two texts of one length, as much comes out.
func TestCutShort(t *testing.T) {
	const value = "correct horse battery staple"
	m := New(Secret{value, "[a]", true}, Secret{"another long value", "[d]", false})
	before := strings.Repeat("a", 100)
	for text, want := range map[string]string{
		value: "[a]", "correct horse": "correct horse", "correct horse battery stapl": "correct horse battery stapl",
		before + " correct horse battery…": before[:100+22-64] + "…", before + " wrong horsé battéry…": before[:100+20-64] + "…",
		"correct horse battery…": "…", "wrong…": "…",
		before + "correct horse … [9 characters left out] … ttery staple" + before: before[:100+14-64] + "… [9 characters left out] …" + before[64-1-12:],
		"note: " + value + " " + before + "…":                                      "note: [a] " + before[:100-64] + "…",
	} {
		if got := m.String(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if text := "another long val…"; New(Secret{"another long value", "[d]", false}).String(text) != text {
		t.Error("a text of others is cut")
	}
}
