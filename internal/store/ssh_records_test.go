package store

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCommandRecordDuration: a command that ended and a statement whose answer was read say how long they
// took, under a millisecond as 0; a record whose duration is not known leaves it out.
func TestCommandRecordDuration(t *testing.T) {
	zero, rows := 0, int64(1)
	for _, c := range []struct {
		rec  CommandRecord
		want string
	}{
		{CommandRecord{Kind: KindSQL, Rows: &rows}, `"duration_ms":0`},
		{CommandRecord{Kind: KindSQL, Error: "42703 column \"bad\" does not exist"}, `"duration_ms":0`},
		{CommandRecord{Kind: "exec", Exit: &zero}, `"duration_ms":0`},
		{CommandRecord{Kind: KindSQL, Rows: &rows, Ms: 12}, `"duration_ms":12`},
		{CommandRecord{Kind: KindSQL}, ""},
		{CommandRecord{Kind: "shell"}, ""},
	} {
		b, err := json.Marshal(c.rec)
		if err != nil {
			t.Fatal(err)
		}
		got := string(b)
		if strings.Count(got, "duration_ms") > 1 || c.want != "" && !strings.Contains(got, c.want) || c.want == "" && strings.Contains(got, "duration_ms") {
			t.Errorf("%+v: %s", c.rec, got)
		}
		var back CommandRecord
		if err := json.Unmarshal(b, &back); err != nil || back.Ms != c.rec.Ms || back.Kind != c.rec.Kind {
			t.Errorf("read back: %+v %v", back, err)
		}
	}
}
