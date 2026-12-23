import { useEffect, useRef, useSyncExternalStore } from 'react'
import type { ComponentProps } from 'react'
import { arrive, move, moveBetween } from './lib/motion'
import { leave, stepping, unsaved } from './lib/panels'
import { addOpen, over, push, start, step as takeStep, waits } from './lib/steps'
import type { Entry } from './lib/steps'

export const base = '/workspace/'
const changeEvent = 'beacon-navigation'

start({ changed: () => dispatchEvent(new Event(changeEvent)), unsaved, leave })

function subscribe(callback: () => void) {
  addEventListener('hashchange', callback)
  addEventListener(changeEvent, callback)
  return () => {
    removeEventListener('hashchange', callback)
    removeEventListener(changeEvent, callback)
  }
}

// useBack makes the browser's Back close what is open over the page, as Escape does, rather than leave the page.
export function useBack(open: boolean, close: () => void) {
  const now = useRef(close)
  now.current = close
  useEffect(() => (open ? addOpen(() => now.current()) : undefined), [open])
}

export function useLocation() {
  return useSyncExternalStore(subscribe, () => location.href)
}

const inside = (pathname: string) => '/' + pathname.slice(base.length).replace(/\/$/, '')

// listAddress is the list that the object on show was opened from, with its filters: they wait in the browser's
// history, and the object's address has only its own.
export function listAddress(): URL | null {
  const from = (history.state as Entry | null)?.from
  if (!from) return null
  const list = new URL(from, location.href)
  return location.pathname.startsWith(list.pathname.replace(/\/$/, '') + '/') ? list : null
}

// navigate goes to an address; from a form with unsaved changes it asks first.
export function navigate(path: string, replace = false) {
  if (!replace) return leave(() => visit(path, false))
  visit(path, true)
}

function visit(path: string, replace: boolean) {
  if (!replace && waits(() => visit(path, false))) return
  const target = new URL(path, location.href)
  const to = target.pathname
  const between = to.startsWith(base) ? moveBetween(inside(location.pathname), inside(to)) : null
  const way = replace ? null : between
  const step = stepping() ?? way?.kind
  const go = () => {
    // the list is one step back, as it was, when its row was opened
    if (step === 'close' && listAddress()?.pathname === to) return arrive(takeStep(-1))
    if ((step === 'open' || step === 'close') && to !== location.pathname && target.search === location.search) path = to + target.hash // each keeps its own filters
    if (path === location.pathname + location.search + location.hash) replace = true // already there: a second click adds no step
    if (step === 'close') over(path, null)
    else if (replace || step === 'swap') over(path) // a filter changed beside what is open, or another of its list
    else push(path, step === 'open' ? location.pathname + location.search : undefined)
  }
  if (way) move(way.kind, go, way.way, way.down)
  else go()
}

// workspaceHref keeps a link inside the console: an address under /console (from the API, or the chat)
// is the console's page of the same name, which the areas' redirects take on from there. A session's
// recording stays where it is.
function workspaceHref(href: string): string {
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
