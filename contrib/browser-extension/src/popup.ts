// The popup: the logins for the page in the current tab, a search over all of them, and for each the
// username, password and verification code to copy and the login to fill. Opened from the toolbar, or
// in a small window (popup.html?tab=ID[&item=ID]) when the keyboard shortcut or the icon in a login field
// needs a choice, a confirmation or the password.

import { errorText, localise, t } from './i18n'
import { sheet, withPassword } from './prompt'
import { readQR } from '../../../frontend/src/lib/qrscan'
import { ask, h, icon, toast } from './ui'
import { secretsAllowed, type FillResult, type Item, type Revealed, type State } from './types'

const params = new URLSearchParams(location.search)
const inWindow = params.has('tab')
const main = document.getElementById('main')!

let tabId: number | undefined
let pageURL = ''
let matched: Item[] = []
let busy = false

function pageHost(): string {
  try {
    return new URL(pageURL).host
  } catch {
    return ''
  }
}

const fillablePage = (): boolean => /^https?:\/\//.test(pageURL)

// ---- asking the person

function askConfirm(text: string, yes = t('fillAnyway')): Promise<boolean> {
  return new Promise(resolve => {
    sheet(close => {
      const done = (v: boolean) => { close(); resolve(v) }
      return h('div', { class: 'dialog', role: 'alertdialog' },
        h('p', {}, text),
        h('div', { class: 'actions' },
          h('button', { type: 'button', class: 'button', onclick: () => done(false) }, t('cancel')),
          h('button', { type: 'button', class: 'button primary', onclick: () => done(true) }, yes)))
    })
  })
}

function failed(err: unknown): void {
  const r = err as { code?: string; error?: string }
  if (r && typeof r.code === 'string') {
    if (r.code === 'not_connected' || r.code === 'auth.invalid') {
      void start()
      return
    }
    toast(errorText(r.code, r.error), 'danger')
  } else {
    toast(errorText('error', String(err)), 'danger')
  }
}

// ---- actions

async function copy(text: string, secret: boolean): Promise<void> {
  await navigator.clipboard.writeText(text)
  if (secret) {
    await ask({ type: 'clearClipboardLater' })
    toast(t('copiedClears'))
  } else {
    toast(t('copied'))
  }
}

async function run(action: () => Promise<void>): Promise<void> {
  if (busy) return
  busy = true
  try {
    await action()
  } catch (err) {
    failed(err)
  } finally {
    busy = false
  }
}

function copySecret(item: Item, field: 'password' | 'totp'): Promise<void> {
  return run(async () => {
    const r = await withPassword(item, password => ask<Revealed>({ type: 'reveal', id: item.id, field, purpose: 'copy', password }))
    if (!r) return
    const value = field === 'totp' ? r.totp?.code : r.login?.password
    if (!value) {
      toast(t('noPassword'), 'danger')
      return
    }
    await copy(value, true)
  })
}

function fill(item: Item): Promise<void> {
  return run(async () => {
    if (tabId === undefined || !fillablePage()) {
      toast(t('errNoAccess'), 'danger')
      return
    }
    if (pageURL.startsWith('http:') && !(await askConfirm(t('confirmHttp')))) return
    if (!matched.some(m => m.id === item.id) && !(await askConfirm(t('confirmOtherSite', pageHost())))) return
    const id = tabId
    const r = await withPassword(item, password => ask<FillResult>({ type: 'fill', tabId: id, url: pageURL, id: item.id, password }))
    if (!r) return
    if (!r.filled) {
      toast(t('noForm'), 'danger')
      return
    }
    toast(t('filled'))
    setTimeout(() => window.close(), 700)
  })
}

// ---- the list

