// What the popup and the options page share: asking the background, building elements, the icons and
// the toast.

import type { Message, Reply } from './types'

export async function ask<T>(msg: Message): Promise<Reply<T>> {
  try {
    const r = await chrome.runtime.sendMessage<Reply<T> | undefined>(msg)
    return r ?? { ok: false, code: 'error', error: 'no answer' }
  } catch (err) {
    return { ok: false, code: 'error', error: String(err) }
  }
}

type Attrs = Record<string, string | boolean | ((e: Event) => void) | undefined>

// h builds an element: attributes (on… are listeners; false and undefined leave one out) and children,
// strings as text. Text from Beacon only ever goes in as text.
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, attrs: Attrs = {}, ...children: (Node | string | null | false | undefined)[]): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag)
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === false) continue
    if (typeof v === 'function') el.addEventListener(k.slice(2).toLowerCase(), v)
    else if (v === true) el.setAttribute(k, '')
    else el.setAttribute(k, v)
  }
  for (const c of children) if (c !== null && c !== false && c !== undefined) el.append(c)
  return el
}

// The icons: static SVG of our own, never data from outside.
const paths: Record<string, string> = {
  mark: '<circle cx="12" cy="12" r="9.5" stroke="currentColor" stroke-width="1.6" opacity="0.28"/><circle cx="12" cy="12" r="5.5" stroke="currentColor" stroke-width="1.75" opacity="0.72"/><circle class="core" cx="12" cy="12" r="2.6" fill="currentColor" stroke="none"/>',
  user: '<circle cx="12" cy="8" r="4"/><path d="M4 21a8 8 0 0 1 16 0"/>',
  key: '<circle cx="7.5" cy="15.5" r="4.5"/><path d="m10.7 12.3 9.8-9.8M17 6l3 3M14.5 8.5l2 2"/>',
  clock: '<circle cx="12" cy="13" r="8"/><path d="M12 9v4l2.5 2.5M9 2h6"/>',
  settings: '<path d="M12.2 2h-.4a2 2 0 0 0-2 2v.2a2 2 0 0 1-1 1.7l-.4.3a2 2 0 0 1-2 0l-.2-.1a2 2 0 0 0-2.7.7l-.2.4a2 2 0 0 0 .7 2.7l.2.1a2 2 0 0 1 1 1.7v.5a2 2 0 0 1-1 1.7l-.2.1a2 2 0 0 0-.7 2.7l.2.4a2 2 0 0 0 2.7.7l.2-.1a2 2 0 0 1 2 0l.4.3a2 2 0 0 1 1 1.7v.2a2 2 0 0 0 2 2h.4a2 2 0 0 0 2-2v-.2a2 2 0 0 1 1-1.7l.4-.3a2 2 0 0 1 2 0l.2.1a2 2 0 0 0 2.7-.7l.2-.4a2 2 0 0 0-.7-2.7l-.2-.1a2 2 0 0 1-1-1.7v-.5a2 2 0 0 1 1-1.7l.2-.1a2 2 0 0 0 .7-2.7l-.2-.4a2 2 0 0 0-2.7-.7l-.2.1a2 2 0 0 1-2 0l-.4-.3a2 2 0 0 1-1-1.7V4a2 2 0 0 0-2-2z"/><circle cx="12" cy="12" r="3"/>',
  search: '<circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/>',
  globe: '<circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18"/>',
  lock: '<rect x="4" y="11" width="16" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
  qr: '<rect width="5" height="5" x="3" y="3" rx="1"/><rect width="5" height="5" x="16" y="3" rx="1"/><rect width="5" height="5" x="3" y="16" rx="1"/><path d="M21 16h-3a2 2 0 0 0-2 2v3M21 21v.01M12 7v3a2 2 0 0 1-2 2H7M3 12h.01M12 3h.01M12 16v.01M16 12h1M21 12v.01M12 21v-1"/>',
  passkey: '<circle cx="9" cy="7" r="4"/><path d="M3 21v-2a5 5 0 0 1 5-5h2M17 11a3 3 0 1 0 0 6 3 3 0 0 0 0-6ZM17 17v4M17 19h2"/>',
}

export function icon(name: keyof typeof paths & string, className = 'icon'): HTMLSpanElement {
  const span = document.createElement('span')
  span.className = className
  span.setAttribute('aria-hidden', 'true')
  span.innerHTML = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${paths[name]}</svg>`
  return span
}

let toastTimer: number | undefined

export function toast(text: string, tone: 'ok' | 'danger' = 'ok'): void {
  const el = document.getElementById('toast')
  if (!el) return
  el.textContent = text
  el.dataset.tone = tone
  el.hidden = false
  clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => { el.hidden = true }, tone === 'danger' ? 6000 : 2600)
}
