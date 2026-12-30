package feishu

// Builders for card JSON 2.0 elements. They return plain maps, so a card can be inspected in tests and
// sent as JSON.

// Header colours (Feishu "template" values).
const (
	Red    = "red"
	Orange = "orange"
	Yellow = "yellow"
	Green  = "green"
	Blue   = "blue"
	Grey   = "grey"
)

// NewCard makes a card that every recipient sees the same way and that can be updated in place. It is not
// forwarded: its buttons and its link to the alert's page are for those it was sent to.
func NewCard(header map[string]any, elements ...map[string]any) Card {
	els := make([]any, 0, len(elements))
	for _, e := range elements {
		if e != nil {
			els = append(els, e)
		}
	}
	return Card{
		"schema": "2.0",
		"config": map[string]any{"update_multi": true, "width_mode": "fill", "enable_forward": false},
		"header": header,
		"body":   map[string]any{"direction": "vertical", "elements": els},
	}
}

// Text is a plain text object.
func Text(s string) map[string]any { return map[string]any{"tag": "plain_text", "content": s} }

// Header is the card header; template is one of the colour constants.
func Header(title, subtitle, template string, tags ...map[string]any) map[string]any {
	h := map[string]any{"title": Text(title), "template": template}
	if subtitle != "" {
		h["subtitle"] = Text(subtitle)
	}
	if len(tags) > 0 {
		list := make([]any, len(tags))
		for i, t := range tags {
			list[i] = t
		}
		h["text_tag_list"] = list
	}
	return h
}

// Tag is a coloured label for the header.
func Tag(text, color string) map[string]any {
	return map[string]any{"tag": "text_tag", "text": Text(text), "color": color}
}

// Markdown is a block of card markdown (lark_md).
func Markdown(s string) map[string]any { return map[string]any{"tag": "markdown", "content": s} }

// Hr is a divider.
func Hr() map[string]any { return map[string]any{"tag": "hr"} }

// Button sends value back to the service when clicked. kind is default, primary_filled or danger.
func Button(label, kind string, value map[string]any) map[string]any {
	return map[string]any{
		"tag": "button", "text": Text(label), "type": kind, "size": "small",
		"behaviors": []any{map[string]any{"type": "callback", "value": value}},
	}
}

// LinkButton opens url. It has no frame and a link's colour, to stand apart from the buttons that act.
func LinkButton(label, url string) map[string]any {
	return map[string]any{
		"tag": "button", "text": Text(label), "type": "primary_text", "size": "small",
		"behaviors": []any{map[string]any{"type": "open_url", "default_url": url}},
	}
}

// Select is a list to choose one of options from, each a label and the value that comes back as the action's "d"
// with value, like a button's.
func Select(placeholder string, options [][2]string, value map[string]any) map[string]any {
	opts := make([]any, len(options))
	for i, o := range options {
		opts[i] = map[string]any{"text": Text(o[0]), "value": o[1]}
	}
	return map[string]any{
		"tag": "select_static", "placeholder": Text(placeholder), "options": opts, "width": "default",
		"behaviors": []any{map[string]any{"type": "callback", "value": value}},
	}
}

// Row lays elements out side by side, each as wide as it needs. Where the card is narrow, as on a phone, those that
// do not fit go to the next line: squeezed into one, each button would show two dots for its label.
func Row(elements ...map[string]any) map[string]any {
	cols := make([]any, 0, len(elements))
	for _, e := range elements {
		if e == nil {
			continue
		}
		cols = append(cols, map[string]any{"tag": "column", "width": "auto", "elements": []any{e}})
	}
	if len(cols) == 0 {
		return nil
	}
	return map[string]any{"tag": "column_set", "flex_mode": "flow", "horizontal_spacing": "8px", "columns": cols}
}

// NoteForm is a text input with a submit button; the input's value comes back as form value "note".
func NoteForm(name, placeholder, label string, value map[string]any) map[string]any {
	submit := Button(label, "default", value)
	submit["form_action_type"] = "submit"
	submit["name"] = name + "_submit"
	return map[string]any{
		"tag": "form", "name": name,
		"elements": []any{
			map[string]any{"tag": "input", "name": "note", "placeholder": Text(placeholder), "max_length": 200},
			submit,
		},
	}
}
