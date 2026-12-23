#!/usr/bin/env node
// The world the guide's pictures are taken in: a Beacon of its own, with the machines, web sites, cluster and
// databases of example.com, once in Chinese and once in English. guide.mjs calls it; by hand:
//
//   node docs/shots/world/world.mjs build           Beacon from this checkout, the made-up machines and the shim
//   node docs/shots/world/world.mjs seed zh|en      lives through the weeks before today (seed.mjs), some ten minutes
//   node docs/shots/world/world.mjs start zh|en     as it stood when the seed ended, always at the same moment
//   node docs/shots/world/world.mjs stop
//
// VICTORIA_METRICS names VictoriaMetrics' program (github.com/VictoriaMetrics/VictoriaMetrics/releases), WORLD_DIR
// the folder everything is kept in, WORLD_SOURCE another checkout to build Beacon from. Everything listens on this
// computer only, from port WORLD_BASE on. For macOS: the clock and the addresses are those of shim.c.
import { execFileSync, spawn } from 'node:child_process'
import { closeSync, cpSync, existsSync, mkdirSync, openSync, readFileSync, rmSync, writeFileSync, writeSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
export const root = process.env.WORLD_DIR ?? join(tmpdir(), 'beacon-world')
const bin = join(root, 'bin')
export const source = process.env.WORLD_SOURCE ?? join(here, '../../..')
const base = Number(process.env.WORLD_BASE ?? 27831)
export const sleep = ms => new Promise(r => setTimeout(r, ms))

// The machines, by the last part of their address (machine.go has the same list).
const hosts = { 'web-1': 11, 'web-2': 12, 'api-1': 13, 'db-1': 14, 'cache-1': 15, 'ci-1': 16, 'backup-1': 17, 'edge-tokyo': 18, 'edge-frankfurt': 19, k8s: 30 }
export const locations = ['tokyo', 'frankfurt']
const zones = { zh: 'Asia/Shanghai', en: 'Europe/London' }

export function build() {
  mkdirSync(bin, { recursive: true })
  const run = (cwd, program, ...args) => execFileSync(program, args, { cwd, stdio: 'inherit' })
  // a program that runs is not written over: macOS would kill whatever starts from it
  for (const f of ['beacon', 'beacon-probe', 'world', 'shim.dylib']) rmSync(join(bin, f), { force: true })
  if (!process.env.WORLD_SOURCE) {
    run(source, 'sh', 'scripts/build-workspace.sh')
    run(source, 'node', 'contrib/browser-extension/build.mjs')
  }
  for (const p of ['beacon', 'beacon-probe']) run(source, 'go', 'build', '-o', join(bin, p), './cmd/' + p)
  run(join(here, '../../..'), 'go', 'build', '-tags', 'shots', '-o', join(bin, 'world'), './docs/shots/world')
  run(here, 'cc', '-dynamiclib', '-O2', '-Wall', '-o', join(bin, 'shim.dylib'), 'shim.c', '-framework', 'Security', '-framework', 'CoreFoundation')
}

// World is one Beacon and what it watches; name is zh or en, or fresh-zh, fresh-en for one that is just installed.
export class World {
  constructor(name) {
    this.name = name
    this.lang = name.slice(-2)
    this.fresh = name.startsWith('fresh')
    this.dir = join(root, name)
    const first = base + 5 * ['zh', 'en', 'fresh-zh', 'fresh-en'].indexOf(name)
    this.ports = { beacon: first, gateway: first + 1, ssh: first + 2, metrics: first + 3, world: first + 4 }
    this.zone = zones[this.lang]
    this.url = 'http://127.0.0.1:' + this.ports.beacon
  }

  path(...p) { return join(this.dir, ...p) }

  // ---- the clock: the seconds the world is ahead of this computer, shared with every program of the world

  get shift() { return existsSync(this.path('map')) ? Number(readFileSync(this.path('map')).readBigInt64LE(0)) : 0 }
  now() { return Date.now() + this.shift * 1000 }
  set(ms) { // moves the world to a moment
    const b = Buffer.alloc(8), f = openSync(this.path('map'), 'r+')
    b.writeBigInt64LE(BigInt(Math.round((ms - Date.now()) / 1000)))
    writeSync(f, b, 0, 8, 0)
    closeSync(f)
  }
  // at is the moment of a local time, some days before the day the pictures are taken: a working day already over.
  at(days, time) {
    const local = ms => Object.fromEntries(new Intl.DateTimeFormat('en-GB', { timeZone: this.zone, year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).formatToParts(ms).map(p => [p.type, p.value]))
    const moment = (ms, t) => { // the zone's offset is found by asking for it
      const d = local(ms), utc = Date.parse(`${d.year}-${d.month}-${d.day}T${t}:00Z`), l = local(utc)
      return utc - (Date.parse(`${l.year}-${l.month}-${l.day}T${l.hour}:${l.minute}:00Z`) - utc)
    }
    let day = Date.now()
    while ([0, 6].includes(new Date(moment(day, '12:00')).getUTCDay()) || moment(day, '15:30') > Date.now()) day -= 864e5
    return moment(day - days * 864e5, time)
  }

  // ---- the programs

  run(name, program, args, env = {}) {
    const log = openSync(this.path('log', name + '.log'), 'a')
    const p = spawn(program, args, { cwd: this.dir, detached: true, stdio: ['ignore', log, log], env: { ...this.env(), ...env } })
    closeSync(log)
    p.unref()
    writeFileSync(this.path(name + '.pid'), String(p.pid))
  }
  env() {
    return {
      PATH: process.env.PATH, HOME: this.dir, TZ: this.zone,
      DYLD_INSERT_LIBRARIES: join(bin, 'shim.dylib'), WORLD_MAP: this.path('map'), WORLD_PORT: String(this.ports.world), WORLD_SSH: String(this.ports.ssh),
      WORLD_HOSTS: Object.entries(hosts).map(([n, i]) => `${n}.example.com=${i}`).join(','),
      BEACON_DATA_DIR: this.path('data'), BEACON_PUBLIC_URL: 'https://beacon.example.com', BEACON_VM_URL: 'http://127.0.0.1:' + this.ports.metrics, BEACON_TRUSTED_PROXIES: '127.0.0.1',
      BEACON_SSH_PUBLIC_ADDRESS: 'beacon.example.com:17002', ...(!this.fresh && { BEACON_LANGUAGE: this.lang, BEACON_TIMEZONE: this.zone }), // a new installation asks its first owner
     
    }
  }
  cli(...args) { return execFileSync(join(bin, 'beacon'), args, { env: this.env(), encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }) }

  // create makes an empty world at a moment.
  create(ms) {
    this.stop()
    rmSync(this.dir, { recursive: true, force: true })
    for (const d of ['data', 'metrics', 'world', 'log']) mkdirSync(this.path(d), { recursive: true })
    writeFileSync(this.path('map'), Buffer.alloc(8 + 8 * 65536))
    this.set(ms)
  }

  async up(probes = true) {
    const metrics = process.env.VICTORIA_METRICS
    if (!metrics) throw new Error("set VICTORIA_METRICS to VictoriaMetrics' program")
    const p = this.ports
    this.run('metrics', metrics, ['-storageDataPath=' + this.path('metrics'), '-httpListenAddr=127.0.0.1:' + p.metrics, '-retentionPeriod=120d', '-memory.allowedBytes=192MB'], { GOMAXPROCS: '2' })
    for (let i = 0; i < 80 && !await fetch(`http://127.0.0.1:${p.metrics}/health`).then(r => r.ok, () => false); i++) await sleep(100)
    this.run('world', join(bin, 'world'), ['serve', '-dir', this.path('world'), '-map', this.path('map'), '-port', String(p.world), '-beacon', '127.0.0.1:' + p.beacon, '-ca', this.path('ca.pub'), ...(this.fresh ? ['-bare', 'web-1'] : [])])
    for (let i = 0; i < 200 && !await this.site('', 'up').then(r => r.ok, () => false); i++) await sleep(100) // a program just built is slow the first time
    await this.beacon()
    if (probes) this.probes()
    this.watchdog()
  }
  async beacon() {
    const p = this.ports
    this.run('beacon', join(bin, 'beacon'), ['serve', '-data-dir', this.path('data'), '-listen', '127.0.0.1:' + p.beacon, '-gateway-listen', '127.0.0.1:' + p.gateway, '-ssh-listen', '127.0.0.1:' + p.ssh])
    for (let i = 0; i < 80; i++) {
      if (await fetch(this.url + '/livez').then(r => r.ok, () => false)) break
      if (i === 79) throw new Error('Beacon does not start: ' + this.path('log/beacon.log'))
      await sleep(250)
    }
    if (!existsSync(this.path('ca.pub'))) writeFileSync(this.path('ca.pub'), this.cli('machine', 'ca'))
  }
  probes() {
    locations.forEach((l, i) => {
      if (existsSync(this.path(l + '.token'))) this.run('probe-' + l, join(bin, 'beacon-probe'), ['agent', '-gateway', 'http://127.0.0.1:' + this.ports.gateway, '-token-file', this.path(l + '.token'), '-state', this.path('probe-' + l), '-interval', '20s', '-textfile', '', '-listen', '', '-proc', this.path('none')], { WORLD_FROM: String(i + 2) })
    })
  }
  // watchdog says that the rules are at work, as the rule engine of an installation does.
  watchdog() {
    if (!existsSync(this.path('rules.token'))) writeFileSync(this.path('rules.token'), this.cli('config', 'rules-token'))
    this.run('watchdog', process.execPath, ['-e', `const t=require('fs').readFileSync('rules.token','utf8').trim();const f=()=>fetch('http://127.0.0.1:${this.ports.gateway}/api/v2/alerts',{method:'POST',headers:{Authorization:'Bearer '+t,'Content-Type':'application/json'},body:'[{"labels":{"alertname":"Watchdog","severity":"none"}}]'}).catch(()=>{});f();setInterval(f,30000)`], { DYLD_INSERT_LIBRARIES: '' })
  }

  // down stops the programs, or those named, and waits until they are gone.
  down(...names) {
    for (const n of names.length ? names : ['watchdog', ...locations.map(l => 'probe-' + l), 'beacon', 'world', 'metrics']) {
      const file = this.path(n + '.pid')
      if (!existsSync(file)) continue
      const pid = Number(readFileSync(file, 'utf8')), alive = () => { try { process.kill(pid, 0); return true } catch { return false } }
      try { process.kill(pid, n.startsWith('probe') ? 'SIGKILL' : 'SIGTERM') } catch { /* gone */ } // a probe asked to stop reports the check it breaks off as failed
      for (let i = 0; i < 80 && alive(); i++) execFileSync('sleep', ['0.1'])
      if (alive()) process.kill(pid, 'SIGKILL')
      rmSync(file)
    }
  }
  stop() { this.down() }

  // keep stores the world as it stands (it is stopped for it), and start puts it back there, whatever was done to it since.
  keep() {
    const at = this.now()
    this.stop()
    rmSync(this.path('kept'), { recursive: true, force: true })
    mkdirSync(this.path('kept'))
    for (const d of ['data', 'metrics', 'world']) cpSync(this.path(d), this.path('kept', d), { recursive: true, filter: f => !f.endsWith('.sock') && !f.endsWith('.lock') })
    writeFileSync(this.path('kept/at'), String(at))
  }
  async start() {
    this.stop()
    if (!existsSync(this.path('kept/at'))) throw new Error(`there is no world ${this.name} yet: seed it first`)
    for (const d of ['data', 'metrics', 'world']) {
      rmSync(this.path(d), { recursive: true, force: true })
      cpSync(this.path('kept', d), this.path(d), { recursive: true })
    }
    for (const l of locations) rmSync(this.path('probe-' + l), { recursive: true, force: true })
    this.set(Number(readFileSync(this.path('kept/at'), 'utf8')))
    await this.up()
  }

  // site breaks a web site of the world or mends it: down, slow, up, the number of the location it
  // cannot be reached from, or down-23 for those it is down for.
  site(name, how) { return fetch(`http://127.0.0.1:${this.ports.world}/.world/${name}/${how}`) }
}

async function main([what, name = 'zh']) {
  if (what === 'build') build()
  else if (what === 'seed') await (await import('./seed.mjs')).seed(new World(name))
  else if (what === 'start') { const w = new World(name); await w.start(); console.log(`${w.name} stands at ${new Date(w.now()).toISOString()}, on ${w.url}`) }
  else if (what === 'stop') for (const n of ['zh', 'en', 'fresh-zh', 'fresh-en']) new World(n).stop()
  else { console.error('world.mjs build | seed zh|en | start zh|en | stop'); process.exit(2) }
}
// not awaited at the top: seed.mjs imports this file
if (process.argv[1] === fileURLToPath(import.meta.url)) main(process.argv.slice(2)).catch(e => { console.error(e); process.exit(1) })
