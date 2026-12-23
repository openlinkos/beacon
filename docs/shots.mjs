#!/usr/bin/env node
// The site's pictures of the console, all of them with one command, after a release or a change of the console:
//
//   BEACON_USER=ada BEACON_PASSWORD=… node docs/shots.mjs [-url http://127.0.0.1:27001] [-lang en|zh]
//     [-theme light|dark] [-out DIR] [NAME…]
//
// Each picture of the list below is taken in both languages and both themes, at twice its size, cut to the part that
// says the thing, and written as NAME-LANG-THEME.webp into docs/public/media/console. NAMEs take only those.
//
// It only looks. Every request but a read is refused before it leaves the browser, the language is set in the answers
// the console gets and not on the account, and the names people gave things on the demonstration (which are in one
// language) are put into the page's language on their way to the screen.
// Nothing beyond Node 22 and a Chrome or Chromium (CHROME names its binary).
import { spawn } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

// A picture: its page of the console (path), the size of the window, the part to cut (cut: a selector, or several
// whose common frame is taken; pad: a margin around it, or [top, right, bottom, left]), what to do before (steps:
// ['click', selector, text], ['type', selector, text], ['wait', selector], ['js', code]) and the themes, where it needs
// only one. phone: what changes for the picture phones get, taken in a window as narrow as theirs, into
// NAME-phone-LANG-THEME.webp.
const row = text => ['js', `[...document.querySelectorAll('tbody tr')].find(r => r.innerText.includes(${JSON.stringify(text)})).click()`]
const commands = (from, to) => `/timeline?machine=web-01&kinds=command&from=2026-12-22T${from}Z&to=2026-12-22T${to}Z`
const shots = [
  // The heartbeat bar, the figures and the response time as each location sees it; then what each change was.
  { name: 'monitor', path: '/monitors/shop', cut: ['.object-head', '.object-page .card'], pad: 1, phone: { cut: ['.object-head', '.mon-health'] } },
  { name: 'changes', path: '/monitors/shop', cut: ['.mon-abreast > .card header, .mon-abreast > .card h2', '.mon-abreast > .card li:nth-child(5)'] },
  // Who may use what, as which account.
  { name: 'rules', path: '/access-rules', cut: '.data-table' },
  // An API credential of the vault, about to be lent to an agent that will not see it. Nothing is sent.
  { name: 'grant', path: '/vault/items/700e2310f061e274cf30a25ae865fcd6', cut: ['.dialog-head', '.dialog .vault-item form'], pad: [0, 0, 12, 0],
    steps: [['click', 'summary, button', { zh: '访问权限', en: 'Access' }], ['type', '.dialog .vault-item form input', 'ops-agent'], ['js', `for (const e of document.querySelectorAll('.dialog, .dialog-panel')) e.style.borderRadius = 0`]] },
  // What the agent changed in the film of the home page: from the film's own Beacon (docs/shots/film/film.mjs show N,
  // then -url http://127.0.0.1:27881, as chen).
  { name: 'diff', path: '/file-transfers', cut: ['tbody tr:nth-child(1)', 'tbody tr:nth-child(2)'], steps: [row('claude-code')], themes: ['dark'] },
  // People and an agent on one timeline.
  { name: 'timeline', path: commands('22:26:17', '22:29:05'), cut: '.tl-events', phone: { path: commands('22:26:57', '22:28:44') } },
  // The switch.
  { name: 'pause', path: '/ssh-access', cut: ['.page-heading-copy', '.page-heading .page-actions'] },
]

// What the demonstration has that a picture should not: its addresses on this computer, and, in English, the names
// people gave things there in Chinese.
const addresses = { 'http://127.0.0.1:27101/': 'https://shop.example.com/' }
const names = {
  商城首页: 'Shop', 上海: 'Shanghai', 新加坡: 'Singapore', 示例商城: 'Example Shop',
  只读查看: 'Read only', 管理员: 'Administrator', 运维组: 'Operations', 林木: 'Lin Mu', 网站: 'Web', 支付: 'Payments',
  短信服务: 'SMS service', 运维: 'Operations',
  '支付接口告警，查看网站一侧的上游错误': 'payment API alert, checking upstream errors on the web side',
}

const options = { url: 'http://127.0.0.1:27001', out: join(dirname(fileURLToPath(import.meta.url)), 'public/media/console') }
const wanted = []
const args = process.argv.slice(2)
for (let i = 0; i < args.length; i++) {
  if (args[i].startsWith('-')) options[args[i].replace(/^-+/, '')] = args[++i]
  else wanted.push(args[i])
}
const { BEACON_USER: username, BEACON_PASSWORD: password } = process.env
if (!username || !password) {
  console.error('set BEACON_USER and BEACON_PASSWORD to an account of the demonstration without two-factor sign-in')
  process.exit(2)
}
// -page tries a picture that is not on the list: -page /machines [-width 1280] [-height 900] [-cut SELECTOR]
const list = options.page
  ? [{ name: options.name ?? 'try', path: options.page, width: Number(options.width ?? 1280), height: Number(options.height ?? 900), cut: options.cut, steps: options.steps && JSON.parse(options.steps) }]
  : shots.filter(s => !wanted.length || wanted.includes(s.name))
