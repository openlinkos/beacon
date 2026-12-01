// The background: it holds the browser's credential for Beacon (a device credential, lbd_…) and makes
// every call to Beacon. The popup, the options page and the content script ask it with messages
// (types.ts); the content script never sees the credential and gets only what it fills.
//
// The credential lives in the extension's own IndexedDB, which pages and content scripts cannot open;
// the address and the settings in chrome.storage.local; a connection under way (the PKCE verifier) in
// chrome.storage.session, which ends with the browser.

import { fillLogin } from './fill'
import { inlineOrigins, normaliseOrigin } from './origin'
import type { Device, FillResult, InlineFillResult, Item, Message, Reply, Revealed, State, User } from './types'

type Credential = { origin: string; token: string; expires: string; user: User; device: Device }
type Pending = { origin: string; verifier: string; state: string; tabId?: number; started: number }

const pendingKey = 'pendingConnect'
const errorKey = 'connectError'
const clearAlarm = 'clear-clipboard'
const inlineID = 'beacon-inline'
const pendingFor = 15 * 60_000

class Failure extends Error {
  constructor(readonly code: string, message = code) {
    super(message)
  }
}

// ---- the credential, in the extension's IndexedDB

let cached: Credential | null | undefined

function database(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open('beacon-extension', 1)
    req.onupgradeneeded = () => req.result.createObjectStore('kv')
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

async function kv<T>(mode: IDBTransactionMode, run: (store: IDBObjectStore) => IDBRequest): Promise<T> {
  const db = await database()
  try {
    return await new Promise<T>((resolve, reject) => {
      const req = run(db.transaction('kv', mode).objectStore('kv'))
      req.onsuccess = () => resolve(req.result as T)
      req.onerror = () => reject(req.error)
    })
  } finally {
    db.close()
  }
}

async function credential(): Promise<Credential | null> {
  if (cached === undefined) cached = (await kv<Credential | undefined>('readonly', s => s.get('credential'))) ?? null
  return cached
}

async function saveCredential(c: Credential): Promise<void> {
  await kv('readwrite', s => s.put(c, 'credential'))
  cached = c
}

async function forget(): Promise<void> {
  await kv('readwrite', s => s.delete('credential'))
  cached = null
  broadcast()
}

function broadcast(): void {
  chrome.runtime.sendMessage({ type: 'changed' } satisfies Message).catch(() => {})
}

// ---- Beacon's API

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const cred = await credential()
  if (!cred) throw new Failure('not_connected')
  const headers: Record<string, string> = { Authorization: 'Bearer ' + cred.token, Accept: 'application/json' }
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  let res: Response
  try {
    res = await fetch(cred.origin + path, {
      method, headers, body: body === undefined ? undefined : JSON.stringify(body),
      credentials: 'omit', cache: 'no-store', redirect: 'error',
    })
  } catch (err) {
    throw new Failure('network', String(err))
  }
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => ({})) as { code?: string; error?: string }
  if (!res.ok) {
    const code = data.code || 'http_' + res.status
    if (res.status === 401) await forget()
    throw new Failure(code, data.error || res.statusText)
  }
  return data as T
}

const itemsPath = '/api/v1/vault/items'

// pageAddress is the address Beacon matches a page by: without its fragment (which may carry a page's
// tokens and never reaches its own server) and without credentials in it.
function pageAddress(url: string): string {
  const u = new URL(url)
  u.hash = ''
  u.username = ''
  u.password = ''
  return u.href
}

async function matches(url: string): Promise<Item[]> {
  if (!/^https?:\/\//i.test(url)) return []
  const out = await call<{ items: Item[] }>('GET', itemsPath + '?' + new URLSearchParams({ uri: pageAddress(url), type: 'login' }))
  return out.items.filter(i => i.type === 'login')
}

async function search(query: string): Promise<Item[]> {
  const q = new URLSearchParams({ type: 'login' })
  if (query.trim()) q.set('search', query.trim())
  const out = await call<{ items: Item[] }>('GET', itemsPath + '?' + q)
  return out.items.filter(i => i.type === 'login')
}

function reveal(id: string, field: 'password' | 'totp', purpose: 'copy' | 'fill', password?: string): Promise<Revealed> {
  return call<Revealed>('POST', itemsPath + '/' + encodeURIComponent(id) + '/reveal', { field, purpose, ...(password ? { password } : {}) })
}

function fillable(i: Item): boolean {
  return i.permission !== 'view_without_secrets'
}

// ---- connecting: PKCE, with the code handed to the tab the extension opened

function base64url(bytes: Uint8Array): string {
  let s = ''
  for (const b of bytes) s += String.fromCharCode(b)
  return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

function random(n: number): string {
  return base64url(crypto.getRandomValues(new Uint8Array(n)))
}

async function challengeOf(verifier: string): Promise<string> {
  return base64url(new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(verifier))))
}

