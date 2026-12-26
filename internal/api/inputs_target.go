package api

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/openlinkos/beacon/internal/channels"
	"github.com/openlinkos/beacon/internal/configdb"
	"github.com/openlinkos/beacon/internal/events"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/kube"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// Whoever asks chooses what the call changes, and may have changed that itself first: a value for a cluster goes to
// the address the cluster has. So the person who fills a request in is shown the object as it is now, where it
// points and who changed it last, read by Beacon and not from the request; and what they fill in goes there or
// nowhere, since the fill says which version of it they saw (InputTarget.Version), and the call is held to that one
// (inputs_held.go).

// lately is how far back a change of the object by whoever asks is pointed out.
const lately = 7 * 24 * time.Hour

// InputTarget is what a call changes as it is now, for the person who may fill the request in.
type InputTarget struct {
	Kind      string      `json:"kind"` // cluster, database, machine, channel, settings, monitor, item, vault or agent
	Name      string      `json:"name"`
	Type      string      `json:"type,omitempty"` // a channel's or a monitor's
	Facts     []InputFact `json:"facts,omitempty"`
	ChangedBy string      `json:"changed_by,omitempty"`
	ChangedAt time.Time   `json:"changed_at,omitzero"`
	// AskerChanged is when whoever asks last changed it, within the last seven days.
	AskerChanged time.Time `json:"asker_changed,omitzero"`
	// AskerReads says that whoever asks can read the value where the call keeps it: in the vault, by its grant.
	AskerReads bool `json:"asker_reads,omitempty"`
	// Insecure says that nobody checks the certificate of the server the value is sent to, once the call is made.
	Insecure bool   `json:"insecure,omitempty"`
	Gone     bool   `json:"gone,omitempty"` // it is not there any more
	Version  string `json:"version"`

	state   []any          // what Version is worked out from
	trail   []trail        // where the operation log has its changes
	pin     map[string]any // the version that was shown, which holds the call to it, by the name its operation has for it
	hold    []string       // what to hold while the call is made (store.Hold)
	expects []vault.Kept   // where the vault keeps it, and who reads it there, which holds the call to that
	place   string         // which part of the vault keeps it after the call, in the reader's words within a sentence
}

// InputFact is one thing of a target: what it is now, and what the call makes it, when it says so. Its label is in
// the reader's language, but a channel's setting, a monitor's or a rule goes by its own name.
type InputFact struct {
	Label string `json:"label"`
	Value string `json:"value,omitempty"`
	New   string `json:"new,omitempty"`

	goes bool // it says where the values go (InputUse)
}

// trail is an object of the operation log, with the actions that change where it points.
type trail struct {
	object  string
	actions []string
}

// inputCall is a prepared call taken apart for whoever describes what it changes.
type inputCall struct {
	route *Operation
	path  map[string]string // the values in the path, by the parameters' names
	body  map[string]any
	owner string // the person whoever asks acts for
	asker string // whoever asks, as the operation log names them
	to    string // the person asked, who is shown it
	place string // which part of the vault keeps the value (InputTarget)
	lang  i18n.Lang
}

func newInputCall(o *Operation, r store.InputRequest, body map[string]any, lang i18n.Lang) inputCall {
	c := inputCall{route: o, path: map[string]string{}, body: body, owner: r.Owner, asker: r.AskerName, to: cmp.Or(r.To, r.Owner), lang: lang}
	at, _, _ := strings.Cut(r.Path, "?")
	names, values := strings.Split(o.Path, "/"), strings.Split(at, "/")
	for i, name := range names {
		if strings.HasPrefix(name, "{") && i < len(values) {
			c.path[strings.Trim(name, "{}")], _ = url.PathUnescape(values[i])
		}
	}
	return c
}

// describers say what a call to a route changes, by the route or by the path of the object it is under.
var describers = map[string]func(*Server, inputCall) *InputTarget{
	prefix + "kubernetes/clusters/{name}": (*Server).clusterTarget,
	prefix + "databases/{name}":           (*Server).databaseTarget,
	prefix + "machines/{name}":            (*Server).machineTarget,
	prefix + "notification-channels/{id}": (*Server).channelTarget,
	prefix + "monitors/{id}":              (*Server).monitorTarget,
	prefix + "vault/items/{id}":           (*Server).itemTarget,
	prefix + "agents/{name}":              (*Server).agentTarget,
	prefix + "settings/{section}":         (*Server).settingsTarget,

	"POST " + prefix + "kubernetes/clusters":        (*Server).newClusterTarget,
	"PUT " + prefix + "settings":                    (*Server).settingsTarget,
	"POST " + prefix + "settings/alerting/test":     (*Server).settingsTarget,
	"POST " + prefix + "notification-channels/test": (*Server).channelTarget,
	"POST " + prefix + "vault/items":                (*Server).vaultTarget,
	"POST " + prefix + "vault/logins":               (*Server).vaultTarget,
}

