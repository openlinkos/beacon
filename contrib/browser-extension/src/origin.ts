// Beacon's address as the person types it, made an origin: https://, or http:// for this computer only.

const local = new Set(['localhost', '127.0.0.1', '[::1]'])

export function normaliseOrigin(input: string): string | null {
  let text = input.trim()
  if (!text) return null
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(text)) text = 'https://' + text
  let u: URL
  try {
    u = new URL(text)
  } catch {
    return null
  }
  if (u.username || u.password) return null
  if (u.protocol === 'https:' || (u.protocol === 'http:' && local.has(u.hostname))) return u.origin
  return null
}

// originPattern is the host permission that reaches origin: every port of its host, as match patterns
// leave ports out.
export function originPattern(origin: string): string {
  const u = new URL(origin)
  return `${u.protocol}//${u.hostname}/*`
}

// Every site, for the icon in login fields.
export const inlineOrigins = ['https://*/*', 'http://*/*']
