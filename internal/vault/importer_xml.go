package vault

import (
	"encoding/xml"
	"strings"
)

// The XML exports of other password managers, read with encoding/xml. KeePass 1.x's is as
// keepass.info describes it ("File Format: XML (KeePass 1.x)"), which Bitwarden does not read; the
// others are read as Bitwarden's importers read them.
const (
	FormatKeePass1XML = "keepass1_xml" //nolint:gosec // G101: a format name
)

// ---- KeePass 1.x XML: a <pwlist> of <pwentry>, each in its group, the groups above it in the
// group's tree attribute, separated by \

type keePass1Entry struct {
	Group struct {
		Name string `xml:",chardata"`
		Tree string `xml:"tree,attr"`
	} `xml:"group"`
	Title    string `xml:"title"`
	Username string `xml:"username"`
	URL      string `xml:"url"`
	Password string `xml:"password"`
	Notes    string `xml:"notes"`
	Expire   struct {
		Expires string `xml:"expires,attr"`
		Time    string `xml:",chardata"`
	} `xml:"expiretime"`
}

func parseKeePass1(content string) ([]importRecord, []ImportProblem, error) {
	var doc struct {
		XMLName xml.Name        `xml:"pwlist"`
		Entries []keePass1Entry `xml:"pwentry"`
	}
	if err := xml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, nil, inputErr("the file is not a KeePass 1.x XML export")
	}
	var out []importRecord
	for _, e := range doc.Entries {
		if e.Title == "Meta-Info" && e.Username == "SYSTEM" && e.URL == "$" {
			continue // KeePass's own settings, kept as an entry
		}
		r := newLogin(e.Title, e.Username, e.Password, "", e.URL)
		r.in.Notes = ptr(e.Notes)
		group := strings.TrimSpace(e.Group.Name)
		if tree := strings.TrimSpace(e.Group.Tree); tree != "" && group != "" {
			group = tree + `\` + group
		}
		r.folder = folderPath(group)
		if e.Expire.Expires == "true" {
			r.field("Expires", strings.Replace(strings.TrimSpace(e.Expire.Time), "T", " ", 1), false)
		}
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}
