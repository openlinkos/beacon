// What stays while the person goes from page to page: the place where an object's page opens over the list it
// was chosen from (ui/Page.tsx's ObjectPage), and the terminals open on machines, which keep their sessions and
// their screens. The machines' page shows both the list and the terminals: /machines is the list, /terminal
// the terminal last chosen.
import { useSyncExternalStore } from 'react'
import { leave, openRow, shut } from './panels'
import { href, navigate, workspacePath } from './router'
import type { TerminalEvent } from '../ui/Terminal'

let place: HTMLElement | null = null
const placeListeners = new Set<() => void>()

// setPlace is the frame saying where an object's page goes; none outside the console's frame.
export function setPlace(el: HTMLElement | null) {
  place = el
  for (const l of placeListeners) l()
}

export function usePlace(): HTMLElement | null {
  return useSyncExternalStore(l => { placeListeners.add(l); return () => { placeListeners.delete(l) } }, () => place)
}

// OpenTerminal is a terminal open on a machine as one of its accounts: a tab, and the state of its session.
export type OpenTerminal = {
  id: number
  machine: string
  account: string
  key: number // changes to connect again
  event: TerminalEvent
  label?: string // a name the person gave it
}

type Terminals = {
  started: boolean // one was opened since the page was loaded: the terminals stay from then on
  waiting: boolean // one was asked for, and opens once the machines are read
  open: OpenTerminal[]
  active: number // the one shown, 0 for none
  went: number // how many times the person went to one, which then takes the keyboard
}

type Request = { machine: string; account?: string; another?: boolean }

let terminals: Terminals = { started: false, waiting: false, open: [], active: 0, went: 0 }
let requests: Request[] = []
const terminalListeners = new Set<() => void>()

export function setTerminals(change: Partial<Terminals> | ((t: Terminals) => Partial<Terminals>)) {
  terminals = { ...terminals, ...(typeof change === 'function' ? change(terminals) : change) }
  for (const l of terminalListeners) l()
}

export function useTerminals(): Terminals {
  return useSyncExternalStore(l => { terminalListeners.add(l); return () => { terminalListeners.delete(l) } }, () => terminals)
}

// toTerminals shows the terminals: from the list as a row's object opens, so that Back returns to the list.
function toTerminals() {
  const at = workspacePath(location.pathname) ?? ''
  const go = () => navigate(href('/terminal'))
  if (at === '/machines' || at.startsWith('/machines/')) openRow(at === '/machines' ? 'open' : 'swap', go)
  else if (at !== '/terminal') go()
}

// toMachines goes back to the list, at its address with its filters; the sessions go on.
export function toMachines(address: string) {
  shut(() => navigate(href(address)))
}

// openTerminal goes to the terminal open on each machine, or opens one; another opens one in any case.
export function openTerminal(machines: string | string[], account?: string, another?: boolean) {
  leave(() => {
    requests = [...requests, ...[machines].flat().map(machine => ({ machine, account, another }))]
    setTerminals({ started: true, waiting: true })
    toTerminals()
  })
}

// takeRequests gives the terminals asked for since the last time, once.
export function takeRequests(): Request[] {
  const out = requests
  requests = []
  return out
}

export function showTerminal(id: number) {
  leave(() => {
    setTerminals(t => ({ active: id, went: t.went + 1 }))
    toTerminals()
  })
}

// closeTerminal ends a terminal's session and closes its tab; the one beside it is shown next.
export function closeTerminal(id: number) {
  leave(() => setTerminals(t => {
    const at = t.open.findIndex(x => x.id === id)
    const open = t.open.filter(x => x.id !== id)
    return { open, active: t.active === id ? open[Math.min(at, open.length - 1)]?.id ?? 0 : t.active }
  }))
}

// The terminals are drawn into one element of their own, which the machines' page takes into its place and
// gives back: an element that moves keeps its screen, where one drawn again would lose it.
let screen: HTMLElement | null = null
let home: HTMLElement | null = null

export function terminalScreen(): HTMLElement {
  if (!screen) {
    screen = document.createElement('div')
    screen.className = 'terminals'
  }
  return screen
}

function put(to: HTMLElement | null) {
  const el = terminalScreen()
  if (!to || el.parentElement === to) return
  if (el.isConnected && to.isConnected && 'moveBefore' in to) (to.moveBefore as (node: Node, before: Node | null) => void)(el, null)
  else to.append(el)
}

// keepScreen is where the terminals wait, out of sight, while no page shows them (a ref).
export function keepScreen(el: HTMLElement | null) {
  home = el
  if (!terminalScreen().isConnected) put(el)
}

// takeScreen is where the page shows them (a ref).
export function takeScreen(el: HTMLElement | null) {
  put(el ?? home)
}
