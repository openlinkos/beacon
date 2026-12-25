package vault

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// Export formats.
const (
	ExportJSON          = "json"           // Bitwarden's unencrypted JSON
	ExportEncryptedJSON = "encrypted_json" // Bitwarden's password-protected JSON
	ExportCSV           = "csv"            // Bitwarden's CSV: logins and secure notes only
)

// ExportInput says what to export: the caller's own vault (an agent's: its owner's), a collection they
// manage, or, for who administers the vault, the whole organisation (Organization): every collection at
// once, named in the file as Bitwarden's organisation export names them. A person gives their account
// password; an encrypted export also an export password, which the file is sealed with.
type ExportInput struct {
	Format         string `json:"format"`
	CollectionID   string `json:"collection_id,omitempty"`
	Organization   bool   `json:"organization,omitempty"`
	Password       string `json:"password,omitempty"`
	ExportPassword string `json:"export_password,omitempty"`
}

// Exported is an export file.
type Exported struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
	Items    int    `json:"items"`
	// AttachmentsLeftOut counts the files on the exported items, which an export never holds (as
	// Bitwarden's does not): download them from each item.
	AttachmentsLeftOut int `json:"attachments_left_out,omitempty"`
	// ItemsLeftOut counts the items a CSV file cannot hold, as Bitwarden's cannot: cards, identities
	// and SSH keys. Export JSON for them.
	ItemsLeftOut int `json:"items_left_out,omitempty"`
	// PasskeysLeftOut counts the passkeys a file without a password, or an agent's, leaves out: a passkey's
	// private key leaves Beacon only in a person's password-protected export (encrypted_json).
	PasskeysLeftOut int `json:"passkeys_left_out,omitempty"`
}

// pbkdf2Iterations is the KDF strength of a password-protected export, as Bitwarden's default.
const pbkdf2Iterations = 600000

// Export writes the caller's own vault, a collection they manage, or (for an owner) every collection, in
// Bitwarden's JSON, plain or password-protected, or in Bitwarden's CSV. It needs a person's password every
// time; an agent's credential is its proof (gate), and its file holds the items it may read the secrets of,
// where its owner could export them. Recorded; an organisation's export, and an agent's of a collection, are
// also told in the alert chat.
func (s *Service) Export(ctx context.Context, p store.Principal, via string, in ExportInput) (Exported, error) {
	if err := in.check(); err != nil {
		return Exported{}, err
	}
	if p.Person() {
		if _, err := s.checkPassword(p, in.Password); err != nil {
			return Exported{}, err
		}
	}
	return s.exportWith(ctx, func(st *state) (who, error) { return s.resolve(st.tx, p) }, via, in)
}

func (in ExportInput) check() error {
	switch {
	case in.Format != ExportJSON && in.Format != ExportEncryptedJSON && in.Format != ExportCSV:
		return inputErr("format is json, encrypted_json or csv")
	case in.Format == ExportEncryptedJSON && len(in.ExportPassword) < 8:
		return inputErr("an encrypted export needs an export password of at least 8 characters")
	case in.Organization && in.CollectionID != "":
		return inputErr("export one collection or the whole organisation, not both")
	}
	return nil
}

