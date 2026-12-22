#!/usr/bin/env node
// Screenshots of the console's pages, to compare before and after a change to its look or its words:
//
//   BEACON_USER=ada BEACON_PASSWORD=… node scripts/console-shots.mjs [-url http://127.0.0.1:17001]
//     [-out DIR] [-width 1440] [-theme light|dark] [-lang en|zh] [PATH…]
//
// It signs in as a person without two-factor sign-in (a throwaway account on a test Beacon, such as
// deploy/try's), starts a headless Chrome or Chromium (CHROME names its binary), opens each page with that
// session and writes one PNG per page, the whole page up to 4000 pixels high. Without PATHs it takes every
// page of the navigation, into DIR (beacon-shots in the system's temporary folder unless -out names one).
// Nothing beyond Node 22 and a Chrome: the DevTools protocol over Node's WebSocket.
import { spawn } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const pages = [
  '/', '/monitors', '/alerts', '/maintenance', '/status-pages', '/machines', '/terminal', '/clusters', '/databases',
  '/jobs', '/sessions', '/commands', '/file-transfers', '/access-rules', '/ssh-access', '/vault',
  '/vault/collections', '/vault/sends', '/vault/tools/generator', '/vault/reports', '/vault/settings', '/people', '/groups', '/agents',
  '/tokens', '/audit', '/sign-ins', '/changes', '/timeline', '/settings/general', '/settings/security', '/settings/email',
  '/settings/storage', '/notifications', '/notification-rules', '/alert-callbacks', '/locations', '/docker-hosts',
  '/account', '/vault/tools/domains', '/vault/emergency-access', '/vault/tools/export', '/mcp', '/api',
]

const options = { url: 'http://127.0.0.1:17001', out: join(tmpdir(), 'beacon-shots'), width: '1440', theme: 'light', lang: 'en' }
const paths = []
const args = process.argv.slice(2)
for (let i = 0; i < args.length; i++) {
  if (args[i].startsWith('-')) options[args[i].replace(/^-+/, '')] = args[++i]
  else paths.push(args[i])
}
const user = process.env.BEACON_USER
const password = process.env.BEACON_PASSWORD
if (!user || !password) {
  console.error('set BEACON_USER and BEACON_PASSWORD to a test account without two-factor sign-in')
  process.exit(2)
}
const base = options.url.replace(/\/$/, '')
const width = Number(options.width)

// Sign in as the console does, and keep the session's cookies.
const signIn = await fetch(base + '/api/v1/sign-in', {
  method: 'POST',
  headers: { 'Content-Type': 'application/json', Origin: base },
  body: JSON.stringify({ username: user, password }),
})
if (!signIn.ok) {
  console.error('sign-in failed:', signIn.status, await signIn.text())
  process.exit(1)
}
const { csrf } = await signIn.json()
const cookies = signIn.headers.getSetCookie().map(c => {
  const [pair, ...attrs] = c.split(';').map(x => x.trim())
  const at = pair.indexOf('=')
  const attr = name => attrs.find(a => a.toLowerCase().startsWith(name))
  return {
    name: pair.slice(0, at), value: pair.slice(at + 1), domain: new URL(base).hostname,
    path: attr('path=')?.slice(5) || '/', secure: Boolean(attr('secure')), httpOnly: Boolean(attr('httponly')),
  }
})

const chrome = process.env.CHROME || [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/Applications/Chromium.app/Contents/MacOS/Chromium',
  '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome',
].find(existsSync)
if (!chrome) {
  console.error('no Chrome or Chromium found: set CHROME')
  process.exit(2)
}
const profile = mkdtempSync(join(tmpdir(), 'console-shots-'))
const port = 9300 + Math.floor(Math.random() * 500)
const browser = spawn(chrome, [
  '--headless=new', `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`,
  '--hide-scrollbars', '--no-first-run', '--no-default-browser-check',
], { stdio: 'ignore' })

let version
for (let i = 0; i < 50 && !version; i++) {
  await new Promise(r => setTimeout(r, 200))
  version = await fetch(`http://127.0.0.1:${port}/json/version`).then(r => r.json()).catch(() => undefined)
}
if (!version) {
  browser.kill()
  console.error('Chrome did not start')
  process.exit(1)
}

const ws = new WebSocket(version.webSocketDebuggerUrl)
await new Promise(r => ws.addEventListener('open', r, { once: true }))
let seq = 0
const pending = new Map()
const listeners = new Set()
ws.addEventListener('message', event => {
  const m = JSON.parse(event.data)
  if (m.id && pending.has(m.id)) {
    const { resolve, reject } = pending.get(m.id)
    pending.delete(m.id)
    if (m.error) reject(new Error(m.error.message))
    else resolve(m.result)
  } else if (m.method) {
    for (const l of listeners) l(m)
  }
})
function send(method, params = {}, sessionId) {
  const id = ++seq
  ws.send(JSON.stringify({ id, method, params, sessionId }))
  return new Promise((resolve, reject) => pending.set(id, { resolve, reject }))
}

const { targetId } = await send('Target.createTarget', { url: 'about:blank' })
const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true })
const page = (method, params) => send(method, params, sessionId)
const mobile = width < 600
const viewport = height => page('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile })
await page('Page.enable')
await page('Network.enable')
await viewport(900)
await page('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: options.theme }] })
await page('Network.setCookies', { cookies })
await page('Network.setExtraHTTPHeaders', { headers: { 'Accept-Language': options.lang === 'zh' ? 'zh-CN,zh;q=0.9' : 'en-GB,en;q=0.9' } })
// The console keeps its theme in localStorage (frontend/src/theme.ts), set before each page loads, and
// the person's language on their account (PUT /api/v1/me/preferences), which this changes.
await page('Page.addScriptToEvaluateOnNewDocument', { source: `try { localStorage.setItem('beacon-theme', ${JSON.stringify(options.theme)}) } catch {}` })
const language = await fetch(base + '/api/v1/me/preferences', {
  method: 'PUT',
  headers: { 'Content-Type': 'application/json', Origin: base, Cookie: cookies.map(c => `${c.name}=${c.value}`).join('; '), 'X-CSRF-Token': csrf ?? '' },
  body: JSON.stringify({ language: options.lang }),
})
if (!language.ok) console.error('the language was not set:', language.status, await language.text())

function loaded() {
  return new Promise(resolve => {
    const l = m => {
      if (m.method === 'Page.loadEventFired' && m.sessionId === sessionId) {
        listeners.delete(l)
        resolve()
      }
    }
    listeners.add(l)
  })
}

mkdirSync(options.out, { recursive: true })
// a PATH is the console's, with or without its /workspace
for (const path of (paths.length ? paths : pages).map(p => p.replace(/^\/workspace(?=\/|$)/, '') || '/')) {
  const done = loaded()
  await page('Page.navigate', { url: base + '/workspace' + (path === '/' ? '/' : path) })
  await done
  await new Promise(r => setTimeout(r, 1500)) // the page's own requests
  const { result } = await page('Runtime.evaluate', { expression: 'document.documentElement.scrollHeight', returnByValue: true })
  await viewport(Math.min(Math.max(900, result.value), 4000))
  await new Promise(r => setTimeout(r, 300))
  const shot = await page('Page.captureScreenshot', { format: 'png' })
  const name = (path.replace(/^\//, '').replace(/[/?=&]+/g, '_') || 'overview') + '.png'
  writeFileSync(join(options.out, name), Buffer.from(shot.data, 'base64'))
  await viewport(900)
  console.log(join(options.out, name))
}

ws.close()
const exited = new Promise(r => browser.once('exit', r))
browser.kill()
await exited
rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 })
