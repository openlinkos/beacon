package vault

import (
	"cmp"
	"encoding/base64"
	"encoding/xml"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The XML exports of other password managers, read with encoding/xml. KeePass 1.x's is as
// keepass.info describes it ("File Format: XML (KeePass 1.x)"), which Bitwarden does not read; the
// others are read as Bitwarden's importers read them.
const (
	FormatKeePass1XML      = "keepass1_xml" //nolint:gosec // G101: a format name
	FormatSafeInCloudXML   = "safeincloud_xml"
	FormatStickyXML        = "stickypassword_xml"
	FormatPasswordDepotXML = "passworddepot_xml"
	FormatPasswordSafeXML  = "pwsafe_xml" //nolint:gosec // G101: a format name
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

// ---- SafeInCloud XML: a <database> of <label>s and <card>s, each card's <field>s typed (login,
// password, secret, one_time_password, website, notes, pin…) and autofilled (cc-number…), its <notes>,
// and the ids of its labels

type safeInCloudField struct {
	Name     string `xml:"name,attr"`
	Type     string `xml:"type,attr"`
	Autofill string `xml:"autofill,attr"`
	Value    string `xml:",chardata"`
}

type safeInCloudCard struct {
	Title    string             `xml:"title,attr"`
	Type     string             `xml:"type,attr"`
	Template string             `xml:"template,attr"`
	Deleted  string             `xml:"deleted,attr"`
	Star     string             `xml:"star,attr"`
	Fields   []safeInCloudField `xml:"field"`
	Notes    []string           `xml:"notes"`
	Labels   []string           `xml:"label_id"`
}

func parseSafeInCloud(content string) ([]importRecord, []ImportProblem, error) {
	var doc struct {
		XMLName xml.Name `xml:"database"`
		Labels  []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"id,attr"`
		} `xml:"label"`
		Cards []safeInCloudCard `xml:"card"`
	}
	if err := xml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, nil, inputErr("the file is not a SafeInCloud XML export")
	}
	labels := map[string]string{}
	for _, l := range doc.Labels {
		labels[strings.TrimSpace(l.ID)] = l.Name
	}
	var out []importRecord
	for _, c := range doc.Cards {
		if c.Template == "true" || c.Deleted == "true" {
			continue
		}
		var r importRecord
		switch {
		case c.Type == "note":
			r = newRecord(TypeNote, c.Title)
			for _, f := range c.Fields {
				r.safeInCloudField(f)
			}
		case slices.ContainsFunc(c.Fields, func(f safeInCloudField) bool { return f.Autofill == "cc-number" && strings.TrimSpace(f.Value) != "" }):
			r = safeInCloudPayment(c)
		default:
			r = safeInCloudLogin(c)
		}
		for _, n := range c.Notes {
			r.note(n)
		}
		if len(c.Labels) > 0 {
			r.folder = folderPath(labels[strings.TrimSpace(c.Labels[0])])
		}
		r.favourite = c.Star == "true"
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}

// safeInCloudField keeps a field as a custom field, or its text in the notes for a notes field.
func (r *importRecord) safeInCloudField(f safeInCloudField) {
	if t := strings.ToLower(f.Type); t == "notes" {
		r.note(f.Value)
	} else {
		r.field(f.Name, f.Value, t == "password" || t == "secret" || t == "pin" || t == "one_time_password")
	}
}

// safeInCloudPayment is a card whose fields fill a payment card, by their autofill.
func safeInCloudPayment(c safeInCloudCard) importRecord {
	r := newRecord(TypeCard, c.Title)
	card := &Card{}
	for _, f := range c.Fields {
		v := strings.TrimSpace(f.Value)
		switch {
		case v == "":
		case f.Autofill == "cc-number" && card.Number == nil:
			card.Number = &v
		case f.Autofill == "cc-name" && card.CardholderName == nil:
			card.CardholderName = &v
		case f.Autofill == "cc-csc" && card.Code == nil:
			card.Code = &v
		case f.Autofill == "cc-exp" && card.ExpMonth == nil && expiryOK(v):
			m, y := expiry(v)
			card.ExpMonth, card.ExpYear = &m, &y
		default:
			r.safeInCloudField(f)
		}
	}
	r.in.Card = card
	return r
}

// safeInCloudLogin is a card as a login: its first login field the username, its website fields the
// addresses, its first one-time password the TOTP, and of its passwords and secrets the one named as a
// password, or else the first password, its password; the others are kept as hidden fields.
func safeInCloudLogin(c safeInCloudCard) importRecord {
	r := newLogin(c.Title, "", "", "")
	l := r.in.Login
	var secrets []safeInCloudField
	for _, f := range c.Fields {
		v := f.Value
		if strings.TrimSpace(v) == "" {
			continue
		}
		switch t := strings.ToLower(f.Type); {
		case t == "login" && l.Username == nil:
			l.Username = ptr(strings.TrimSpace(v))
		case t == "password" || t == "secret":
			secrets = append(secrets, f)
		case t == "one_time_password" && l.TOTP == nil:
			l.TOTP = ptr(strings.TrimSpace(v))
		case t == "website" || t == "weblogin":
			l.URIs = append(l.URIs, URI{URI: strings.TrimSpace(v)})
		default:
			r.safeInCloudField(f)
		}
	}
	chosen := slices.IndexFunc(secrets, func(f safeInCloudField) bool {
		return slices.Contains(passwordNames, strings.ToLower(strings.TrimSpace(f.Name)))
	})
	if chosen < 0 {
		chosen = slices.IndexFunc(secrets, func(f safeInCloudField) bool { return strings.EqualFold(f.Type, "password") })
	}
	for i, f := range secrets {
		if i == chosen {
			l.Password = &f.Value
			continue
		}
		r.field(f.Name, f.Value, true)
	}
	return r
}

// expiryOK reports whether a card's expiry can be read.
func expiryOK(s string) bool {
	m, _ := expiry(s)
	return m != ""
}

// ---- Sticky Password XML: a <root><Database> of <Logins> (a username and a password each), <Accounts>
// (a name, an address and comments, linking to their logins) and <Groups>

// stickyLink is an account's link to one of its logins.
type stickyLink struct {
	SourceLoginID string `xml:"SourceLoginID,attr"`
}

func parseStickyPassword(content string) ([]importRecord, []ImportProblem, error) {
	var doc struct {
		XMLName  xml.Name `xml:"root"`
		Database struct {
			Logins []struct {
				ID       string `xml:"ID,attr"`
				Name     string `xml:"Name,attr"`
				RealName string `xml:"RealName,attr"`
				Password string `xml:"Password,attr"`
			} `xml:"Logins>Login"`
			Accounts []struct {
				Name     string       `xml:"Name,attr"`
				Link     string       `xml:"Link,attr"`
				Comments string       `xml:"Comments,attr"`
				ParentID string       `xml:"ParentID,attr"`
				Logins   []stickyLink `xml:"LoginLinks>Login"`
			} `xml:"Accounts>Account"`
			Groups []struct {
				ID       string `xml:"ID,attr"`
				Name     string `xml:"Name,attr"`
				ParentID string `xml:"ParentID,attr"`
			} `xml:"Groups>Group"`
		} `xml:"Database"`
	}
	if err := xml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, nil, inputErr("the file is not a Sticky Password XML export")
	}
	db := doc.Database
	groupName, groupParent := map[string]string{}, map[string]string{}
	for _, g := range db.Groups {
		groupName[g.ID], groupParent[g.ID] = strings.TrimSpace(g.Name), g.ParentID
	}
	groupPath := func(id string) string {
		var levels []string
		for depth := 0; id != "" && groupName[id] != "" && depth < maxFolderDepth; depth++ {
			levels = append([]string{groupName[id]}, levels...)
			id = groupParent[id]
		}
		return strings.Join(levels, "/")
	}
	var out []importRecord
	for _, login := range db.Logins {
		if strings.TrimSpace(login.ID) == "" {
			continue
		}
		username := login.Name
		if strings.TrimSpace(login.RealName) != "" {
			username = login.RealName // the login's name is then its remark
		}
		var name, link, comments, group string
		for _, a := range db.Accounts {
			if slices.Contains(a.Logins, stickyLink{login.ID}) {
				name, link, comments, group = a.Name, a.Link, a.Comments, a.ParentID
				break
			}
		}
		r := newLogin(cmp.Or(strings.TrimSpace(name), strings.TrimSpace(link), strings.TrimSpace(username)), username, login.Password, "", link)
		if username == login.RealName {
			r.field("Remark", login.Name, false)
		}
		r.note(strings.ReplaceAll(comments, "/n", "\n"))
		r.folder = groupPath(group)
		out = append(out, r)
	}
	return out, nil, nil
}

// ---- Password Depot 17 XML: <passwordfile> of a <header>, nested <group>s of <item>s and the
// fingerprints of the <favorites>. An item's kind is its <type>; its own elements and its
// <customfields> hold the rest, Password Depot's own fields named IDS_…

// xmlNode is an element of any shape.
type xmlNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Nodes   []xmlNode  `xml:",any"`
}

func (n *xmlNode) child(name string) *xmlNode {
	for i := range n.Nodes {
		if n.Nodes[i].XMLName.Local == name {
			return &n.Nodes[i]
		}
	}
	return nil
}

func (n *xmlNode) text(name string) string {
	if c := n.child(name); c != nil {
		return c.Text
	}
	return ""
}

func (n *xmlNode) attr(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

// The kinds of Password Depot's items.
const (
	pdCreditCard = "1"
	pdIdentity   = "3"
)

var (
	pdNotes = []string{"2", "4", "7"} // software licence, information, document
	// pdAside are the elements of an item that say how Password Depot shows and fills it, not what it holds.
	pdAside = []string{"lastmodified", "importance", "imageindex", "imagecustom", "wndtitle", "paramstr", "custombrowser",
		"autocompletemethod", "loginid", "passid", "created", "lastaccessed", "donotaddon", "markassafe", "safemode",
		"rndtype", "rndcustom", "usagecount", "keephistory", "author", "ownerid", "warnmsg", "warnlvl", "warnverify",
		"serverrqrd", "istemplate", "infotemplate", "usetabs", "islink", "linkeditem", "template", "hitems"}
	pdIdentityFields = map[string]func(*Identity, string){
		"IDS_IdentityEmail":     func(i *Identity, v string) { i.Email = &v },
		"IDS_IdentityFirstName": func(i *Identity, v string) { i.FirstName = &v },
		"IDS_IdentityLastName":  func(i *Identity, v string) { i.LastName = &v },
		"IDS_IdentityCompany":   func(i *Identity, v string) { i.Company = &v },
		"IDS_IdentityAddress1":  func(i *Identity, v string) { i.Address1 = &v },
		"IDS_IdentityAddress2":  func(i *Identity, v string) { i.Address2 = &v },
		"IDS_IdentityCity":      func(i *Identity, v string) { i.City = &v },
		"IDS_IdentityState":     func(i *Identity, v string) { i.State = &v },
		"IDS_IdentityZIP":       func(i *Identity, v string) { i.PostalCode = &v },
		"IDS_IdentityCountry":   func(i *Identity, v string) { i.Country = &v },
		"IDS_IdentityPhone":     func(i *Identity, v string) { i.Phone = &v },
	}
)

func parsePasswordDepot(content string) ([]importRecord, []ImportProblem, error) {
	var doc xmlNode
	if err := xml.Unmarshal([]byte(content), &doc); err != nil || doc.XMLName.Local != "passwordfile" {
		return nil, nil, inputErr("the file is not a Password Depot XML export")
	}
	header, passwords := doc.child("header"), doc.child("passwords")
	if header == nil || passwords == nil {
		return nil, nil, inputErr("the file is not a Password Depot XML export: it has no header or passwords")
	}
	if v := strings.TrimSpace(cmp.Or(header.text("version"), header.text("dataformat"))); !strings.HasPrefix(v, "17") {
		return nil, nil, inputErr("only Password Depot 17's XML export is read; export it from Password Depot 17")
	}
	if strings.EqualFold(strings.TrimSpace(header.text("encrypted")), "true") {
		return nil, nil, inputErr("the export is encrypted: export from Password Depot again without encryption")
	}
	favourites := map[string]bool{}
	if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(doc.text("favorites"))); err == nil {
		for _, fp := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			favourites[strings.TrimSpace(fp)] = fp != ""
		}
	}
	database := strings.TrimSpace(header.text("fingerprint"))
	var out []importRecord
	var walk func(g *xmlNode, path string, depth int)
	walk = func(g *xmlNode, path string, depth int) {
		// The database's own group, and macOS's of no fingerprint, are no folder.
		if fp, _ := g.attr("fingerprint"); fp != "" && fp != "null" && fp != database {
			name, _ := g.attr("name")
			path = strings.TrimLeft(path+"/"+cmp.Or(strings.TrimSpace(name), "-"), "/")
		}
		for i := range g.Nodes {
			switch n := &g.Nodes[i]; n.XMLName.Local {
			case "item":
				r := passwordDepotItem(n)
				r.folder, r.favourite = path, favourites[strings.TrimSpace(n.text("fingerprint"))]
				out = append(out, r)
			case "group":
				if depth < maxFolderDepth {
					walk(n, path, depth+1)
				}
			}
		}
	}
	for i := range passwords.Nodes {
		if passwords.Nodes[i].XMLName.Local == "group" {
			walk(&passwords.Nodes[i], "", 0)
		}
	}
	return out, nil, nil
}

// passwordDepotItem is an item as a login (passwords, remote desktops, PuTTY, TeamViewer, banking,
// certificates, encrypted files), a card, an identity or a note, by its kind.
func passwordDepotItem(n *xmlNode) importRecord {
	kind := strings.TrimSpace(n.text("type"))
	name := n.text("description")
	var r importRecord
	card, identity := &Card{}, &Identity{}
	holder := "" // a card's user name, which Password Depot gives its holder
	switch {
	case kind == pdCreditCard:
		r = newRecord(TypeCard, name)
	case kind == pdIdentity:
		r = newRecord(TypeIdentity, name)
	case slices.Contains(pdNotes, kind):
		r = newRecord(TypeNote, name)
	default:
		r = newLogin(name, n.text("username"), n.text("password"), "", n.text("url"))
	}
	for i := range n.Nodes {
		e := &n.Nodes[i]
		switch tag := e.XMLName.Local; {
		case tag == "description", tag == "type", tag == "fingerprint", slices.Contains(pdAside, tag):
		case tag == "comment":
			r.note(e.Text)
		case r.in.Type == TypeLogin && (tag == "username" || tag == "password" || tag == "url"):
		case r.in.Type == TypeCard && tag == "username":
			holder = strings.TrimSpace(e.Text)
		case tag == "customfields":
			for j := range e.Nodes {
				if e.Nodes[j].XMLName.Local == "field" {
					passwordDepotField(&r, card, identity, &e.Nodes[j])
				}
			}
		case tag == "tans":
			for j := range e.Nodes {
				tan := &e.Nodes[j]
				number := cmp.Or(strings.TrimSpace(tan.text("number")), strconv.Itoa(j+1))
				for k := range tan.Nodes {
					switch t := tan.Nodes[k].XMLName.Local; t {
					case "number":
					case "value":
						r.field("TAN "+number, tan.Nodes[k].Text, true)
					default:
						r.field("TAN "+number+" "+t, strings.TrimSpace(tan.Nodes[k].Text), false)
					}
				}
			}
		default:
			r.field(tag, e.Text, tag == "password" || tag == "secret")
		}
	}
	switch r.in.Type {
	case TypeCard:
		if card.CardholderName == nil {
			card.CardholderName = ptr(holder)
		} else if holder != *card.CardholderName {
			r.field("username", holder, false)
		}
		r.in.Card = card
	case TypeIdentity:
		r.in.Identity = identity
	}
	r.noteIfEmpty()
	return r
}

// passwordDepotField puts a custom field where Beacon keeps it on a card or an identity, its text in
// the notes for an information item's, and keeps any other as a custom field without its IDS_.
// Windows writes a field's name, value, visibility and type as elements, macOS as attributes.
func passwordDepotField(r *importRecord, card *Card, identity *Identity, f *xmlNode) {
	get := func(name string) string {
		if v, ok := f.attr(name); ok {
			return v
		}
		return f.text(name)
	}
	name, value, typ := strings.TrimSpace(get("name")), get("value"), strings.TrimSpace(get("type"))
	v := strings.TrimSpace(value)
	if name == "" || v == "" {
		return
	}
	switch {
	case r.in.Type == TypeCard && name == "IDS_CardHolder":
		card.CardholderName = &v
	case r.in.Type == TypeCard && name == "IDS_CardNumber":
		card.Number = &v
	case r.in.Type == TypeCard && name == "IDS_CardCode":
		card.Code = &v
	case r.in.Type == TypeCard && name == "IDS_CardExpires" && expiryOK(v):
		m, y := expiry(v)
		card.ExpMonth, card.ExpYear = &m, &y
	case r.in.Type == TypeIdentity && name == "IDS_IdentityName":
		first, middle, last := splitName(v)
		identity.FirstName, identity.MiddleName, identity.LastName = ptr(first), ptr(middle), ptr(last)
	case r.in.Type == TypeIdentity && pdIdentityFields[name] != nil:
		pdIdentityFields[name](identity, v)
	case r.in.Type == TypeNote && name == "IDS_InformationText":
		r.note(value)
	default:
		label := strings.TrimPrefix(name, "IDS_")
		switch typ {
		case "3": // a date, as a spreadsheet's serial number of days
			if days, err := strconv.Atoi(v); err == nil && days > 0 && days < 2958466 {
				value = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days).Format(time.DateOnly)
			}
		case "5": // yes or no
			on := v == "1" || v == "-1" || strings.EqualFold(v, "true")
			r.in.Fields = append(r.in.Fields, Field{Name: label, Type: FieldBoolean, Value: ptr(strconv.FormatBool(on))})
			return
		}
		hidden := typ == "1" || get("visible") == "0" || secretName(label) || strings.HasSuffix(strings.ToLower(label), "pin")
		r.field(label, value, hidden)
	}
}

// ---- Password Safe (pwsafe.org) XML: a <passwordsafe> of <entry>s, each with its group (levels
// separated by .), title, username, email, password, url and notes, the notes' line breaks written as
// the passwordsafe's delimiter

func parsePasswordSafe(content string) ([]importRecord, []ImportProblem, error) {
	var doc struct {
		XMLName   xml.Name `xml:"passwordsafe"`
		Delimiter string   `xml:"delimiter,attr"`
		Entries   []struct {
			Group    string `xml:"group"`
			Title    string `xml:"title"`
			Username string `xml:"username"`
			Email    string `xml:"email"`
			Password string `xml:"password"`
			URL      string `xml:"url"`
			Notes    string `xml:"notes"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, nil, inputErr("the file is not a Password Safe XML export")
	}
	var out []importRecord
	for _, e := range doc.Entries {
		username, email := e.Username, e.Email
		if strings.TrimSpace(username) == "" {
			username, email = email, ""
		}
		r := newLogin(e.Title, username, e.Password, "", e.URL)
		notes := e.Notes
		if doc.Delimiter != "" {
			notes = strings.ReplaceAll(notes, doc.Delimiter, "\n")
		}
		r.note(notes)
		r.field("Email", email, false)
		r.folder = folderPath(strings.ReplaceAll(e.Group, ".", "/"))
		r.noteIfEmpty()
		out = append(out, r)
	}
	return out, nil, nil
}