const base = options.url.replace(/\/$/, '')
const languages = options.lang ? [options.lang] : ['en', 'zh']
const themes = options.theme ? [options.theme] : ['light', 'dark']

const signIn = await fetch(base + '/api/v1/sign-in', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Origin: base },
  body: JSON.stringify({ username, password }),
})
if (!signIn.ok) {
  console.error('sign-in failed:', signIn.status, await signIn.text())
  process.exit(1)
}
const cookies = signIn.headers.getSetCookie().map(c => {
  const [pair, ...attributes] = c.split(';').map(x => x.trim())
  const at = pair.indexOf('=')
  const has = name => attributes.some(a => a.toLowerCase() === name)
  const path = attributes.find(a => /^path=/i.test(a))?.slice(5) || '/'
  return { name: pair.slice(0, at), value: pair.slice(at + 1), domain: new URL(base).hostname, path, secure: has('secure'), httpOnly: has('httponly') }
})

const chrome = process.env.CHROME || [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/Applications/Chromium.app/Contents/MacOS/Chromium',
  '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome',
].find(existsSync)
if (!chrome) {
  console.error('no Chrome or Chromium found: set CHROME')
  process.exit(2)
}
const profile = mkdtempSync(join(tmpdir(), 'beacon-shots-'))
const browser = spawn(chrome, [
  '--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--hide-scrollbars', '--no-first-run', '--no-default-browser-check',
], { stdio: ['ignore', 'ignore', 'pipe'] })
const address = await new Promise((resolve, reject) => {
  let said = ''
  browser.stderr.setEncoding('utf8').on('data', s => {
    said += s
    const m = /DevTools listening on (ws:\S+)/.exec(said)
    if (m) resolve(m[1])
  })
  browser.once('exit', () => reject(new Error('Chrome did not start: ' + said.slice(-400))))
})

const ws = new WebSocket(address)
await new Promise(r => ws.addEventListener('open', r, { once: true }))
let seq = 0
const pending = new Map()
const listeners = new Set()
ws.addEventListener('message', event => {
  const m = JSON.parse(event.data)
  if (!m.id) return listeners.forEach(l => l(m))
  const { resolve, reject } = pending.get(m.id)
  pending.delete(m.id)
  if (m.error) reject(new Error(m.error.message))
  else resolve(m.result)
})
const send = (method, params = {}, sessionId) => new Promise((resolve, reject) => {
  const id = ++seq
  pending.set(id, { resolve, reject })
  ws.send(JSON.stringify({ id, method, params, sessionId }))
})
const sleep = ms => new Promise(r => setTimeout(r, ms))

// The answers of the API on their way to the page: in the language asked for, the names included.
const replace = (text, words) => Object.keys(words).sort((a, b) => b.length - a.length).reduce((s, w) => s.replaceAll(w, words[w]), text)
function answer(path, text, lang) {
  if (/\/api\/v1\/me$/.test(path)) return JSON.stringify({ ...JSON.parse(text), language: lang })
  return replace(text, lang === 'en' ? { ...addresses, ...names } : addresses)
}

async function open(lang, theme) {
  const { browserContextId } = await send('Target.createBrowserContext')
  const { targetId } = await send('Target.createTarget', { url: 'about:blank', browserContextId })
  const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true })
  const page = (method, params) => send(method, params, sessionId)
  const refused = new Set()
  const listener = async m => {
    if (m.sessionId !== sessionId || m.method !== 'Fetch.requestPaused') return
    const { requestId, request, responseStatusCode, responseHeaders = [] } = m.params
    try {
      if (responseStatusCode === undefined) {
        if (['GET', 'HEAD', 'OPTIONS'].includes(request.method)) return await page('Fetch.continueRequest', { requestId, interceptResponse: true })
        refused.add(request.method + ' ' + new URL(request.url).pathname)
        return await page('Fetch.failRequest', { requestId, errorReason: 'BlockedByClient' })
      }
      const json = responseHeaders.some(h => h.name.toLowerCase() === 'content-type' && h.value.includes('json'))
      if (!json || responseStatusCode !== 200) return await page('Fetch.continueRequest', { requestId })
      const { body, base64Encoded } = await page('Fetch.getResponseBody', { requestId })
      const text = answer(new URL(request.url).pathname, base64Encoded ? Buffer.from(body, 'base64').toString() : body, lang)
      await page('Fetch.fulfillRequest', {
        requestId, responseCode: 200, body: Buffer.from(text).toString('base64'),
        responseHeaders: responseHeaders.filter(h => !/^content-(length|encoding)$/i.test(h.name)),
      })
    } catch { /* the page went on without this answer */ }
  }
  listeners.add(listener)
  await page('Page.enable')
  await page('Network.enable')
  await page('Fetch.enable', { patterns: [{ urlPattern: base + '/api/*', requestStage: 'Request' }] })
  await page('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: theme }, { name: 'prefers-reduced-motion', value: 'reduce' }] })
  await page('Emulation.setTimezoneOverride', { timezoneId: options.timezone ?? 'Asia/Shanghai' })
  await page('Network.setCookies', { cookies })
  await page('Network.setExtraHTTPHeaders', { headers: { 'Accept-Language': lang === 'zh' ? 'zh-CN,zh;q=0.9' : 'en-GB,en;q=0.9' } })
  await page('Page.addScriptToEvaluateOnNewDocument', { source: `try { localStorage.setItem('beacon-theme', ${JSON.stringify(theme)}) } catch {}` })
  const js = async expression => {
    const { result, exceptionDetails } = await page('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
    if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text)
    return result.value
  }
  return { page, js, refused, close: async () => { listeners.delete(listener); await send('Target.disposeBrowserContext', { browserContextId }) } }
}

