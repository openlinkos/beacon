// The console's router: history API paths under /workspace, with params (/monitors/:id), back and
// forward, <Link> and navigate(). Each area declares its routes, redirects, navigation items and command
// palette providers in one module (frontend/src/areas/<area>/index.tsx), which main.tsx registers:
//
//   export const monitoring: Area = {
//     id: 'monitoring',
//     nav: [{ group: 'monitoring', items: [{ key: 'monitors', label: msg('Monitors'), path: '/monitors', icon: 'activity', scope: 'status:read' }] }],
//     routes: [{ path: '/monitors', render: () => <MonitorsPage /> }, { path: '/monitors/:id', render: ({ params }) => <MonitorPage id={params.id} /> }],
//     redirects: [{ from: '/checks/:id', to: '/monitors/:id' }],
//     palette: [monitorsProvider],
//   }
//
// Paths are relative to /workspace unless a route says absolute (a public page such as /send/:id); a
// route with shell: false renders without the console's frame (sidebar, top bar), and public: true
// renders without signing in.
import type { ComponentType, ReactNode } from 'react'
import { base, Link, navigate, useLocation } from '../navigation'
import type { Me } from './session'
import type { PaletteProvider } from '../ui/CommandPalette'

export { Link, navigate, useLocation }

type Params = Record<string, string>

type RouteContext = {
  params: Params
  query: URLSearchParams
  hash: string
  path: string // the path matched, without /workspace
}

type RouteDef = {
  path: string // '/groups', '/groups/:name'; '*' at the end matches the rest ('/files/*')
  render: (ctx: RouteContext) => ReactNode
  scope?: string // 'a|b': whoever lacks all of them is told the page is not theirs
  absolute?: boolean // path is from the site's root, not /workspace
  shell?: boolean // false: without the console's frame
  public?: boolean // true: shown without signing in (implies shell: false)
}

type Redirect = { from: string; to: string } // to may use the params of from: /members/:name -> /people/:name

export type NavItem = {
  key: string
  label: string // English, marked with msg(); shown with t()
  path: string // under /workspace; the item is current on it and below it
  icon: string
  scope?: string // 'a|b'; the item shows only to whoever has one of them
  when?: (me: Me) => boolean // any other condition, such as a person rather than a token
  badge?: ComponentType // a count beside the label, which reads its own data
  order?: number // its place in a group that several areas fill; the rest keep the areas' order
}

export type NavGroupKey = 'top' | 'monitoring' | 'machines' | 'vault' | 'audit' | 'administration'

export type Area = {
  id: string
  nav?: { group: NavGroupKey; items: NavItem[] }[]
  routes: RouteDef[]
  redirects?: Redirect[]
  palette?: PaletteProvider[]
}

type Compiled = { re: RegExp; names: string[] }
const compiled = new Map<string, Compiled>()

function compile(pattern: string): Compiled {
  let c = compiled.get(pattern)
  if (!c) {
    const names: string[] = []
    const source = pattern
      .replace(/\/+$/, '')
      .split('/')
      .map(part => {
        if (part === '*') {
          names.push('*')
          return '(.*)'
        }
        if (part.startsWith(':')) {
          names.push(part.slice(1))
          return '([^/]+)'
        }
        return part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
      })
      .join('/')
    c = { re: new RegExp('^' + (source || '') + '/?$'), names }
    compiled.set(pattern, c)
  }
  return c
}

// matchPath matches path ('/groups/ops') against pattern ('/groups/:name'), giving the params decoded.
function matchPath(pattern: string, path: string): Params | null {
  const { re, names } = compile(pattern)
  const m = re.exec(path)
  if (!m) return null
  const params: Params = {}
  names.forEach((name, i) => {
    try {
      params[name] = decodeURIComponent(m[i + 1])
    } catch {
      params[name] = m[i + 1]
    }
  })
  return params
}

// fillPath puts params into a pattern: fillPath('/people/:name', {name: 'a b'}) is /people/a%20b.
function fillPath(pattern: string, params: Params): string {
  return pattern.replace(/:([A-Za-z0-9_]+)|\*/g, (whole, name?: string) => {
    if (whole === '*') return params['*'] ?? ''
    return encodeURIComponent(params[name!] ?? '')
  })
}

// workspacePath is the path under /workspace for a full pathname, or null outside it.
export function workspacePath(pathname: string): string | null {
  if (pathname === base.slice(0, -1)) return '/'
  if (!pathname.startsWith(base)) return null
  return '/' + pathname.slice(base.length).replace(/\/$/, '')
}

// href is the full address of a path under /workspace.
export function href(path: string): string {
  return base + path.replace(/^\/+/, '')
}

// fullURL is an address Beacon handed out as a path (it does without a public address setting) as the
// whole address on this site, for a link that is sent to someone or used elsewhere.
export function fullURL(url: string): string {
  return url.startsWith('/') && !url.startsWith('//') ? location.origin + url : url
}

export type Match = { route: RouteDef; ctx: RouteContext }

// resolve finds the route for a location among areas, first area first, first route first.
export function resolve(areas: Area[], url: URL): Match | null {
  const inside = workspacePath(url.pathname)
  for (const area of areas) {
    for (const route of area.routes) {
      const path = route.absolute ? url.pathname : inside
      if (path === null) continue
      const params = matchPath(route.path, path === '' ? '/' : path)
      if (params) return { route, ctx: { params, query: url.searchParams, hash: url.hash, path } }
    }
  }
  return null
}

// redirectFor is where an older address now lives, if it moved.
export function redirectFor(areas: Area[], url: URL): string | null {
  const inside = workspacePath(url.pathname)
  if (inside === null) return null
  for (const area of areas) {
    for (const r of area.redirects ?? []) {
      const params = matchPath(r.from, inside)
      if (params) return href(fillPath(r.to, params)) + url.search + url.hash
    }
  }
  return null
}

// setQuery changes the current address's query (filters, sort, page) without a new history entry
// unless push says so; a value of '' or null removes the key.
export function setQuery(changes: Record<string, string | null>, push = false) {
  const url = new URL(location.href)
  for (const [k, v] of Object.entries(changes)) {
    if (v === null || v === '') url.searchParams.delete(k)
    else url.searchParams.set(k, v)
  }
  const next = url.pathname + url.search + url.hash
  if (next !== location.pathname + location.search + location.hash) navigate(next, !push)
}

// useQueryParam is one query parameter of the current address.
export function useQueryParam(name: string): string {
  return new URL(useLocation()).searchParams.get(name) ?? ''
}