func describesTarget(o *Operation) func(*Server, inputCall) *InputTarget {
	if see := describers[o.Name()]; see != nil {
		return see
	}
	for at := o.Path; at != ""; at = at[:strings.LastIndex(at, "/")] {
		if see := describers[at]; see != nil && strings.HasSuffix(at, "}") {
			return see
		}
	}
	return nil
}

// changesObject reports whether a route changes something that is there already, as far as its form says: it is
// about an object the path names, or replaces a part of a whole.
func changesObject(o *Operation) bool {
	return o.Method != http.MethodPost || strings.Contains(o.Path, "{")
}

// inputTarget is what a call changes; nil for a call that adds something, whose body says all there is, and for one
// nobody can be shown the object of, which takes no secret (checkTarget).
func (s *Server) inputTarget(c inputCall) *InputTarget {
	see := describesTarget(c.route)
	if see == nil {
		return nil
	}
	t := see(s, c)
	if t == nil {
		return nil
	}
	t.Facts = slices.DeleteFunc(t.Facts, func(f InputFact) bool { return f.Value == "" && f.New == "" })
	b, _ := json.Marshal([]any{t.Kind, t.Gone, t.state}) // which read the same in each language
	sum := sha256.Sum256(b)
	t.Version = hex.EncodeToString(sum[:16])
	for _, x := range t.trail {
		if e, ok := s.changeOf(events.Filter{Object: x.object, Actions: x.actions}); ok && e.Time.After(t.ChangedAt) {
			t.ChangedBy, t.ChangedAt = e.Actor, e.Time
		}
		if e, ok := s.changeOf(events.Filter{Object: x.object, Actions: x.actions, Actor: c.asker, From: s.Auth.now().Add(-lately)}); ok && e.Time.After(t.AskerChanged) {
			t.AskerChanged = e.Time
		}
	}
	return t
}

// changeOf is the latest entry of the operation log that f selects.
func (s *Server) changeOf(f events.Filter) (store.AuditEntry, bool) {
	f.Limit = 1
	es, err := s.Auth.Store.AuditWhere(f)
	if err != nil || len(es) == 0 {
		return store.AuditEntry{}, false
	}
	return es[0], true
}

// goesTo are the facts that say where the values are sent, and what tells that server from another.
var goesTo = map[string]bool{"API server": true, "CA fingerprint": true, "TLS server name": true, "Address": true, "Through": true, "Callback address": true}

// fact adds what the target is at a place: now, and next, the value of the body for it, if the body has one.
func (t *InputTarget) fact(c inputCall, label, now string, next any) {
	t.named(c, i18n.T(c.lang, label), now, next)
	t.Facts[len(t.Facts)-1].goes = goesTo[label]
}

// named is a fact whose label is in the reader's language already, or a name.
func (t *InputTarget) named(c inputCall, label, now string, next any) {
	f := InputFact{Label: label, Value: now}
	if x, given := shownValue(next); given && x != now {
		f.New = cmp.Or(x, i18n.T(c.lang, "None"))
	}
	t.Facts = append(t.Facts, f)
}

// shownValue is a value of a body in words, a blank by its name in brackets; false for none.
func shownValue(v any) (string, bool) {
	switch v := v.(type) {
	case nil:
		return "", false
	case string:
		return v, true
	case []any:
		var out []string
		for _, x := range v {
			if text, ok := shownValue(x); ok {
				out = append(out, text)
			}
		}
		return strings.Join(out, ", "), true
	case map[string]any:
		if name, is, _ := blankOf(v); is {
			return "[" + name + "]", true
		}
		return "", false
	}
	return fmt.Sprint(v), true
}

// in is the value of v at a path of keys joined with dots. A key is found as the handlers find it, without case.
func in(v any, path string) any {
	for key := range strings.SplitSeq(path, ".") {
		m, _ := v.(map[string]any)
		x, ok := m[key]
		for _, k := range slices.Sorted(maps.Keys(m)) {
			if !ok && foldKey(k) == foldKey(key) {
				x, ok = m[k], true
			}
		}
		v = x
	}
	return v
}

