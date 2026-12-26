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
		v[:14] + "…", "line: QUJDREVGR0hJSktM", "QUJDREVGR0hJ and no more", "the pin is 42.",
	} {
		got := m.String(text)
		if !strings.Contains(got, "[p") && !strings.Contains(got, "[key]") || strings.Contains(got, `Pa"ss`) || strings.Contains(got, "QUJD") || strings.Contains(got, "42") {
			t.Errorf("%q: %q", text, got)
		}
	}
	for _, text := range []string{"", "nothing here", "Pa\"ss alone is too little", "4 2"} {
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

// TestCutShort: of a value Beacon cut short its beginning is taken out, never where a longer one stands, nor
// through the middle of a character; of any other text only the whole value is.
func TestCutShort(t *testing.T) {
	m := New(Secret{"correct horse battery staple", "[a]", true}, Secret{"correct horse", "[b]", true}, Secret{"wört-wört-wört", "[c]", true}, Secret{"another long value", "[d]", false})
	for text, want := range map[string]string{
		"correct horse battery staple": "[a]", "correct horse battery…": "[a]…", "correct horse": "[b]", "correct horsé": "[a]é", "correct hors…": "[a]…",
		"wört-wört-w…": "[c]…", "wört-wört-wö": "[c]", "another long val…": "another long val…", "correct ho…": "correct ho…",
		"-----BEGIN": "-----BEGIN",
	} {
		got := m.String(text)
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
		s, pieces := m.Stream(), ""
		for i := range len(text) {
			pieces += string(s.Next([]byte(text[i : i+1])))
		}
		if pieces += string(s.Rest()); pieces != got {
			t.Errorf("%q a byte at a time: %q, want %q", text, pieces, got)
		}
	}
}