func (s *Service) exportWith(ctx context.Context, resolve func(*state) (who, error), via string, in ExportInput) (Exported, error) {
	var ex bwExport
	var rows []itemRow
	var label string
	folderNames := map[string]string{} // the caller's folders: name by id as exported (a UUID)
	collNames := map[string]string{}   // the exported collections: name by id as exported (a UUID)
	shared := in.CollectionID != "" || in.Organization
	withKeys := in.Format == ExportEncryptedJSON // the passkeys' private keys
	err := s.writeWith(ctx, resolve, func(st *state, w who) error {
		withKeys = withKeys && w.agent == nil
		ex = bwExport{Folders: []bwFolder{}, Items: []bwItem{}}
		if in.Organization {
			if !w.owner {
				return w.notAdmin()
			}
			ids := slices.Sorted(maps.Keys(st.colls))
			for _, id := range ids {
				c := st.colls[id]
				ex.Collections = append(ex.Collections, bwCollection{ID: uuidOf(c.ID), OrganizationID: orgID, Name: c.Name})
				collNames[uuidOf(c.ID)] = c.Name
			}
			label = "the organisation (" + itoa(len(ids)) + " collections)"
		} else if in.CollectionID != "" {
			c := st.colls[in.CollectionID]
			if c == nil || !st.collAccess(w, c.ID).sees() {
				return ErrNotFound
			}
			if err := st.exportable(w, c.ID); err != nil {
				return err
			}
			label = c.Name
			ex.Collections = []bwCollection{{ID: uuidOf(c.ID), OrganizationID: orgID, Name: c.Name}}
			collNames[uuidOf(c.ID)] = c.Name
		} else {
			if w.user == "" {
				return inputErr("export a collection")
			}
			if !st.vaultAccess(w).canSecrets() {
				return w.lacksVault(PermView)
			}
			label = w.user
			for _, f := range st.folders(w.user) {
				ex.Folders = append(ex.Folders, bwFolder{ID: uuidOf(f.ID), Name: f.Name})
				folderNames[uuidOf(f.ID)] = f.Name
			}
		}
		st.eachItem(func(it *itemRow) {
			if !it.Deleted.IsZero() || !st.itemAccess(w, it).canSecrets() {
				return
			}
			switch {
			case in.Organization:
				if it.Owner == "" && len(it.Collections) > 0 {
					rows = append(rows, *it)
				}
			case in.CollectionID != "":
				if containsStr(it.Collections, in.CollectionID) {
					rows = append(rows, *it)
				}
			case it.Owner != "" && it.Owner == w.user:
				rows = append(rows, *it)
			}
		})
		st.uses = true
		exported := len(rows)
		if in.Format == ExportCSV {
			exported -= csvLeftOut(rows)
		}
		st.record(w.event(via, "vault.export", in.CollectionID, in.Format+": "+itoa(exported)+" items of "+label))
		switch {
		case in.Organization:
			st.tell(i18n.T(st.lang, "%s exported every vault collection (%d items) via %s", w.name(), exported, via))
		case w.agent != nil && in.CollectionID != "":
			st.tell(i18n.T(st.lang, "%s exported vault collection %s (%d items) via %s", w.name(), label, exported, via))
		}
		for i := range rows {
			if w.user != "" && !shared {
				pr := st.prefs(w.user, rows[i].ID)
				ex.Items = append(ex.Items, bwItem{FolderID: ptrUUID(pr.Folder), Favorite: pr.Favourite})
			} else {
				ex.Items = append(ex.Items, bwItem{})
			}
		}
		return nil
	})
	if err != nil {
		return Exported{}, err
	}
	passkeysLeftOut := 0
	for i := range rows {
		c, err := s.unseal(&rows[i])
		if err != nil {
			return Exported{}, err
		}
		// A passkey's private key leaves only in a person's password-protected file; the others leave passkeys out.
		var keys passkeyKeys
		if c.Login != nil && len(c.Login.Passkeys) > 0 {
			if withKeys {
				if keys, err = s.unsealKeys(&rows[i]); err != nil {
					return Exported{}, err
				}
			} else {
				passkeysLeftOut += len(c.Login.Passkeys)
			}
		}
		item := toBitwarden(&rows[i], &c, ex.Items[i], keys)
		for _, k := range keys {
			clear(k)
		}
		switch {
		case in.Organization:
			item.OrganizationID = ptr(orgID)
			item.CollectionIDs = []string{}
			for _, id := range rows[i].Collections {
				if _, ok := collNames[uuidOf(id)]; ok {
					item.CollectionIDs = append(item.CollectionIDs, uuidOf(id))
				}
			}
		case in.CollectionID != "":
			item.OrganizationID = ptr(orgID)
			item.CollectionIDs = []string{uuidOf(in.CollectionID)}
		}
		ex.Items[i] = item
	}
	stamp := s.d.Now().UTC().Format("20060102150405")
	kind := "export_"
	if in.Organization {
		kind = "organisation_export_"
	}
	if in.Format == ExportCSV {
		out, err := s.exportCSV(rows, ex.Items, folderNames, collNames, shared, "beacon_vault_"+kind+stamp+".csv")
		out.PasskeysLeftOut = passkeysLeftOut
		return out, err
	}
	plain, err := json.MarshalIndent(ex, "", "  ")
	if err != nil {
		return Exported{}, err
	}
	out := Exported{Filename: "beacon_vault_" + kind + stamp + ".json", Content: string(plain), Items: len(rows), PasskeysLeftOut: passkeysLeftOut}
	for i := range rows {
		out.AttachmentsLeftOut += len(rows[i].Attachments)
	}
	if in.Format == ExportEncryptedJSON {
		sealed, err := encryptProtected(plain, in.ExportPassword)
		clear(plain)
		if err != nil {
			return Exported{}, err
		}
		out.Content, out.Filename = string(sealed), "beacon_vault_encrypted_"+kind+stamp+".json"
	}
	return out, nil
}

