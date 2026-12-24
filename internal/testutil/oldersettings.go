package testutil

import (
	"encoding/json"
	"testing"

	"github.com/openlinkos/beacon/internal/secrets"
	"github.com/openlinkos/beacon/internal/store"
)

// OlderSettings has the stored settings be as a version from before notification channels wrote them: the
// sections it had for its webhook and Slack destinations, escalation as given ("null" for none), and sec
// among the sealed secrets. The settings exist already (config.OpenManager made them), and key is their
// master key. The database's names and their domains are written out here, as they may not change.
func OlderSettings(t testing.TB, st *store.Store, key []byte, escalation string, sec map[string]string) {
	t.Helper()
	const domain, aad = "beacon/system-settings/v1", "beacon/system-settings/secrets/v1"
	aead, err := secrets.DeriveAEAD(key, domain)
	if err != nil {
		t.Fatal(err)
	}
	was, err := st.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	plain, err := secrets.UnsealValue(aead, was.Secrets, aad)
	if err != nil {
		t.Fatal(err)
	}
	cfg, all := map[string]json.RawMessage{}, map[string]any{}
	for raw, into := range map[string]any{string(was.Config): &cfg, string(plain): &all} {
		if err := json.Unmarshal([]byte(raw), into); err != nil {
			t.Fatal(err)
		}
	}
	cfg["notification_webhook"], cfg["slack"], cfg["escalation"] = json.RawMessage("{}"), json.RawMessage("{}"), json.RawMessage(escalation)
	for k, v := range sec {
		all[k] = v
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	box, err := secrets.SealValue(aead, raw, aad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CommitSettings("alice", "console", "settings of an older version", was.Version, body, box); err != nil {
		t.Fatal(err)
	}
}