func (s *Server) clusterTarget(c inputCall) *InputTarget {
	t := &InputTarget{Kind: "cluster", Name: c.path["name"]}
	x, ok := s.Auth.Store.Cluster(t.Name)
	if t.Gone = !ok; t.Gone {
		return t
	}
	var change kube.ClusterUpdate
	c.read(&change)
	t.pointing(c, &x, change.Pointing(x))
	t.ChangedBy, t.ChangedAt = cmp.Or(x.UpdatedBy, x.AddedBy), latest(x.Updated, x.Added)
	t.state = []any{x.Registration, x.Version}
	t.keep(c, store.ClusterTarget(x.Name), "if_version", x.Version)
	t.trail = clusterTrail(x.Name)
	return t
}

func clusterTrail(name string) []trail {
	return []trail{{store.ClusterTarget(name), []string{"cluster_add", "cluster_replace", "cluster_update"}}}
}

// newClusterTarget is a cluster that is not there yet, as its body has it, or the one of its name that it replaces.
func (s *Server) newClusterTarget(c inputCall) *InputTarget {
	name, _ := shownValue(in(c.body, "name"))
	t := &InputTarget{Kind: "cluster", Name: name}
	var cluster kube.ClusterInput
	c.read(&cluster)
	var now *store.Cluster
	if x, ok := s.Auth.Store.Cluster(name); ok && cluster.Replace {
		now, t.ChangedBy, t.ChangedAt = &x, cmp.Or(x.UpdatedBy, x.AddedBy), latest(x.Updated, x.Added)
		t.state = []any{x.Registration, x.Version}
		t.trail = clusterTrail(x.Name)
	}
	if next := cluster.Pointing(); next.Server != "" { // else it is in the kubeconfig that the person fills in
		t.pointing(c, now, next)
	}
	return t
}

// pointing says where a cluster points, now, unless it is new, and after the call: its API server, and what tells that
// one from another which stands in its place.
func (t *InputTarget) pointing(c inputCall, now *store.Cluster, next store.Cluster) {
	var was store.Cluster
	if now != nil {
		was = *now
	}
	check := map[bool]string{false: i18n.T(c.lang, "On"), true: i18n.T(c.lang, "Off")}
	checked := check[was.Insecure]
	if now == nil && next.Insecure {
		checked = ""
	}
	t.fact(c, "API server", was.Server, next.Server)
	t.fact(c, "TLS verification", checked, check[next.Insecure])
	t.Facts[len(t.Facts)-1].goes = was.Insecure || next.Insecure
	t.fact(c, "CA fingerprint", fingerprints(was.CA), fingerprints(next.CA))
	t.fact(c, "TLS server name", was.TLSServerName, next.TLSServerName)
	t.Insecure = next.Insecure
}

// fingerprints are the SHA-256 fingerprints of a bundle's certificates, as openssl x509 writes them. What is none is
// shown as it stands.
func fingerprints(bundle string) string {
	var out []string
	for rest := []byte(bundle); ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		sum := sha256.Sum256(block.Bytes)
		out = append(out, strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":"))
	}
	if len(out) == 0 {
		return store.CleanText(bundle, 200, false)
	}
	return someOf(out)
}

// read reads the body as its operation does, with the name of each blank, in brackets, where its value goes.
func (c inputCall) read(into any) {
	b, err := json.Marshal(named(c.body))
	if err == nil {
		_ = json.Unmarshal(b, into) // what does not fit its field is refused when it is asked for
	}
}

// named is v with the name of each blank, in brackets, in its place.
func named(v any) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = named(v[i])
		}
		return out
	case map[string]any:
		if _, is, _ := blankOf(v); is {
			text, _ := shownValue(v)
			return text
		}
		out := map[string]any{}
		for k := range v {
			out[k] = named(v[k])
		}
		return out
	}
	return v
}

func (s *Server) databaseTarget(c inputCall) *InputTarget {
	t := &InputTarget{Kind: "database", Name: c.path["name"]}
	x, ok := s.Auth.Store.Database(t.Name)
	if t.Gone = !ok; t.Gone {
		return t
	}
	t.fact(c, "Address", x.Address, in(c.body, "address"))
	t.route(c, s.machinesTo(x.Via), "via")
	t.fact(c, "Account", c.path["account"], nil)
	t.ChangedBy, t.ChangedAt = cmp.Or(x.UpdatedBy, x.AddedBy), latest(x.Updated, x.Added)
	t.state = append(t.state, x.Registration, x.Version)
	t.keep(c, store.DatabaseTarget(x.Name), "if_version", x.Version)
	t.trail = append(t.trail, trail{store.DatabaseTarget(x.Name), []string{"database_add", "database_replace", "database_update"}})
	return t
}