// exportable checks that w may export collection id: a person manages it; an agent reads it, and its owner
// manages it.
func (st *state) exportable(w who, id string) error {
	if w.agent == nil {
		if !st.collAccess(w, id).canManage() {
			return ErrDenied
		}
		return nil
	}
	if !st.collAccess(w, id).canSecrets() {
		return w.lacks(PermView)
	}
	if owner := st.ownerOf(w.agent); owner == nil || !st.collAccess(*owner, id).canManage() {
		return Refusal{Kind: ErrDenied, Text: "exporting a collection needs your owner, " + w.user + ", to manage it"}
	}
	return nil
}

// ExportAs exports a collection for the command line, password-protected.
func (s *Service) ExportAs(ctx context.Context, actor, collection, exportPassword string) (Exported, error) {
	in := ExportInput{Format: ExportEncryptedJSON, CollectionID: collection, ExportPassword: exportPassword}
	if err := in.check(); err != nil {
		return Exported{}, err
	}
	return s.exportWith(ctx, func(*state) (who, error) { return who{cli: actor, owner: true}, nil }, "cli", in)
}

// ImportAs imports a file into a collection for the command line.
func (s *Service) ImportAs(ctx context.Context, actor string, in ImportInput) (ImportPreview, error) {
	if in.CollectionID == "" {
		return ImportPreview{}, inputErr("import into a collection")
	}
	return s.importAs(ctx, func(*state) (who, error) { return who{cli: actor, owner: true}, nil }, "cli", in, false)
}

// CollectionByName finds a collection's id for the command line.
func (s *Service) CollectionByName(name string) (string, error) {
	var id string
	err := s.writeAs(context.Background(), "cli", func(st *state, _ who) error {
		for _, c := range st.colls {
			if c.Name == name || c.ID == name {
				id = c.ID
				return nil
			}
		}
		return ErrNotFound
	})
	return id, err
}

