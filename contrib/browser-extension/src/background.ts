// The background: it holds the browser's credential for Beacon (a device credential, lbd_…) and makes
// every call to Beacon. The popup, the options page and the content script ask it with messages
// (types.ts); the content script never sees the credential and gets only what it fills.
//
// The credential lives in the extension's own IndexedDB, which pages and content scripts cannot open;
// the address and the settings in chrome.storage.local; a connection under way (the PKCE verifier) in
// chrome.storage.session, which ends with the browser.

import { fillLogin } from './fill'
import { inlineOrigins, normaliseOrigin } from './origin'
import { secretsAllowed, type Device, type FillResult, type InlineFillResult, type Item, type Linked, type Message, type OfferResult, type OfferView, type PageSettings, type Reply, type Revealed, type State, type User } from './types'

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
  const local = await chrome.storage.local.get(['origin', 'inlineIcon', 'autofillOnLoad', 'saveOffers', 'neverSave'])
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
    autofillOnLoad: !!local.autofillOnLoad,
    saveOffers: !!local.saveOffers,
    neverSave: Array.isArray(local.neverSave) ? local.neverSave : [],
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
  await clearOffers()
  await forget()
}

// ---- filling

// fill fills a login into the top frame of a tab still on url's origin; onLoad leaves a form the person
// has started on alone (fill.ts).
async function fill(tabId: number, url: string, id: string, password?: string, onLoad = false): Promise<FillResult> {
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
      args: [r.login?.username ?? '', r.login?.password ?? '', origin, onLoad, linkedOf(r)],
    })
  } catch {
    throw new Failure('no_access')
  }
  return { filled: !!results[0]?.result?.filled }
}

