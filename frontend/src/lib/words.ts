// Words for the API's stable codes, so that people never read a scope or an access code as such.

// msg marks English text for the catalogue, as i18n.tsx's does, which the tests of this file cannot read.
const msg = (text: string) => text

type T = (text: string, vars?: Record<string, string | number>) => string

// What each scope lets its holder do, in a phrase.
const scopeWords: Record<string, string> = {
  'status:read': msg('See alerts, monitors and history'),
  'alerts:write': msg('Acknowledge, note and silence alerts'),
  'alerts:raise': msg('Raise alerts and add notes'),
  'audit:read': msg('Read all records'),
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

// What a page is that asks for a scope, or one of several ('a|b', as its route says it), for whoever has none of them.
const refusedPages: Record<string, string> = {
  'status:read': msg('Your role cannot see alerts and history'),
  'status:read|config:write': msg('Your role cannot see monitors'),
  'metrics:read|status:read': msg('Your role cannot see metrics'),
  'config:write': msg('Your role cannot change monitors'),
  'config:write|accounts:write': msg('Your role cannot change settings'),
  'accounts:write': msg('Your role cannot manage people and settings'),
  'status:read|machines:ssh': msg('Your role cannot see machines'),
  'machines:ssh': msg('You have no access to a machine'),
  'sessions:read|machines:ssh': msg('Your role cannot see sessions'),
  'status:read|kubernetes:access|machines:write': msg('Your role cannot see clusters'),
  'kubernetes:access': msg('You have no access to a cluster'),
  'machines:write|config:write': msg('Your role cannot see system credentials'),
  'config:write|accounts:write|machines:write': msg('Your role cannot change SSH access'),
}

// refusedText says that a page is not for the reader's role, by the scopes it asks for.
export function refusedText(t: T, scope: string): string {
  return t(refusedPages[scope] ?? msg('Your role cannot open this page'))
}

// scopesText lists what the scopes allow, one phrase each.
export function scopesText(t: T, scopes: string[]): string[] {
  return scopes.map(s => scopeText(t, s))
}

// accessOf is a machine access as the texts here take it: everything when all covers clusters and databases too.
export const accessOf = (a: { machine_access?: string; everything?: boolean }) => a.everything ? 'everything' : a.machine_access

// machineAccessText says what an access reaches: access is every, everything, all (machines alone), named or none.
export function machineAccessText(t: T, access: string | undefined, machines: string[] = []): string {
  switch (access) {
    case 'every': // an owner's
    case 'everything':
      return t('All machines, clusters and databases, including those added later')
    case 'all':
      return t('All machines, including machines added later')
    case 'named':
    case 'none':
      return machines.length ? t('Only {names}', { names: machines.join(t(', ')) }) : t('No machines')
  }
  return machines.length ? t('Only {names}', { names: machines.join(t(', ')) }) : '—'
}

// What an action came through, by the records' word for it; names (MCP, SSH, Slack) stay as they are.
const viaWords: Record<string, string> = {
  console: msg('Console'), cli: msg('Command line'), api: 'API', mcp: 'MCP', ssh: 'SSH', oauth: 'OAuth', kube: 'Kubernetes',
  feishu: msg('Feishu'), telegram: 'Telegram', slack: 'Slack', pushover: 'Pushover', send: 'Send',
  extension: msg('Browser extension'), schedule: msg('Job schedule'), hook: msg('Healing rule'), healing: msg('Healing rule'), start: msg('Startup'),
  input: msg('Input request'), vault: msg('Vault'), system: msg('Internal system'), migration: msg('Migration'),
}

// viaText says what an action came through; a token's or a grant's own name, and an unknown word, as they are.
export function viaText(t: T, via: string): string {
  const w = viaWords[via]
  return w ? t(w) : via
}

// The parts of the monitoring configuration.
const itemWords: Record<string, string> = {
  location: msg('Probe location'), locations: msg('Probe location'), resource: msg('Expiring resource'), resources: msg('Expiring resource'),
  docker_host: msg('Docker host'), docker_hosts: msg('Docker host'),
  alert_rule: msg('Alert rule'), alert_rules: msg('Alert rule'),
  tag: msg('Tag'), tags: msg('Tag'), status_page: msg('Status page'), status_pages: msg('Status page'), monitor: msg('Monitor'), monitors: msg('Monitor'),
  heartbeat: msg('Heartbeat'), heartbeats: msg('Heartbeat'), targets: msg('Target set'), module: msg('Check profile'), modules: msg('Check profile'),
}
// partText names a kind of the configuration's parts.
export const partText = (t: T, kind: string) => (itemWords[kind] ? t(itemWords[kind]) : kind)