// deviceName is how Beacon lists this browser: the browser and the system.
function deviceName(): string {
  const ua = navigator.userAgent
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /OPR\//.test(ua) ? 'Opera' : /Chrome\//.test(ua) ? 'Chrome' : 'Browser'
  const system = /Macintosh|Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /CrOS/.test(ua) ? 'ChromeOS' : /Android/.test(ua) ? 'Android' : /Linux/.test(ua) ? 'Linux' : ''
  return system ? `${browser} on ${system}` : browser
}

async function connect(input: string): Promise<void> {
  const origin = normaliseOrigin(input)
  if (!origin) throw new Failure('bad_address')
  const verifier = random(32)
  const state = random(16)
  const challenge = await challengeOf(verifier)
  await chrome.storage.local.set({ origin })
  await chrome.storage.session.remove(errorKey)
  await chrome.storage.session.set({ [pendingKey]: { origin, verifier, state, started: Date.now() } satisfies Pending })
  const url = origin + '/workspace/connect-extension?' + new URLSearchParams({ challenge, state, name: deviceName() })
  const tab = await chrome.tabs.create({ url })
  const { [pendingKey]: p } = await chrome.storage.session.get(pendingKey)
  if (p && p.state === state) await chrome.storage.session.set({ [pendingKey]: { ...p, tabId: tab.id } })
  broadcast()
}

const exchanging = new Set<string>()

// onTabURL finishes a connection when the console sends the tab to …/connect-extension/done#code=…&state=…
// (or #error=…): the state must be this connection's, and the code goes back with the verifier.
async function onTabURL(tabId: number, url: string): Promise<void> {
  const { [pendingKey]: p } = await chrome.storage.session.get(pendingKey) as { [pendingKey]?: Pending }
  if (!p) return
  if (Date.now() - p.started > pendingFor) {
    await chrome.storage.session.remove(pendingKey)
    return
  }
  if (!url.startsWith(p.origin + '/workspace/connect-extension/done')) return
  const answer = new URLSearchParams(new URL(url).hash.slice(1))
  if (answer.get('state') !== p.state || exchanging.has(p.state)) return
  exchanging.add(p.state)
  try {
    await chrome.storage.session.remove(pendingKey)
    const code = answer.get('code')
    if (!code) {
      await chrome.storage.session.set({ [errorKey]: answer.get('error') || 'access_denied' })
      return
    }
    const res = await fetch(p.origin + '/api/v1/devices/token', {
      method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify({ code, code_verifier: p.verifier }), credentials: 'omit', cache: 'no-store', redirect: 'error',
    })
    const data = await res.json().catch(() => ({})) as { token?: string; expires?: string; user?: User; device?: Device; code?: string }
    if (!res.ok || !data.token?.startsWith('lbd_') || !data.user || !data.device) {
      await chrome.storage.session.set({ [errorKey]: data.code || 'http_' + res.status })
      return
    }
    await saveCredential({ origin: p.origin, token: data.token, expires: data.expires ?? data.device.expires, user: data.user, device: data.device })
    chrome.tabs.remove(tabId).catch(() => {})
  } catch {
    await chrome.storage.session.set({ [errorKey]: 'network' })
  } finally {
    exchanging.delete(p.state)
    broadcast()
  }
}

chrome.tabs.onUpdated.addListener((tabId, info, tab) => {
  const url = info.url ?? (info.status === 'complete' ? tab.url : undefined)
  if (url && url.includes('/workspace/connect-extension/done')) void onTabURL(tabId, url)
})

async function state(): Promise<State> {
  const cred = await credential()
  const local = await chrome.storage.local.get(['origin', 'inlineIcon'])
  const session = await chrome.storage.session.get([pendingKey, errorKey])
  const pending = session[pendingKey] as Pending | undefined
  return {
    origin: cred?.origin ?? local.origin ?? '',
    connected: !!cred,
    connecting: !cred && !!pending && Date.now() - pending.started < pendingFor,
    connectError: session[errorKey],
    user: cred?.user,
    device: cred?.device,
    inlineIcon: !!local.inlineIcon,
  }
}

