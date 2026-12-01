// The icon in login fields, registered only while the person has switched it on in the options. On a
// page's top frame, beside a login form's username (or password) field, it shows Beacon's mark; a click
// lists the logins saved for this page, and choosing one asks the background to fill it. The content
// script never holds the credential and never calls Beacon; it sees no secret either: the background
// fills the page itself. A page could try to hide the icon or the menu and trick a click on it, so a
// click counts only when it is the person's (isTrusted), lands on the icon or menu itself, and nothing on
// the way to the field is transparent or hidden.

type InlineItem = { id: string; name: string; username: string; fillable: boolean }
type Reply<T> = { ok: true; value: T } | { ok: false; code: string; error: string }

const maxIcons = 4
const css = `
:host { all: initial; }
.icon { all: initial; box-sizing: border-box; display: grid; place-items: center; width: 20px; height: 20px; border-radius: 5px; cursor: pointer; color: #2563eb; background: transparent; }
.icon:hover, .icon:focus-visible { background: rgba(37, 99, 235, 0.12); outline: none; }
.icon svg { width: 16px; height: 16px; }
.menu { all: initial; box-sizing: border-box; display: block; min-width: 240px; max-width: 320px; padding: 4px; border-radius: 10px; border: 1px solid #e2e8f0; background: #fff; color: #0f172a;
  box-shadow: 0 20px 50px -12px rgba(15, 23, 42, 0.22); font: 13px/1.35 -apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Microsoft YaHei', sans-serif; }
.menu button { all: initial; box-sizing: border-box; display: block; width: 100%; padding: 7px 10px; border-radius: 6px; cursor: pointer; font: inherit; color: inherit; }
.menu button:hover, .menu button:focus-visible { background: #f1f5f9; outline: none; }
.menu button[disabled] { opacity: .5; cursor: default; }
.menu strong { display: block; font-weight: 600; }
.menu span { display: block; color: #5b6b80; font-size: 12px; }
.menu p { margin: 0; padding: 7px 10px; color: #5b6b80; }
.menu .open { color: #2563eb; border-top: 1px solid #e2e8f0; border-radius: 0 0 6px 6px; margin-top: 4px; }
@media (prefers-color-scheme: dark) {
  .icon { color: #3b82f6; }
  .menu { background: #111827; color: #f1f5f9; border-color: #1e293b; }
  .menu button:hover, .menu button:focus-visible { background: #182235; }
  .menu span, .menu p { color: #94a3b8; }
  .menu .open { color: #60a5fa; border-color: #1e293b; }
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
      c.setAttribute('fill', 'currentColor')
    }
    svg.append(c)
  }
  return svg
}

function message(key: string): string {
  return chrome.i18n.getMessage(key) || key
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

function trusted(e: MouseEvent, host: HTMLElement, field: HTMLElement): boolean {
  return e.isTrusted && exposed(host) && exposed(field) && document.elementFromPoint(e.clientX, e.clientY) === host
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
        if (!trusted(e, host, field)) return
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
    if (!trusted(e, host, field)) return
    if (menuHost) closeMenu()
    else void openMenu(field)
  })
  document.documentElement.append(host)
  const d = { field, host }
  decorated.push(d)
  place(d)
}

function scan(): void {
  for (const pw of Array.from(document.querySelectorAll<HTMLInputElement>('input[type="password"]'))) {
    if (shown(pw)) decorate(anchor(pw))
  }
  decorated.forEach(place)
}

function start(): void {
  scan()
  let pending = 0
  let scans = 0
  new MutationObserver(() => {
    if (pending || scans > 300) return
    pending = window.setTimeout(() => {
      pending = 0
      scans++
      scan()
    }, 400)
  }).observe(document.documentElement, { childList: true, subtree: true })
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

const marker = '__beaconInline'
const w = window as unknown as Record<string, boolean>
if (window === window.top && /^https?:$/.test(location.protocol) && !w[marker]) {
  w[marker] = true
  start()
}
