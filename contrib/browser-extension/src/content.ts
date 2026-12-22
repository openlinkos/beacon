// The content script, registered only while the person has switched on the icon in login fields,
// filling when a page loads or the offers to save and update logins in the options; it runs in a page's
// top frame and does what is on.
//
// The icon: beside a login form's username (or password) field it shows Beacon's mark; a click lists the
// logins saved for this page, and choosing one asks the background to fill it. The content script never
// holds the credential and never calls Beacon; it sees no secret either: the background fills the page
// itself.
//
// Filling when a page loads: once a password field shows, within ten seconds of the script's start, the
// script asks the background once to fill the page; the background decides whether it may, and fills.
//
// The offers: when the person submits a form with a password, the script hands its username and
// password to the background, which decides whether to offer to save the login or to update its
// password, and keeps them. The bar it shows at the top of the page has no password in it, and saves or
// updates only when the person clicks it.
//
// A page could try to hide the icon, the menu or the bar and trick a click on it, so a click counts only
// when it is the person's (isTrusted), lands on Beacon's own element, and nothing around it is
// transparent or hidden.

type InlineItem = { id: string; name: string; username: string; fillable: boolean }
type Reply<T> = { ok: true; value: T } | { ok: false; code: string; error: string }
type OfferView = { kind: 'save' | 'update'; host: string; username: string; name?: string }
type OfferResult = { done: boolean; id?: string; name?: string }

