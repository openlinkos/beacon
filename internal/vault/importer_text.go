package vault

import (
	"slices"
	"strings"
)

// FormatKasperskyTXT is Kaspersky Password Manager's text export, read as Bitwarden's importer reads it.
const FormatKasperskyTXT = "kaspersky_txt"

// ---- Kaspersky Password Manager TXT: sections (Websites, Applications, Notes), each a title line and
// a blank one, then entries of "Key: value" lines, each ending with a line of ---. A Comment or a note's
// Text runs to the end of its entry, over as many lines as it has.

func parseKaspersky(content string) ([]importRecord, []ImportProblem, error) {
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n"), "\n")
	var out []importRecord
	section := ""
	var entry []string
	flush := func() {
		if len(entry) > 0 && section != "" {
			out = append(out, kasperskyEntry(section, entry))
		}
		entry = nil
	}
	for i, line := range lines {
		switch {
		case strings.TrimSpace(line) == "---":
			flush()
		case len(entry) == 0 && strings.TrimSpace(line) == "":
		case len(entry) == 0 && !strings.Contains(line, ": ") && !strings.HasSuffix(line, ":") && (i+1 == len(lines) || strings.TrimSpace(lines[i+1]) == ""):
			section = strings.TrimSpace(line) // a section's title, between entries
		default:
			entry = append(entry, line)
		}
	}
	flush()
	if len(out) == 0 {
		return nil, nil, inputErr("the file is not Kaspersky Password Manager's text export: it has no websites, applications or notes")
	}
	return out, nil, nil
}

// kasperskyEntry is an entry of a section: a website's or an application's login, a note, or of a
// section Beacon does not know, a note with the entry's lines as fields.
func kasperskyEntry(section string, lines []string) importRecord {
	var keys []string
	vals := map[string]string{}
	for i, line := range lines {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, value = strings.TrimSpace(key), strings.TrimPrefix(value, " ")
		if key == "Comment" || key == "Text" {
			value = strings.TrimRight(strings.Join(append([]string{value}, lines[i+1:]...), "\n"), " \n")
		}
		if _, seen := vals[key]; !seen {
			keys = append(keys, key)
		}
		vals[key] = value
		if key == "Comment" || key == "Text" {
			break
		}
	}
	var r importRecord
	var used []string
	switch section {
	case "Websites", "Applications":
		name := vals["Website name"]
		if section == "Applications" {
			name = vals["Application"]
		}
		if ln := strings.TrimSpace(vals["Login name"]); ln != "" {
			name = strings.TrimPrefix(strings.TrimSpace(name)+": "+ln, ": ")
		}
		r = newLogin(name, vals["Login"], vals["Password"], "", vals["Website URL"])
		r.note(vals["Comment"])
		used = []string{"Website name", "Application", "Login name", "Login", "Password", "Website URL", "Comment"}
	case "Notes":
		r = newRecord(TypeNote, vals["Name"])
		r.note(vals["Text"])
		used = []string{"Name", "Text"}
	default:
		name := section
		if len(keys) > 0 {
			name = strings.TrimPrefix(section+": "+strings.TrimSpace(vals[keys[0]]), ": ")
		}
		r = newRecord(TypeNote, name)
	}
	for _, k := range keys {
		switch {
		case slices.Contains(used, k):
		case k == "Comment" || k == "Text":
			r.note(vals[k])
		default:
			r.field(k, vals[k], secretName(k))
		}
	}
	r.noteIfEmpty()
	return r
}
