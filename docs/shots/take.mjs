// Takes the pictures of a list (run): guide.mjs has the guide's, docs/shots.mjs those and the home page's.
//
// They are taken in a made-up world, a Beacon of its own with the machines of example.com (world/world.mjs, which
// builds it). The pictures are what the console shows: nothing is painted over, only the one box (mark) around what a
// step names is drawn on top. Each run starts from the same moment, so a picture changes only when the console does.
import { mkdirSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { browse, Page } from './browser.mjs'
import { Person, people } from './world/seed.mjs'
import { World, sleep } from './world/world.mjs'

const docs = join(dirname(fileURLToPath(import.meta.url)), '..')
const options = {}, wanted = []
for (let args = process.argv.slice(2), i = 0; i < args.length; i++) {
  if (args[i].startsWith('-')) options[args[i].replace(/^-+/, '')] = args[++i]
  else wanted.push(args[i])
}

// ---- the pictures

const seen = {} // who is signed in, by world
async function enter(browser, world, who) {
  if (seen[world.name] === who) return
  if (world.film) return await world.enter(browser)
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

// Every picture there is of a shot: one for the guide; for the home page one in each theme, and as many for phones, taken
// in a window as narrow as theirs.
const variants = shot => !shot.home ? [{ ...shot, theme: 'light' }]
  : [shot, { ...shot, height: 2400, ...shot.phone, width: 390, phone: true }].flatMap(s => (shot.themes ?? ['light', 'dark']).map(theme => ({ width: 1180, height: 1300, ...s, theme })))

async function picture(browser, world, shot) {
  if (shot.as !== null) await enter(browser, world, shot.as ?? 'owner')
  const page = await Page.open(browser, world, { width: 960, ...shot })
  const open = async path => {
    await page.go((world.film ? world.url : 'https://beacon.example.com') + (path.startsWith('/status/') || path === '/status' ? '' : '/workspace') + path)
    await sleep(1300) // the page's own requests
  }
  const save = async (page, clip, scale = 1) => { // of another page than the one opened here
    await page.take(file, clip, shot.quality, scale)
    return saved
  }
  const name = shot.home ? `${shot.name}${shot.phone === true ? '-phone' : ''}-${world.lang}-${shot.theme}` : `${shot.name}-${world.lang}`
  const file = join(options.out ?? join(docs, 'public/media', shot.home ? 'console' : 'guide'), `${name}.${options.png ? 'png' : 'webp'}`)
  mkdirSync(dirname(file), { recursive: true })
  try {
    if (shot.path) await open(shot.path)
    if (await shot.steps?.(page, { browser, world, open, consent, save, phone: shot.phone === true }) === saved) return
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
    await page.take(join(tmpdir(), `${name}.png`), { x: 0, y: 0, width: shot.width ?? 960, height: shot.height ?? 900 }, 0, 0.5).catch(() => {})
    throw e
  } finally {
    await page.close()
  }
}

// film is the Beacon that `film/film.mjs show N` starts on what the home page's film left; only its language is set.
const film = lang => ({
  name: 'film', film: true, lang, zone: 'Asia/Shanghai', shift: 0, url: 'http://127.0.0.1:27881', ports: { world: 27881 },
  async enter(browser) {
    const headers = { 'Content-Type': 'application/json', Origin: this.url }
    const r = await fetch(this.url + '/api/v1/sign-in', { method: 'POST', headers, body: JSON.stringify({ username: 'chen', password: 'beacon-demo-2026' }) }), pairs = r.headers.getSetCookie().map(c => c.split(';')[0])
    if (!r.ok) throw new Error('the film’s Beacon refuses chen: ' + r.status)
    await fetch(this.url + '/api/v1/me/preferences', { method: 'PUT', headers: { ...headers, Cookie: pairs.join('; '), 'X-CSRF-Token': (await r.json()).csrf }, body: JSON.stringify({ language: lang }) })
    await browser.send('Storage.setCookies', { cookies: pairs.map(p => ({ name: p.slice(0, p.indexOf('=')), value: p.slice(p.indexOf('=') + 1), url: 'https://127.0.0.1/', secure: true, httpOnly: true, path: '/' })) })
  },
})
const answers = world => fetch(world.url + '/livez').then(r => r.ok, () => false)

// run takes the pictures of a list, or those the command line names.
export async function run(shots) {
  const unknown = wanted.filter(n => !shots.some(s => s.name === n))
  if (unknown.length) {
    console.error('no such picture:', unknown.join(', '))
    process.exit(2)
  }
  let failed = 0
  const all = async (world, some) => {
    const browser = await browse(world)
    try {
      for (const shot of some) for (const v of variants(shot)) {
        await picture(browser, world, v).catch(e => {
          failed++
          console.error(`${shot.name} ${world.lang}: ${e.message}`)
        })
      }
    } finally {
      await browser.close()
      delete seen[world.name]
    }
  }
  const list = shots.filter(s => !wanted.length || wanted.includes(s.name))
  for (const lang of options.lang ? [options.lang] : ['zh', 'en']) {
    const fresh = list.filter(s => s.fresh), seeded = list.filter(s => !s.fresh && !s.film), changing = seeded.filter(s => s.changes), filmed = list.filter(s => s.film)
    if (fresh.length) {
      const world = new World('fresh-' + lang)
      await (await import('./world/fresh.mjs')).fresh(world)
      await all(world, fresh)
      if (!options.keep) world.stop()
    }
    if (seeded.length) {
      const world = new World(lang)
      if (!options.keep || !await answers(world)) await world.start()
      await all(world, [...seeded.filter(s => !s.changes), ...changing])
      if (!options.keep) world.stop()
      else if (changing.length) await world.start()
    }
    if (filmed.length) {
      if (await answers(film(lang))) await all(film(lang), filmed)
      else if (wanted.length) throw new Error('start the film’s Beacon first: node docs/shots/film/film.mjs show N')
      else console.log(filmed.map(s => s.name).join(', ') + ': left as it is, for the film’s Beacon does not run (docs/shots/film/film.mjs show N)')
    }
  }
  process.exit(failed ? 1 : 0)
}
