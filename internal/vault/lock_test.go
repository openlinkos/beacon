package vault

import (
	"testing"
	"time"

	"github.com/openlinkos/beacon/internal/store"
)

func TestVaultLock(t *testing.T) {
	e := newEnv(t)
	it := e.login(e.bob, "Mail")
	state := func(p store.Principal) LockState {
		t.Helper()
		st, ok := e.v.LockState(p)
		if !ok {
			t.Fatal("no lock in a console session")
		}
		return st
	}
	reveal := func(p store.Principal) error {
		_, err := e.v.Reveal(e.ctx, p, "console", it.ID, RevealInput{Field: "password"})
		return err
	}

	// signing in unlocks it for the timeout, 15 minutes unless the person chose otherwise
	st := state(e.bob)
	if st.Locked || st.Timeout != DefaultLockTimeout || !st.LocksAt.Equal(e.clock().Add(15*time.Minute)) {
		t.Fatalf("after signing in: %+v", st)
	}
	// activity keeps it unlocked: the console's reports, and the vault's own gated operations
	e.advance(10 * time.Minute)
	if st, _ := e.v.KeepUnlocked(e.bob); st.Locked || !st.LocksAt.Equal(e.clock().Add(15*time.Minute)) {
		t.Fatalf("kept: %+v", st)
	}
	e.advance(10 * time.Minute)
	if err := reveal(e.bob); err != nil {
		t.Fatal("twenty minutes after signing in, ten after the last activity:", err)
	}
	e.advance(14 * time.Minute)
	if err := reveal(e.bob); err != nil {
		t.Fatal("a reveal is activity too:", err)
	}
	// 15 minutes without activity lock it; activity then never unlocks it
	e.advance(15 * time.Minute)
	err := reveal(e.bob)
	want(t, err, ErrLocked, "after the timeout")
	if st, _ := e.v.KeepUnlocked(e.bob); !st.Locked || !st.LocksAt.IsZero() {
		t.Fatalf("activity after the timeout: %+v", st)
	}
	_, err = e.v.Export(e.ctx, e.bob, "console", ExportInput{Format: ExportJSON, Password: "password-of-bob"})
	want(t, err, ErrLocked, "an export")
	// a longer timeout chosen now does not bring it back
	if _, err := e.v.SetPreferences(e.ctx, e.bob, "console", PreferencesInput{LockTimeout: s("4h")}); err != nil {
		t.Fatal(err)
	}
	want(t, reveal(e.bob), ErrLocked, "a longer timeout after the vault locked")

	// unlocking (the API checks the password and code first) binds it to the browser's new cookie
	bob := e.fresh(e.bob)
	if err := reveal(bob); err != nil {
		t.Fatal(err)
	}
	if st := state(bob); st.Locked || st.Timeout != "4h" || !st.LocksAt.Equal(e.clock().Add(4*time.Hour)) {
		t.Fatalf("unlocked for four hours: %+v", st)
	}
	// a shorter timeout counts at once
	if _, err := e.v.SetPreferences(e.ctx, bob, "console", PreferencesInput{LockTimeout: s("1m")}); err != nil {
		t.Fatal(err)
	}
	if st := state(bob); st.Locked || !st.LocksAt.Equal(e.clock().Add(time.Minute)) {
		t.Fatalf("a minute: %+v", st)
	}
	e.advance(time.Minute)
	want(t, reveal(bob), ErrLocked, "a minute later")

	// the browser restarted: without its cookie the session's vault is locked, and stays so
	stale := bob // the cookie of an unlock that is replaced
	bob = e.fresh(bob)
	restarted := bob.WithVaultKey("")
	want(t, reveal(stale), ErrLocked, "an earlier unlock's cookie")
	if err := reveal(bob); err != nil {
		t.Fatal(err)
	}
	if !state(restarted).Locked {
		t.Fatal("no cookie, and unlocked")
	}
	want(t, reveal(restarted), ErrLocked, "after a restart")

	// on browser restart: no time limit but the session's
	if _, err := e.v.SetPreferences(e.ctx, bob, "console", PreferencesInput{LockTimeout: s(LockOnRestart)}); err != nil {
		t.Fatal(err)
	}
	bob = e.fresh(bob)
	e.advance(10 * time.Hour)
	if st := state(bob); st.Locked || !st.LocksAt.IsZero() || st.Timeout != LockOnRestart {
		t.Fatalf("until the browser restarts: %+v", st)
	}
	if err := reveal(bob); err != nil {
		t.Fatal(err)
	}

	// locking at once
	if st, ok := e.v.Lock(bob); !ok || !st.Locked {
		t.Fatalf("lock: %+v", st)
	}
	want(t, reveal(bob), ErrLocked, "after locking")
	_, err = e.v.ItemTOTP(e.ctx, bob, "console", it.ID, "")
	want(t, err, ErrLocked, "a TOTP code after locking")

	// what is not a secret works while it is locked
	if _, err := e.v.Get(bob, it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.v.UpdateItem(e.ctx, bob, "console", it.ID, ItemInput{Revision: 1, Name: s("Mail (old)")}); err != nil {
		t.Fatal(err)
	}

	// only a person in a console session has a lock
	if _, ok := e.v.LockState(e.agent); ok {
		t.Error("an agent has a lock")
	}
	_, _, err = e.v.Unlock(e.agent)
	want(t, err, ErrDenied, "an agent unlocking")
	if Lockable(e.agent) {
		t.Error("an agent is lockable")
	}
}
