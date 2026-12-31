package bridge

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/alertmanager"
	"github.com/openlinkos/beacon/internal/feishu"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/web/link"
)

// withPages gives the env a public URL and a signer, as a deployment with pages has.
func withPages(t *testing.T, e *env) *link.Signer {
	t.Helper()
	s, err := link.NewSigner(bytes.Repeat([]byte{3}, link.KeySize), 30*24*time.Hour, func() time.Time { return e.now })
	if err != nil {
		t.Fatal(err)
	}
	e.b.d.Config.PublicURL = "https://beacon.example.com"
	e.b.d.Pages = &link.Pages{Signer: s, PublicURL: e.b.d.Config.PublicURL}
	return s
}

func verifies(t *testing.T, s *link.Signer, u, path string) {
	t.Helper()
	p, err := url.Parse(u)
	if err != nil || p.Host != "beacon.example.com" || p.Path != path {
		t.Fatalf("link %q: %v", u, err)
	}
	if _, ok := s.Verify(http.MethodGet, p.Path, p.Query().Get(link.Param)); !ok {
		t.Errorf("link %q does not verify", u)
	}
}

func TestPageLinks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if e.b.AlertPage("abc") != "" {
		t.Error("links without a public URL")
	}
	s := withPages(t, e)
	w := hook("firing", "critical", "f1")
	w.CommonLabels["host"] = "edge-1"
	if err := e.b.HandleWebhook(ctx, w); err != nil {
		t.Fatal(err)
	}
	id := GroupID(w.GroupKey)
	verifies(t, s, e.b.AlertPage(id), link.AlertPath(id))
	verifies(t, s, e.b.SessionPage("20261030-015900-abcdef-1"), link.SessionPath("20261030-015900-abcdef-1"))

	// sessions of the agent run the alert started, a shell with two commands and one exec; and one on its
	// machine for something else
	zero := 0
	for _, r := range []store.SessionRecord{
		{ID: "20261030-015900-abcdef-1", Agent: "claude-code", Via: "ssh", Machine: "edge-1", Kind: "shell", Run: id + "/d-1", Started: e.now.Add(-time.Minute),
			Ended: e.now.Add(-30 * time.Second), Exit: &zero, Commands: 2, Recording: "2026/10/30/20261030-015900-abcdef-1"},
		{ID: "20261030-015930-abcdef-1", Agent: "claude-code", Via: "mcp", Machine: "edge-1", Kind: "exec", Run: id + "/d-1", Command: "systemctl status relay",
			Started: e.now.Add(-30 * time.Second), Ended: e.now.Add(-29 * time.Second), Exit: &zero},
		{ID: "20261030-015940-abcdef-1", Agent: "codex", Via: "mcp", Machine: "edge-1", Kind: "exec", Command: "uptime", Started: e.now, Ended: e.now, Exit: &zero},
	} {
		if err := e.st.PutSession(r); err != nil {
			t.Fatal(err)
		}
	}
	g, _ := e.st.Group(id)
	c := cardText(e.b.card(ctx, &g))
	incident := link.IncidentPath(id, g.Episode)
	if !strings.Contains(c, `"default_url":"https://beacon.example.com`+incident+`?s=`) || !strings.Contains(c, `"content":"View details"`) {
		t.Errorf("the card lacks the button to the alert's page: %s", c)
	}

	// the API and MCP answers carry the links too
	view, err := e.b.Group(id)
	if err != nil || view.Page == "" {
		t.Fatalf("group view: %+v %v", view, err)
	}
	verifies(t, s, view.Page, incident)
	ev, err := e.b.Evidence(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	verifies(t, s, ev.Links.Page, incident)
	if len(ev.Done.Sessions) != 2 {
		t.Fatalf("sessions: %+v", ev.Done.Sessions)
	}
	for _, v := range ev.Done.Sessions {
		verifies(t, s, v.Page, link.SessionPath(v.ID))
	}
	if ev.Done.Sessions[0].Commands != 2 {
		t.Errorf("the shell's commands are not counted: %+v", ev.Done.Sessions[0])
	}
}

