package api

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/vault"
)

// auditNamed are the audit log's actions whose target is only an id, with what the id is of. An entry
// says what its target is called (target_name) when whoever reads the log may read that where it is kept.
var auditNamed = map[string]string{
	"ack": "alert", "takeover": "alert", "note": "alert", "add_note": "alert", "silence": "alert", "wake_agent": "alert", "raise_alert": "alert", "end_alert": "alert", "notify_people": "alert", "report_agent_run": "alert", "alert_export": "alert",
	"expire_silence": "silence",
	"job_stop":       "job",
	"access_request": "access", "access_request_grant": "access", "access_request_refuse": "access", "access_request_withdraw": "access",
	"create_page_link": "page", "revoke_page_links": "page",
	"vault.item.read": "item", "vault.item.copy": "item", "vault.item.reveal": "item", "vault.item.fill": "item", "vault.item.totp": "item", "vault.item.use": "item", "vault.item.request": "item", "vault.item.lend": "item", "vault.item.use_result": "item", "vault.item.use_reflected": "item", "vault.item.use_resumed": "item",
	"vault.item.link": "item", "vault.item.unlink": "item", "vault.item.push": "item", "vault.item.push_result": "item",
	"vault.attachment.upload": "item", "vault.attachment.download": "item", "vault.attachment.delete": "item",
	"vault.send.upload": "send", "vault.send.access": "send",
}

// auditNames looks the names up for one reader, each list it needs read once.
type auditNames struct {
	s                              *Server
	ctx                            context.Context
	p                              store.Principal
	alerts, silences, items, sends map[string]string
}

// of is what the target of an entry with this action is called: an alert's title, what a silence matches,
// a job's command or file, what an access request asks for, a vault item's or a Send's name, and the machine of a session whose page was
// shared. Empty: the target says it, it is gone, or p may not know.
func (n *auditNames) of(action, target string) string {
	switch auditNamed[action] {
	case "alert":
		return n.alert(target)
	case "silence":
		if n.silences == nil {
			n.silences = map[string]string{}
			list, _ := n.s.Bridge.Silences(n.ctx)
			for _, x := range list {
				parts := make([]string, 0, len(x.Matchers))
				for _, m := range x.Matchers {
					parts = append(parts, m.Name+"="+m.Value)
				}
				n.silences[x.ID] = strings.Join(parts, ",")
			}
		}
		return n.silences[target]
	case "job":
		j, err := n.s.SSH.Job(n.p, target)
		if err == nil && j.File != nil {
			return j.File.Name
		}
		return j.Command
	case "access":
		r, ok := n.s.Auth.Store.AccessRequest(target)
		if !ok {
			return ""
		}
		return bridge.WantTitle(n.p.Lang, n.s.wantAs(n.p, r), n.s.readsAccess(n.p, r)) // a vault item by its name only then
	case "page":
		if id, ok := strings.CutPrefix(target, "alert/"); ok {
			return n.alert(id)
		}
		return n.s.Bridge.SessionMachine(n.p, strings.TrimPrefix(target, "session/"))
	case "item":
		if n.items == nil {
			n.items = map[string]string{}
			for _, f := range []vault.Filter{{}, {Archived: true}, {Trash: true}} {
				if n.s.Vault == nil {
					break
				}
				list, _ := n.s.Vault.List(n.p, f)
				for _, it := range list {
					n.items[it.ID] = it.Name
				}
			}
		}
		return n.items[target]
	case "send":
		if n.sends == nil {
			n.sends = map[string]string{}
			if n.s.Vault != nil {
				list, _ := n.s.Vault.Sends(n.p)
				for _, x := range list {
					n.sends[x.ID] = x.Name
				}
			}
		}
		return n.sends[target]
	}
	return ""
}

func (n *auditNames) alert(id string) string {
	title, ok := n.alerts[id]
	if !ok {
		title = n.s.Bridge.AlertTitle(n.p.Lang, id)
		n.alerts[id] = title
	}
	return title
}

// auditNames gives the names for p, and has f's text looked for in them too: the targets of the entries f
// selects otherwise are named, and those whose name holds it are added to what f finds.
func (s *Server) auditNames(ctx context.Context, p store.Principal, f *store.AuditFilter) (*auditNames, error) {
	n := &auditNames{s: s, ctx: ctx, p: p, alerts: map[string]string{}}
	if f.Text == "" {
		return n, nil
	}
	all := *f
	all.Text = ""
	targets, err := s.Bridge.AuditTargets(ctx, all, slices.Sorted(maps.Keys(auditNamed)))
	if err != nil {
		return nil, err
	}
	text := strings.ToLower(f.Text)
	for _, e := range targets {
		if len(f.Targets) == 10000 { // about a third of what one SQL statement takes
			break
		}
		if strings.Contains(strings.ToLower(n.of(e.Action, e.Target)), text) {
			f.Targets = append(f.Targets, e.Target)
		}
	}
	return n, nil
}

// fill names the targets of entries.
func (n *auditNames) fill(entries []store.AuditEntry) {
	for i, e := range entries {
		entries[i].TargetName = cmp.Or(callAsked(n.p.Lang, e.Action, e.Detail), n.of(e.Action, e.Target))
	}
}

// callAsked is what the call of a request for a value does, in words, for an entry of the operation log about one: its
// detail begins with the operation. Empty for any other entry, and for an operation that has no words (inputWords).
func callAsked(lang i18n.Lang, action, detail string) string {
	if action != "input_request" && action != "input_fill" && action != "input_decline" {
		return ""
	}
	method, rest, _ := strings.Cut(detail, " ")
	path, _, _ := strings.Cut(rest, " ")
	if w, ok := inputWords[method+" "+strings.TrimRight(path, ":;")]; ok {
		return w.summary(lang)
	}
	return ""
}