function row(item: Item): HTMLElement {
  const secrets = secretsAllowed(item)
  const hasPassword = item.summary.has_password !== false
  const passwordTitle = !secrets ? t('hiddenPassword') : !hasPassword ? t('noPassword') : t('copyPassword')
  const username = item.summary.username ?? ''
  const actions = h('div', { class: 'item-actions' },
    h('button', { type: 'button', class: 'icon-button', title: t('copyUsername'), 'aria-label': t('copyUsername'), disabled: !username, onclick: () => void run(() => copy(username, false)) }, icon('user')),
    h('button', { type: 'button', class: 'icon-button', title: passwordTitle, 'aria-label': t('copyPassword'), disabled: !secrets || !hasPassword, onclick: () => void copySecret(item, 'password') }, icon('key')),
    item.summary.has_totp ? h('button', { type: 'button', class: 'icon-button', title: secrets ? t('copyTotp') : t('hiddenPassword'), 'aria-label': t('copyTotp'), disabled: !secrets, onclick: () => void copySecret(item, 'totp') }, icon('clock')) : null,
    h('button', { type: 'button', class: 'button primary small', title: secrets ? t('fill') : t('hiddenPassword'), disabled: !secrets || !fillablePage(), onclick: () => void fill(item) }, t('fill')))
  return h('li', { class: 'item', 'data-id': item.id },
    h('span', { class: 'avatar', 'aria-hidden': 'true' }, (item.name.trim()[0] || '?').toUpperCase()),
    h('div', { class: 'item-text' },
      h('span', { class: 'name' }, h('strong', {}, item.name), item.reprompt ? h('span', { class: 'lock', title: t('passwordReprompt') }, icon('lock', 'icon tiny')) : null),
      username ? h('span', { class: 'sub' }, username) : null),
    actions)
}

function list(title: string, items: Item[], empty: string): HTMLElement {
  return h('section', { class: 'list-section' },
    h('h2', { class: 'section-title' }, title),
    items.length ? h('ul', { class: 'items' }, ...items.map(row)) : h('p', { class: 'empty' }, empty))
}

let searchTimer: number | undefined
let searchSeq = 0

function renderConnected(st: State): void {
  const host = pageHost()
  const results = h('div', { id: 'results' })
  const input = h('input', {
    type: 'search', id: 'search', placeholder: t('searchPlaceholder'), 'aria-label': t('searchPlaceholder'), autocomplete: 'off',
    oninput: () => {
      clearTimeout(searchTimer)
      searchTimer = window.setTimeout(() => void searchFor(input.value), 220)
    },
  })
  // Reading a QR code on the page needs the browser's leave to capture the tab, which a click on the
  // toolbar button gives (activeTab): so only in the toolbar's popup, not in a window. It stands under the
  // list, and goes while what a scan found is shown, which has its own way back.
  const scan = fillablePage() && !inWindow
    ? h('div', { class: 'scan' }, h('button', { type: 'button', class: 'button small', onclick: () => void scanPage(results, showMatches, scanning) }, icon('qr'), t('scanPage')))
    : null
  const scanning = (on: boolean) => {
    stopCode()
    if (scan) scan.hidden = on
  }
  main.replaceChildren(
    h('div', { class: 'search' }, icon('search'), input),
    results,
    ...(scan ? [scan] : []))
  document.getElementById('host')!.textContent = host
  document.getElementById('host')!.title = st.user ? t('connectedAs', st.user.display_name || st.user.username) : ''
  showMatches()
  input.focus()

  async function searchFor(q: string): Promise<void> {
    const seq = ++searchSeq
    if (!q.trim()) {
      showMatches()
      return
    }
    const r = await ask<Item[]>({ type: 'search', query: q })
    if (seq !== searchSeq) return
    if (!r.ok) return failed(r)
    scanning(false)
    results.replaceChildren(list(t('searchResults'), r.value, t('noResults')))
  }

  function showMatches(): void {
    scanning(false)
    results.replaceChildren(fillablePage() ? list(t('forThisSite'), matched, t('noMatches')) : h('p', { class: 'empty' }, t('noPage')))
  }
}

// ---- a TOTP secret from a QR code on the page
//
// "Scan the page for a QR code" captures what the tab shows (captureVisibleTab), reads a QR code in it
// here, in the popup (lib/qrscan: the browser's BarcodeDetector, or the extension's own reader), and when
// it holds an otpauth://totp/ address, offers to keep it in a login saved for the page that the person may
// change. The picture never leaves the browser; only the address goes to Beacon, and only on a click.

type Scanned = { uri: string; label: string; issuer: string }