// TestResolvedCardLink: the card of an alert that ended opens the alert's page without a sign-in, as it did while the
// alert fired: the link lasts as long, and is signed when the card is drawn, which nothing but a change of the alert
// has done.
func TestResolvedCardLink(t *testing.T) {
	e := newEnv(t)
	s := withPages(t, e)
	s.SetTTL(48 * time.Hour)
	app := &recoveryApp{fakeFeishu: e.fs}
	e.b.d.Feishu, e.b.d.Pushover = app, nil
	fire, end := hook("firing", "critical", "f1"), hook("resolved", "critical", "f1")
	id := GroupID(fire.GroupKey)
	send := func(w alertmanager.Webhook) {
		t.Helper()
		if err := e.b.HandleWebhook(t.Context(), w); err != nil {
			t.Fatal(err)
		}
	}
	send(fire)
	e.now = e.now.Add(3 * time.Hour)
	send(end)
	g, _ := e.st.Group(id)
	if len(app.cards) != 1 || g.Firing() {
		t.Fatalf("%d cards drawn of the alert that ended, which is %s", len(app.cards), g.Status)
	}
	path, drawn := link.IncidentPath(id, g.Episode), e.now
	u := openAlert(t, app.cards[0])
	verifies(t, s, u, path)
	p, _ := url.Parse(u)
	if until, _ := s.Verify(http.MethodGet, path, p.Query().Get(link.Param)); !until.Equal(drawn.Add(48 * time.Hour).Truncate(time.Second)) {
		t.Errorf("the link lasts until %s, drawn at %s", until, drawn)
	}

	// told of the same end again, and hours later, the card stays as it is, with its link
	for range 3 {
		e.now = e.now.Add(patchEvery + time.Minute)
		send(end)
		e.b.Tick(t.Context())
	}
	if len(app.cards) != 1 {
		t.Errorf("the card was drawn %d times for one end", len(app.cards))
	}
	e.now = drawn.Add(48*time.Hour + time.Second)
	if _, ok := s.Verify(http.MethodGet, path, p.Query().Get(link.Param)); ok {
		t.Error("the link works after its time")
	}

	// the group bot's message opens the same page; a notification channel's link asks for a sign-in, whatever it tells
	text := e.b.plainResolved(&g)
	verifies(t, s, text[strings.LastIndex(text, "\n")+1:], path)
	signIn := "https://beacon.example.com" + link.SignInPath(path)
	if got := e.b.transitionOf(&g).URL; got != signIn {
		t.Errorf("a notification channel's link: %q", got)
	}

	// where no link can be signed, both lead to the console; without a public address there is none
	e.b.d.Pages = nil
	if got, text := openAlert(t, e.b.card(t.Context(), &g)), e.b.plainResolved(&g); got != signIn || !strings.HasSuffix(text, "\n"+signIn) {
		t.Errorf("without signed links: %q, %q", got, text)
	}
	e.b.d.Pages, e.b.d.Config.PublicURL = &link.Pages{Signer: s}, ""
	if c := cardText(e.b.card(t.Context(), &g)); strings.Contains(c, "View details") {
		t.Errorf("a link without a public address: %s", c)
	}
}

// openAlert is the address of a card's button to the alert's page.
func openAlert(t *testing.T, c feishu.Card) string {
	t.Helper()
	for _, x := range c["body"].(map[string]any)["elements"].([]any) {
		columns, _ := x.(map[string]any)["columns"].([]any)
		for _, col := range columns {
			b := col.(map[string]any)["elements"].([]any)[0].(map[string]any)
			if text, _ := b["text"].(map[string]any); text["content"] == "View details" {
				return b["behaviors"].([]any)[0].(map[string]any)["default_url"].(string)
			}
		}
	}
	t.Fatalf("no button to the alert's page: %s", cardText(c))
	return ""
}
