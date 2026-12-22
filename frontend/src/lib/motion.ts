// How the console moves. One rule for all of it: a movement says where something came from or where it
// went, takes under a third of a second, gives way to the next, and never keeps anyone waiting. What is
// done with the keyboard does not move at all, nor does anything for whoever asked their system for less.
//
//   page    another page: from the side its function lies on in the bar, or from above or below in the menu
//   open    an object's page opened from a list: its name travels to the head of the page, which rises after it
//   swap    another object of the same list
//   close   back to the list
//   theme   light and dark: the new one spreads from the button pressed
import { flushSync } from 'react-dom'
import { pending } from './api'

export type Move = 'page' | 'open' | 'swap' | 'close' | 'theme'

let byPointer = false
let pointed: Element | null = null
let origin = { x: 0, y: 0 }
let early = false // the press came while something was still moving
if (typeof window !== 'undefined') {
  addEventListener('pointerdown', e => {
    byPointer = true
    pointed = e.target as Element
    origin = { x: e.clientX, y: e.clientY }
    early = running !== null
    running?.skipTransition()
  }, true)
  // What moves takes no press: the browser gives it to whatever lies behind. The movement ends there and
  // then, and the press goes to what the person saw under the pointer.
  addEventListener('click', e => {
    if (!early || !e.isTrusted || e.detail === 0) return
    early = false
    if (Math.hypot(e.clientX - origin.x, e.clientY - origin.y) > 6) return
    const meant = document.elementFromPoint(e.clientX, e.clientY)
    if (!meant || meant === e.target || !(e.target as Element).contains(meant)) return
    e.stopPropagation()
    e.preventDefault()
    pointed = meant
    meant.closest<HTMLElement>('input, textarea, select, button, a, [tabindex]')?.focus({ preventScroll: true })
    meant.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, view: window, detail: 1, clientX: e.clientX, clientY: e.clientY, ctrlKey: e.ctrlKey, metaKey: e.metaKey, shiftKey: e.shiftKey, altKey: e.altKey }))
  }, true)
  addEventListener('keydown', () => { byPointer = false }, true)
}

export function still(): boolean {
  return matchMedia('(prefers-reduced-motion: reduce)').matches
}

// The pages in the menu's order, a list for each function, which say from where one comes in (the shell sets
// them).
let order: string[] = []
let group: number[] = []
export function setOrder(groups: string[][]) {
  order = groups.flat()
  group = groups.flatMap((g, i) => g.map(() => i))
}

function pageOf(path: string): number {
  let at = -1
  let length = -1
  order.forEach((p, i) => { if ((path === p || path.startsWith(p === '/' ? '//' : p + '/')) && p.length > length) { at = i; length = p.length } })
  return at
}

// moveBetween is how the console goes from one address to another.
export function moveBetween(from: string, to: string): { kind: Move; way: number; down?: boolean } | null {
  if (from === to) return null
  const a = pageOf(from)
  const b = pageOf(to)
  if (a !== b || a < 0) return { kind: 'page', way: Math.sign(b - a) || 1, down: group[a] === group[b] }
  if (order[a] === from) return { kind: 'open', way: 1 }
  if (order[a] === to) return { kind: 'close', way: -1 }
  return { kind: 'swap', way: 1 }
}

let running: ViewTransition | null = null
let arriving: Promise<unknown> | null = null // a step back in the browser's history, which comes a moment later
let changing = false // a movement is making its change: what that sets off belongs to it

// subject is the name the person pointed at, in the row that opens: it travels to the object's page.
const subjects = 'td[data-primary] :is(strong, .data-title, a), .now-row strong'
const head = () => [...document.querySelectorAll('.object-page .object-name h1')].at(-1) // an object's page may lie over another's

function name(el: Element | null | undefined, value: string) {
  if (el instanceof HTMLElement) el.style.viewTransitionName = value
}

export function arrive(at: Promise<unknown>) {
  arriving = at
}

// move makes change, which updates the page at once, and shows how it got there.
export function move(kind: Move, change: () => void, way = 1, down = false) {
  if (changing) return change()
  const make = () => {
    changing = true
    try { change() } finally { changing = false }
  }
  if (!byPointer || !document.startViewTransition || document.visibilityState !== 'visible' || still()) {
    make()
    return
  }
  const root = document.documentElement
  running?.skipTransition()
  const row = kind === 'open' ? pointed?.closest('li, tr, a')?.querySelector(subjects) : null
  root.dataset.move = kind
  root.style.setProperty('--across', String(down ? 0 : way))
  root.style.setProperty('--along', String(down ? way : 0))
  root.style.setProperty('--from-x', origin.x + 'px')
  root.style.setProperty('--from-y', origin.y + 'px')
  name(row, 'subject')
  const t = document.startViewTransition(async () => {
    const from = document.querySelector('.object-page')
    flushSync(make)
    await arriving
    arriving = null
    // a dialog comes by itself, and nothing else moves for it
    if (kind !== 'page' && kind !== 'theme' && !from && !document.querySelector('.object-page')) { name(row, ''); return queueMicrotask(() => t.skipTransition()) }
    await settled(kind === 'theme' ? 0 : 160)
    name(row, '')
    if (row) name(head(), 'subject')
  })
  running = t
  const done = () => {
    name(head(), '')
    if (running !== t) return
    running = null
    delete root.dataset.move
  }
  t.finished.then(done, done)
  t.ready.catch(() => undefined) // another movement took its place
}

// settled waits for the first answers a new page asked for, so that it comes in with what it shows, not
// with its placeholders; no longer than ms.
async function settled(ms: number) {
  const end = performance.now() + ms
  await new Promise(r => setTimeout(r, 0))
  while (pending() > 0 && performance.now() < end) await new Promise(r => setTimeout(r, 8))
  if (ms) await new Promise(r => setTimeout(r, 0))
}
