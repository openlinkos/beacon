package feishu

import "testing"

// A row wraps where the card is narrow: in one line, a phone shows each label as dots.
func TestRowWraps(t *testing.T) {
	row := Row(Select("Handle", nil, nil), nil, LinkButton("View alert", "https://beacon.example.com/t"))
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

// The list and the button beside it fill half of one row each, also on a phone. A button alone keeps its own width,
// which on a computer would else be the whole card's.
func TestControlsShareTheRow(t *testing.T) {
	page := func() map[string]any { return PageButton("View details", "https://beacon.example.com/t") }
	for _, c := range []struct {
		of            []map[string]any
		column, width string
		weight        any
	}{
		{[]map[string]any{Select("Handle", nil, nil), page()}, "weighted", "fill", 1},
		{[]map[string]any{nil, page()}, "auto", "default", nil},
		{[]map[string]any{Select("Handle", nil, nil), nil}, "auto", "default", nil},
	} {
		row := Controls(c.of...)
		if row["flex_mode"] != "none" { // the only one with which a column's width counts
			t.Errorf("flex_mode = %v, want none", row["flex_mode"])
		}
		for _, x := range row["columns"].([]any) {
			col := x.(map[string]any)
			if e := col["elements"].([]any)[0].(map[string]any); col["width"] != c.column || col["weight"] != c.weight || e["width"] != c.width {
				t.Errorf("of %d: column %v, weight %v, %v %v", len(c.of), col["width"], col["weight"], e["tag"], e["width"])
			}
		}
	}
	if b := page(); b["type"] != "default" || b["size"] != "medium" {
		t.Errorf("the button is %v, %v", b["type"], b["size"])
	}
	if Controls(nil, nil) != nil {
		t.Error("a row of nothing is no row")
	}
}
