package web

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/api"
	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/web/link"
)

func TestSessionDetailsRespectTheCallersScope(t *testing.T) {
	e := newEnv(t, i18n.EN)
	apiServer := api.Server{Auth: e.srv.Auth, Bridge: e.b, SSH: e.srv.SSH}
	apiServer.Register(e.mux)
	rec, ok := e.st.Session(sessionID)
	if !ok {
		t.Fatal("fixture session is missing")
	}
	const fixture = "fixture command marker"
	rec.Command = fixture
	if err := e.st.PutSession(rec); err != nil {
		t.Fatal(err)
	}
	metadata := e.token("metadata", "status:read")
	detail := e.token("session-detail", "status:read", "sessions:read")
	for _, path := range []string{"/api/v1/sessions", "/api/v1/alerts/" + e.id} {
		code, payload, _ := e.get(path, metadata)
		if code != http.StatusOK || !strings.Contains(payload, sessionID) || strings.Contains(payload, fixture) || strings.Contains(payload, link.SessionPath(sessionID)+"?s=") {
			t.Errorf("%s did not keep command text and signed playback within the session scope: %d", path, code)
		}
		code, payload, _ = e.get(path, detail)
		if code != http.StatusOK || !strings.Contains(payload, fixture) || !strings.Contains(payload, link.SignInPath(link.SessionPath(sessionID))) || strings.Contains(payload, link.SessionPath(sessionID)+"?s=") {
			t.Errorf("%s did not retain session text and playback for an authorized credential: %d", path, code)
		}
	}
}

func TestOwnerRevokesOutstandingSessionLinks(t *testing.T) {
	e := newEnv(t, i18n.EN)
	legacy := e.signer
	var err error
	e.signer, err = link.NewRevocableSigner(bytes.Repeat([]byte{1}, link.KeySize), time.Hour,
		func() time.Time { return e.now }, e.st.PageLinkGeneration)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.Pages.Signer = e.signer
	e.owner()
	owner := bridge.Actor{Name: "alice", Via: "console", Key: "user:alice"}
	path := link.SessionPath(sessionID)
	if _, err := e.b.CreateShareLink(context.Background(), bridge.Actor{Name: "reader", Via: "api", Key: "token:reader"}, "session", sessionID); err == nil {
		t.Fatal("a token without share links' scope issued a link")
	}
	issue := func() string {
		t.Helper()
		shared, err := e.b.CreateShareLink(context.Background(), owner, "session", sessionID)
		if err != nil || !strings.HasPrefix(shared.URL, publicURL+path+"?s=") {
			t.Fatalf("issue share: %v %q", err, shared.URL)
		}
		return strings.TrimPrefix(shared.URL, publicURL)
	}
	shared := issue()
	anon := e.browser()
	a := anon.get(shared)
	recordings := hrefs(a.body, link.RecordingPath(sessionID)+"?s=")
	if a.code != http.StatusOK || len(recordings) == 0 {
		t.Fatalf("anonymous replay or scope: %d", a.code)
	}
	old := "/sessions/" + sessionID
	old += "?" + legacy.Query(old)
	redirect := anon.get(old)
	if redirect.code != http.StatusPermanentRedirect || !strings.Contains(redirect.header.Get("Location"), "?s=") ||
		anon.get(redirect.header.Get("Location")).code != http.StatusOK {
		t.Fatalf("legacy link stopped too early: %d", redirect.code)
	}
	other := e.link(link.AlertPath(e.id))
	if err := e.b.RevokeShareLinks(context.Background(), owner, "session", sessionID); err != nil {
		t.Fatalf("revocation: %v", err)
	}
	for _, removed := range []string{shared, recordings[0], redirect.header.Get("Location")} {
		if a := anon.get(removed); a.code != http.StatusNotFound {
			t.Fatalf("revoked link still opens: %d", a.code)
		}
	}
	if a := anon.get(old); a.code != http.StatusPermanentRedirect || a.header.Get("Location") != path {
		t.Fatalf("old path re-issued a revoked credential: %d", a.code)
	}
	if a := anon.get(other); a.code != http.StatusOK {
		t.Fatalf("revocation affected another resource: %d", a.code)
	}
	if code, _, _ := e.get(link.RecordingPath(sessionID), e.token("replays", "sessions:read")); code != http.StatusOK {
		t.Fatalf("revocation affected authenticated access: %d", code)
	}
	if recreated := issue(); recreated == shared || anon.get(recreated).code != http.StatusOK {
		t.Fatal("a share created after revocation should work with a new URL")
	}
	if !e.bot.told("revoked share links", "session/"+sessionID) || e.bot.told(shared) {
		t.Fatal("the chat should show the revocation without the bearer URL")
	}
}
