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

// workspaceHref keeps a link inside the console: an address under /console (from the API, or the chat)
// is the console's page of the same name, which the areas' redirects take on from there. A session's
// recording stays where it is.
export function workspaceHref(href: string): string {
  if (href === '/console' || href === '/console/') return base
  if (href.startsWith('/console/') && !href.includes('/recording')) return base + href.slice('/console/'.length)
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