// linkedOf is a login's linked fields: the page fields that take its username or its password.
function linkedOf(r: Revealed): Linked[] {
  return (r.fields ?? []).filter(f => f.type === 'linked' && (f.value === 'username' || f.value === 'password') && f.name.trim() !== '')
    .map(f => ({ name: f.name, value: f.value as string }))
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
    found = (await matches(url)).filter(secretsAllowed)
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

// ---- the content script, registered only while the person wants the icon in login fields, filling
// when a page loads or the offers to save and update logins: all three read the pages they open

const readers = ['inlineIcon', 'autofillOnLoad', 'saveOffers']

async function setInline(on: boolean): Promise<void> {
  await chrome.storage.local.set({ inlineIcon: on })
  await reconcileInline()
}

async function setAutofill(on: boolean): Promise<void> {
  await chrome.storage.local.set({ autofillOnLoad: on })
  await reconcileInline()
}

async function setSaveOffers(on: boolean): Promise<void> {
  await chrome.storage.local.set({ saveOffers: on })
  if (!on) await clearOffers()
  await reconcileInline()
}

async function reconcileInline(): Promise<void> {
  const local = await chrome.storage.local.get(readers)
  const wanted = readers.some(k => !!local[k])
  const allowed = await chrome.permissions.contains({ origins: inlineOrigins })
  const registered = await chrome.scripting.getRegisteredContentScripts({ ids: [inlineID] })
  if (wanted && allowed && registered.length === 0) {
    await chrome.scripting.registerContentScripts([{ id: inlineID, matches: inlineOrigins, js: ['content.js'], runAt: 'document_idle', allFrames: false }])
  } else if ((!wanted || !allowed) && registered.length > 0) {
    await chrome.scripting.unregisterContentScripts({ ids: [inlineID] })
  }
  if (wanted && !allowed) await chrome.storage.local.set({ inlineIcon: false, autofillOnLoad: false, saveOffers: false })
}

async function pageSettings(): Promise<PageSettings> {
  const { inlineIcon, autofillOnLoad, saveOffers } = await chrome.storage.local.get(readers)
  const connected = !!(await credential())
  return { inlineIcon: !!inlineIcon, autofillOnLoad: !!autofillOnLoad && connected, saveOffers: !!saveOffers && connected }
}

void reconcileInline().catch(() => {})

// inlineFill fills, from the icon's menu, only a login that matches the page the menu is on.
async function inlineFill(sender: chrome.runtime.MessageSender, id: string): Promise<InlineFillResult> {
  const tabId = sender.tab?.id
  const url = sender.tab?.url ?? sender.url ?? ''
  if (tabId === undefined || sender.frameId !== 0 || !/^https?:\/\//.test(url)) throw new Failure('no_access')
  const item = (await matches(url)).find(i => i.id === id)
  if (!item || !secretsAllowed(item)) throw new Failure('vault.denied')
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

// ---- filling when a page loads, as Bitwarden's "Autofill on page load"
//
// Off at first. Once a page shows a password field, the content script asks once; the background decides
// and fills the page itself, and answers nothing. It fills only the top frame of an https page,
// only when Beacon lists exactly one login for the page, and only when that login is saved for the page's
// very host (not through its base domain or an equivalent domain), the person may fill its secrets and it
// does not ask for the password every time. Filling reveals the password as any fill does, so Beacon
// records it. It never opens a window or asks for the password, and when it cannot fill (no recent
// sign-in, say) nothing happens. It leaves a form the person has started on alone (fill.ts), and fills a
// tab at one address at most once in 30 seconds, however often the page asks.

const autofillAgain = 30_000
const autofilled = new Map<string, number>()

async function fillOnLoad(sender: chrome.runtime.MessageSender): Promise<void> {
  const tabId = sender.tab?.id
  const url = sender.tab?.url ?? ''
  if (tabId === undefined || sender.frameId !== 0 || !url.startsWith('https://')) return
  try {
    if (sender.url && new URL(sender.url).origin !== new URL(url).origin) return
    const now = Date.now()
    for (const [k, at] of autofilled) if (now - at >= autofillAgain) autofilled.delete(k)
    const key = tabId + ' ' + pageAddress(url)
    if (autofilled.has(key)) return
    autofilled.set(key, now)
    const { autofillOnLoad } = await chrome.storage.local.get('autofillOnLoad')
    if (!autofillOnLoad || !(await credential())) return
    const found = await matches(url)
    if (found.length !== 1) return
    const [item] = found
    if (!secretsAllowed(item) || item.reprompt || item.same_host !== true) return
    await fill(tabId, url, item.id, undefined, true)
  } catch {
    // no recent sign-in, a limit, the page gone, Beacon out of reach: nothing is filled, and nothing said
  }
}

chrome.tabs.onRemoved.addListener(tabId => {
  for (const k of autofilled.keys()) if (k.startsWith(tabId + ' ')) autofilled.delete(k)
})

// ---- offering to save a new login or to update a changed password, as Bitwarden's notification bar
//
// The content script reports a sign-in form's username and password when the person submits it. The
// background decides what to offer: to save the login when Beacon has none for that username on this
// site, or to update it when the password differs (a change-password form says so; for a sign-in form
// Beacon compares, under a reveal's rules, and nothing is offered when it cannot). The offer, with the
// password, stays in the browser's session storage, which pages and content scripts cannot read, for two
// minutes at most; the page's bar shows it without the password. Nothing is saved until the person
// clicks Save or Update on the bar.

type Offer = { kind: 'save' | 'update'; url: string; origin: string; host: string; username: string; password: string; item?: { id: string; name: string }; at: number }

const offerFor = 2 * 60_000
const offerKey = (tabId: number) => 'offer:' + tabId

function offerView(o: Offer): OfferView {
  return { kind: o.kind, host: o.host, username: o.username, name: o.item?.name }
}

async function offerOf(tabId: number): Promise<Offer | undefined> {
  const { [offerKey(tabId)]: o } = await chrome.storage.session.get(offerKey(tabId)) as Record<string, Offer | undefined>
  if (o && Date.now() - o.at < offerFor) return o
  if (o) await chrome.storage.session.remove(offerKey(tabId))
  return undefined
}

async function clearOffers(): Promise<void> {
  const all = await chrome.storage.session.get(null)
  const keys = Object.keys(all).filter(k => k.startsWith('offer:'))
  if (keys.length) await chrome.storage.session.remove(keys)
}

chrome.tabs.onRemoved.addListener(tabId => { void chrome.storage.session.remove(offerKey(tabId)) })

// editable reports whether the person may change a login's password from the extension.
function editable(i: Item): boolean {
  return (i.permission === 'edit' || i.permission === 'manage') && !i.reprompt
}

async function formSubmitted(sender: chrome.runtime.MessageSender, msg: Extract<Message, { type: 'formSubmitted' }>): Promise<void> {
  const tabId = sender.tab?.id
  const url = sender.tab?.url ?? sender.url ?? ''
  if (tabId === undefined || sender.frameId !== 0 || !/^https?:\/\//.test(url)) return
  const { saveOffers, neverSave } = await chrome.storage.local.get(['saveOffers', 'neverSave'])
  const page = new URL(url)
  if (!saveOffers || !(await credential()) || (Array.isArray(neverSave) && neverSave.includes(page.origin))) return
  const password = typeof msg.password === 'string' ? msg.password : ''
  const username = typeof msg.username === 'string' ? msg.username.trim().slice(0, 500) : ''
  if (!password || password.length > 5000) return
  const logins = await matches(url)
  const named = username ? logins.find(i => (i.summary.username ?? '').trim().toLowerCase() === username.toLowerCase()) : undefined
  const target = named ?? (!username && logins.length === 1 ? logins[0] : undefined)
  const base = { url, origin: page.origin, host: page.host, username, password, at: Date.now() }
  let offer: Offer | undefined
  if (!target) {
    // nothing saved for this username here: offer to save, unless this is a password step of a site
    // Beacon already holds logins for and the username is not known
    if (username || logins.length === 0) offer = { ...base, kind: 'save' }
  } else if (editable(target)) {
    let changed = msg.newPassword || target.summary.has_password === false
    if (!changed) {
      try {
        changed = (await call<{ changed: boolean }>('POST', itemsPath + '/' + encodeURIComponent(target.id) + '/password/compare', { password })).changed
      } catch {
        // no recent sign-in, a limit, Beacon out of reach: nothing is offered
      }
    }
    if (changed) offer = { ...base, kind: 'update', username: username || target.summary.username || '', item: { id: target.id, name: target.name } }
  }
  if (!offer) return
  await chrome.storage.session.set({ [offerKey(tabId)]: offer })
  chrome.tabs.sendMessage(tabId, { type: 'showOffer', offer: offerView(offer) } satisfies Message, { frameId: 0 }).catch(() => {})
}

async function offerAction(sender: chrome.runtime.MessageSender, action: Extract<Message, { type: 'offerAction' }>['action']): Promise<OfferResult> {
  const tabId = sender.tab?.id
  if (tabId === undefined || sender.frameId !== 0) throw new Failure('no_access')
  const offer = await offerOf(tabId)
  if (!offer) throw new Failure('offer_gone')
  await chrome.storage.session.remove(offerKey(tabId))
  switch (action) {
    case 'dismiss':
      return { done: false }
    case 'never': {
      const { neverSave } = await chrome.storage.local.get('neverSave')
      const list = Array.isArray(neverSave) ? neverSave.filter((o: unknown) => typeof o === 'string') : []
      if (!list.includes(offer.origin)) list.push(offer.origin)
      await chrome.storage.local.set({ neverSave: list.slice(-500) })
      broadcast()
      return { done: false }
    }
    case 'save': {
      if (offer.kind !== 'save') throw new Failure('offer_gone')
      const it = await call<Item>('POST', '/api/v1/vault/logins', { uri: offer.url, username: offer.username, password: offer.password })
      return { done: true, id: it.id, name: it.name }
    }
    case 'update': {
      if (offer.kind !== 'update' || !offer.item) throw new Failure('offer_gone')
      const it = await call<Item>('PUT', itemsPath + '/' + encodeURIComponent(offer.item.id) + '/password', { password: offer.password })
      return { done: true, id: it.id, name: it.name }
    }
  }
  throw new Failure('unknown_message')
}

async function removeNever(origin: string): Promise<void> {
  const { neverSave } = await chrome.storage.local.get('neverSave')
  await chrome.storage.local.set({ neverSave: (Array.isArray(neverSave) ? neverSave : []).filter((o: unknown) => o !== origin) })
  broadcast()
}

// openItem opens a login just saved or updated in Beacon's console.
async function openItem(id: string): Promise<void> {
  const cred = await credential()
  if (!cred || !/^[a-f0-9]{32}$/.test(id)) throw new Failure('no_access')
  await chrome.tabs.create({ url: cred.origin + '/workspace/vault/items/' + id })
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
const fromPage: Message['type'][] = ['inlineMatches', 'inlineFill', 'autofillOnLoad', 'openPopup', 'pageSettings', 'formSubmitted', 'pendingOffer', 'offerAction', 'openItem']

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
    case 'setAutofill':
      return setAutofill(msg.on)
    case 'setSaveOffers':
      return setSaveOffers(msg.on)
    case 'removeNever':
      return removeNever(msg.origin)
    case 'pageSettings':
      if (sender.frameId !== 0) return { inlineIcon: false, autofillOnLoad: false, saveOffers: false } satisfies PageSettings
      return pageSettings()
    case 'formSubmitted':
      await formSubmitted(sender, msg)
      return null
    case 'pendingOffer': {
      const tabId = sender.tab?.id
      if (tabId === undefined || sender.frameId !== 0) return null
      const offer = await offerOf(tabId)
      return offer ? offerView(offer) : null
    }
    case 'offerAction':
      return offerAction(sender, msg.action)
    case 'openItem':
      return openItem(msg.id)
    case 'inlineMatches': {
      const url = sender.tab?.url ?? sender.url ?? ''
      if (sender.frameId !== 0) throw new Failure('no_access')
      if (!(await credential())) return { connected: false, items: [] }
      const found = await matches(url)
      return { connected: true, items: found.map(i => ({ id: i.id, name: i.name, username: i.summary.username ?? '', fillable: secretsAllowed(i) })) }
    }
    case 'inlineFill':
      return inlineFill(sender, msg.id)
    case 'autofillOnLoad':
      await fillOnLoad(sender)
      return null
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
  if (sender.id !== chrome.runtime.id || msg.type === 'changed' || msg.type === 'offscreenClear' || msg.type === 'showOffer') return
  handle(msg, sender).then(
    value => sendResponse({ ok: true, value: value ?? null } satisfies Reply),
    (err: unknown) => sendResponse({ ok: false, code: err instanceof Failure ? err.code : 'error', error: err instanceof Error ? err.message : String(err) } satisfies Reply),
  )
  return true
})
