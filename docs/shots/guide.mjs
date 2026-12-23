#!/usr/bin/env node
// The guide's pictures, all of them with one command, after a release or a change of the console:
//
//   VICTORIA_METRICS=… node docs/shots/guide.mjs [-lang zh|en] [-out DIR] [-keep yes] [NAME…]
//
// Each picture of the list below is taken in Chinese and English, light, at twice its size, cut to the part its step
// is about, and written as NAME-zh.webp and NAME-en.webp into docs/public/media/guide. NAMEs take only those.
//
// They are taken in a made-up world, a Beacon of its own with the machines of example.com (world/world.mjs, which
// builds it; its first run needs `build` and `seed` there). The pictures are what the console shows: nothing is
// painted over, only the one box (mark) around what a step names is drawn on top. Each run starts from the same
// moment, so a picture changes only when the console does; -keep yes leaves the world running for the next one.
//
// Nothing beyond Node 22, macOS and a Chrome (CHROME names its binary).
import { mkdirSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { browse, Page } from './browser.mjs'
import { shots } from './pictures.mjs'
import { Person, people } from './world/seed.mjs'
import { World, sleep } from './world/world.mjs'

const docs = join(dirname(fileURLToPath(import.meta.url)), '..')
const options = { out: join(docs, 'public/media/guide') }, wanted = []
for (let args = process.argv.slice(2), i = 0; i < args.length; i++) {
  if (args[i].startsWith('-')) options[args[i].replace(/^-+/, '')] = args[++i]
  else wanted.push(args[i])
}
const unknown = wanted.filter(n => !shots.some(s => s.name === n))
if (unknown.length) {
  console.error('no such picture:', unknown.join(', '))
  process.exit(2)
}
const list = shots.filter(s => !wanted.length || wanted.includes(s.name))

// ---- the pictures

const seen = {} // who is signed in, by world
async function enter(browser, world, who) {
  if (seen[world.name] === who) return
  if (world.fresh) await world.owner()
  const name = people[world.lang][who]
  const p = await new Person(world, name).signIn()
  await browser.send('Storage.setCookies', { cookies: Object.entries(p.jar).map(([name, value]) => ({ name, value, url: 'https://beacon.example.com/', secure: true, httpOnly: true, path: '/' })) })
  seen[world.name] = who
}

// consent is the address Claude Code opens in the browser when it connects to Beacon the first time.
async function consent(world) {
  const headers = { 'Content-Type': 'application/json', 'X-Forwarded-For': '198.51.100.24', 'X-Forwarded-Proto': 'https' }, redirect = 'http://localhost:52814/callback'
  const client = await fetch(world.url + '/oauth/register', { method: 'POST', headers, body: JSON.stringify({ client_name: 'Claude Code', redirect_uris: [redirect], grant_types: ['authorization_code', 'refresh_token'], response_types: ['code'], token_endpoint_auth_method: 'none' }) }).then(r => r.json())
  return 'https://beacon.example.com/oauth/authorize?' + new URLSearchParams({ response_type: 'code', client_id: client.client_id, redirect_uri: redirect, code_challenge: 'E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM', code_challenge_method: 'S256', state: 'made-up', resource: 'https://beacon.example.com/mcp' })
}

const saved = Symbol('saved')

async function picture(browser, world, shot) {
  if (shot.as !== null) await enter(browser, world, shot.as ?? 'owner')
  const page = await Page.open(browser, world, { width: 960, ...shot })
  const open = async path => {
    await page.go('https://beacon.example.com' + (path.startsWith('/status/') || path === '/status' ? '' : '/workspace') + path)
    await sleep(1300) // the page's own requests
  }
  const save = async (page, clip, scale = 1) => { // of another page than the one opened here
    await page.take(file, clip, shot.quality, scale)
    return saved
  }
  const file = join(options.out, `${shot.name}-${world.lang}.${options.png ? 'png' : 'webp'}`)
  try {
    if (shot.path) await open(shot.path)
    if (await shot.steps?.(page, { browser, world, open, consent, save }) === saved) return
    await page.js(`document.fonts.ready.then(() => true)`)
    if (!shot.focus) await page.js('document.activeElement?.blur()')
    await page.send('Input.dispatchMouseEvent', { type: 'mouseMoved', x: 1, y: 1 })
    if (shot.mark) await page.mark(...shot.mark)
    // a dialog is cut along its frame: its round corners would show what lies behind it
    await page.js(`for (const e of document.querySelectorAll('.dialog, .dialog-panel, .ws-modal')) e.style.borderRadius = 0`)
    await sleep(300)
    const clip = await page.rect(shot.cut, shot.pad)
    if (shot.max) clip.height = Math.min(clip.height, shot.max)
    await page.take(file, clip, shot.quality)
  } catch (e) {
    await page.take(join(tmpdir(), `${shot.name}-${world.lang}.png`), { x: 0, y: 0, width: shot.width ?? 960, height: shot.height ?? 900 }, 0, 0.5).catch(() => {})
    throw e
  } finally {
    await page.close()
  }
}

mkdirSync(options.out, { recursive: true })
let failed = 0
for (const lang of options.lang ? [options.lang] : ['zh', 'en']) {
  for (const fresh of [true, false]) {
    const some = list.filter(s => !!s.fresh === fresh)
    if (!some.length) continue
    const world = new World((fresh ? 'fresh-' : '') + lang)
    if (fresh) await (await import('./world/fresh.mjs')).fresh(world)
    else if (!options.keep || !await fetch(world.url + '/livez').then(r => r.ok, () => false)) await world.start()
    const browser = await browse(world)
    try {
      for (const shot of some) {
        await picture(browser, world, shot).catch(e => {
          failed++
          console.error(`${shot.name} ${lang}: ${e.message}`)
        })
      }
    } finally {
      await browser.close()
      if (!options.keep) world.stop()
    }
  }
}
process.exit(failed ? 1 : 0)