// otpauthOf reads an otpauth://totp/ address: the label and the issuer it names, and that it has a secret.
function otpauthOf(text: string): Scanned | null {
  const m = /^otpauth:\/\/totp\/([^?#]*)\?([^#]*)$/i.exec(text.trim())
  if (!m) return null
  const q = new URLSearchParams(m[2])
  if (!/^[A-Z2-7]+=*$/i.test((q.get('secret') ?? '').replace(/\s/g, ''))) return null
  let label = m[1]
  try {
    label = decodeURIComponent(m[1])
  } catch {
    // shown as it is
  }
  return { uri: text.trim(), label, issuer: q.get('issuer') ?? '' }
}

function blobOf(dataURL: string): Blob {
  const comma = dataURL.indexOf(',')
  const bin = atob(dataURL.slice(comma + 1))
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
  return new Blob([bytes], { type: /^data:([^;,]+)/.exec(dataURL)?.[1] ?? 'image/png' })
}

function scanPage(results: HTMLElement, back: () => void, scanning: (on: boolean) => void): Promise<void> {
  return run(async () => {
    const tab = await currentTab()
    if (tab?.windowId === undefined || !tab.url || tab.url !== pageURL) {
      toast(t('errPageChanged'), 'danger')
      return
    }
    scanning(true)
    results.replaceChildren(h('p', { class: 'empty' }, t('scanReading')))
    let shot: string
    try {
      shot = await chrome.tabs.captureVisibleTab(tab.windowId, { format: 'png' })
    } catch {
      back()
      toast(t('scanNoCapture'), 'danger')
      return
    }
    const text = await readQR(blobOf(shot)).catch(() => null)
    const found = text ? otpauthOf(text) : null
    if (!found) {
      back()
      toast(t(text ? 'scanNotTotp' : 'scanNothing'), 'danger')
      return
    }
    showScanned(results, found, back)
  })
}

// editable reports whether the person may change a login from the extension: edit or manage, and not a
// login that asks for the password every time, which the console changes.
const editable = (i: Item): boolean => (i.permission === 'edit' || i.permission === 'manage') && !i.reprompt

function showScanned(results: HTMLElement, found: Scanned, back: () => void): void {
  const targets = matched.filter(editable)
  const keep = (item: Item) => run(async () => {
    if (item.summary.has_totp && !(await askConfirm(t('scanReplaceConfirm', item.name), t('scanReplace')))) return
    const r = await ask<Item>({ type: 'setTOTP', id: item.id, totp: found.uri })
    if (!r.ok) throw r
    showCode(results, item)
  })
  results.replaceChildren(h('section', { class: 'list-section' },
    h('h2', { class: 'section-title' }, t('scanFound')),
    h('p', { class: 'scanned' }, h('strong', {}, found.issuer || found.label), found.issuer && found.label ? h('span', { class: 'sub' }, found.label) : null),
    targets.length
      ? h('ul', { class: 'items' }, ...targets.map(item => h('li', { class: 'item' },
        h('span', { class: 'avatar', 'aria-hidden': 'true' }, (item.name.trim()[0] || '?').toUpperCase()),
        h('div', { class: 'item-text' }, h('span', { class: 'name' }, h('strong', {}, item.name)), item.summary.username ? h('span', { class: 'sub' }, item.summary.username) : null),
        h('button', { type: 'button', class: 'button primary small', onclick: () => void keep(item) }, item.summary.has_totp ? t('scanReplace') : t('scanKeep')))))
      : h('p', { class: 'empty' }, t('scanNoLogin')),
    h('div', { class: 'scan' }, h('button', { type: 'button', class: 'button small', onclick: back }, t('scanBack')))))
}

// ---- the code of a secret just kept
//
// Kept, a secret is mostly not on yet: the site asks for its current code to turn two-step sign-in on. So
// the popup shows the code, to copy or type, with the seconds it has left, and reads the next one from
// Beacon when it runs out (each reading is a copy in the login's history), a few times at most; then a
// button reads it again. Done goes back to the logins.

const codeReads = 6 // about three minutes of codes before the button
let codeTimer: number | undefined

function stopCode(): void {
  clearInterval(codeTimer)
  codeTimer = undefined
}

function showCode(results: HTMLElement, item: Item): void {
  stopCode()
  let reads = 0
  let current = ''
  const code = h('output', { class: 'totp-code', 'aria-live': 'polite' }, '······')
  const left = h('span', { class: 'totp-left' })
  const copyCode = h('button', { type: 'button', class: 'button small', disabled: true, onclick: () => void run(() => copy(current, true)) }, t('scanCopyCode'))
  const again = h('button', { type: 'button', class: 'button small', hidden: true, onclick: () => { reads = 0; void read() } }, t('scanNextCode'))
  const blank = () => {
    stopCode()
    current = ''
    code.textContent = '······'
    left.textContent = ''
    copyCode.disabled = true
  }
  results.replaceChildren(h('section', { class: 'list-section' },
    h('h2', { class: 'section-title' }, t('scanKeptIn', item.name)),
    h('p', { class: 'scan-note' }, t('scanEnterCode')),
    h('div', { class: 'totp-now' }, h('div', { class: 'totp-figure' }, code, left), copyCode, again),
    h('div', { class: 'scan' }, h('button', { type: 'button', class: 'button primary small', onclick: () => { stopCode(); void start() } }, t('scanDone')))))
  void read()

  async function read(): Promise<void> {
    blank()
    again.hidden = true
    reads++
    let r: Revealed | null
    try {
      r = await withPassword(item, password => ask<Revealed>({ type: 'reveal', id: item.id, field: 'totp', purpose: 'copy', password }))
    } catch (err) {
      again.hidden = false
      failed(err)
      return
    }
    if (!code.isConnected) return
    if (!r?.totp) {
      again.hidden = false
      return
    }
    current = r.totp.code
    code.textContent = current.length === 6 ? current.slice(0, 3) + ' ' + current.slice(3) : current
    copyCode.disabled = false
    let remaining = r.totp.remaining
    const tick = () => {
      if (!code.isConnected) {
        stopCode()
        return
      }
      if (remaining <= 0) {
        if (reads < codeReads) {
          void read()
        } else {
          blank()
          again.hidden = false
        }
        return
      }
      left.textContent = t('scanSecondsLeft', String(remaining))
      remaining--
    }
    tick()
    codeTimer = window.setInterval(tick, 1000)
  }
}

function renderNotConnected(): void {
  document.getElementById('host')!.textContent = ''
  main.replaceChildren(h('div', { class: 'welcome' },
    icon('mark', 'mark large'),
    h('p', {}, t('popupNotConnected')),
    h('button', { type: 'button', class: 'button primary', onclick: () => void chrome.runtime.openOptionsPage().then(() => window.close()) }, t('openSettings'))))
}

async function currentTab(): Promise<chrome.tabs.Tab | undefined> {
  if (inWindow) {
    try {
      return await chrome.tabs.get(Number(params.get('tab')))
    } catch {
      return undefined
    }
  }
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true })
  return tab
}

