package metrics

import "testing"

func TestSamples(t *testing.T) {
	m := New("test")
	m.Register("x_last", "help", "gauge", func() []Sample {
		return []Sample{{Labels: Labels("subject", `a"b\c`, "region", "overseas"), Value: 7}}
	})
	got := m.Samples("x_last")
	if len(got) != 1 || got[0].Value != 7 {
		t.Fatalf("samples %v", got)
	}
	if got[0].Labels != `{subject="a\"b\\c",region="overseas"}` {
		t.Errorf("labels %s", got[0].Labels)
	}
	if m.Samples("unknown") != nil {
		t.Error("an unknown metric has samples")
	}
}
