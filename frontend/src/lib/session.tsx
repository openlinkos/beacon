// Who is signed in: GET /api/v1/me, read once by the shell and given to every page.
import { createContext, useContext } from 'react'
import type { TerminalPrefs } from './terminal-prefs'
import type { PasswordRules } from '../areas/platform/passwordrules'

export type Me = {
  kind: 'person' | 'agent' | 'token'
  name: string
  username?: string
  display_name?: string
  agent?: string
  token?: string
  role?: 'viewer' | 'oncall' | 'operator' | 'owner'
  admin: boolean
  scopes: string[]
  machine_scope: 'all' | 'listed' | 'none'
  machine_access: string
  machines?: string[]
  machine_summary: string
  language: 'en' | 'zh'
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
  password_rules?: PasswordRules // a person's: the rules a new password meets
  password_below_rules?: boolean // their password did not meet them when they last signed in with it
}

export const MeContext = createContext<Me | null>(null)

// useMe is who is signed in; only pages inside the shell may use it.
export function useMe(): Me {
  const me = useContext(MeContext)
  if (!me) throw new Error('useMe outside the signed-in shell')
  return me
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