func containsStr(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// orgID stands for Beacon in an export's organizationId.
const orgID = "00000000-0000-4000-8000-00000000beac"

// uuidOf writes a 32-hex id as a UUID, the form Bitwarden's ids take.
func uuidOf(id string) string {
	if len(id) != 32 {
		return id
	}
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

func ptrUUID(id string) *string {
	if id == "" {
		return nil
	}
	u := uuidOf(id)
	return &u
}

// toBitwarden writes an item in Bitwarden's JSON; a login's passkeys go in only with their private keys
// (keys, which only a password-protected export unseals).
func toBitwarden(it *itemRow, c *Content, base bwItem, keys passkeyKeys) bwItem {
	created, revised := it.Created, it.Updated
	out := bwItem{ID: uuidOf(it.ID), FolderID: base.FolderID, Favorite: base.Favorite, Name: it.Name, Notes: c.Notes,
		CreationDate: &created, RevisionDate: &revised, CollectionIDs: nil, Fields: []bwField{}, PasswordHistory: []bwHistory{}}
	if it.Reprompt {
		out.Reprompt = 1
	}
	for _, f := range c.Fields {
		name := f.Name
		field := bwField{Name: &name, Value: f.Value}
		switch f.Type {
		case FieldHidden:
			field.Type = 1
		case FieldBoolean:
			field.Type = 2
		case FieldLinked:
			id := bwLinkedUsername
			if str(f.Value) == LinkedPassword {
				id = bwLinkedPassword
			}
			field.Type, field.Value, field.LinkedID = 3, nil, &id
		}
		out.Fields = append(out.Fields, field)
	}
	for _, h := range c.PasswordHistory {
		out.PasswordHistory = append(out.PasswordHistory, bwHistory{LastUsedDate: h.LastUsed, Password: h.Password})
	}
	switch it.Type {
	case TypeLogin:
		out.Type = 1
		l := &bwLogin{URIs: []bwURI{}}
		if c.Login != nil {
			l.Username, l.Password, l.TOTP = c.Login.Username, c.Login.Password, c.Login.TOTP
			for _, u := range c.Login.URIs {
				var m *int
				for i, name := range bwMatches {
					if u.Match == name {
						m = &i
					}
				}
				l.URIs = append(l.URIs, bwURI{URI: u.URI, Match: m})
			}
			for _, k := range c.Login.Passkeys {
				if der := keys[k.CredentialID]; len(der) > 0 {
					l.Fido2Credentials = append(l.Fido2Credentials, toBWFido2(k, der))
				}
			}
		}
		out.Login = l
	case TypeNote:
		out.Type, out.SecureNote = 2, &bwSecureNote{}
	case TypeCard:
		out.Type = 3
		if x := c.Card; x != nil {
			out.Card = &bwCard{CardholderName: x.CardholderName, Brand: x.Brand, Number: x.Number, ExpMonth: x.ExpMonth, ExpYear: x.ExpYear, Code: x.Code}
		}
	case TypeIdentity:
		out.Type = 4
		if x := c.Identity; x != nil {
			out.IdentityRaw = &bwIdentity{Title: x.Title, FirstName: x.FirstName, MiddleName: x.MiddleName, LastName: x.LastName,
				Address1: x.Address1, Address2: x.Address2, Address3: x.Address3, City: x.City, State: x.State, PostalCode: x.PostalCode,
				Country: x.Country, Company: x.Company, Email: x.Email, Phone: x.Phone, SSN: x.SSN, Username: x.Username,
				PassportNumber: x.PassportNumber, LicenseNumber: x.LicenseNumber}
		}
	case TypeSSHKey:
		out.Type = 5
		if x := c.SSHKey; x != nil {
			out.SSHKey = &bwSSHKey{PrivateKey: x.PrivateKey, PublicKey: x.PublicKey, KeyFingerprint: x.Fingerprint}
		}
	case TypeAPI: // a login to Bitwarden, with Beacon's request beside it
		out.Type = 1
		l := &bwLogin{URIs: []bwURI{}}
		if x := c.API; x != nil {
			l.Password = x.Secret
			if e := str(x.Endpoint); e != "" {
				l.URIs = append(l.URIs, bwURI{URI: e})
			}
			out.Beacon = &bwBeacon{Type: TypeAPI, Endpoint: str(x.Endpoint), Method: str(x.Method), HeaderName: str(x.HeaderName)}
		}
		out.Login = l
	}
	return out
}

// ---- Bitwarden's password-protected export
//
// The file is {"encrypted": true, "passwordProtected": true, "salt", "kdfType": 0, "kdfIterations",
// "encKeyValidation_DO_NOT_EDIT", "data"}. The key is PBKDF2-SHA256 of the export password with the
// salt (the base64 text, as bytes), stretched with HKDF-Expand-SHA256 into a 32-byte encryption key
// ("enc") and a 32-byte MAC key ("mac"). "data" and the validation are Bitwarden encrypted strings of
// type 2: "2." + base64(iv) + "|" + base64(AES-256-CBC ciphertext, PKCS#7) + "|" + base64(HMAC-SHA256
// of iv and ciphertext). "data" holds the unencrypted JSON export.

func protectedKeys(password, salt string, iterations int) (enc, mac []byte, err error) {
	master, err := pbkdf2.Key(sha256.New, password, []byte(salt), iterations, 32)
	if err != nil {
		return nil, nil, err
	}
	if enc, err = hkdf.Expand(sha256.New, master, "enc", 32); err != nil {
		return nil, nil, err
	}
	mac, err = hkdf.Expand(sha256.New, master, "mac", 32)
	return enc, mac, err
}

func encString(plain, enc, mac []byte) (string, error) {
	block, err := aes.NewCipher(enc)
	if err != nil {
		return "", err
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)
	clear(padded)
	h := hmac.New(sha256.New, mac)
	h.Write(iv)
	h.Write(ct)
	b64 := base64.StdEncoding
	return "2." + b64.EncodeToString(iv) + "|" + b64.EncodeToString(ct) + "|" + b64.EncodeToString(h.Sum(nil)), nil
}

func decString(s string, enc, mac []byte) ([]byte, error) {
	body, ok := strings.CutPrefix(s, "2.")
	parts := strings.Split(body, "|")
	if !ok || len(parts) != 3 {
		return nil, inputErr("the protected export is not in Bitwarden's form")
	}
	b64 := base64.StdEncoding
	iv, e1 := b64.DecodeString(parts[0])
	ct, e2 := b64.DecodeString(parts[1])
	sum, e3 := b64.DecodeString(parts[2])
	if e1 != nil || e2 != nil || e3 != nil || len(iv) != aes.BlockSize || len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return nil, inputErr("the protected export is not in Bitwarden's form")
	}
	h := hmac.New(sha256.New, mac)
	h.Write(iv)
	h.Write(ct)
	if !hmac.Equal(sum, h.Sum(nil)) {
		return nil, ErrPassword
	}
	block, err := aes.NewCipher(enc)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, ct)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(out) {
		return nil, ErrPassword
	}
	return out[:len(out)-pad], nil
}

