// When a monitor warns of its certificate, or of its domain, as internal/monitor/expiry.go has it: an unset number is
// 30 days for a domain and off for a certificate, and a new monitor begins with 14 where its checks speak TLS.
import type { Monitor, ServiceType } from './shared'

type Hosts = { name: string; tls?: boolean }[]

const certDays = 14
const domainDays = 30

// seesExpiry says whether the monitor's checks may read an expiry, and so whether its form asks when to warn.
export function seesExpiry(m: Monitor, dockerHosts: Hosts = []): boolean {
  switch (m.type) {
    case 'rdap': case 'http': case 'registry': case 'git': return true // http:// can lead to https://
    case 'tcp': return !!m.tcp?.tls
    case 'grpc': return !m.grpc?.plaintext
    case 'docker': return !!dockerHosts.find(h => h.name === m.docker?.host)?.tls
    case 'rabbitmq': return [m.target ?? '', ...(m.rabbitmq?.nodes ?? [])].some(u => u.startsWith('https://'))
  }
  const s = m[m.type as ServiceType] as { tls?: boolean; starttls?: boolean } | undefined
  return !!(s?.tls || s?.starttls)
}

// usualDays is how long before it expires a monitor of this kind usually warns.
export function usualDays(m: Monitor): number {
  return m.type === 'rdap' ? domainDays : certDays
}

// warnDays is how many days before it expires the monitor warns, 0 for not at all; a new one is told what it gets.
export function warnDays(m: Monitor, isNew = false): number {
  if (m.cert_expiry_days !== undefined) return m.cert_expiry_days
  if (m.type === 'rdap') return domainDays
  return isNew && !m.target?.startsWith('http://') ? certDays : 0
}

// usualRetries is how many failures in a row a new monitor waits out: none of a job's reports, which come seldom.
export function usualRetries(type: Monitor['type']): number {
  return type === 'push' ? 0 : 1
}

// usualInterval is how often a new monitor checks, in seconds: a domain's registration seldom changes, and
// registries limit who asks often (DomainInterval in internal/monitor).
export function usualInterval(type: Monitor['type']): number {
  return type === 'push' ? 300 : type === 'rdap' ? 3600 : 60
}
