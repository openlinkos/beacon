package sshgate

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

// What the overview counts and shows as open is what the list of sessions has, for each caller.
func TestSessionsForTheOverview(t *testing.T) {
	t.Parallel()
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g, err := New(Deps{Store: st, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, name := range []string{"web", "db"} {
		if err := st.PutMachine(store.Machine{Name: name, Address: name + ".example.com:22", User: "deploy", Added: now.Add(-100 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range []store.SessionRecord{
		{Machine: "web", Kind: "shell", Started: now.Add(-50 * time.Hour)},
		{Machine: "web", Kind: "shell", Started: now.Add(-5 * time.Hour)},
		{Machine: "web", Kind: "exec", Command: "uptime", Started: now.Add(-4 * time.Hour)},
		{Machine: "db", Kind: "shell", Started: now.Add(-3 * time.Hour)},
		{Machine: "web", Kind: "shell", Command: "less /etc/hosts", Started: now.Add(-2 * time.Hour)},
		{Machine: "web", Kind: "exec", Command: "sleep 9", Started: now.Add(-time.Hour)},
		{Machine: "db", Kind: "sftp", Started: now.Add(-time.Minute)},
	} {
		m, _ := st.Machine(r.Machine)
		r.ID, r.Agent, r.MachineRegistration = fmt.Sprintf("%s-%06x-1", r.Started.Format("20060102-150405"), i), "alice", m.Registration()
		if i < 4 {
			r.Ended = r.Started.Add(time.Minute)
		}
		if err := st.PutSession(r); err != nil {
			t.Fatal(err)
		}
		if i >= 4 {
			g.live.by[r.ID] = &liveSession{rec: r}
		}
	}
	everything := store.MachineAccess{Access: store.AccessEvery}
	for name, p := range map[string]store.Principal{
		"an owner":               {User: "alice", Scopes: []string{"status:read", "sessions:read", "machines:ssh"}, MachineAccess: everything},
		"one who may use web":    {User: "bob", Scopes: []string{"status:read", "sessions:read", "machines:ssh"}, MachineAccess: store.NamedAccess("web")},
		"one who reads no more":  {Token: "status", Scopes: []string{"status:read"}, MachineAccess: store.NamedAccess("web")},
		"one without machines":   {User: "vera", Scopes: []string{"status:read", "sessions:read"}, MachineAccess: store.NamedAccess()},
		"one without the scopes": {Token: "metrics", Scopes: []string{"metrics:read"}, MachineAccess: everything},
	} {
		ids := func(f SessionFilter) (out []string) {
			f.Exclude = []string{"exec"}
			vs, err := g.SessionsFor(p, f)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range vs {
				out = append(out, v.ID)
			}
			return out
		}
		var counted []string
		if err := g.SessionsStartedFor(p, now.Add(-24*time.Hour), now, func(r store.SessionRecord) { counted = append(counted, r.ID) }); err != nil {
			t.Fatal(err)
		}
		slices.Reverse(counted)
		if want := ids(SessionFilter{From: now.Add(-24 * time.Hour)}); !slices.Equal(counted, want) {
			t.Errorf("%s: counted %v, listed %v", name, counted, want)
		}
		live, err := g.LiveFor(p, 10)
		if err != nil {
			t.Fatal(err)
		}
		var open []string
		for _, v := range live {
			open = append(open, v.ID)
			if v.Command != "" && !p.Has("sessions:read") {
				t.Errorf("%s: a command's text: %q", name, v.Command)
			}
		}
		if want := ids(SessionFilter{State: "live"}); !slices.Equal(open, want) {
			t.Errorf("%s: open %v, listed %v", name, open, want)
		}
		if name == "an owner" && (len(counted) != 4 || len(open) != 2) || name == "one who may use web" && (len(counted) != 2 || len(open) != 1) || name == "one without machines" && len(counted)+len(open) != 0 {
			t.Errorf("%s: %d counted, %d open", name, len(counted), len(open))
		}
		if one, _ := g.LiveFor(p, 1); len(open) > 0 && (len(one) != 1 || one[0].ID != open[0]) {
			t.Errorf("%s: the newest: %v", name, one)
		}
	}
	var none *Gate
	if _, err := none.LiveFor(store.Principal{}, 1); !errors.Is(err, ErrDisabled) {
		t.Errorf("without the channel: %v", err)
	}
	clear(g.live.by)
}
