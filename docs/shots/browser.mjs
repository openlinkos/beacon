// A Chrome of its own for a world, spoken to over the DevTools protocol's pipe, and what guide.mjs does on its pages.
import { spawn } from 'node:child_process'
import { existsSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { sleep } from './world/world.mjs'

const chrome = process.env.CHROME || ['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/Applications/Chromium.app/Contents/MacOS/Chromium'].find(existsSync)

export async function browse(world) {
  const profile = mkdtempSync(join(tmpdir(), 'beacon-guide-'))
  const p = spawn(chrome, [
    '--headless=new', '--remote-debugging-pipe', '--enable-unsafe-extension-debugging', `--user-data-dir=${profile}`, '--hide-scrollbars', '--no-first-run', '--no-default-browser-check',
    '--ignore-certificate-errors', `--host-resolver-rules=MAP * 127.0.0.1:${world.ports.world}`,
    '-AppleLanguages', world.lang === 'zh' ? '(zh-CN)' : '(en-GB)', // the language of its own parts, such as a date's field; it takes the word for its first page, which nothing uses
  ], { stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'] })
  let seq = 0, rest = ''
  const pending = new Map()
  p.stdio[4].setEncoding('utf8').on('data', s => {
    const parts = (rest + s).split('\0')
    rest = parts.pop()
    for (const m of parts.map(x => JSON.parse(x))) {
      if (m.method === 'Page.javascriptDialogOpening') send('Page.handleJavaScriptDialog', { accept: true }, m.sessionId).catch(() => {}) // leaving a form that is filled in
      if (!m.id) continue
      const { resolve, reject } = pending.get(m.id)
      pending.delete(m.id)
      if (m.error) reject(new Error(m.error.message))
      else resolve(m.result)
    }
  })
  const send = (method, params = {}, sessionId) => new Promise((resolve, reject) => {
    pending.set(++seq, { resolve, reject })
    p.stdio[3].write(JSON.stringify({ id: seq, method, params, sessionId }) + '\0')
  })
  const close = async () => {
    const gone = new Promise(r => p.once('exit', r))
    p.kill()
    const slow = setTimeout(() => p.kill('SIGKILL'), 5000)
    await gone
    clearTimeout(slow)
    rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 })
  }
  return { send, close }
}

// A page and what is done on it. A word that differs between the languages is { zh, en }.

// find is the element of a selector that is on the screen and says the text: exactly, or else with the fewest words more.
const find = (selector, text) => `((all, text) => text === undefined ? all[0]
  : (says => all.find(e => says(e).includes(text)) ?? all.map(e => [says(e).join(' '), e]).filter(([s]) => s.includes(text)).sort((a, b) => a[0].length - b[0].length)[0]?.[1])(e => [e.innerText?.trim(), e.getAttribute('aria-label'), e.title, e.placeholder].filter(Boolean)))
  ([...document.querySelectorAll(${JSON.stringify(selector)})].filter(e => e.getClientRects().length), ${JSON.stringify(text)})`

export class Page {
  constructor(browser, world, session, target) { Object.assign(this, { browser, world, session, target }) }
  static async open(browser, world, { width = 1180, height = 900, url = 'about:blank', theme = 'light' } = {}) {
    const { targetId } = await browser.send('Target.createTarget', { url: 'about:blank' })
    const { sessionId } = await browser.send('Target.attachToTarget', { targetId, flatten: true })
    const page = new Page(browser, world, sessionId, targetId)
    await page.prepare(width, height, theme)
    if (url !== 'about:blank') await page.go(url)
    return page
  }
  send(method, params) { return this.browser.send(method, params, this.session) }
  async prepare(width, height, theme) {
    await this.send('Page.enable')
    await this.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 2, mobile: width < 600 })
    await this.send('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: theme }, { name: 'prefers-reduced-motion', value: 'reduce' }] })
    await this.send('Emulation.setTimezoneOverride', { timezoneId: this.world.zone })
    await this.send('Page.addScriptToEvaluateOnNewDocument', { source: `try { localStorage.setItem('beacon-theme', ${JSON.stringify(theme)}) } catch {}` })
    // the page's clock is the world's
    await this.send('Page.addScriptToEvaluateOnNewDocument', { source: `(() => {
      const ahead = ${this.world.shift * 1000}, Real = Date
      globalThis.Date = class extends Real { constructor(...a) { a.length ? super(...a) : super(Real.now() + ahead) } static now() { return Real.now() + ahead } }
    })()` })
  }
  async js(expression) {
    const { result, exceptionDetails } = await this.send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true, userGesture: true })
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text)
    return result.value
  }
  api(path) { return this.js(`fetch('/api/v1${path}').then(r => r.json())`) }
  // local is a moment as a date field takes it, in the zone of the page.
  local(ms) { return new Intl.DateTimeFormat('sv-SE', { timeZone: this.world.zone, dateStyle: 'short', timeStyle: 'short' }).format(ms).replace(' ', 'T') }
  say(v) { return v && typeof v === 'object' && !Array.isArray(v) && ('zh' in v || 'en' in v) ? v[this.world.lang] : v }
  async wait(selector, text, seconds = 12) {
    selector = this.say(selector)
    text = this.say(text)
    for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(80)) if (await this.js(`!!(${find(selector, text)})`)) return
    throw new Error(`not seen: ${selector} ${text ?? ''}\n${(await this.js('document.body.innerText')).slice(0, 600)}`)
  }
  async go(url) {
    await this.send('Page.navigate', { url })
    await sleep(300)
    for (let i = 0; i < 100 && await this.js('document.readyState') !== 'complete'; i++) await sleep(60)
  }
  async click(selector, text) {
    await this.wait(selector, text)
    const [x, y] = await this.js(`(() => { const e = ${find(this.say(selector), this.say(text))}; e.scrollIntoView({ block: 'nearest' }); const r = e.getBoundingClientRect(); return [r.x + r.width / 2, r.y + r.height / 2] })()`)
    for (const type of ['mouseMoved', 'mousePressed', 'mouseReleased']) await this.send('Input.dispatchMouseEvent', { type, x, y, button: 'left', clickCount: type === 'mouseMoved' ? 0 : 1 })
    await sleep(500)
  }
  async type(selector, text) { // in place of what the field holds
    await this.wait(selector)
    await this.js(`(() => { const e = ${find(this.say(selector))}; e.focus(); e.select?.() })()`)
    await this.send('Input.insertText', { text: String(this.say(text)) })
    await sleep(120)
  }
  async field(label, text) { // the field with that label
    await this.wait('label, .field', label)
    await this.js(`(() => { const l = ${find('label, .field', this.say(label))}, e = l.control ?? l.querySelector('input, textarea, select') ?? document.getElementById(l.htmlFor); e.focus(); e.select?.() })()`)
    await this.send('Input.insertText', { text: String(this.say(text)) })
    await sleep(120)
  }
  async set(selector, value) { // a list's option by its value or its words, or a field that is not typed in, such as a date
    await this.wait(selector)
    await this.js(`(() => { const e = ${find(this.say(selector))}, w = ${JSON.stringify(this.say(value))}
      const v = e.options ? [...e.options].find(o => o.value === w || o.text.includes(w)).value : w
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(e), 'value').set.call(e, v); e.dispatchEvent(new Event(e.options ? 'change' : 'input', { bubbles: true })) })()`)
    await sleep(250)
  }
  top(selector) { // scrolls a dialog until the part is at its top
    return this.js(`(() => { const e = ${find(selector)}, b = e.closest('.dialog-body'); b.scrollTop += e.getBoundingClientRect().top - b.getBoundingClientRect().top - 8 })()`)
  }
  async key(key, code = key, windowsVirtualKeyCode = { Enter: 13, Tab: 9, Escape: 27 }[key] ?? 0) {
    for (const type of ['keyDown', 'keyUp']) await this.send('Input.dispatchKeyEvent', { type, key, code, windowsVirtualKeyCode, ...(type === 'keyDown' && key === 'Enter' ? { text: '\r' } : {}) })
    await sleep(150)
  }
  async write(text) { for (const c of this.say(text)) { await this.send('Input.dispatchKeyEvent', { type: 'char', text: c }); await sleep(12) } }

  // rect is the frame around all the parts named: [selector, text] or a selector each.
  async rect(parts, pad = 0) {
    const [top, right, bottom, left] = [pad].flat().length === 4 ? pad : [pad, pad, pad, pad]
    const all = []
    for (const p of [parts].flat()) {
      const [selector, text] = Array.isArray(p) ? p : [this.say(p)]
      const r = await this.js(`(() => { const e = ${find(this.say(selector), this.say(text))}; if (!e) return null; const r = e.getBoundingClientRect(); return [r.left, r.top, r.right, r.bottom] })()`)
      if (!r) throw new Error('nothing to cut: ' + JSON.stringify(p))
      all.push(r)
    }
    // whole pixels inside the parts, or an edge shows what lies behind
    const [width, height] = await this.js('[innerWidth, innerHeight]')
    const x = Math.ceil(Math.max(0, Math.min(...all.map(r => r[0])) - left)), y = Math.ceil(Math.max(0, Math.min(...all.map(r => r[1])) - top))
    return { x, y, width: Math.floor(Math.min(width, Math.max(...all.map(r => r[2])) + right)) - x, height: Math.floor(Math.min(height, Math.max(...all.map(r => r[3])) + bottom)) - y }
  }
  // mark draws the one box, over everything, dialogs too.
  async mark(selector, text, pad = 4) {
    const r = await this.rect([[selector, text]], pad)
    await this.js(`(() => { const d = document.createElement('div'); d.className = 'guide-mark'; d.popover = 'manual'
      d.style.cssText = 'position:fixed;inset:auto;margin:0;padding:0;background:none;pointer-events:none;overflow:visible;box-sizing:border-box;border:2px solid #1f6feb;border-radius:9px;left:${r.x}px;top:${r.y}px;width:${r.width}px;height:${r.height}px'
      document.body.append(d); d.showPopover() })()`)
  }
  async take(file, clip, quality = 86, scale = 1) {
    const box = { x: Math.round(clip.x), y: Math.round(clip.y), width: Math.round(clip.width), height: Math.round(clip.height), scale }
    const { data } = await this.send('Page.captureScreenshot', { format: file.endsWith('.png') ? 'png' : 'webp', ...(file.endsWith('.png') ? {} : { quality }), clip: box })
    const bytes = Buffer.from(data, 'base64')
    writeFileSync(file, bytes)
    const kb = Math.round(bytes.length / 1024)
    console.log(`${file}  ${box.width}x${box.height}  ${kb} KB${kb > 120 ? '  TOO LARGE' : ''}`)
  }
  close() { return this.browser.send('Target.closeTarget', { targetId: this.target }) }
}
