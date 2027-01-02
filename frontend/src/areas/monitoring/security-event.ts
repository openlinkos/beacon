// What the security events' page says of one event, and what an event adds to the exceptions of its detection: the
// parts of the page that are words and settings alone (security-events.tsx, security-exceptions.tsx).
//
// Everything in an event but its machine and its times is text from the machine.
import type { I18n } from '../../lib/i18n'

export type SecurityEvent = {
  seq: number
  time: string
  received?: string
  machine: string
  kind: string
  id?: string
  alert?: { name: string; severity?: string; id?: string }
  result?: string
  user?: string
  source?: string
  method?: string
  service?: string
  pid?: number
  ppid?: number
  exe?: string
  comm?: string
  cmdline?: string
  parent?: string
  deleted_exe?: boolean
  change?: string
  initial?: boolean
  protocol?: string
  address?: string
  port?: number
  process?: string
  path?: string
  sha256?: string
  mode?: string
  owner?: string
}

// portText is a listening port as it is written: tcp 0.0.0.0:8080, udp [::]:53.
function portText(e: SecurityEvent): string {
  const address = e.address?.includes(':') ? '[' + e.address + ']' : e.address
  return [e.protocol, (address ?? '') + (e.port ? ':' + e.port : '')].filter(Boolean).join(' ')
}

// happened says an event in one line, from its fields. What the machine did not say is a dash.
export function happened(t: I18n['t'], e: SecurityEvent): string {
  const or = (v?: string) => v || '-'
  switch (e.kind) {
    case 'login': {
      const vars = { user: or(e.user), source: or(e.source), service: or(e.service) }
      const failed = e.result === 'failed'
      if (e.source) return failed ? t('{user} failed to sign in from {source}', vars) : t('{user} signed in from {source}', vars)
      return failed ? t('{user} failed to sign in through {service}', vars) : t('{user} signed in through {service}', vars)
    }
    case 'process':
      return t('{user} started {exe}', { user: or(e.user), exe: or(e.exe || e.comm) })
    case 'port': {
      const vars = { process: or(e.process), port: portText(e) }
      return e.change === 'closed' ? t('{process} stopped listening on {port}', vars) : e.initial ? t('{process} was listening on {port}', vars) : t('{process} began to listen on {port}', vars)
    }
    case 'file': {
      const vars = { path: or(e.path) }
      return e.change === 'created' ? t('{path} created', vars) : e.change === 'deleted' ? t('{path} deleted', vars) : t('{path} modified', vars)
    }
  }
  return ''
}

// ---- the exceptions

// Security are the detections' exceptions, as the settings' section security has them.
export type Security = { trusted_sources: string[]; ignore_processes: string[]; allowed_ports: Record<string, string[]> }

// everyMachine is the machine whose allowed ports are every machine's.
export const everyMachine = '*'

// An Exception is one value of one of the exceptions; an allowed port is its machine's.
export type Exception = { list: 'trusted_sources' | 'ignore_processes'; value: string } | { list: 'allowed_ports'; value: string; machine: string }

// exact is an executable's path as a pattern that matches it alone.
const exact = (path: string) => path.replace(/[\\*?[]/g, '\\$&')

// exceptionOf is what takes an event out of the detection it joined: the source of a login, a process's executable
// (its name where the machine gave no path), the port that began to listen on its machine. An event that joined no
// alert, and one of a watched file, has none.
export function exceptionOf(e: SecurityEvent): Exception | undefined {
  if (!e.alert) return undefined
  if (e.kind === 'login' && e.source) return { list: 'trusted_sources', value: e.source }
  if (e.kind === 'process' && (e.exe || e.comm)) return { list: 'ignore_processes', value: e.exe?.startsWith('/') ? exact(e.exe) : e.comm || e.exe || '' }
  if (e.kind === 'port' && e.change !== 'closed' && e.port && (e.protocol === 'tcp' || e.protocol === 'udp')) return { list: 'allowed_ports', value: e.protocol + '/' + e.port, machine: e.machine }
  return undefined
}

// excepted says whether the exceptions have x as it is written.
export function excepted(s: Security, x: Exception): boolean {
  if (x.list !== 'allowed_ports') return s[x.list].includes(x.value)
  return [x.machine, everyMachine].some(m => (s.allowed_ports[m] ?? []).includes(x.value))
}

// withException is the exceptions with x added.
export function withException(s: Security, x: Exception): Security {
  if (x.list !== 'allowed_ports') return { ...s, [x.list]: [...s[x.list], x.value] }
  return { ...s, allowed_ports: { ...s.allowed_ports, [x.machine]: [...(s.allowed_ports[x.machine] ?? []), x.value] } }
}

// securityPatch is what the settings are sent to make had into next. They take a merge patch, in which a machine
// that has no allowed ports any more is named with null.
export function securityPatch(had: Security, next: Security): Omit<Security, 'allowed_ports'> & { allowed_ports: Record<string, string[] | null> } {
  const gone = Object.fromEntries(Object.keys(had.allowed_ports).filter(m => !(m in next.allowed_ports)).map(m => [m, null]))
  return { ...next, allowed_ports: { ...gone, ...next.allowed_ports } }
}