func encryptProtected(plain []byte, password string) ([]byte, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	salt := base64.StdEncoding.EncodeToString(raw)
	enc, mac, err := protectedKeys(password, salt, pbkdf2Iterations)
	if err != nil {
		return nil, err
	}
	guid := make([]byte, 16)
	_, _ = rand.Read(guid)
	validation, err := encString([]byte(uuidOf(hex.EncodeToString(guid))), enc, mac)
	if err != nil {
		return nil, err
	}
	data, err := encString(plain, enc, mac)
	if err != nil {
		return nil, err
	}
	kdf := 0
	return json.MarshalIndent(bwExport{Encrypted: true, PasswordProtected: true, Salt: salt, KdfType: &kdf,
		KdfIterations: pbkdf2Iterations, EncKeyValidation: validation, Data: data}, "", "  ")
}

func decryptProtected(ex bwExport, password string) ([]byte, error) {
	if ex.KdfType != nil && *ex.KdfType != 0 {
		return nil, inputErr("only PBKDF2 password-protected exports can be read; export again with PBKDF2")
	}
	if ex.KdfIterations < 5000 || ex.KdfIterations > 2000000 || ex.Salt == "" {
		return nil, inputErr("the protected export's key settings are not usable")
	}
	enc, mac, err := protectedKeys(password, ex.Salt, ex.KdfIterations)
	if err != nil {
		return nil, err
	}
	if _, err := decString(ex.EncKeyValidation, enc, mac); err != nil {
		return nil, err
	}
	return decString(ex.Data, enc, mac)
}