func (s *Server) machineTarget(c inputCall) *InputTarget {
	t := &InputTarget{Kind: "machine", Name: c.path["name"]}
	x, ok := s.Auth.Store.Machine(t.Name)
	if t.Gone = !ok; t.Gone {
		return t
	}
	address := x.Address
	if x.Connector() {
		address = i18n.T(c.lang, "It connects to Beacon")
	}
	t.fact(c, "Address", address, in(c.body, "address"))
	t.route(c, s.machinesTo(x.Gateway), "gateway")
	t.fact(c, "Account", c.path["account"], nil)
	t.ChangedBy, t.ChangedAt = x.AddedBy, x.Added
	t.through(x)
	if t.keep(c, store.MachineHold(x.Name), "if_version", x.MetadataVersion); t.pin != nil {
		t.state = append(t.state, x.MetadataVersion)
	}
	return t
}

// route says which machines the way to the target leads through, the one Beacon reaches first last; field is the
// one of the body that changes it.
func (t *InputTarget) route(c inputCall, by []store.Machine, field string) {
	var way []string
	for _, m := range by {
		way = append(way, m.Name+" ("+m.Address+")")
		t.through(m)
		t.hold = append(t.hold, store.MachineHold(m.Name))
	}
	next := c.body[field]
	if len(by) > 0 && next == by[0].Name {
		next = nil
	}
	t.fact(c, "Through", strings.Join(way, ", "), next)
}

// through has the target's version say where a machine is and what it proves itself with.
func (t *InputTarget) through(m store.Machine) {
	t.state = append(t.state, m.Name, m.Registration(), m.Address, m.Gateway, m.Protocol, m.HostKey, m.HostKeys, m.ConnectorFingerprint)
	t.trail = append(t.trail, trail{m.Name, []string{"machine_add", "machine_import", "machine_update", "machine_host_key", "machine_connector"}})
}

// machinesTo are the machines on the way to whatever is reached through the one called name.
func (s *Server) machinesTo(name string) (out []store.Machine) {
	for name != "" && len(out) < 8 {
		m, ok := s.Auth.Store.Machine(name)
		if !ok {
			return out
		}
		out, name = append(out, m), m.Gateway
	}
	return out
}

// channelTarget is a notification channel, or the saved one a test's form is of.
func (s *Server) channelTarget(c inputCall) *InputTarget {
	id := c.path["id"]
	if id == "" {
		if id, _ = c.body["id"].(string); id == "" {
			return nil // a form of a channel that is not saved: its body says where it sends
		}
	}
	x, ok := s.Auth.Store.Channel(id)
	t := &InputTarget{Kind: "channel", Name: cmp.Or(x.Name, id), Gone: !ok}
	if t.Gone {
		return t
	}
	t.Type = x.Type
	for _, f := range channels.Providers[x.Type] { // by the names the API gives its fields, which the console has words for
		if f.Secret {
			continue
		}
		next := in(c.body, "settings."+f.Name)
		if next == nil { // a change gives every setting: one it leaves out is as when nobody set it
			next = f.Default
		}
		t.named(c, f.Name, cmp.Or(x.Settings[f.Name], f.Default), next)
		t.Facts[len(t.Facts)-1].goes = f.Kind == "url"
	}
	t.ChangedBy, t.ChangedAt = x.By, x.Updated
	t.state = []any{x.ID, x.Created, x.Version}
	t.keep(c, store.ChannelHold(x.ID), "if_version", x.Version)
	t.trail = []trail{{x.ID, []string{"channel_add", "channel_change"}}}
	return t
}

