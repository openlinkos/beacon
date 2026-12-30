package feishu

import "testing"

// A row of buttons wraps where the card is narrow: in one line, a phone shows each label as dots.
func TestRowWraps(t *testing.T) {
	row := Row(Button("Acknowledge", "primary_filled", nil), nil, LinkButton("View timeline", "https://beacon.example.com/t"))
	if row["flex_mode"] != "flow" {
		t.Errorf("flex_mode = %v, want flow", row["flex_mode"])
	}
	if cols := row["columns"].([]any); len(cols) != 2 {
		t.Errorf("%d columns, want 2: nil is left out", len(cols))
	}
	if Row(nil) != nil {
		t.Error("a row of nothing is no row")
	}
}
