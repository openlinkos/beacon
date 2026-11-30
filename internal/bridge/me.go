package bridge

import (
	"errors"
	"fmt"

	"github.com/openlinkos/beacon/internal/i18n"
	"github.com/openlinkos/beacon/internal/store"
)

// The caller's own account: what GET /api/v1/me shows of it, and the preferences a person keeps.

// OwnAccount is the account behind p: the person, or the person an agent acts for; false for a token
// of no one's.
func (b *Bridge) OwnAccount(p store.Principal) (store.Account, bool) {
	if p.User == "" {
		return store.Account{}, false
	}
	return b.d.Store.Account(p.User)
}

// SetLanguage keeps the console's language for the person p is (en or zh), audited (preferences). An
// agent or a token has no preferences of its own (ErrForbidden).
func (b *Bridge) SetLanguage(p store.Principal, via string, lang i18n.Lang) error {
	if !p.Person() {
		return fmt.Errorf("%w: preferences belong to people's accounts", ErrForbidden)
	}
	_, err := b.d.Store.UpdateAccountRecorded(p.User, func(a *store.Account) error {
		a.Language = string(lang)
		return nil
	}, func(before, after store.Account) []store.AuditEntry {
		if before.Language == after.Language {
			return nil
		}
		return []store.AuditEntry{{Time: b.now(), Actor: p.Name(), Via: via, Action: "preferences", Target: p.User, Detail: "language " + after.Language}}
	})
	if errors.Is(err, store.ErrUnrecorded) {
		return unrecorded("preferences", p.User)
	}
	return err
}
