// Older addresses of the console: a page with ?tab= or an anchor, from earlier releases and from links
// in the chat, go to the page that now manages that thing. Plain moved paths are each area's redirects.
const settingsParts: Record<string, string> = {
  general: '/workspace/settings/general',
  security: '/workspace/settings/security',
  ssh: '/workspace/ssh-access',
  storage: '/workspace/settings/storage',
  email: '/workspace/settings/email',
  routing: '/workspace/notification-rules',
  notify: '/workspace/notifications',
  alerting: '/workspace/notification-rules',
  'agent-hooks': '/workspace/self-healing',
  probing: '/workspace/locations',
  probe: '/workspace/locations/beacon',
  vault: '/workspace/vault/settings',
  drill: '/workspace/alerts',
}

// movedTarget is where an older address with a tab or anchor now lives, or ''.
export function movedTarget(route: string, url: URL): string {
  const tab = url.searchParams.get('tab') || ''
  // Access: an agent addressed by ?agent= has its own page
  const agent = url.searchParams.get('agent')
  if ((route === 'members' || route === 'people' || route === 'agents') && agent) return '/workspace/agents/' + encodeURIComponent(agent)
  // Monitoring: an incident kept in history, the old tabs and anchors of the alerts, monitors and configuration pages
  const outcome = route === 'alerts' && tab === 'history' ? url.searchParams.get('outcome') : ''
  if (outcome) return '/workspace/incidents/' + encodeURIComponent(outcome)
  if (route.startsWith('incident-outcomes/')) return '/workspace/incidents/' + route.slice('incident-outcomes/'.length)
  if (route === 'changes' && url.searchParams.get('view') === 'versions') return '/workspace/changes#versions'
  if (route === 'alerts' && url.searchParams.get('view') === 'silences') return '/workspace/silences'
  // Settings: each part, once an anchor of one page, has its own
  if (route === 'settings' && settingsParts[url.hash.slice(1)]) return settingsParts[url.hash.slice(1)]
  if (route === 'silences' && url.hash === '#maintenance') return '/workspace/maintenance'
  if (route === 'monitors' && url.hash === '#resources') return '/workspace/monitors?type=expiring'
  if (route === 'config' && url.hash === '#locations') return '/workspace/locations'
  if (route === 'config' && (url.hash === '#modules' || url.hash === '#targets')) return '/workspace/monitors'
  const paths: Record<string, string> = {
    capabilities: '/workspace/mcp',
    'incident-outcomes': '/workspace/incidents',
    'incident-episodes': '/workspace/incidents',
    config: '/workspace/changes#versions',
    'ssh-keys': '/workspace/account#ssh-keys',
    hooks: '/workspace/self-healing',
  }
  const tabs: Record<string, Record<string, string>> = {
    members: { tokens: '/workspace/tokens', mcp: '/workspace/mcp', account: '/workspace/account', members: '/workspace/people', agents: '/workspace/agents' },
    credentials: { vault: '/workspace/vault', history: '/workspace/vault' },
    alerts: { history: '/workspace/incidents', silences: '/workspace/silences' },
    'status-pages': { maintenance: '/workspace/maintenance' },
    audit: { changes: '/workspace/changes', versions: '/workspace/changes#versions' },
    monitors: {
      locations: '/workspace/locations',
      modules: '/workspace/monitors',
      targets: '/workspace/monitors',
      http: '/workspace/monitors',
      heartbeats: '/workspace/monitors?type=heartbeats',
      resources: '/workspace/monitors?type=expiring',
    },
    settings: settingsParts,
  }
  const found = paths[route] || (tab && tabs[route]?.[tab]) || ''
  return found && !found.includes('#') ? found + url.hash : found
}