const maxIcons = 4
const css = `
:host { all: initial; }
.core { fill: #e82532; }
.icon { all: initial; box-sizing: border-box; display: grid; place-items: center; width: 20px; height: 20px; border-radius: 6px; cursor: pointer; color: #6d7178; background: transparent; }
.icon:hover, .icon:focus-visible { background: rgba(109, 113, 120, 0.16); outline: none; }
.icon svg { width: 16px; height: 16px; }
.menu { all: initial; box-sizing: border-box; display: block; min-width: 240px; max-width: 320px; padding: 5px; border-radius: 10px; background: #fff; color: #15171b;
  box-shadow: 0 0 0 1px rgba(24, 27, 32, 0.09), 0 2px 4px rgba(20, 22, 26, 0.04), 0 12px 32px -8px rgba(20, 22, 26, 0.18); font: 13px/1.4 -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Microsoft YaHei', sans-serif; }
.menu button { all: initial; box-sizing: border-box; display: block; width: 100%; padding: 6px 10px; border-radius: 6px; cursor: pointer; font: inherit; color: inherit; }
.menu button:hover, .menu button:focus-visible { background: rgba(24, 27, 32, 0.06); outline: none; }
.menu button[disabled] { opacity: .5; cursor: default; }
.menu strong { display: block; font-weight: 500; }
.menu span { display: block; color: #61656b; font-size: 12px; }
.menu p { margin: 0; padding: 6px 10px; color: #61656b; }
.menu .open { margin-top: 5px; color: #0f62df; box-shadow: 0 -3px 0 -2px rgba(24, 27, 32, 0.09); }
@media (prefers-color-scheme: dark) {
  .core { fill: #fc5852; }
  .menu { background: #1a1b1e; color: #edeef0; box-shadow: 0 0 0 1px rgba(240, 241, 244, 0.17), 0 16px 40px -8px rgba(0, 0, 0, 0.7); }
  .menu button:hover, .menu button:focus-visible { background: rgba(240, 241, 244, 0.08); }
  .menu span, .menu p { color: #95989e; }
  .menu .open { color: #6ca7f5; box-shadow: 0 -3px 0 -2px rgba(240, 241, 244, 0.12); }
}
.bar { all: initial; box-sizing: border-box; display: flex; flex-direction: column; gap: 12px; width: 360px; max-width: calc(100vw - 24px); padding: 16px;
  border-radius: 14px; background: #fff; color: #15171b; box-shadow: 0 0 0 1px rgba(24, 27, 32, 0.09), 0 2px 4px rgba(20, 22, 26, 0.04), 0 12px 32px -8px rgba(20, 22, 26, 0.24);
  font: 13px/1.45 -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Microsoft YaHei', sans-serif; }
.bar .head { display: flex; align-items: center; gap: 9px; }
.bar .head svg { width: 20px; height: 20px; flex: none; }
.bar .head strong { flex: 1; font-weight: 560; font-size: 14px; }
.bar .x { all: initial; box-sizing: border-box; display: grid; place-items: center; width: 24px; height: 24px; border-radius: 6px; cursor: pointer; color: #61656b; font: 18px/1 sans-serif; }
.bar .x:hover, .bar .x:focus-visible { background: rgba(24, 27, 32, 0.08); outline: none; }
.bar .what { display: flex; flex-direction: column; gap: 1px; padding: 8px 12px; border-radius: 8px; background: rgba(24, 27, 32, 0.045); }
.bar .what b { font-weight: 500; overflow-wrap: anywhere; }
.bar .what span { color: #61656b; font-size: 12px; overflow-wrap: anywhere; }
.bar .actions { display: flex; justify-content: flex-end; gap: 8px; }
.bar .btn { all: initial; box-sizing: border-box; display: inline-flex; align-items: center; min-height: 30px; padding: 0 12px; border-radius: 8px; box-shadow: inset 0 0 0 1px rgba(24, 27, 32, 0.16); cursor: pointer;
  font: 450 13px/1.3 -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Microsoft YaHei', sans-serif; color: #15171b; background: transparent; }
.bar .btn:hover { background: rgba(24, 27, 32, 0.045); }
.bar .btn:focus-visible { outline: 2px solid #0f62df; outline-offset: 2px; }
.bar .btn.primary { background: #1c1e22; box-shadow: none; color: #fff; font-weight: 500; }
.bar .btn.primary:hover { background: #35383d; }
.bar .btn[disabled] { opacity: .6; cursor: default; }
.bar .note { margin: 0; color: #61656b; font-size: 12px; }
.bar .note.ok { color: #0b703f; }
.bar .note.bad { color: #c40f1e; }
@media (prefers-color-scheme: dark) {
  .bar { background: #1a1b1e; color: #edeef0; box-shadow: 0 0 0 1px rgba(240, 241, 244, 0.17), 0 16px 40px -8px rgba(0, 0, 0, 0.7); }
  .bar .x { color: #95989e; }
  .bar .x:hover, .bar .x:focus-visible { background: rgba(240, 241, 244, 0.1); }
  .bar .what { background: rgba(240, 241, 244, 0.055); }
  .bar .what span, .bar .note { color: #95989e; }
  .bar .btn { color: #edeef0; box-shadow: inset 0 0 0 1px rgba(240, 241, 244, 0.17); }
  .bar .btn:hover { background: rgba(240, 241, 244, 0.055); }
  .bar .btn:focus-visible { outline-color: #6ca7f5; }
  .bar .btn.primary { background: #eaebed; box-shadow: none; color: #101214; }
  .bar .btn.primary:hover { background: #fff; }
  .bar .note.ok { color: #6fd395; }
  .bar .note.bad { color: #ff7e74; }
}`
// markSVG is Beacon's mark, built element by element: a page's Trusted Types policy may refuse innerHTML.
function markSVG(): SVGSVGElement {
  const ns = 'http://www.w3.org/2000/svg'
  const svg = document.createElementNS(ns, 'svg')
  svg.setAttribute('viewBox', '0 0 24 24')
  svg.setAttribute('fill', 'none')
  svg.setAttribute('aria-hidden', 'true')
  for (const [r, width, opacity] of [['9.5', '1.6', '0.28'], ['5.5', '1.75', '0.72'], ['2.6', '', '']]) {
    const c = document.createElementNS(ns, 'circle')
    c.setAttribute('cx', '12')
    c.setAttribute('cy', '12')
    c.setAttribute('r', r)
    if (width) {
      c.setAttribute('stroke', 'currentColor')
      c.setAttribute('stroke-width', width)
      c.setAttribute('opacity', opacity)
    } else {
      c.setAttribute('class', 'core')
    }
    svg.append(c)
  }
  return svg
}

function message(key: string, ...subs: string[]): string {
  return chrome.i18n.getMessage(key, subs) || key
}