const seen = (selector, text) => `[...document.querySelectorAll(${JSON.stringify(selector)})].filter(e => e.getClientRects().length)` +
  (text ? `.find(e => (e.innerText + ' ' + (e.getAttribute('aria-label') ?? '')).includes(${JSON.stringify(text)}))` : '[0]')

async function until(js, expression, what) {
  for (let i = 0; i < 100; i++) {
    if (await js(`!!(${expression})`)) return
    await sleep(100)
  }
  throw new Error('not seen: ' + what)
}

async function take(shot, lang, theme) {
  const { page, js, refused, close } = await open(lang, theme)
  const said = v => (v && typeof v === 'object' && !Array.isArray(v) ? v[lang] : v) // a word that differs between languages
  try {
    const { width = 1180, height = 1300 } = shot
    await page('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: Number(options.scale ?? 2), mobile: width < 600 })
    await page('Page.navigate', { url: base + '/workspace' + shot.path })
    await until(js, seen('main'), shot.path)
    await sleep(1800) // the page's own requests
    for (const [act, selector, text] of shot.steps ?? []) {
      if (act === 'js') await js(selector)
      else {
        await until(js, seen(selector, act === 'type' ? undefined : said(text)), selector + ' ' + (said(text) ?? ''))
        if (act === 'click') await js(`${seen(selector, said(text))}.click()`)
        if (act === 'type') {
          await js(`${seen(selector)}.focus()`)
          await page('Input.insertText', { text: said(text) })
        }
      }
      await sleep(act === 'click' ? 900 : 200)
    }
    await js('document.activeElement?.blur()')
    const pad = [shot.pad ?? 0].flat()
    const [top, right, bottom, left] = pad.length === 4 ? pad : [pad[0], pad[0], pad[0], pad[0]]
    let clip = await js(`(() => {
      const all = ${JSON.stringify([shot.cut ?? 'body'].flat())}.map(s => [...document.querySelectorAll(s)].find(e => e.getClientRects().length)).filter(Boolean).map(e => e.getBoundingClientRect())
      if (!all.length) return null
      const x = Math.min(...all.map(r => r.left)) + scrollX, y = Math.min(...all.map(r => r.top)) + scrollY
      return { x, y, width: Math.max(...all.map(r => r.right)) + scrollX - x, height: Math.max(...all.map(r => r.bottom)) + scrollY - y }
    })()`)
    if (!clip) throw new Error('nothing to cut: ' + shot.cut)
    clip = { x: Math.round(clip.x - left), y: Math.round(clip.y - top), width: Math.round(clip.width + left + right), height: Math.round(clip.height + top + bottom), scale: 1 }
    const file = join(options.out, `${shot.name}-${lang}-${theme}.webp`)
    const { data } = await page('Page.captureScreenshot', { format: 'webp', quality: shot.quality ?? 86, clip, captureBeyondViewport: true })
    writeFileSync(file, Buffer.from(data, 'base64'))
    console.log(`${file}  ${clip.width}x${clip.height}  ${Math.round(statSync(file).size / 1024)} KB${refused.size ? '  refused: ' + [...refused].join(', ') : ''}`)
  } finally {
    await close()
  }
}

mkdirSync(options.out, { recursive: true })
let failed = 0
// each picture, then what phones get of it
const all = list.flatMap(shot => [shot, ...(shot.path && !options.page ? [{ ...shot, height: 2400, ...shot.phone, width: 390, name: shot.name + '-phone' }] : [])])
for (const shot of all) {
  for (const lang of languages) {
    for (const theme of themes.filter(t => !shot.themes || shot.themes.includes(t))) {
      await take(shot, lang, theme).catch(err => {
        failed++
        console.error(`${shot.name} ${lang} ${theme}: ${err.message}`)
      })
    }
  }
}
ws.close()
const exited = new Promise(r => browser.once('exit', r))
browser.kill()
await exited
rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 })
process.exit(failed ? 1 : 0)
