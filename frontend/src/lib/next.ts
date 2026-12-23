// Where signing in leads. The address of the sign-in page names it (?next=), so anyone can write it in a link: only
// a page of this console is gone to, and never the sign-in page itself.
const start = '/workspace/'

// The console's pages, their older addresses, and the question of an MCP client's sign-in, which the server asks.
const pages = /^\/(?:(?:workspace|console)(?:\/|$)|oauth\/authorize$)/

// nextPage is the page of the console that raw names, or the console's start.
export function nextPage(raw: string | null | undefined): string {
  // browsers drop spaces and control characters, and take a backslash for a slash
  if (!raw || !/^\/(?!\/)/.test(raw) || /[\s\\\p{Cc}]/u.test(raw)) return start
  let url: URL
  try { url = new URL(raw, 'https://beacon.invalid') } catch { return start }
  if (url.origin !== 'https://beacon.invalid' || !pages.test(url.pathname) || /^\/(?:workspace|console)\/sign-in(?:\/|$)/.test(url.pathname)) return start
  return url.pathname + url.search + url.hash
}
