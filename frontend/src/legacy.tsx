// The bridge to the console's older pages while they move onto the REST API: they read their labels
// and CSRF secret from the older session (/console/api/v1/session) and take them as props. Areas
// register an older page with legacy((l, ctx) => <Page csrf={l.csrf} t={l.t} />). This file goes when
// the last older page has moved.
import { createContext, useContext } from 'react'
import type { ReactNode } from 'react'
import type { Label, WorkspaceSession } from './api'
import type { RouteContext, RouteDef } from './lib/router'

export type Legacy = {
  session: WorkspaceSession
  t: Label
  csrf: string
  reload: () => void // read the older session again (after a change of name or language)
}

export const LegacyContext = createContext<Legacy | null>(null)

export function useLegacy(): Legacy {
  const l = useContext(LegacyContext)
  if (!l) throw new Error('useLegacy outside the signed-in shell')
  return l
}

function LegacyPage({ render, ctx }: { render: (l: Legacy, ctx: RouteContext) => ReactNode; ctx: RouteContext }) {
  return <>{render(useLegacy(), ctx)}</>
}

// legacy renders an older page with what it takes.
export function legacy(render: (l: Legacy, ctx: RouteContext) => ReactNode): RouteDef['render'] {
  return ctx => <LegacyPage render={render} ctx={ctx} />
}

// search is the route's query as the older pages take it: '?a=b', or ''.
export function search(ctx: RouteContext): string {
  const s = ctx.query.toString()
  return s ? '?' + s : ''
}

// legacyCount is the count the older session gives a navigation item (firing alerts, say).
export function useLegacyCount(key: string): string {
  const l = useContext(LegacyContext)
  for (const group of l?.session.navigation ?? []) {
    for (const item of group.Items) {
      if (item.Key === key) return item.Count
    }
  }
  return ''
}

// legacyTarget is where an older address with a tab or anchor now lives, or ''.
export function legacyTarget(route: string, url: URL): string {
  const tab = url.searchParams.get('tab') || ''
  // Access: an agent addressed by ?agent= has its own page
  const agent = url.searchParams.get('agent')
  if ((route === 'members' || route === 'people' || route === 'agents') && agent) return '/workspace/agents/' + encodeURIComponent(agent)
  // Monitoring: an incident kept in history, the old tabs and anchors of the alerts, monitors and configuration pages
  const outcome = route === 'alerts' && tab === 'history' ? url.searchParams.get('outcome') : ''
  if (outcome) return '/workspace/incidents/' + encodeURIComponent(outcome)
  if (route.startsWith('incident-outcomes/')) return '/workspace/incidents/' + route.slice('incident-outcomes/'.length)
  if (route === 'changes' && url.searchParams.get('view') === 'versions') return '/workspace/changes#versions'
  if (route === 'settings' && url.hash === '#drill') return '/workspace/alerts'
  if (route === 'silences' && url.hash === '#maintenance') return '/workspace/maintenance'
  if (route === 'monitors' && url.hash === '#resources') return '/workspace/monitors?type=expiring'
  if (route === 'config' && url.hash === '#locations') return '/workspace/locations'
  if (route === 'config' && (url.hash === '#modules' || url.hash === '#targets')) return '/workspace/settings#probing'
  const paths: Record<string, string> = {
    capabilities: '/workspace/mcp',
    'incident-outcomes': '/workspace/incidents',
    'incident-episodes': '/workspace/incidents',
    config: '/workspace/changes#versions',
    'ssh-keys': '/workspace/account#ssh-keys',
    hooks: '/workspace/settings#notify',
  }
  const tabs: Record<string, Record<string, string>> = {
    members: { tokens: '/workspace/tokens', mcp: '/workspace/mcp', account: '/workspace/account', members: '/workspace/people', agents: '/workspace/agents' },
    credentials: { vault: '/workspace/credentials', history: '/workspace/credentials' },
    alerts: { history: '/workspace/incidents', silences: '/workspace/silences' },
    'status-pages': { maintenance: '/workspace/maintenance' },
    audit: { changes: '/workspace/changes', versions: '/workspace/changes#versions' },
    monitors: {
      locations: '/workspace/locations',
      modules: '/workspace/settings#probing',
      targets: '/workspace/settings#probing',
      http: '/workspace/monitors',
      heartbeats: '/workspace/monitors?type=heartbeats',
      resources: '/workspace/monitors?type=expiring',
    },
    settings: { general: '/workspace/settings#general', routing: '/workspace/settings#notify', notify: '/workspace/settings#notify', storage: '/workspace/settings#storage', drill: '/workspace/alerts' },
  }
  const found = paths[route] || (tab && tabs[route]?.[tab]) || ''
  return found && !found.includes('#') ? found + url.hash : found
}

// jump is what the older search finds by name: machines, agents, monitors and status pages.
export type JumpThing = { kind: string; name: string; sub?: string; href: string }

let jumpCache: { at: number; items: Promise<JumpThing[]> } | null = null

// jumpThings reads them at most every 30 seconds, for the palette's providers to share.
export function jumpThings(): Promise<JumpThing[]> {
  if (!jumpCache || Date.now() - jumpCache.at > 30_000) {
    const items = fetch('/console/api/v1/jump', { credentials: 'same-origin', headers: { Accept: 'application/json' } })
      .then(r => (r.ok ? r.json() : { items: [] }))
      .then((body: { items?: JumpThing[] }) => body.items ?? [])
      .catch(() => [] as JumpThing[])
    jumpCache = { at: Date.now(), items }
  }
  return jumpCache.items
}