// settingsTarget is a section of the settings, or all of them, with the settings that say where Beacon sends what
// the settings' secrets are for.
func (s *Server) settingsTarget(c inputCall) *InputTarget {
	section := c.path["section"]
	if strings.HasPrefix(c.route.Path, prefix+"settings/alerting/") {
		section = "alerting"
	}
	t := &InputTarget{Kind: "settings", Name: section}
	if _, known := SettingsSections[section]; s.Settings == nil || section != "" && !known {
		t.Gone = true
		return t
	}
	view := s.Settings.View()
	all, err := toMap(view.Settings)
	if err != nil {
		t.Gone = true
		return t
	}
	whole := c.route.Path == prefix+"settings" && c.body["settings"] != nil // it replaces every setting
	for _, x := range []struct{ section, label, path string }{
		{"ssh", i18n.T(c.lang, "Endpoint"), "ssh.recordings_s3.endpoint"},
		{"storage", i18n.T(c.lang, "Address"), "victoriametrics.url"},
		{"email", i18n.T(c.lang, "Mail server"), "email.host"},
		{"email", i18n.T(c.lang, "Port"), "email.port"},
		{"alerting", "Pushover", "pushover.api"},
		{"alerting", i18n.T(c.lang, "Feishu"), "feishu.domain"},
	} {
		if section != "" && x.section != section {
			continue
		}
		now, _ := shownValue(in(all, x.path))
		next := in(c.body, "settings."+x.path)
		if next == nil && whole {
			next = ""
		}
		t.named(c, x.label, now, next)
		t.Facts[len(t.Facts)-1].goes = section != "" && section != "alerting" && x.path != "email.port"
	}
	t.rules(c, all)
	t.state = []any{view.Version}
	t.pin = map[string]any{"if_version": view.Version}
	t.trail = []trail{{"system", []string{"settings.update"}}}
	return t
}

// rules says where the self-healing rules call whose secrets the body gives.
func (t *InputTarget) rules(c inputCall, all map[string]any) {
	where := func(list any, rule string) any {
		for _, x := range sequence(list) {
			if a, _ := x.(map[string]any); a != nil && (in(a, "id") == rule || in(a, "name") == rule) {
				if in(a, "kind") == "github" {
					return cmp.Or(fmt.Sprint(cmp.Or(in(a, "api"), any(""))), "https://api.github.com")
				}
				return in(a, "url")
			}
		}
		return nil
	}
	given, _ := in(c.body, "secrets.agent_secrets").(map[string]any)
	for _, rule := range slices.Sorted(maps.Keys(given)) {
		now, _ := shownValue(where(all["agents"], rule))
		t.named(c, rule, now, where(in(c.body, "settings.agents"), rule))
		t.Facts[len(t.Facts)-1].goes = true
	}
}

func (s *Server) monitorTarget(c inputCall) *InputTarget {
	t := &InputTarget{Kind: "monitor", Name: c.path["id"]}
	if s.Config == nil {
		t.Gone = true
		return t
	}
	st := s.Config.State()
	m, ok := st.Monitor(t.Name)
	if t.Gone = !ok; t.Gone {
		return t
	}
	now, _ := toMap(m)
	t.Name = cmp.Or(m.Name, m.ID)
	t.Type = m.Type
	t.fact(c, "Address", m.Target, in(c.body, "target"))
	t.state = []any{now}
	about := func(ch store.ConfigChange) bool {
		return slices.ContainsFunc(ch.Items, func(i store.ConfigItem) bool { return i.Kind == configdb.KindMonitor && i.Key == m.ID })
	}
	if last := s.Auth.Store.ConfigChanges(0, 1, about); len(last) > 0 {
		t.ChangedBy, t.ChangedAt = last[0].Actor, last[0].Time
	}
	t.pin = map[string]any{"if_version": st.Version}
	t.trail = []trail{{configdb.KindMonitor + " " + m.ID, []string{"config_put", "config_revert", "config_import"}}}
	return t
}

func (s *Server) agentTarget(c inputCall) *InputTarget {
	t := &InputTarget{Kind: "agent", Name: c.path["name"]}
	a, ok := s.Auth.Store.Agent(t.Name)
	if t.Gone = !ok; t.Gone {
		return t
	}
	t.fact(c, "Owner", a.Owner, nil)
	callback := ""
	if x, ok := s.Auth.Store.AgentCallback(a.Name); ok {
		callback = x.URL
	}
	var next any
	if strings.HasSuffix(c.route.Path, "/callback") {
		next = c.body["url"]
	}
	t.fact(c, "Callback address", callback, next)
	t.ChangedAt = a.Created
	t.state = []any{a.Created, a.Version, callback}
	t.pin = map[string]any{"if_version": a.Version}
	t.trail = []trail{{a.Name, []string{"agent_create", "agent_update", "agent_enable", "agent_disable", "agent_callback_set", "agent_callback_remove"}}}
	return t
}