async function send<T>(msg: unknown): Promise<Reply<T>> {
  try {
    return (await chrome.runtime.sendMessage<Reply<T>>(msg)) ?? { ok: false, code: 'error', error: '' }
  } catch (err) {
    return { ok: false, code: 'error', error: String(err) }
  }
}

function shadowOf(host: HTMLElement): ShadowRoot {
  const root = host.attachShadow({ mode: 'closed' })
  try {
    const sheet = new CSSStyleSheet()
    sheet.replaceSync(css)
    root.adoptedStyleSheets = [sheet]
  } catch {
    const style = document.createElement('style')
    style.textContent = css
    root.append(style)
  }
  return root
}

// exposed reports whether el and everything around it is shown in full: no ancestor transparent,
// hidden or filtered, which a page could use to hide what it tricks a click on.
function exposed(el: Element | null): boolean {
  for (let n = el; n; n = n.parentElement) {
    const s = getComputedStyle(n)
    if (Number(s.opacity) < 1 || s.visibility !== 'visible' || s.display === 'none' || (s.filter !== 'none' && s.filter !== '')) return false
  }
  return true
}

// pressed reports whether e is a person's own press of button, in host's shadow, with nothing of the page's hiding
// the host or lying over the place pressed. A press with the keyboard has no place of its own (detail 0, at 0,0):
// what counts then is the middle of the button.
function pressed(e: MouseEvent, host: HTMLElement, button: HTMLElement): boolean {
  if (!e.isTrusted || !exposed(host)) return false
  const r = button.getBoundingClientRect()
  const [x, y] = e.detail === 0 ? [r.left + r.width / 2, r.top + r.height / 2] : [e.clientX, e.clientY]
  return document.elementFromPoint(x, y) === host
}

function shown(el: HTMLInputElement): boolean {
  const r = el.getBoundingClientRect()
  const s = getComputedStyle(el)
  return r.width > 30 && r.height > 10 && s.visibility === 'visible' && s.display !== 'none' && !el.disabled
}

let menuHost: HTMLElement | null = null

function closeMenu(): void {
  menuHost?.remove()
  menuHost = null
}

async function openMenu(field: HTMLInputElement): Promise<void> {
  closeMenu()
  const host = document.createElement('beacon-menu')
  const r = field.getBoundingClientRect()
  Object.assign(host.style, { position: 'absolute', zIndex: '2147483647', left: `${r.left + window.scrollX}px`, top: `${r.bottom + window.scrollY + 4}px` })
  const root = shadowOf(host)
  const menu = document.createElement('div')
  menu.className = 'menu'
  menu.setAttribute('role', 'menu')
  root.append(menu)
  document.documentElement.append(host)
  menuHost = host

  const answer = await send<{ connected: boolean; items: InlineItem[] }>({ type: 'inlineMatches' })
  if (menuHost !== host) return
  const note = (text: string) => {
    const p = document.createElement('p')
    p.textContent = text
    menu.append(p)
  }
  if (!answer.ok) note(message('errNetwork'))
  else if (!answer.value.connected) note(message('inlineNotConnected'))
  else if (answer.value.items.length === 0) note(message('inlineNoMatches'))
  else {
    for (const item of answer.value.items) {
      const b = document.createElement('button')
      b.type = 'button'
      b.setAttribute('role', 'menuitem')
      b.disabled = !item.fillable
      const name = document.createElement('strong')
      name.textContent = item.name
      const user = document.createElement('span')
      user.textContent = item.username
      b.append(name, user)
      b.addEventListener('click', e => {
        if (!pressed(e, host, b) || !exposed(field)) return
        closeMenu()
        void send({ type: 'inlineFill', id: item.id })
      })
      menu.append(b)
    }
  }
  const open = document.createElement('button')
  open.type = 'button'
  open.className = 'open'
  open.textContent = message('inlineOpen')
  open.addEventListener('click', e => {
    if (!e.isTrusted) return
    closeMenu()
    void send({ type: 'openPopup' })
  })
  menu.append(open)
}

type Decorated = { field: HTMLInputElement; host: HTMLElement }
const decorated: Decorated[] = []
const seen = new WeakSet<HTMLInputElement>()

