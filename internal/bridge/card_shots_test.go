package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// TestCardShots writes the Feishu card of each state an alert goes through, as JSON, into the folder
// BEACON_CARD_SHOTS names; scripts/card-shots.mjs draws them as a phone shows them. It is how a change to the
// card is looked at before it is released. BEACON_CARD_LANG chooses the language (zh by default) and
// BEACON_CARD_NOTE the text of the long note. Skipped without the folder.
func TestCardShots(t *testing.T) {
	dir := os.Getenv("BEACON_CARD_SHOTS")
	if dir == "" {
		t.Skip("BEACON_CARD_SHOTS names no folder")
	}
	e, id := displayed(t, "Ops Bot")
	// As an installation is unless someone sets them: no runbook and no dashboard, so that the pictures show what
	// people get.
	e.b.d.Config.Links.Runbook, e.b.d.Config.Links.GrafanaService = "", ""
	if e.b.lang = i18n.Lang(os.Getenv("BEACON_CARD_LANG")); e.b.lang == "" {
		e.b.lang = i18n.ZH
	}
	withPages(t, e) // or the card has no button to the alert's page
	fired, _ := e.st.Group(id)
	at := e.now
	long := os.Getenv("BEACON_CARD_NOTE")
	if long == "" {
		long = "Fixed, and the alert resolved at 00:03. " + strings.Repeat("The timer on edge-1 was stopped by hand and is running again. ", 5)
	}
	note := store.Note{By: "alice / ops-bot", Via: "mcp", At: at.Add(3 * time.Minute), Text: long}
	ack := &store.Ack{By: "alice / ops-bot", Via: "mcp", At: at, Kind: "agent", Severity: "critical", Note: "restarting it"}
	owner := map[string]string{"alertname": "OwnerRoleGiven", "service": "beacon"}
	summary := map[string]string{"summary": "alice / ops-bot was given the owner role"}
	given := store.Group{ID: "own", Status: "firing", Severity: "warning", StartsAt: at, Channel: "app", Labels: owner, Common: owner, Annotations: summary,
		Alerts: []store.Alert{{Fingerprint: "o1", Status: "firing", Annotations: summary,
			Labels: map[string]string{"alertname": "OwnerRoleGiven", "service": "beacon", "kind": "agent", "name": "alice / ops-bot", "by": "cli:root"}}}}
	for i, x := range []struct {
		name string
		g    store.Group
		is   func(g *store.Group)
	}{
		{"firing", fired, func(*store.Group) {}},
		{"firing-note", fired, func(g *store.Group) { g.Notes = []store.Note{note} }},
		{"acknowledged", fired, func(g *store.Group) { g.Ack = ack }},
		{"silenced-note", fired, func(g *store.Group) {
			g.Ack, g.Notes = ack, []store.Note{note}
			g.Silence = &store.Silence{ID: "s1", By: "Alice", Kind: "person", Until: at.Add(4 * time.Hour)}
		}},
		{"silenced-until-resolved", fired, func(g *store.Group) {
			g.Ack = &store.Ack{By: "Alice", Via: "feishu", At: at, Kind: "person", Severity: "critical", Silence: "s1"}
			g.Silence = &store.Silence{ID: "s1", By: "Alice", Kind: "person", Until: at.Add(UntilResolved), UntilResolved: true}
		}},
		{"healing", fired, func(g *store.Group) {
			g.Agents = []store.AgentCall{
				{Hook: "r1", HookName: "Restart git", Kind: store.KindJob, JobName: "restart-git", Event: "firing", Status: "ok", Machines: []string{"web-1"}},
				{Hook: "r2", HookName: "Free disk", Kind: store.KindJob, JobName: "clean", Event: "firing", Status: "failed", Machines: []string{"web-1"}, Error: "exit 1"}}
		}},
		{"resolved-note", fired, func(g *store.Group) {
			g.Status, g.ResolvedAt, g.Ack, g.Notes = "resolved", at.Add(4*time.Minute), ack, []store.Note{note}
		}},
		{"owner-given", given, func(*store.Group) {}},
		{"owner-given-note", given, func(g *store.Group) { g.Notes = []store.Note{{By: "alice", Via: "console", At: at, Text: "Meant."}} }},
	} {
		g := x.g
		x.is(&g)
		raw, err := json.MarshalIndent(e.b.card(context.Background(), &g), "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d-%s.json", i+1, x.name)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
