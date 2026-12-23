// Which field of the monitor form each line of a refusal is about. The API names the setting first (config.invalid:
// "monitor shop: target: a domain such as example.com"), and a setting is under one field, whose id this gives.
const fields: [RegExp, string][] = [
  [/^id\b/, 'mon-id'],
  [/^monitor \S+ exists\b/, 'mon-id'],
  [/^name\b/, 'mon-name'],
  [/^target\b/, 'mon-target'],
  [/^description\b/, 'mon-description'],
  [/^(parent|a monitor cannot be its own parent)\b/, 'mon-parent'],
  [/^machine\b/, 'mon-machine'],
  [/^interval\b/, 'mon-interval'],
  [/^timeout\b/, 'mon-timeout'],
  [/^retries\b/, 'mon-retries'],
  [/^retry_interval\b/, 'mon-retry'],
  [/^resend_interval\b/, 'mon-resend'],
  [/^cert_expiry_days\b/, 'mon-cert'],
  [/^locations?\b/, 'mon-locations'],
  [/^http\.accepted_status\b/, 'mon-codes'],
  [/^http\.max_redirects\b/, 'mon-redirects'],
  [/^http\.headers\b/, 'mon-headers'],
  [/^http\.body\b/, 'mon-body'],
  [/^http\.keyword\b/, 'mon-keyword'],
  [/^(http\.)?json_query\b/, 'mon-jpath'],
  [/^http\.basic_auth\b/, 'mon-buser'],
  [/^http\.oauth2\.token_url\b/, 'mon-oauth-url'],
  [/^http\.oauth2\.scopes\b/, 'mon-oauth-scopes'],
  [/^http\.oauth2\.endpoint_params\b/, 'mon-oauth-params'],
  [/^http\.proxy_url\b/, 'mon-proxy'],
  [/^browser\.accepted_status\b/, 'mon-browser-codes'],
  [/^browser\.keyword\b/, 'mon-browser-keyword'],
  [/^browser\.viewport_width\b/, 'mon-browser-width'],
  [/^ping\.packets\b/, 'mon-packets'],
  [/^dns\.record_type\b/, 'mon-rr'],
  [/^dns\.resolver\b/, 'mon-resolver'],
  [/^registry\.repository\b/, 'mon-repo'],
  [/^rdap\.server\b/, 'mon-rdap'],
  [/^docker\.host\b/, 'mon-docker-host'],
  [/^(postgres|mysql|sqlserver)\.username\b/, 'mon-sql-user'],
  [/^(postgres|mysql|sqlserver)\.query\b/, 'mon-sql-query'],
  [/^(redis|mqtt)\.username\b/, 'mon-login-user'],
]

// refusedAt sorts a refusal's lines: those about a field that is there (has), by its id, and the rest.
export function refusedAt(message: string, has: (id: string) => boolean): { at: Record<string, string>; rest: string } {
  const at: Record<string, string> = {}
  const rest: string[] = []
  for (const line of message.split('\n').map(l => l.trim()).filter(Boolean)) {
    const parts = line.split(': ')
    let id = ''
    for (let i = 0; i < parts.length && !id; i++) {
      const said = parts.slice(i).join(': ')
      id = fields.find(([about]) => about.test(said))?.[1] ?? ''
    }
    if (!id || !has(id)) rest.push(line)
    else at[id] = at[id] ? at[id] + '\n' + line : line
  }
  return { at, rest: rest.join('\n') }
}

// The kinds whose target is a web address.
const web = ['http', 'browser', 'registry', 'git', 'rabbitmq']

// webAddress is a target as typed with https:// before it, where the kind takes a web address and none is there.
export function webAddress(type: string, target: string): string {
  if (!web.includes(type) || !target || /^[a-z][a-z0-9+.-]*:\/\//i.test(target)) return target
  return 'https://' + target.replace(/^\/+/, '')
}