// itemTarget is an item of the vault: where it is kept, who reads its secrets there, and where they are used.
func (s *Server) itemTarget(c inputCall) *InputTarget {
	t := &InputTarget{Kind: "item", Name: c.path["id"]}
	if s.Vault == nil {
		t.Gone = true
		return t
	}
	id := t.Name
	at, err := s.Vault.PlaceOf(c.to, id)
	if t.Gone = err != nil; t.Gone {
		return t
	}
	t.Name = at.Name
	next := at
	t.expects = []vault.Kept{at}
	if ids := textsOf(c.body["collection_ids"]); len(ids) > 0 {
		if next, err = s.Vault.PlaceIn(c.to, c.owner, ids); err != nil {
			t.Gone = true
			return t
		}
		t.expects = append(t.expects, next)
	}
	t.kept(c, at, next)
	uses := in(c.body, "api.endpoint")
	if uses == nil {
		uses = urisOf(in(c.body, "login.uris"))
	}
	t.fact(c, "Address", strings.Join(at.Addresses, ", "), uses)
	t.ChangedBy, t.ChangedAt = at.UpdatedBy, at.Updated
	t.state = []any{id, at, next}
	t.pin = map[string]any{"revision": at.Revision}
	t.trail = []trail{{id, []string{"vault.item.create", "vault.item.update", "vault.item.clone", "vault.item.restore"}}}
	return t
}

// vaultTarget is where a new item of the vault is kept, and who reads its secrets there.
func (s *Server) vaultTarget(c inputCall) *InputTarget {
	t := &InputTarget{Kind: "vault"}
	if s.Vault == nil {
		t.Gone = true
		return t
	}
	ids := textsOf(c.body["collection_ids"])
	at, err := s.Vault.PlaceIn(c.to, c.owner, ids)
	if t.Gone = err != nil; t.Gone {
		return t
	}
	t.Name = cmp.Or(strings.Join(at.Collections, ", "), i18n.T(c.lang, "Personal vault"))
	t.expects = []vault.Kept{at}
	t.kept(c, at, at)
	t.state = []any{ids, at}
	for _, id := range ids {
		t.trail = append(t.trail, trail{id, []string{"vault.collection.create", "vault.collection.update"}})
	}
	return t
}

// kept says in which vault an item is, and who reads its secrets there: now, and after the call.
func (t *InputTarget) kept(c inputCall, now, next vault.Kept) {
	where := func(p vault.Kept) string {
		if p.Owner != "" {
			return i18n.T(c.lang, "Personal vault of %s", p.Owner)
		}
		return strings.Join(p.Collections, ", ")
	}
	then := where(next)
	for _, x := range sequence(c.body["collection_ids"]) { // which a person names, of what is no secret
		if name, blank := shownValue(x); blank && !slices.Contains(textsOf([]any{x}), name) {
			then += ", " + name
		}
	}
	t.fact(c, "Kept in", where(now), then)
	t.fact(c, "Readers", someOf(now.Readers), someOf(next.Readers))
	t.AskerReads = slices.Contains(next.Readers, c.asker)
	if t.place = i18n.T(c.lang, "collection %s", strings.Join(next.Collections, ", ")); next.Owner != "" {
		t.place = i18n.T(c.lang, "the personal vault of %s", next.Owner)
	}
}

// someOf are the first names of a list, and how many more there are.
func someOf(names []string) string {
	const most = 20
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s, +%d", strings.Join(names[:most], ", "), len(names)-most)
}

// textsOf are the texts of a list in a body.
func textsOf(v any) (out []string) {
	for _, x := range sequence(v) {
		if text, ok := x.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// urisOf are the addresses of a login's list of them in a body; nil when it gives none.
func urisOf(v any) any {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	out := []any{}
	for _, x := range list {
		out = append(out, in(x, "uri"))
	}
	return out
}

func latest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// personalOf is the person whose personal vault a call is about, "" when it is about nobody's. What a call to the
// vault is about is theirs unless it says otherwise.
func (s *Server) personalOf(c inputCall) string {
	rest, ok := strings.CutPrefix(c.route.Path, prefix+"vault")
	switch {
	case !ok || s.Vault == nil || strings.HasPrefix(rest, "/collections"):
		return ""
	case strings.HasPrefix(rest, "/items/{id}"):
		return s.Vault.OwnerOf(c.path["id"])
	case c.route.Name() == "POST "+prefix+"vault/items" && len(textsOf(c.body["collection_ids"])) > 0:
		return ""
	}
	return c.owner
}