async function refresh(): Promise<State> {
  const cred = await credential()
  if (cred) {
    try {
      const out = await call<{ device: Device; user: User }>('GET', '/api/v1/devices/current')
      await saveCredential({ ...cred, device: out.device, user: out.user, expires: out.device.expires })
    } catch (err) {
      if (!(err instanceof Failure) || err.code !== 'network') throw err
    }
  }
  return state()
}

async function disconnect(): Promise<void> {
  try {
    await call('DELETE', '/api/v1/devices/current')
  } catch {
    // ended already, or Beacon is out of reach: forget it here either way
  }
  await forget()
}

// ---- filling

async function fill(tabId: number, url: string, id: string, password?: string): Promise<FillResult> {
  let tab: chrome.tabs.Tab
  try {
    tab = await chrome.tabs.get(tabId)
  } catch {
    throw new Failure('no_access')
  }
  if (!tab.url) throw new Failure('no_access')
  const origin = new URL(url).origin
  if (new URL(tab.url).origin !== origin) throw new Failure('page_changed')
  const r = await reveal(id, 'password', 'fill', password)
  let results: chrome.scripting.InjectionResult<{ filled: boolean }>[]
  try {
    results = await chrome.scripting.executeScript({
      target: { tabId, frameIds: [0] },
      func: fillLogin,
      args: [r.login?.username ?? '', r.login?.password ?? '', origin],
    })
  } catch {
    throw new Failure('no_access')
  }
  return { filled: !!results[0]?.result?.filled }
}

function openPopup(tabId: number, item?: string): Promise<unknown> {
  const q = new URLSearchParams({ tab: String(tabId) })
  if (item) q.set('item', item)
  return chrome.windows.create({ url: chrome.runtime.getURL('popup.html?' + q), type: 'popup', width: 380, height: 600, focused: true })
}

// The keyboard shortcut fills the one login for an https page at once; anything else opens the popup
// in a window, to choose, confirm or enter the password.
async function fillCommand(tab?: chrome.tabs.Tab): Promise<void> {
  if (!tab?.id) [tab] = await chrome.tabs.query({ active: true, lastFocusedWindow: true })
  if (!tab?.id) return
  if (!(await credential())) {
    await chrome.runtime.openOptionsPage()
    return
  }
  const url = tab.url ?? ''
  if (!url.startsWith('https://')) {
    await openPopup(tab.id)
    return
  }
  let found: Item[]
  try {
    found = (await matches(url)).filter(fillable)
  } catch {
    await openPopup(tab.id)
    return
  }
  if (found.length !== 1 || found[0].reprompt) {
    await openPopup(tab.id, found.length === 1 ? found[0].id : undefined)
    return
  }
  try {
    if (!(await fill(tab.id, url, found[0].id)).filled) await openPopup(tab.id)
  } catch {
    await openPopup(tab.id, found[0].id)
  }
}

chrome.commands.onCommand.addListener((command, tab) => {
  if (command === 'fill-login') void fillCommand(tab)
})

// ---- the icon in login fields: a content script registered only while the person wants it

async function setInline(on: boolean): Promise<void> {
  await chrome.storage.local.set({ inlineIcon: on })
  await reconcileInline()
}

async function reconcileInline(): Promise<void> {
  const { inlineIcon } = await chrome.storage.local.get('inlineIcon')
  const allowed = await chrome.permissions.contains({ origins: inlineOrigins })
  const registered = await chrome.scripting.getRegisteredContentScripts({ ids: [inlineID] })
  if (inlineIcon && allowed && registered.length === 0) {
    await chrome.scripting.registerContentScripts([{ id: inlineID, matches: inlineOrigins, js: ['content.js'], runAt: 'document_idle', allFrames: false }])
  } else if ((!inlineIcon || !allowed) && registered.length > 0) {
    await chrome.scripting.unregisterContentScripts({ ids: [inlineID] })
  }
  if (inlineIcon && !allowed) await chrome.storage.local.set({ inlineIcon: false })
}

void reconcileInline().catch(() => {})

