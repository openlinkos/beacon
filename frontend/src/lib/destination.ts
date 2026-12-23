// Where a kept secret goes. Beacon sends one only to the server it was saved for: a form that changes the host,
// the port or turns TLS off asks for the secret again, as the API does (internal/secrets/destination.go); a path or
// a name asks for nothing.

type Server = { host: string; port: string; tls: boolean }

function serverOf(address: string): Server | undefined {
  try {
    const u = new URL(address.trim())
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return undefined
    const tls = u.protocol === 'https:'
    return { host: u.hostname, port: u.port || (tls ? '443' : '80'), tls }
  } catch {
    return undefined
  }
}

// sameDestination reports whether what goes to the web address was goes to the same server at now, by a connection no
// weaker. An empty now is a destination nothing goes to.
export function sameDestination(was: string, now: string): boolean {
  if (!now.trim() || was === now) return true
  const a = serverOf(was), b = serverOf(now)
  return !!a && !!b && a.host === b.host && a.port === b.port && (b.tls || !a.tls)
}

export type MailServer = { host: string; port: string; security: string }

// sameMailServer is sameDestination for a mail server.
export function sameMailServer(was: MailServer, now: MailServer): boolean {
  return !now.host || (was.host.toLowerCase() === now.host.toLowerCase() && was.port === now.port && (now.security !== 'none' || was.security === 'none'))
}
