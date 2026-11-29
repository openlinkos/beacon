import { useSyncExternalStore } from 'react'
import type { ComponentProps } from 'react'

export const base = '/workspace/'
const pushEvent = 'beacon-navigation'

function subscribe(callback: () => void) {
  addEventListener('popstate', callback)
  addEventListener('hashchange', callback)
  addEventListener(pushEvent, callback)
  return () => {
    removeEventListener('popstate', callback)
    removeEventListener('hashchange', callback)
    removeEventListener(pushEvent, callback)
  }
}

export function useLocation() {
  return useSyncExternalStore(subscribe, () => location.href)
}

export function navigate(path: string, replace = false) {
  if (replace) history.replaceState(null, '', path)
  else history.pushState(null, '', path)
  dispatchEvent(new Event(pushEvent))
}

export function workspaceHref(href: string): string {
  if (!href) return ''
  if (href === '/console' || href === '/console/') return base
  if (href.startsWith('/console/people')) return '/workspace/members'
  if (href.startsWith('/console/agents/')) return '/workspace/agents?agent=' + encodeURIComponent(href.slice('/console/agents/'.length))
  if (href.startsWith('/console/agents')) return '/workspace/agents'
  if (href.startsWith('/console/tokens')) return '/workspace/tokens'
  if (href.startsWith('/console/account')) return '/workspace/account'
  if (href.startsWith('/console/capabilities')) return '/workspace/mcp'
  if (href.startsWith('/console/silences#maintenance')) return '/workspace/maintenance'
  if (href.startsWith('/console/silences')) return '/workspace/silences'
  if (href.startsWith('/console/incident-outcomes/')) return '/workspace/incidents/' + href.slice('/console/incident-outcomes/'.length)
  if (href.startsWith('/console/incident-outcomes') || href.startsWith('/console/incident-episodes')) return '/workspace/incidents'
  if (href.startsWith('/console/config#locations')) return '/workspace/locations'
  if (href.startsWith('/console/monitors#resources')) return '/workspace/monitors?type=expiring'
  if (href.startsWith('/console/changes')) return '/workspace/changes'
  if (href.startsWith('/console/config')) return '/workspace/changes?view=versions'
  if (href.startsWith('/console/hooks')) return '/workspace/settings#notify'
  if (href.startsWith('/console/sessions/') && !href.includes('/recording')) {
    return '/workspace/' + href.slice('/console/'.length)
  }
  if (/^\/console\/(?:sign-in|setup|join|reset|alerts|machines|monitors|sessions|status-pages|credentials|audit)(?:[/?#]|$)/.test(href)) {
    return base + href.slice('/console/'.length)
  }
  return href
}

export function Link({ href = '', onClick, ...props }: ComponentProps<'a'>) {
  const to = workspaceHref(href)
  return (
    <a
      {...props}
      href={to}
      onClick={event => {
        onClick?.(event)
        if (
          event.defaultPrevented ||
          !to.startsWith(base) ||
          event.button !== 0 ||
          props.target ||
          event.altKey ||
          event.ctrlKey ||
          event.metaKey ||
          event.shiftKey
        ) {
          return
        }
        event.preventDefault()
        const current = new URL(location.href)
        const target = new URL(to, current)
        if (current.pathname !== target.pathname || current.search !== target.search) window.scrollTo(0, 0)
        navigate(to)
      }}
    />
  )
}
