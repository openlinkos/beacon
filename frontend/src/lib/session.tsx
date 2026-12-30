// Who is signed in: GET /api/v1/me, read once by the shell and given to every page.
import { createContext, useCallback, useContext } from 'react'
import { called } from './people'
import type { TerminalPrefs } from './terminal-prefs'

export type Me = {
  kind: 'person' | 'agent' | 'token'
  name: string
  username?: string
  display_name?: string
  agent?: string
  token?: string
  role?: 'viewer' | 'auditor' | 'oncall' | 'operator' | 'owner'
  admin: boolean
  scopes: string[]
  machine_scope: 'all' | 'listed' | 'none'
  machine_access: string
  everything?: boolean
  machines?: string[]
  machine_summary: string
  language: 'en' | 'zh'
  timezone?: string // a person's: Beacon's own, which its messages and status pages use
  features: {
    ssh: boolean
    ssh_paused: boolean
    config: boolean
    settings: boolean
    status: boolean
    probe_now: boolean
    vault: boolean
    share_links: boolean
    mail: boolean // a mail server is set: Beacon sends email
  }
  version: string
  links: { docs: string; api: string; openapi: string; mcp: string; repo: string; home: string }
  expires?: string
  csrf?: string
  terminal?: TerminalPrefs // a person's: how the console's terminal looks
  email?: string // a person's address for Beacon's own email
  email_verified?: boolean // they confirmed it: notices go there
  getting_started_hidden?: boolean // a person hid the overview's first steps
  agent_names?: Record<string, string> // the display names of agents, by the name records have (OWNER / AGENT)
}

export const MeContext = createContext<Me | null>(null)

// useMe is who is signed in; only pages inside the shell may use it.
export function useMe(): Me {
  const me = useContext(MeContext)
  if (!me) throw new Error('useMe outside the signed-in shell')
  return me
}

// useCalled says who a record names as people read it (people.ts); both: with the name an agent signs in with too.
export function useCalled() {
  const names = useContext(MeContext)?.agent_names
  return useCallback((actor = '', both = false) => called(names, actor, both), [names])
}

// can reports whether me may use one of the scopes in 'a|b' ('' for anyone).
export function can(me: Me | null, scope?: string): boolean {
  if (!scope) return true
  if (!me) return false
  return scope.split('|').some(s => me.scopes.includes(s))
}

// useCan reports whether the person signed in may use one of the scopes in 'a|b'.
export function useCan(scope?: string): boolean {
  return can(useContext(MeContext), scope)
}

// roleName says a role in the console's words.
export function roleName(t: (s: string) => string, role?: string): string {
  return ({ viewer: t('Viewer'), auditor: t('Auditor'), oncall: t('User'), operator: t('Operator'), owner: t('Owner') } as Record<string, string>)[role ?? ''] ?? (role || '')
}

const tabOf = 'beacon.tab-of'

// keepTab holds what a browser tab keeps for itself (the generator's history) to one person: whoever signs
// in after them in the same tab finds nothing. Without a name, nobody is signed in any more.
export function keepTab(name = '') {
  try {
    if (sessionStorage.getItem(tabOf) === name) return
    sessionStorage.clear()
    if (name) sessionStorage.setItem(tabOf, name)
  } catch {
    // no storage, nothing kept
  }
}
