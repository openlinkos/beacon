package bridge

import (
	"errors"
	"fmt"
	"strings"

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

// ReaderLang is the language to answer p in: the person's own choice (an agent's person's), else what the
// client asks for in Accept-Language; empty, Beacon's own, when neither says. The console has its own.
func (b *Bridge) ReaderLang(p store.Principal, acceptLanguage string) i18n.Lang {
	if acc, ok := b.OwnAccount(p); ok {
		if l, ok := i18n.Parse(acc.Language); ok {
			return l
		}
	}
	if prefs := i18n.Preferred(acceptLanguage); len(prefs) > 0 {
		return prefs[0]
	}
	return ""
}

// SetPreferences keeps the preferences of the person p is: the console's language (en or zh; "" leaves
// it), how the console's terminal looks (nil leaves it; the zero value is Beacon's own look) and whether
// the overview hides its first steps (nil leaves it), audited (preferences) when they change. An agent or
// a token has no preferences of its own (ErrForbidden); a terminal preference the console does not offer
// is store.ErrBadTerminalPrefs.
func (b *Bridge) SetPreferences(p store.Principal, via string, lang i18n.Lang, term *store.TerminalPrefs, hideFirstSteps *bool) error {
	if !p.Person() {
		return fmt.Errorf("%w: preferences belong to people's accounts", ErrForbidden)
	}
	if term != nil {
		if err := term.Check(); err != nil {
			return err
		}
	}
	_, err := b.d.Store.UpdateAccountRecorded(p.User, func(a *store.Account) error {
		if lang != "" {
			a.Language = string(lang)
		}
		if term != nil {
			a.Terminal = nil
			if *term != (store.TerminalPrefs{}) {
				t := *term
				a.Terminal = &t
			}
		}
		if hideFirstSteps != nil {
			a.GettingStartedHidden = *hideFirstSteps
		}
		return nil
	}, func(before, after store.Account) []store.AuditEntry {
		var changed []string
		if before.Language != after.Language {
			changed = append(changed, "language "+after.Language)
		}
		if t0, t1 := terminalText(before.Terminal), terminalText(after.Terminal); t0 != t1 {
			changed = append(changed, "terminal "+t1)
		}
		if before.GettingStartedHidden != after.GettingStartedHidden {
			changed = append(changed, fmt.Sprintf("getting started hidden %t", after.GettingStartedHidden))
		}
		if len(changed) == 0 {
			return nil
		}
		return []store.AuditEntry{{Time: b.now(), Actor: p.Name(), Via: via, Action: "preferences", Target: p.User, Detail: strings.Join(changed, "; ")}}
	})
	if errors.Is(err, store.ErrUnrecorded) {
		return unrecorded("preferences", p.User)
	}
	return err
}

// terminalText says what terminal preferences hold, for the audit log ("font size 14, font fira-code,
// theme default"), with default for what is Beacon's own.
func terminalText(t *store.TerminalPrefs) string {
	var v store.TerminalPrefs
	if t != nil {
		v = *t
	}
	size, family, theme := "default", "default", "default"
	if v.FontSize != 0 {
		size = fmt.Sprint(v.FontSize)
	}
	if v.FontFamily != "" {
		family = v.FontFamily
	}
	if v.Theme != "" {
		theme = v.Theme
	}
	out := "font size " + size + ", font " + family + ", theme " + theme
	if v.CopyOnSelect {
		out += ", copy on select"
	}
	return out
}