function place(d: Decorated): void {
  if (!d.field.isConnected || !shown(d.field)) {
    d.host.style.display = 'none'
    return
  }
  const r = d.field.getBoundingClientRect()
  Object.assign(d.host.style, {
    display: 'block', position: 'absolute', zIndex: '2147483646', width: '20px', height: '20px',
    left: `${r.right + window.scrollX - 26}px`, top: `${r.top + window.scrollY + (r.height - 20) / 2}px`,
  })
}

// anchor is the field the icon goes in: the username field before the password field, else the password.
function anchor(password: HTMLInputElement): HTMLInputElement {
  const inputs = Array.from((password.form ?? document).querySelectorAll('input'))
  const before = inputs.filter(i => (i.type === 'text' || i.type === 'email' || i.type === 'tel') && shown(i) &&
    (i.compareDocumentPosition(password) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0)
  return before.find(i => /\b(username|email)\b/.test(i.autocomplete)) ?? before[before.length - 1] ?? password
}

function decorate(field: HTMLInputElement): void {
  if (seen.has(field) || decorated.length >= maxIcons) return
  seen.add(field)
  const host = document.createElement('beacon-fill')
  const root = shadowOf(host)
  const button = document.createElement('div')
  button.className = 'icon'
  button.setAttribute('role', 'button')
  button.setAttribute('tabindex', '-1')
  button.title = message('inlineButton')
  button.setAttribute('aria-label', message('inlineButton'))
  button.append(markSVG())
  root.append(button)
  host.addEventListener('mousedown', e => e.preventDefault())
  host.addEventListener('click', e => {
    e.preventDefault()
    e.stopPropagation()
    if (!pressed(e, host, button) || !exposed(field)) return
    if (menuHost) closeMenu()
    else void openMenu(field)
  })
  document.documentElement.append(host)
  const d = { field, host }
  decorated.push(d)
  place(d)
}

function passwordFields(): HTMLInputElement[] {
  return Array.from(document.querySelectorAll<HTMLInputElement>('input[type="password"]')).filter(shown)
}

function scanIcons(): boolean {
  for (const pw of passwordFields()) decorate(anchor(pw))
  decorated.forEach(place)
  return true
}

// watch runs each scanner now and, while the page's elements change, again at most every 400 ms; a
// scanner that returns false is done, and the watching ends when every one is.
function watch(scanners: (() => boolean)[]): void {
  let live = scanners
  let pending = 0
  let scans = 0
  const observer = new MutationObserver(() => {
    if (pending || scans > 300) return
    pending = window.setTimeout(() => {
      pending = 0
      scans++
      run()
    }, 400)
  })
  const run = () => {
    live = live.filter(s => s())
    if (live.length === 0) observer.disconnect()
  }
  observer.observe(document.documentElement, { childList: true, subtree: true })
  run()
}

// autofill is the scanner that asks the background, once, to fill the page when a password field shows
// within ten seconds.
function autofill(): () => boolean {
  const until = Date.now() + 10_000
  return () => {
    if (Date.now() > until) return false
    if (passwordFields().length === 0) return true
    void send({ type: 'autofillOnLoad' })
    return false
  }
}

function startIcons(): void {
  let frame = 0
  const replace = () => {
    if (frame) return
    frame = requestAnimationFrame(() => {
      frame = 0
      decorated.forEach(place)
    })
  }
  window.addEventListener('scroll', replace, { passive: true, capture: true })
  window.addEventListener('resize', replace, { passive: true })
  document.addEventListener('click', e => {
    if (menuHost && e.target !== menuHost && !decorated.some(d => d.host === e.target)) closeMenu()
  }, true)
  document.addEventListener('keydown', e => {
    if (e.key === 'Escape') closeMenu()
  }, true)
}

// ---- offering to save or update a login

let barHost: HTMLElement | null = null
let barTimer = 0

function closeBar(): void {
  window.clearTimeout(barTimer)
  barHost?.remove()
  barHost = null
}

function errorKey(code: string): string {
  switch (code) {
    case 'vault.denied': return 'errDenied'
    case 'vault.not_found': return 'errNotFound'
    case 'vault.conflict': return 'offerConflict'
    case 'vault.rate_limited': return 'errRateLimited'
    case 'auth.invalid': case 'auth.required': case 'not_connected': return 'errDisconnected'
    case 'offer_gone': return 'offerGone'
    case 'network': return 'errNetwork'
  }
  return 'offerFailed'
}

function showOffer(offer: OfferView): void {
  closeBar()
  const host = document.createElement('beacon-offer')
  Object.assign(host.style, { position: 'fixed', zIndex: '2147483647', top: '12px', right: '12px', display: 'block' })
  const root = shadowOf(host)
  const bar = document.createElement('div')
  bar.className = 'bar'
  bar.setAttribute('role', 'dialog')
  const save = offer.kind === 'save'
  const title = message(save ? 'offerSaveTitle' : 'offerUpdateTitle')
  bar.setAttribute('aria-label', title)

  const head = document.createElement('div')
  head.className = 'head'
  const strong = document.createElement('strong')
  strong.textContent = title
  const x = document.createElement('button')
  x.type = 'button'
  x.className = 'x'
  x.textContent = '×'
  x.title = message('offerClose')
  x.setAttribute('aria-label', message('offerClose'))
  head.append(markSVG(), strong, x)

  const what = document.createElement('div')
  what.className = 'what'
  const main = document.createElement('b')
  main.textContent = save ? offer.username || message('offerNoUsername') : offer.name || offer.host
  const sub = document.createElement('span')
  sub.textContent = save ? offer.host : [offer.username, offer.host].filter(Boolean).join(' · ')
  what.append(main, sub)

  const actions = document.createElement('div')
  actions.className = 'actions'
  const button = (key: string, primary = false) => {
    const b = document.createElement('button')
    b.type = 'button'
    b.className = primary ? 'btn primary' : 'btn'
    b.textContent = message(key)
    return b
  }
  const never = save ? button('offerNever') : null
  const go = button(save ? 'offerSave' : 'offerUpdate', true)
  if (never) actions.append(never)
  actions.append(go)
  const note = document.createElement('p')
  note.className = 'note'
  note.hidden = true
  bar.append(head, what, note, actions)
  root.append(bar)
  document.documentElement.append(host)
  barHost = host

  const act = async (action: 'save' | 'update' | 'never' | 'dismiss') => {
    go.disabled = true
    if (never) never.disabled = true
    const r = await send<OfferResult>({ type: 'offerAction', action })
    if (action === 'never' || action === 'dismiss') {
      closeBar()
      return
    }
    note.hidden = false
    if (!r.ok) {
      note.className = 'note bad'
      note.textContent = message(errorKey(r.code), r.error)
      actions.remove()
      barTimer = window.setTimeout(closeBar, 8000)
      return
    }
    note.className = 'note ok'
    note.textContent = message(save ? 'offerSaved' : 'offerUpdated')
    actions.replaceChildren()
    if (r.value.id) {
      const open = button('offerOpen')
      const id = r.value.id
      open.addEventListener('click', e => {
        if (!pressed(e, host, open)) return
        closeBar()
        void send({ type: 'openItem', id })
      })
      actions.append(open)
    }
    barTimer = window.setTimeout(closeBar, 8000)
  }
  x.addEventListener('click', e => { if (pressed(e, host, x)) void act('dismiss') })
  never?.addEventListener('click', e => { if (pressed(e, host, never)) void act('never') })
  go.addEventListener('click', e => { if (pressed(e, host, go)) void act(save ? 'save' : 'update') })
  host.addEventListener('keydown', e => { if (e.key === 'Escape') void act('dismiss') })
}

// What a submitted form says: the username and the password, and whether it sets a new password (a
// sign-up or a change, with its new password twice or after the current one).
type Captured = { username: string; password: string; newPassword: boolean }

function usernameFor(scope: ParentNode, password: HTMLInputElement): string {
  const before = Array.from(scope.querySelectorAll('input')).filter(i => (i.type === 'text' || i.type === 'email' || i.type === 'tel') && i.value.trim() &&
    (i.compareDocumentPosition(password) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0)
  const named = before.find(i => /\b(username|email)\b/.test(i.autocomplete)) ?? before[before.length - 1]
  return named?.value.trim() ?? ''
}

function capture(scope: ParentNode): Captured | null {
  const pws = Array.from(scope.querySelectorAll<HTMLInputElement>('input[type="password"]')).filter(i => i.value && !i.disabled)
  if (pws.length === 0 || pws.length > 3) return null
  const fresh = pws.filter(i => i.autocomplete === 'new-password')
  const current = pws.find(i => i.autocomplete === 'current-password')
  let password = pws[0].value
  let newPassword = false
  let before: string | undefined
  if (fresh.length) {
    if (fresh.some(f => f.value !== fresh[0].value)) return null // the new password and its repeat differ
    password = fresh[0].value
    newPassword = true
    before = current?.value
  } else if (pws.length === 2) {
    newPassword = true
    if (pws[0].value !== pws[1].value) [before, password] = [pws[0].value, pws[1].value]
  } else if (pws.length === 3) {
    if (pws[1].value !== pws[2].value) return null
    newPassword = true
    before = pws[0].value
    password = pws[1].value
  }
  if (newPassword && before === password) return null
  return { username: usernameFor(scope, pws[0]), password, newPassword }
}

let lastReport = ''
let lastReportAt = 0

function report(scope: ParentNode): void {
  const c = capture(scope)
  if (!c) return
  const key = c.username + '\u0000' + c.password
  if (key === lastReport && Date.now() - lastReportAt < 5000) return
  lastReport = key
  lastReportAt = Date.now()
  void send({ type: 'formSubmitted', ...c })
}

// scopeOf is the form an element is in, or the document for a page whose sign-in is not a form.
function scopeOf(el: Element | null): ParentNode {
  return el?.closest('form') ?? document
}

function watchForms(): void {
  document.addEventListener('submit', e => {
    if (e.isTrusted && e.target instanceof HTMLFormElement) report(e.target)
  }, true)
  document.addEventListener('click', e => {
    if (!e.isTrusted || !(e.target instanceof Element)) return
    const b = e.target.closest('button, input[type="submit"], input[type="button"], [role="button"]')
    if (!b || b.closest('beacon-offer, beacon-fill, beacon-menu')) return
    const kind = (b.getAttribute('type') ?? '').toLowerCase()
    const words = (b.textContent ?? '') + ' ' + (b.getAttribute('aria-label') ?? '') + ' ' + (b.getAttribute('title') ?? '') + ' ' + b.className
    if (kind === 'reset' || /show|hide|reveal|toggle|visib|eye|cancel|back/i.test(words)) return
    report(scopeOf(b))
  }, true)
  document.addEventListener('keydown', e => {
    if (e.isTrusted && e.key === 'Enter' && e.target instanceof HTMLInputElement && !e.target.form) report(document)
  }, true)
}

async function boot(): Promise<void> {
  // Listening before anything else: an offer the background sends while this page is still starting
  // arrives here, and one sent before is asked for below; showing it twice shows it once.
  chrome.runtime.onMessage.addListener((msg: { type?: string; offer?: OfferView }) => {
    if (msg?.type === 'showOffer' && msg.offer) showOffer(msg.offer)
  })
  const settings = await send<{ inlineIcon: boolean; autofillOnLoad: boolean; saveOffers: boolean }>({ type: 'pageSettings' })
  if (!settings.ok) return
  const scanners: (() => boolean)[] = []
  if (settings.value.autofillOnLoad) scanners.push(autofill())
  if (settings.value.inlineIcon) {
    startIcons()
    scanners.push(scanIcons)
  }
  if (scanners.length) watch(scanners)
  if (settings.value.saveOffers) {
    watchForms()
    const pending = await send<OfferView | null>({ type: 'pendingOffer' })
    if (pending.ok && pending.value) showOffer(pending.value)
  }
}

const marker = '__beaconInline'
const w = window as unknown as Record<string, boolean>
if (window === window.top && /^https?:$/.test(location.protocol) && !w[marker]) {
  w[marker] = true
  void boot()
}
