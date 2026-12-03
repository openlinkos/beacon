package vault

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/secrets"
)

// legacyRow is a team credential as versions before the vault kept it: one sealed value, a kind, an
// agent policy and its grants inside the row.
type legacyRow struct {
	ID         string        `json:"id"`
	Schema     int           `json:"schema"`
	Name       string        `json:"name"`
	Kind       string        `json:"kind"`
	Vault      string        `json:"vault"`
	Username   string        `json:"username"`
	URL        string        `json:"url"`
	Endpoint   string        `json:"endpoint"`
	Method     string        `json:"method"`
	HeaderName string        `json:"header_name"`
	Note       string        `json:"note"`
	Policy     string        `json:"policy"`
	Version    int64         `json:"version"`
	Updated    time.Time     `json:"updated"`
	Grants     []legacyGrant `json:"grants"`
	Ciphertext []byte        `json:"ciphertext"`
}

type legacyGrant struct {
	Agent   string    `json:"agent"`
	Owner   string    `json:"owner"`
	Created time.Time `json:"agent_created"`
	Mode    string    `json:"mode"`
	Until   time.Time `json:"until"`
}

// migrate turns the team credentials of earlier versions into items, in one signed commit: each keeps
// its id, goes into a collection named after its old vault ("Team credentials" when it had none, which
// owners manage, as they managed every credential), and its grants become grants on the item in the
// mode its old policy allowed.
func (s *Service) migrate() error {
	return s.write(context.Background(), nil, func(st *state, _ who) error {
		var olds []legacyRow
		for key := range st.h.Head.Entries {
			if !idRE.MatchString(key) {
				continue
			}
			var r legacyRow
			if st.verified(key, &r) && r.ID == key && r.Schema == 0 {
				olds = append(olds, r)
			}
		}
		if len(olds) == 0 {
			return nil
		}
		slices.SortFunc(olds, func(a, b legacyRow) int { return strings.Compare(a.ID, b.ID) })
		byName := map[string]string{}
		for _, c := range st.colls {
			byName[c.Name] = c.ID
		}
		for _, r := range olds {
			collName := strings.TrimSpace(r.Vault)
			if collName == "" {
				collName = "Team credentials"
			}
			cid, ok := byName[collName]
			if !ok {
				c := &Collection{ID: newID(), Name: collName, Members: []Member{}, Version: 1, Created: st.now, Updated: st.now, CreatedBy: "migration"}
				st.colls[c.ID] = c
				if err := st.save(collectionKey+c.ID, c); err != nil {
					return err
				}
				cid, byName[collName] = c.ID, c.ID
			}
			it, c, err := s.convert(r)
			if err != nil {
				return err
			}
			it.Collections = []string{cid}
			it.Created, it.Updated, it.PasswordChanged = r.Updated, st.now, r.Updated
			it.Summary = summarise(it.Type, c)
			if err := s.seal(it, c); err != nil {
				return err
			}
			if err := st.saveItem(it); err != nil {
				return err
			}
			policy := r.Policy
			if policy == "" {
				policy = "never"
				if it.Type == TypeAPI {
					policy = "use"
				}
			}
			for _, g := range r.Grants {
				mode := ModeUse
				switch {
				case policy == "never":
					continue
				case g.Mode == ModeRead && policy == "read":
					mode = ModeRead
				}
				ng := &Grant{ID: newID(), Agent: g.Agent, Owner: g.Owner, AgentCreated: g.Created, Item: r.ID, Mode: mode,
					Until: g.Until, Created: st.now, CreatedBy: "migration"}
				st.grants[ng.ID] = ng
				if err := st.save(grantKey+ng.ID, ng); err != nil {
					return err
				}
			}
		}
		st.record(systemEvent("vault.migrate", itoa(len(olds))+" team credentials became vault items"))
		return nil
	})
}

func (s *Service) convert(r legacyRow) (*itemRow, *Content, error) {
	plain, err := secrets.UnsealValue(s.aead, r.Ciphertext, "beacon/team-credential/value/v1\x00"+r.ID+"\x00"+r.Endpoint)
	if err != nil {
		return nil, nil, ErrState
	}
	value := string(plain)
	clear(plain)
	kind := r.Kind
	if kind == "" {
		kind = "password"
		if r.Endpoint != "" {
			kind = "api"
		}
	}
	it := &itemRow{ID: r.ID, Schema: schema, Name: r.Name, Version: r.Version + 1}
	c := &Content{Notes: ptr(r.Note)}
	var uris []URI
	if r.URL != "" {
		uris = []URI{{URI: r.URL}}
	}
	switch kind {
	case "api", "token":
		it.Type = TypeAPI
		c.API = &API{Endpoint: ptr(r.Endpoint), Method: ptr(r.Method), HeaderName: ptr(r.HeaderName), Secret: &value}
		if len(uris) > 0 {
			c.Fields = append(c.Fields, Field{Name: "URL", Type: FieldText, Value: &r.URL})
		}
		if r.Username != "" {
			c.Fields = append(c.Fields, Field{Name: "Username", Type: FieldText, Value: &r.Username})
		}
	case "ssh":
		it.Type = TypeSSHKey
		c.SSHKey = &SSHKey{PrivateKey: &value}
		if err := completeSSHKey(c.SSHKey); err != nil {
			c.SSHKey.PublicKey = nil
		}
	case "note":
		it.Type = TypeNote
		notes := value
		if r.Note != "" {
			notes = r.Note + "\n\n" + value
		}
		c.Notes = &notes
	default: // password, database
		it.Type = TypeLogin
		c.Login = &Login{Username: ptr(r.Username), Password: &value, URIs: uris}
		if r.Endpoint != "" {
			c.Fields = append(c.Fields, Field{Name: "Endpoint", Type: FieldText, Value: &r.Endpoint})
		}
	}
	return it, c, nil
}

// legacyEditExceptSecrets is a collection permission of earlier builds, Bitwarden's "can edit, except
// passwords", which edited items without seeing their secrets.
const legacyEditExceptSecrets = "edit_except_secrets" //nolint:gosec // G101: a permission's name

// migratePermissions gives the members who had edit_except_secrets in a collection view_without_secrets
// there, the narrower choice: a migration never widens who sees secrets. It is one signed commit, with an
// audit record for each collection it changes naming the people and groups; once done, there is nothing
// left for it to do.
func (s *Service) migratePermissions() error {
	return s.write(context.Background(), nil, func(st *state, _ who) error {
		ids := make([]string, 0, len(st.colls))
		for id := range st.colls {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			c := st.colls[id]
			var changed []string
			next := *c
			next.Members = slices.Clone(c.Members)
			for i, m := range next.Members {
				if m.Permission == legacyEditExceptSecrets {
					next.Members[i].Permission = PermViewWithoutSecrets
					changed = append(changed, m.Kind+" "+m.Name)
				}
			}
			if len(changed) == 0 {
				continue
			}
			next.Version++
			next.Updated = st.now
			st.colls[id] = &next
			if err := st.save(collectionKey+id, &next); err != nil {
				return err
			}
			e := systemEvent("vault.migrate", "collection "+quoteName(c.Name)+": "+legacyEditExceptSecrets+" became "+
				PermViewWithoutSecrets+" for "+strings.Join(changed, ", "))
			e.Object = id
			st.record(e)
		}
		return nil
	})
}
