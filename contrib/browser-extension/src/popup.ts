// The popup: the logins for the page in the current tab, a search over all of them, and for each the
// username, password and verification code to copy and the login to fill. Opened from the toolbar, or
// in a small window (popup.html?tab=ID[&item=ID]) when the keyboard shortcut or the icon in a login field
// needs a choice, a confirmation or the password.

import { errorText, localise, t } from './i18n'
import { ask, h, icon, toast } from './ui'
import { secretsAllowed, type FillResult, type Item, type Reply, type Revealed, type State } from './types'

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

function sheet(build: (close: () => void) => HTMLElement): void {
  const layer = h('div', { class: 'sheet' })
  const close = () => layer.remove()
  layer.append(build(close))
  document.body.append(layer)
  layer.querySelector<HTMLElement>('input, button.primary')?.focus()
}

function askPassword(reason: 'reauth' | 'reprompt', problem = ''): Promise<string | null> {
  return new Promise(resolve => {
    sheet(close => {
      const input = h('input', { type: 'password', id: 'password', autocomplete: 'current-password', required: true })
      const done = (v: string | null) => { close(); resolve(v) }
      return h('form', {
        class: 'dialog', onsubmit: (e: Event) => { e.preventDefault(); if (input.value) done(input.value) },
      },
      h('h2', {}, t('passwordTitle')),
      h('p', { class: 'muted' }, t(reason === 'reauth' ? 'passwordReauth' : 'passwordReprompt')),
      h('label', { class: 'field', for: 'password' }, h('span', {}, t('password')), input),
      problem ? h('p', { class: 'error', role: 'alert' }, problem) : null,
      h('div', { class: 'actions' },
        h('button', { type: 'button', class: 'button', onclick: () => done(null) }, t('cancel')),
        h('button', { type: 'submit', class: 'button primary' }, t('continue'))))
    })
  })
}

function askConfirm(text: string): Promise<boolean> {
  return new Promise(resolve => {
    sheet(close => {
      const done = (v: boolean) => { close(); resolve(v) }
      return h('div', { class: 'dialog', role: 'alertdialog' },
        h('p', {}, text),
        h('div', { class: 'actions' },
          h('button', { type: 'button', class: 'button', onclick: () => done(false) }, t('cancel')),
          h('button', { type: 'button', class: 'button primary', onclick: () => done(true) }, t('fillAnyway'))))
    })
  })
}

// withPassword runs attempt, asking for the password first for a reprompt item, and again when Beacon
// wants a recent sign-in (then verifying it) or says the password was wrong. null: the person cancelled.
async function withPassword<T>(item: Item, attempt: (password?: string) => Promise<Reply<T>>): Promise<T | null> {
  let password: string | undefined
  if (item.reprompt) {
    const p = await askPassword('reprompt')
    if (p === null) return null
    password = p
  }
  for (let tries = 0; tries < 5; tries++) {
    const r = await attempt(password)
    if (r.ok) return r.value
    if (r.code === 'vault.reauth_required') {
      if (!(await verify())) return null
      continue
    }
    if (r.code === 'vault.password_wrong' && item.reprompt) {
      const p = await askPassword('reprompt', t('passwordWrong'))
      if (p === null) return null
      password = p
      continue
    }
    throw r
  }
  return null
}

async function verify(): Promise<boolean> {
  let problem = ''
  for (;;) {
    const p = await askPassword('reauth', problem)
    if (p === null) return false
    const r = await ask({ type: 'verify', password: p })
    if (r.ok) return true
    if (r.code !== 'vault.password_wrong') throw r
    problem = t('passwordWrong')
  }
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
  main.replaceChildren(
    h('div', { class: 'search' }, icon('search'), input),
    results)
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
    results.replaceChildren(list(t('searchResults'), r.value, t('noResults')))
  }

  function showMatches(): void {
    results.replaceChildren(fillablePage() ? list(t('forThisSite'), matched, t('noMatches')) : h('p', { class: 'empty' }, t('noPage')))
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