// inlineFill fills, from the icon's menu, only a login that matches the page the menu is on.
async function inlineFill(sender: chrome.runtime.MessageSender, id: string): Promise<InlineFillResult> {
  const tabId = sender.tab?.id
  const url = sender.tab?.url ?? sender.url ?? ''
  if (tabId === undefined || sender.frameId !== 0 || !/^https?:\/\//.test(url)) throw new Failure('no_access')
  const item = (await matches(url)).find(i => i.id === id)
  if (!item || !fillable(item)) throw new Failure('vault.denied')
  if (!url.startsWith('https://') || item.reprompt) {
    await openPopup(tabId, id)
    return { filled: false, opened: true }
  }
  try {
    return await fill(tabId, url, id)
  } catch (err) {
    if (err instanceof Failure && (err.code === 'vault.reauth_required' || err.code === 'vault.password_wrong')) {
      await openPopup(tabId, id)
      return { filled: false, opened: true }
    }
    throw err
  }
}

// ---- the clipboard, cleared 30 seconds after a secret is copied

function clearHere(): void {
  const onCopy = (e: ClipboardEvent) => {
    e.clipboardData?.setData('text/plain', '')
    e.preventDefault()
  }
  document.addEventListener('copy', onCopy)
  try {
    document.execCommand('copy')
  } finally {
    document.removeEventListener('copy', onCopy)
  }
}

async function clearClipboard(): Promise<void> {
  if (typeof chrome.offscreen?.createDocument === 'function') {
    try {
      await chrome.offscreen.createDocument({ url: 'offscreen.html', reasons: ['CLIPBOARD'], justification: 'Clear a copied password from the clipboard.' })
    } catch {
      // open already
    }
    await chrome.runtime.sendMessage({ type: 'offscreenClear', target: 'offscreen' } satisfies Message).catch(() => {})
    await chrome.offscreen.closeDocument().catch(() => {})
    return
  }
  // Firefox: the background is a page with a document of its own.
  try {
    await navigator.clipboard.writeText('')
  } catch {
    clearHere()
  }
}

chrome.alarms.onAlarm.addListener(alarm => {
  if (alarm.name === clearAlarm) void clearClipboard()
})

// ---- messages

const extensionURL = chrome.runtime.getURL('')
const fromPage: Message['type'][] = ['inlineMatches', 'inlineFill', 'openPopup']

async function handle(msg: Message, sender: chrome.runtime.MessageSender): Promise<unknown> {
  const own = (sender.url ?? '').startsWith(extensionURL)
  if (!own && !fromPage.includes(msg.type)) throw new Failure('forbidden')
  switch (msg.type) {
    case 'state':
      return state()
    case 'refresh':
      return refresh()
    case 'connect':
      return connect(msg.origin)
    case 'cancelConnect':
      await chrome.storage.session.remove([pendingKey, errorKey])
      broadcast()
      return null
    case 'disconnect':
      return disconnect()
    case 'matches':
      return matches(msg.url)
    case 'search':
      return search(msg.query)
    case 'verify':
      return call('POST', '/api/v1/vault/verify', { password: msg.password })
    case 'reveal':
      return reveal(msg.id, msg.field, msg.purpose, msg.password)
    case 'fill':
      return fill(msg.tabId, msg.url, msg.id, msg.password)
    case 'clearClipboardLater':
      await chrome.alarms.create(clearAlarm, { when: Date.now() + 30_000 })
      return null
    case 'setInline':
      return setInline(msg.on)
    case 'inlineMatches': {
      const url = sender.tab?.url ?? sender.url ?? ''
      if (sender.frameId !== 0) throw new Failure('no_access')
      if (!(await credential())) return { connected: false, items: [] }
      const found = await matches(url)
      return { connected: true, items: found.map(i => ({ id: i.id, name: i.name, username: i.summary.username ?? '', fillable: fillable(i) })) }
    }
    case 'inlineFill':
      return inlineFill(sender, msg.id)
    case 'openPopup': {
      const tabId = sender.tab?.id
      if (tabId === undefined) throw new Failure('no_access')
      await openPopup(tabId)
      return null
    }
  }
  throw new Failure('unknown_message')
}

chrome.runtime.onMessage.addListener((msg: Message, sender, sendResponse) => {
  if (sender.id !== chrome.runtime.id || msg.type === 'changed' || msg.type === 'offscreenClear') return
  handle(msg, sender).then(
    value => sendResponse({ ok: true, value: value ?? null } satisfies Reply),
    (err: unknown) => sendResponse({ ok: false, code: err instanceof Failure ? err.code : 'error', error: err instanceof Error ? err.message : String(err) } satisfies Reply),
  )
  return true
})
