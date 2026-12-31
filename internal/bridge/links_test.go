package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/router"
	"github.com/openlinkos/beacon/internal/store"
)

// linked is a firing group whose alerts name a runbook and a dashboard of their own, from sender ("" for the
// rule engine).
func linked(sender string) alertmanager.Webhook {
	w := hook("firing", "critical", "f1")
	w.CommonAnnotations["runbook"] = "https://runbooks.example.net/fix-it-now"
	w.CommonAnnotations["dashboard"] = "https://dash.example.net/d/x"
	if sender != "" {
		w.GroupKey = `{}:{alertname="ServiceDown",sender="` + sender + `",service="git-example-com"}`
		w.GroupLabels[router.SenderLabel] = sender
		w.CommonLabels[router.SenderLabel] = sender
	}
	for i := range w.Alerts {
		w.Alerts[i].Labels = w.CommonLabels
		w.Alerts[i].Annotations = w.CommonAnnotations
	}
	return w
}

// TestAnAlertLinksToItsOwnPageAlone: the runbook and the dashboard an alert names, the rule engine's or another
// sender's, stay annotations it has, and make no link: not on the card, in a chat, in the API's view, in the evidence,
// in a callback's payload or on a job's standard input.
func TestAnAlertLinksToItsOwnPageAlone(t *testing.T) {
	ctx := context.Background()
	for _, sender := range []string{"", "flux"} {
		e := newEnv(t)
		withPages(t, e)
		w := linked(sender)
		if err := e.b.HandleWebhook(ctx, w); err != nil {
			t.Fatal(err)
		}
		g, ok := e.st.Group(GroupID(w.GroupKey))
		if !ok {
			t.Fatalf("%q: no group", sender)
		}
		for _, kept := range []map[string]string{g.Annotations, g.Alerts[0].Annotations} {
			if kept["runbook"] != w.CommonAnnotations["runbook"] || kept["dashboard"] != w.CommonAnnotations["dashboard"] {
				t.Errorf("%q: the annotations it has: %v", sender, kept)
			}
		}
		asJSON := func(v any) string {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
		page := "https://beacon.example.com/"
		for where, text := range map[string]string{
			"card":     cardText(e.b.card(ctx, &g)),
			"chat":     e.b.plainFiring(&g),
			"view":     asJSON(e.b.view("", &g)),
			"evidence": asJSON(e.b.evidence(ctx, "", &g, e.b.window(&g, defaultBefore), nil, nil)),
			"payload":  string(e.b.hookBody(&g, config.Agent{Name: "claude-oncall", Kind: "webhook"}, store.AgentCall{Event: "firing"})),
			"job":      e.b.jobInput(&g, store.AgentCall{Event: "firing"}),
		} {
			if low := strings.ToLower(text); strings.Contains(low, "runbook") || strings.Contains(low, "dashboard") || strings.Contains(low, "example.net") {
				t.Errorf("%q: %s: %s", sender, where, text)
			}
			if !strings.Contains(text, page) {
				t.Errorf("%q: %s has no link to the alert: %s", sender, where, text)
			}
		}
	}
}
