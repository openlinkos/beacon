// Words for the API's stable codes, so that people never read a scope or an access code as such.
import { msg } from './i18n'

type T = (text: string, vars?: Record<string, string | number>) => string

// What each scope lets its holder do, in a phrase.
const scopeWords: Record<string, string> = {
  'status:read': msg('See alerts, monitors and history'),
  'alerts:write': msg('Acknowledge, note and silence alerts'),
  'incidents:write': msg('Record incident outcomes'),
  'maintenance:write': msg('Schedule maintenance'),
  'machines:ssh': msg('Connect to machines'),
  'machines:write': msg('Change machines'),
  'sessions:read': msg('Watch sessions'),
  'config:write': msg('Change monitors and status pages'),
  'accounts:write': msg('Manage people and agents'),
  'secrets:use': msg('Use vault items granted to it'),
  'alerts:report': msg('Report agent runs'),
  'kubernetes:access': msg('Use Kubernetes clusters'),
  'probe:write': msg('Send probe results'),
  'host:write': msg('Send host metrics'),
  'heartbeat:write': msg('Send heartbeats'),
  'metrics:read': msg('Read metrics'),
  'alerts:send': msg('Send alerts'),
  'changes:write': msg('Report changes'),
}

// scopeText is the phrase for one scope; an unknown scope shows as itself.
export function scopeText(t: T, scope: string): string {
  const w = scopeWords[scope]
  return w ? t(w) : scope
}

// scopesText lists what the scopes allow, one phrase each.
export function scopesText(t: T, scopes: string[]): string[] {
  return scopes.map(s => scopeText(t, s))
}

// machineAccessText says which machines an access reaches: access is every, all, named or none.
export function machineAccessText(t: T, access: string | undefined, machines: string[] = []): string {
  const names = machines.join(', ')
  switch (access) {
    case 'every':
      return t('Every machine, core ones included')
    case 'all':
      return machines.length
        ? t('All machines except core ones, and these core machines: {names}', { names })
        : t('All machines except core ones, including machines added later')
    case 'named':
      return machines.length ? t('Only {names}', { names }) : t('No machines')
    case 'none':
      return t('No machines')
  }
  return machines.length ? t('Only {names}', { names }) : '—'
}
