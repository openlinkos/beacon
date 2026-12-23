// The offer to save a login (src/content.ts), as built (dist/chrome/content.js), run against the few browser globals
// it touches: its buttons answer the mouse and the keyboard, and nothing a page does with them. Run by
// scripts/build-extension.sh after the build.

import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import vm from 'node:vm'
import assert from 'node:assert/strict'
import test from 'node:test'

const built = join(dirname(fileURLToPath(import.meta.url)), '..', 'dist', 'chrome', 'content.js')

// An element with what the script asks of one; every button is 80 wide and 30 high, at 700,40.
class Element {
  constructor(tag) { Object.assign(this, { tag, children: [], listeners: {}, style: {}, look: {}, parentElement: null }) }
  append(...of) { for (const c of of) { if (c instanceof Element) c.parentElement = this; this.children.push(c) } }
  replaceChildren(...of) { this.children = []; this.append(...of) }
  remove() { this.gone = true }
  setAttribute() {}
  addEventListener(type, f) { this.listeners[type] = f }
  attachShadow() { this.root = new Element('shadow'); return this.root }
  getBoundingClientRect() { return { left: 700, top: 40, width: 80, height: 30 } }
  find(text) { return this.textContent === text ? this : this.children.map(c => c instanceof Element && c.find(text)).find(Boolean) }
}

// page runs the script and shows an offer to save a login; press is a click on one of its buttons, and over is what
// lies at a point of the page.
async function page() {
  const sent = []
  let tell
  const documentElement = new Element('html')
  const at = { over: () => host() }
  const host = () => documentElement.children.at(-1)
  const window = { location: { protocol: 'https:' }, setTimeout: () => 1, clearTimeout: () => {} }
  window.top = window
  const answers = { pageSettings: { inlineIcon: false, autofillOnLoad: false, saveOffers: false }, offerAction: {} }
  vm.runInNewContext(readFileSync(built, 'utf8'), {
    window, location: window.location, CSSStyleSheet: class { replaceSync() {} },
    document: { documentElement, createElement: tag => new Element(tag), createElementNS: (_, tag) => new Element(tag), elementFromPoint: (x, y) => at.over(x, y) },
    getComputedStyle: el => ({ opacity: '1', visibility: 'visible', display: 'block', filter: 'none', ...el.look }),
    chrome: {
      i18n: { getMessage: key => key },
      runtime: { onMessage: { addListener: f => { tell = f } }, sendMessage: async m => { sent.push(m); return { ok: true, value: answers[m.type] } } },
    },
  })
  tell({ type: 'showOffer', offer: { kind: 'save', username: 'ada', host: 'example.com' } })
  return {
    at, host: host(),
    press: (name, e) => host().root.find(name).listeners.click({ isTrusted: true, ...e }),
    sent: () => sent.filter(m => m.type === 'offerAction').map(m => m.action),
  }
}

const mouse = { detail: 1, clientX: 730, clientY: 50 }
const keyboard = { detail: 0, clientX: 0, clientY: 0 }

for (const [name, action] of [['offerSave', 'save'], ['offerNever', 'never'], ['×', 'dismiss']]) {
  test(`${name} answers the mouse and the keyboard`, async () => {
    for (const e of [mouse, keyboard]) {
      const p = await page()
      p.at.over = (x, y) => (x >= 700 && x <= 780 && y >= 40 && y <= 70 ? p.host : null)
      p.press(name, e)
      assert.deepEqual(p.sent(), [action])
    }
  })
}

test('nothing a page does presses a button', async () => {
  for (const e of [mouse, keyboard]) {
    const script = await page()
    script.press('offerSave', { ...e, isTrusted: false })
    assert.deepEqual(script.sent(), [], 'a click of a script')

    const covered = await page()
    covered.at.over = () => new Element('div')
    covered.press('offerSave', e)
    assert.deepEqual(covered.sent(), [], 'something of the page over it')

    const faint = await page()
    faint.host.look = { opacity: '0.01' }
    faint.press('offerSave', e)
    assert.deepEqual(faint.sent(), [], 'made transparent')
  }
})
