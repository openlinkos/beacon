// The extension's side of passkeys in a page: a content script in the top frame's isolated world,
// registered with passkeys-page.ts while the person has Beacon for passkeys switched on. It passes the
// page script's requests to the background, which settles them with the person, and passes the answers
// back. It holds no credential and calls no server; the background learns the page's origin from the
// browser, not from here.

import type { PasskeyAnswer, PasskeyCreateOptions, PasskeyGetOptions, Reply } from './types'

const tag = 'beacon-passkeys'
const notAllowed: PasskeyAnswer = { kind: 'error', name: 'NotAllowedError', message: 'The operation either timed out or was not allowed.' }

// waiting are the requests the background is settling with the person: by its id, the page's id for it
// and the timer that gives up when the site's timeout passes.
const waiting = new Map<string, { page: string; timer: number }>()

function answer(page: string, a: PasskeyAnswer): void {
  window.postMessage({ tag, dir: 'answer', id: page, answer: a }, location.origin)
}

function forget(request: string): void {
  const w = waiting.get(request)
  if (!w) return
  window.clearTimeout(w.timer)
  waiting.delete(request)
}

async function start(page: string, kind: 'create' | 'get', options: PasskeyCreateOptions | PasskeyGetOptions): Promise<void> {
  let r: Reply<{ request?: string; answer?: PasskeyAnswer }>
  try {
    r = (await chrome.runtime.sendMessage<Reply<{ request?: string; answer?: PasskeyAnswer }>>({ type: 'passkeyRequest', kind, options })) ??
      { ok: false, code: 'error', error: '' }
  } catch {
    r = { ok: false, code: 'error', error: '' }
  }
  // When the extension cannot help, the browser's own authenticator answers, as without the extension.
  if (!r.ok || r.value.answer || !r.value.request) {
    answer(page, r.ok && r.value.answer ? r.value.answer : { kind: 'fallback' })
    return
  }
  const request = r.value.request
  const timeout = Math.min(Math.max(Number(options.timeout) || 300_000, 30_000), 600_000)
  const timer = window.setTimeout(() => {
    forget(request)
    void chrome.runtime.sendMessage({ type: 'passkeyCancel', request }).catch(() => {})
    answer(page, notAllowed)
  }, timeout)
  waiting.set(request, { page, timer })
}

window.addEventListener('message', e => {
  if (e.source !== window) return
  const d = e.data as { tag?: string; dir?: string; id?: string; kind?: string; options?: PasskeyCreateOptions | PasskeyGetOptions } | null
  if (!d || d.tag !== tag || typeof d.id !== 'string') return
  if (d.dir === 'ask' && (d.kind === 'create' || d.kind === 'get') && d.options && typeof d.options === 'object') {
    void start(d.id, d.kind, d.options)
  } else if (d.dir === 'abort') {
    for (const [request, w] of waiting) {
      if (w.page !== d.id) continue
      forget(request)
      void chrome.runtime.sendMessage({ type: 'passkeyCancel', request }).catch(() => {})
    }
  }
})

chrome.runtime.onMessage.addListener((msg: { type?: string; request?: string; answer?: PasskeyAnswer }) => {
  if (msg?.type !== 'passkeyResult' || typeof msg.request !== 'string' || !msg.answer) return
  const w = waiting.get(msg.request)
  if (!w) return
  forget(msg.request)
  answer(w.page, msg.answer)
})
