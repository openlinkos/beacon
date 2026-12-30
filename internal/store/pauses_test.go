package store

import (
	"encoding/json"
	"testing"
)

// Whose acknowledgements and silences hold people back, with the records an older Beacon kept: an agent's
// acknowledgement counts, and a silence that was only recorded goes on muting nothing.
func TestPausesPeople(t *testing.T) {
	for in, want := range map[string]bool{
		`null`:                              false,
		`{"by": "alice"}`:                   true, // before kinds were kept
		`{"by": "alice", "kind": "person"}`: true,
		`{"by": "alice / claude", "kind": "agent"}`:                                                                 true,
		`{"by": "alice / claude", "kind": "agent", "at": "2026-12-30T10:00:00Z", "paused": "2026-12-30T08:00:00Z"}`: true,
		`{"by": "ci", "kind": "unattributed"}`:                                                                      false,
	} {
		var a *Ack
		if err := json.Unmarshal([]byte(in), &a); err != nil || a.StopsEscalation() != want {
			t.Errorf("%s: %v %v", in, a.StopsEscalation(), err)
		}
	}
	for in, want := range map[string]struct{ recorded, persons bool }{
		`{"createdBy": "alice"}`:                           {false, true},
		`{"createdBy": "alice", "kind": "person"}`:         {false, true},
		`{"createdBy": "alice / claude", "kind": "agent"}`: {false, false},
		`{"createdBy": "alice / claude", "byAgent": true}`: {true, false},
	} {
		var s SilenceRecord
		if err := json.Unmarshal([]byte(in), &s); err != nil || s.RecordOnly != want.recorded || s.Persons() != want.persons {
			t.Errorf("%s: only recorded %v, a person's %v, %v", in, s.RecordOnly, s.Persons(), err)
		}
	}
}