async function start(): Promise<void> {
  stopCode()
  main.replaceChildren(h('p', { class: 'empty' }, t('loading')))
  const st = await ask<State>({ type: 'state' })
  if (!st.ok || !st.value.connected) {
    renderNotConnected()
    return
  }
  const tab = await currentTab()
  tabId = tab?.id
  pageURL = tab?.url && !tab.url.startsWith(chrome.runtime.getURL('')) ? tab.url : ''
  matched = []
  if (fillablePage()) {
    const r = await ask<Item[]>({ type: 'matches', url: pageURL })
    if (!r.ok) {
      if (r.code === 'not_connected' || r.code === 'auth.invalid') return renderNotConnected()
      failed(r)
    } else {
      matched = r.value
    }
  }
  renderConnected(st.value)
  const wanted = params.get('item')
  const item = wanted ? matched.find(i => i.id === wanted) : undefined
  if (item) void fill(item)
}

localise()
document.body.classList.toggle('in-window', inWindow)
document.getElementById('settings')!.addEventListener('click', () => void chrome.runtime.openOptionsPage())
document.getElementById('settings')!.title = t('settings')
document.getElementById('settings')!.setAttribute('aria-label', t('settings'))
document.getElementById('brand')!.prepend(icon('mark', 'mark'))
document.getElementById('settings')!.append(icon('settings'))
chrome.runtime.onMessage.addListener(msg => {
  if ((msg as { type?: string }).type === 'changed') void start()
})
void start()
