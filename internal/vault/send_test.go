package vault

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// TestEditSend: a Send's settings change after it is made, without its content: deletion date, expiry,
// password set, changed and removed, the most views, the sender hidden and disabled, at its revision and
// by its owner only. Its link key, which the browser that made it wrapped, is kept as given, listed to
// its owner while the vault is unlocked, and never in the audit log.
func TestEditSend(t *testing.T) {
	e := newEnv(t)
	b64 := base64.RawURLEncoding.EncodeToString
	ct, iv := make([]byte, 40), make([]byte, 12)
	const wrapped = "v1.Zm9yLXRoaXMtYnJvd3Nlcg.c2VhbGVkLWJ5LXRoZS1icm93c2VyLWtleS1vbmx5"
	snd, err := e.v.CreateSend(e.ctx, e.bob, "console", SendInput{Name: s("door"), Ciphertext: s(b64(ct)), IV: s(b64(iv)),
		LinkKey: s(wrapped), DeletionAt: timep(e.clock().Add(48 * time.Hour))})
	if err != nil {
		t.Fatal(err)
	}
	if snd.LinkKey != "" {
		t.Error("making a Send answers its link key")
	}
	list, err := e.v.Sends(e.bob)
	if err != nil || len(list) != 1 || list[0].LinkKey != wrapped {
		t.Fatalf("the owner's list: %+v %v", list, err)
	}

	edit := func(in SendInput) (Send, error) {
		t.Helper()
		cur, _ := e.v.Sends(e.bob)
		in.Revision = cur[0].Revision
		return e.v.UpdateSend(e.ctx, e.bob, "console", snd.ID, in)
	}
	deletion, expiry := e.clock().Add(10*24*time.Hour), e.clock().Add(5*24*time.Hour)
	got, err := edit(SendInput{DeletionAt: &deletion, ExpiresAt: &expiry, Password: s("open sesame"), MaxViews: intp(3), HideSender: b(true)})
	if err != nil || !got.DeletionAt.Equal(deletion) || !got.ExpiresAt.Equal(expiry) || !got.HasPassword || got.MaxViews != 3 || !got.HideSender {
		t.Fatalf("edit: %+v %v", got, err)
	}
	opened, err := e.v.AccessSend(e.ctx, snd.ID, "open sesame", "192.0.2.1")
	if err != nil || opened.Ciphertext != b64(ct) || opened.IV != b64(iv) || opened.Sender != "" || *opened.ViewsLeft != 2 {
		t.Fatalf("the content stays and the settings hold: %+v %v", opened, err)
	}
	if _, err := edit(SendInput{Password: s("new door")}); err != nil {
		t.Fatal(err)
	}
	_, err = e.v.AccessSend(e.ctx, snd.ID, "open sesame", "192.0.2.1")
	want(t, err, ErrSendWrongPassword, "the old password after a change")
	if got, err := edit(SendInput{Password: s(""), Disabled: b(true)}); err != nil || got.HasPassword || !got.Disabled || got.Available {
		t.Fatalf("password removed, disabled: %+v %v", got, err)
	}
	_, err = e.v.AccessSend(e.ctx, snd.ID, "", "192.0.2.1")
	want(t, err, ErrSendGone, "a disabled Send")
	if got, err := edit(SendInput{Disabled: b(false), MaxViews: intp(0)}); err != nil || !got.Available || got.MaxViews != 0 {
		t.Fatalf("enabled again: %+v %v", got, err)
	}
	if _, err := e.v.AccessSend(e.ctx, snd.ID, "", "192.0.2.1"); err != nil {
		t.Fatalf("no password: %v", err)
	}

	// what an edit may not do
	_, err = edit(SendInput{DeletionAt: timep(e.clock().Add(40 * 24 * time.Hour))})
	want(t, err, ErrInput, "a deletion date beyond 31 days")
	_, err = edit(SendInput{ExpiresAt: timep(e.clock().Add(20 * 24 * time.Hour))})
	want(t, err, ErrInput, "an expiry after the deletion date")
	_, err = edit(SendInput{LinkKey: s("v1.has spaces")})
	want(t, err, ErrInput, "a link key that is not base64url")
	_, err = edit(SendInput{LinkKey: s(strings.Repeat("a", 257))})
	want(t, err, ErrInput, "a link key too long")
	_, err = e.v.UpdateSend(e.ctx, e.bob, "console", snd.ID, SendInput{Revision: 1, MaxViews: intp(5)})
	want(t, err, ErrConflict, "a stale revision")
	_, err = e.v.UpdateSend(e.ctx, e.alice, "console", snd.ID, SendInput{Revision: 1, MaxViews: intp(5)})
	want(t, err, ErrNotFound, "another person's Send")
	_, err = e.v.UpdateSend(e.ctx, e.agent, "mcp", snd.ID, SendInput{Revision: 1, MaxViews: intp(5)})
	want(t, err, ErrDenied, "an agent")

	// The link key stays through the edits, is listed only while the vault is unlocked, and is in no audit record.
	e.db.LockVault(e.bob)
	if list, _ := e.v.Sends(e.bob); len(list) != 1 || list[0].LinkKey != "" {
		t.Fatalf("a locked vault lists no link key: %+v", list)
	}
	key, err := e.db.UnlockVault(e.bob, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	bob := e.bob.WithVaultKey(key)
	list, _ = e.v.Sends(bob)
	if len(list) != 1 || list[0].LinkKey != wrapped {
		t.Fatalf("unlocked again: %+v", list)
	}
	for _, a := range e.db.AuditLog(200) {
		if strings.Contains(a.Detail, "c2VhbGVk") {
			t.Fatalf("the link key is in the audit log: %+v", a)
		}
	}
	if got, err := e.v.UpdateSend(e.ctx, bob, "console", snd.ID, SendInput{Revision: list[0].Revision, LinkKey: s("")}); err != nil || got.LinkKey != "" {
		t.Fatalf("remove the link key: %+v %v", got, err)
	}
	if list, _ := e.v.Sends(bob); list[0].LinkKey != "" {
		t.Fatal("the link key was not removed")
	}
}
