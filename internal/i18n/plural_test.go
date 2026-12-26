package i18n

import "testing"

// TestOne: one of something is said as one, in English, and the arguments stay each at its place.
func TestOne(t *testing.T) {
	for _, c := range []struct {
		format string
		args   []any
		want   string
	}{
		{"%d sessions on %d machines, %d commands", []any{1, 2, 1}, "1 session on 2 machines, 1 command"},
		{"%s acknowledged %d alerts via %s", []any{"ada", 1, "MCP"}, "ada acknowledged 1 alert via MCP"},
		{"%d components are down", []any{1}, "1 component is down"},
		{"%d of %d locations failed", []any{1, 1}, "1 of 1 location failed"},
		{"Last %d days: %s available, an outage on %d", []any{90, "99 %", 1}, "Last 90 days: 99 % available, an outage on 1"},
		{"%d %% of %d entries", []any{1, 1}, "1 % of 1 entry"},
		{"%s days", []any{"1"}, "1 days"},
		{"%d machines", []any{11}, "11 machines"},
	} {
		if got := T(EN, c.format, c.args...); got != c.want {
			t.Errorf("%q with %v: %q, want %q", c.format, c.args, got, c.want)
		}
	}
	if got := T(ZH, "%d sessions on %d machines, %d commands", 1, 1, 1); got == "" || got == T(EN, "%d sessions on %d machines, %d commands", 1, 1, 1) {
		t.Errorf("in Chinese: %q", got)
	}
}
