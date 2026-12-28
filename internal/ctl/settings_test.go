package ctl

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/config"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/testutil/quick"
)

// TestRecipientsOverTheSocket: the host's root says who the recipients are before the chat they are in is there, so
// that a script which may not choose them can set the chat up after. It is told what does nothing yet, and each
// change is recorded and told of.
func TestRecipientsOverTheSocket(t *testing.T) {
	t.Parallel()
	st, _ := quick.Store(t)
	mgr, err := config.OpenManager(st, bytes.Repeat([]byte{0x5a}, 32), config.Seed{})
	if err != nil {
		t.Fatal(err)
	}
	var told []int64
	c := dialTest(t, SettingsHandler(mgr, func(_ context.Context, who bridge.Actor, version int64) {
		if who.Via != "cli" || !strings.HasPrefix(who.Name, "cli:") {
			t.Errorf("told that %+v changed the settings", who)
		}
		told = append(told, version)
	}))
	ctx := t.Context()
	id := func(s string) *string { return &s }

	out, err := c.SetRecipient(ctx, "Alice", Recipient{OpenID: id("ou_alice"), TelegramID: id("1001")})
	if err != nil || !slices.Equal(out.Recipients, []config.OnCaller{{Name: "Alice", OpenID: "ou_alice", TelegramID: "1001"}}) {
		t.Fatalf("the first recipient: %+v %v", out, err)
	}
	if len(out.Chatless) != 2 || !strings.Contains(out.Chatless[0], "waits for the Feishu app") || !strings.Contains(out.Chatless[1], "waits for a Telegram channel") {
		t.Errorf("what does nothing yet: %q", out.Chatless)
	}
	entries := func() (n int) {
		for _, e := range st.AuditLog(100) {
			if e.Via == "cli" && strings.HasPrefix(e.Actor, "cli:") && strings.Contains(e.Detail, "recipient Alice") {
				n++
			}
		}
		return n
	}
	if entries() != 1 || len(told) != 1 {
		t.Errorf("recorded %d times, told %d times", entries(), len(told))
	}
	if _, err := c.SetRecipient(ctx, "Alice", Recipient{OpenID: id("ou_alice")}); err != nil || entries() != 1 || len(told) != 1 {
		t.Errorf("a script run again: %v, recorded %d times, told %d times", err, entries(), len(told))
	}

	// a script with a token sets the Feishu app up, and may not say who presses its buttons
	script := func(in config.SettingsInput) error {
		in.SavedBy(store.Principal{Token: "script", Scopes: []string{"accounts:write", "config:write"}}, store.Cause{})
		_, _, err := mgr.Update(ctx, "script", "api", in)
		return err
	}
	theirs := mgr.View().Settings
	theirs.Feishu.OnCall = []config.OnCaller{{Name: "Mallory", OpenID: "ou_mallory"}}
	if err := script(config.SettingsInput{Settings: &theirs, ChatsLater: true}); !errors.Is(err, config.ErrRecipients) || !strings.Contains(err.Error(), "beacon config recipients") {
		t.Fatalf("a token's recipients: %v", err)
	}
	app := mgr.View().Settings
	app.Feishu.ChatID = "oc_1"
	if err := script(config.SettingsInput{Settings: &app, Secrets: &config.SecretUpdates{FeishuAppID: id("cli_1"), FeishuAppSecret: id("secret")}}); err != nil {
		t.Fatalf("the Feishu app, by a token, for the recipient there is: %v", err)
	}
	if out, err := c.Recipients(ctx); err != nil || len(out.Recipients) != 1 || len(out.Chatless) != 1 || !strings.Contains(out.Chatless[0], "Telegram") {
		t.Errorf("once the app is there: %+v %v", out, err)
	}

	// changing, removing, and what is refused
	if out, err = c.SetRecipient(ctx, "Alice", Recipient{TelegramID: id("")}); err != nil || out.Recipients[0] != (config.OnCaller{Name: "Alice", OpenID: "ou_alice"}) || len(out.Chatless) != 0 {
		t.Errorf("without a Telegram ID: %+v %v", out, err)
	}
	if _, err := c.SetRecipient(ctx, "Bob", Recipient{OpenID: id("bob")}); err == nil || !strings.Contains(err.Error(), "not an open_id") {
		t.Errorf("an ID that is none: %v", err)
	}
	if out, err = c.SetRecipient(ctx, "Bob", Recipient{OpenID: id("ou_bob")}); err != nil || len(out.Recipients) != 2 {
		t.Errorf("another recipient: %+v %v", out, err)
	}
	if out, err = c.RemoveRecipient(ctx, "Alice"); err != nil || len(out.Recipients) != 1 || out.Recipients[0].Name != "Bob" {
		t.Errorf("remove: %+v %v", out, err)
	}
	if _, err := c.RemoveRecipient(ctx, "Alice"); err == nil || !strings.Contains(err.Error(), "no such recipient") {
		t.Errorf("removed twice: %v", err)
	}
	if _, err := c.RemoveRecipient(ctx, "Bob"); err == nil || !strings.Contains(err.Error(), "at least one person") {
		t.Errorf("the last one of the Feishu app: %v", err)
	}
	if cfg, _ := mgr.Current(); len(cfg.Feishu.OnCall) != 1 || cfg.Feishu.ChatID != "oc_1" {
		t.Errorf("the settings in force: %+v", cfg.Feishu)
	}
}
