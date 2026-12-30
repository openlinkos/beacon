#!/usr/bin/env node
// The film of the home page: a real fault on a real machine, found by Beacon and repaired by an agent that Beacon
// starts, recorded by Beacon's SSH channel. For a Mac with Apple's chips; everything stays in FILM_DIR.
//
//   node docs/shots/film/film.mjs build     Beacon from this checkout, and the machine (needs Debian's image: IMAGE)
//   node docs/shots/film/film.mjs up        the machine, Beacon, its locations and the agent's receiver
//   node docs/shots/film/film.mjs take      sets tonight's job to the next minute, waits for the alert, the agent and the
//                                           recovery, and writes what Beacon recorded into FILM_DIR/takes/N
//   node docs/shots/film/film.mjs show N    Beacon's console on what take N left
//   node docs/shots/film/film.mjs keep N    makes take N the page's film (docs/public/media/repair-web-1.cast and .json)
//   node docs/shots/film/film.mjs down
//
// IMAGE is debian-13-generic-arm64's disk.raw (cloud.debian.org), VICTORIA_METRICS VictoriaMetrics' program,
// FILM_SOURCE another checkout to build Beacon from, FILM_BASE the first of ten free ports.
import { execFileSync, spawn } from 'node:child_process'
import { closeSync, constants, copyFileSync, cpSync, existsSync, mkdirSync, openSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const root = process.env.FILM_DIR ?? join(tmpdir(), 'beacon-film')
const source = process.env.FILM_SOURCE ?? join(here, '../../..')
const base = Number(process.env.FILM_BASE ?? 27881)
const port = { beacon: base, gateway: base + 1, ssh: base + 2, machine: base + 3, metrics: base + 4, oncall: base + 5, chat: base + 6, shop: base + 8 }
const at = (...p) => join(root, ...p)
const bin = name => at('bin', name)
const url = 'http://127.0.0.1:' + port.beacon
const password = 'beacon-demo-2026'
// The locations in the order in which their programs start, and so in which each one's turn to look comes.
const locations = { frankfurt: 'Frankfurt', singapore: 'Singapore', tokyo: 'Tokyo', 'sao-paulo': 'São Paulo', virginia: 'Virginia' }
const sleep = ms => new Promise(r => setTimeout(r, ms))
const sh = (program, args, o = {}) => execFileSync(program, args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'], ...o })

// ---- building

function certificates() {
  const d = at('certificates')
  mkdirSync(d, { recursive: true })
  const ssl = (...a) => sh('/usr/bin/openssl', a, { cwd: d, stdio: ['ignore', 'pipe', 'ignore'] })
  ssl('req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '3650', '-subj', '/O=Example/CN=Example CA', '-keyout', 'ca.key', '-out', 'ca.crt')
  writeFileSync(join(d, 'names'), 'subjectAltName=DNS:shop.example.com\n')
  for (const [year, days] of [['2026', '9'], ['2027', '374']]) {
    ssl('req', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=shop.example.com', '-keyout', `${year}.key`, '-out', `${year}.csr`)
    ssl('x509', '-req', '-in', `${year}.csr`, '-CA', 'ca.crt', '-CAkey', 'ca.key', '-CAcreateserial', '-days', days, '-extfile', 'names', '-out', `${year}.crt`)
  }
  return n => readFileSync(join(d, n), 'utf8')
}

async function build() {
  mkdirSync(at('bin'), { recursive: true })
  const run = (cwd, program, ...args) => sh(program, args, { cwd, stdio: 'inherit' })
  if (!process.env.FILM_SOURCE) run(source, 'sh', 'scripts/build-workspace.sh')
  for (const p of ['beacon', 'beacon-probe', 'beacon-oncall']) run(source, 'go', 'build', '-o', bin(p), './cmd/' + p)
  run(here, 'cc', '-dynamiclib', '-O2', '-o', bin('hosts.dylib'), '../world/shim.c', '-framework', 'Security', '-framework', 'CoreFoundation')
  run(here, 'swiftc', '-O', '-o', bin('machine'), 'machine.swift')
  writeFileSync(at('machine.plist'), '<plist version="1.0"><dict><key>com.apple.security.virtualization</key><true/></dict></plist>')
  run(root, 'codesign', '-f', '-s', '-', '--entitlements', 'machine.plist', bin('machine'))

  for (const k of ['root', 'agent']) if (!existsSync(at(k + '.key'))) sh('ssh-keygen', ['-q', '-t', 'ed25519', '-N', '', '-C', k, '-f', at(k + '.key')])
  const file = certificates(), quoted = s => JSON.stringify(s).slice(1, -1) // in the double quotes put around it below
  const say = { key: readFileSync(at('root.key.pub'), 'utf8').trim(), ports: readFileSync(join(here, 'ports.py'), 'utf8'), ca: file('ca.crt') }
  for (const y of ['2026', '2027']) Object.assign(say, { ['crt-' + y]: file(y + '.crt'), ['key-' + y]: file(y + '.key') })
  rmSync(at('seed'), { recursive: true, force: true })
  mkdirSync(at('seed'))
  writeFileSync(at('seed/user-data'), readFileSync(join(here, 'machine.yaml'), 'utf8').replace(/'\{\{([\w-]+)\}\}'/g, (_, k) => `"${quoted(say[k])}"`))
  writeFileSync(at('seed/meta-data'), 'instance-id: web-1\nlocal-hostname: web-1\n')
  mkdirSync(at('machine'), { recursive: true })
  rmSync(at('machine/seed.iso'), { force: true })
  sh('hdiutil', ['makehybrid', '-quiet', '-iso', '-joliet', '-default-volume-name', 'cidata', '-o', at('machine/seed.iso'), at('seed')])
}

// ---- the programs

function run(name, program, args, env = {}) {
  mkdirSync(at('log'), { recursive: true })
  const log = openSync(at('log', name + '.log'), 'a')
  const p = spawn(program, args, { cwd: root, detached: true, stdio: ['ignore', log, log], env: { PATH: process.env.PATH, HOME: process.env.HOME, USER: process.env.USER, ...env } })
  closeSync(log)
  p.unref()
  writeFileSync(at(name + '.pid'), String(p.pid))
}
async function until(what, f, seconds = 60) {
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(250)) {
    const v = await Promise.resolve().then(f).catch(() => undefined)
    if (v) return v
  }
  throw new Error('not in time: ' + what)
}
const beaconEnv = { BEACON_DATA_DIR: at('data'), BEACON_PUBLIC_URL: url, BEACON_VM_URL: 'http://127.0.0.1:' + port.metrics, BEACON_SSH_PUBLIC_ADDRESS: '127.0.0.1:' + port.ssh, BEACON_LANGUAGE: 'en', BEACON_TIMEZONE: 'Asia/Shanghai', BEACON_BUILTIN_PROBE: 'off' }
const cli = (...args) => sh(bin('beacon'), args, { env: { ...process.env, ...beaconEnv } })
// asRoot runs a script on the machine, behind Beacon's back: what the film's makers do to it.
const asRoot = script => sh('ssh', ['-i', at('root.key'), '-p', String(port.machine), '-o', 'StrictHostKeyChecking=no', '-o', 'UserKnownHostsFile=/dev/null', '-o', 'LogLevel=ERROR', '-o', 'ConnectTimeout=5', 'root@127.0.0.1', script], { stdio: ['ignore', 'pipe', 'pipe'] })

async function machine() {
  if (!existsSync(at('machine/disk.raw'))) copyFileSync(process.env.IMAGE, at('machine/disk.raw'), constants.COPYFILE_FICLONE)
  run('machine', bin('machine'), [at('machine'), `${port.machine}:22`, `${port.shop}:443`])
  await until('the machine', () => asRoot('test -f /root/ready && systemctl is-active nginx').includes('active'), 300)
}

class Person {
  cookies = {}
  async call(method, path, body) {
    const r = await fetch(url + '/api/v1' + path, { method, headers: { 'Content-Type': 'application/json', Origin: url, Cookie: Object.entries(this.cookies).map(([k, v]) => k + '=' + v).join('; '), ...(this.csrf && { 'X-CSRF-Token': this.csrf }) }, body: body && JSON.stringify(body) })
    for (const c of r.headers.getSetCookie()) { const [p] = c.split(';'); this.cookies[p.slice(0, p.indexOf('='))] = p.slice(p.indexOf('=') + 1) }
    const text = await r.text()
    if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text.slice(0, 300)}`)
    const out = (r.headers.get('content-type') ?? '').includes('json') ? JSON.parse(text) : text
    if (out?.csrf) this.csrf = out.csrf
    return out
  }
}

async function serve() {
  mkdirSync(at('data'), { recursive: true })
  run('metrics', process.env.VICTORIA_METRICS, ['-storageDataPath=' + at('metrics'), '-httpListenAddr=127.0.0.1:' + port.metrics, '-memory.allowedBytes=128MB'], { GOMAXPROCS: '2' })
  run('beacon', bin('beacon'), ['serve', '-data-dir', at('data'), '-listen', '127.0.0.1:' + port.beacon, '-gateway-listen', '127.0.0.1:' + port.gateway, '-ssh-listen', '127.0.0.1:' + port.ssh], beaconEnv)
  await until('Beacon', () => fetch(url + '/livez').then(r => r.ok))
}

async function beacon() {
  await serve()
  await people()
  for (const l of Object.keys(locations)) {
    writeFileSync(at(l + '.token'), cli('enroll', 'probe', l), { mode: 0o600 })
    run('probe-' + l, bin('beacon-probe'), ['agent', '-gateway', 'http://127.0.0.1:' + port.gateway, '-token-file', at(l + '.token'), '-state', at('probe-' + l), '-interval', '20s', '-textfile', '', '-listen', '', '-proc', at('none')],
      { DYLD_INSERT_LIBRARIES: bin('hosts.dylib'), WORLD_MAP: at('map'), WORLD_HOSTS: 'shop.example.com=80', WORLD_PORT: String(port.shop) })
    await sleep(3000) // so that they do not all look at the same moment
  }
}

// people makes everything a person would make on the console: the accounts, the monitor and its locations, the machine
// (set up by Beacon with a login used once), the agent, the chat that is told and the healing rule that calls the agent.
async function people() {
  mkdirSync(at('config/catalog'), { recursive: true })
  mkdirSync(at('config/monitors'), { recursive: true })
  writeFileSync(at('config/catalog/locations.yaml'), 'locations:\n' + Object.entries(locations).map(([id, name]) => `  - {id: ${id}, name: ${name}, region: overseas, network: BGP}\n`).join(''))
  writeFileSync(at('config/monitors/monitors.yaml'), `monitors:
  - {id: shop, name: Shop, type: http, target: "https://shop.example.com/", interval: 20, timeout: 10, retries: 0, severity: critical, http: {accepted_status: ["200"], keyword: Shop}}
`)
  writeFileSync(at('map'), Buffer.alloc(8 + 8 * 65536)) // shim.c's clock, not moved
  cli('config', 'import', at('config'))
  const chen = new Person()
  const code = new URL(cli('setup').match(/https?:\S+/)[0]).searchParams.get('code')
  await chen.call('POST', '/links/' + code, { username: 'chen', display_name: 'Chen', password, language: 'en', timezone: 'Asia/Shanghai' })
  await chen.call('POST', '/sign-in', { username: 'chen', password })
  await chen.call('PUT', '/me/preferences', { language: 'en', getting_started_hidden: true })

  cli('machine', 'add', 'web-1', '127.0.0.1:' + port.machine, '-user', 'ops', '-accounts', 'ops', '-note', 'shop.example.com')
  await chen.call('POST', '/machines/web-1/setup', { username: 'root', private_key: readFileSync(at('root.key'), 'utf8') })
  const { machine } = await chen.call('GET', '/machines/web-1')
  await chen.call('PATCH', '/monitors/shop', { machine: { name: 'web-1', registration: machine.registration } })
  const added = cli('agent', 'add', 'claude-code', '-owner', 'chen', '-role', 'oncall', '-machines', 'web-1', '-ssh-key', '@' + at('agent.key.pub'))
  writeFileSync(at('agent.token'), added.match(/lbt_\w+/)[0], { mode: 0o600 })

  await chen.call('POST', '/notification-channels', { name: 'Ops chat', type: 'webhook', secrets: { url: `http://127.0.0.1:${port.chat}/`, signing_secret: 'film-signing-secret-0123456789' }, default: true, apply_to_all: true })
  const secret = 'film-hook-secret-0123456789abcdef'
  writeFileSync(at('hook.secret'), secret, { mode: 0o600 })
  const { version } = await chen.call('GET', '/settings/alerting')
  await chen.call('PATCH', '/settings/alerting', { if_version: version, settings: { agents: [{ name: 'Claude Code', kind: 'webhook', enabled: true, severities: ['critical'], url: 'http://127.0.0.1:' + port.oncall }] }, secrets: { agent_secrets: { 'Claude Code': { secret } } } })
  run('chat', process.execPath, ['-e', `require('http').createServer((q,r)=>{let b='';q.on('data',d=>b+=d).on('end',()=>{console.log(new Date().toISOString(),b);r.end('ok')})}).listen(${port.chat},'127.0.0.1')`])
  run('oncall', bin('beacon-oncall'), ['-secret-file', at('hook.secret'), '-listen', '127.0.0.1:' + port.oncall, '-log-dir', at('log/agent'), '-run', join(here, 'agent.sh')],
    { ...Object.fromEntries(Object.entries(process.env).filter(([k]) => /^(ANTHROPIC|CLAUDE_CODE_OAUTH|ONCALL)_/.test(k))), BEACON_TOKEN_FILE: at('agent.token'), SHELL_KEY: at('agent.key'), SHELL_TO: 'ops@web-1@127.0.0.1', SHELL_PORT: String(port.ssh) })
}

function down(all = true) {
  for (const f of readdirSync(root).filter(f => f.endsWith('.pid') && (all || f !== 'machine.pid'))) {
    const pid = Number(readFileSync(at(f), 'utf8')), alive = () => { try { process.kill(pid, 0); return true } catch { return false } }
    if (f === 'machine.pid' && alive()) try { asRoot('poweroff') } catch { /* it goes away while it answers */ }
    else if (alive()) process.kill(pid)
    for (let i = 0; i < 100 && alive(); i++) execFileSync('sleep', ['0.1'])
    if (alive()) process.kill(pid, 'SIGKILL')
    rmSync(at(f))
  }
}

// ---- the film

async function up() {
  if (!existsSync(at('machine.pid'))) await machine()
  down(false)
  for (const d of ['data', 'metrics', 'log', ...Object.keys(locations).map(l => 'probe-' + l)]) rmSync(at(d), { recursive: true, force: true })
  // the machine as it was before the night
  asRoot(`systemctl stop renew-certificate.timer; cp -a /root/kept/. /; rm -f /etc/nginx/ssl/shop-2027.* /home/ops/.bash_history
    systemctl reset-failed; systemctl reload-or-restart nginx; sleep 1; journalctl -q --rotate; journalctl -q --vacuum-time=1s`)
  await beacon()
  console.log(url, 'chen', password)
}

async function take() {
  await up()
  const chen = new Person()
  await chen.call('POST', '/sign-in', { username: 'chen', password })
  await until('every location sees the shop', async () => {
    const m = await chen.call('GET', '/monitors/shop')
    return Object.keys(locations).every(l => JSON.stringify(m).includes(l)) && JSON.stringify(m).includes('"up"')
  }, 90)
  await sleep(Number(process.env.FILM_CALM ?? 60) * 1000) // a while in which all is well
  // Tonight's job is at the next whole minute. Nothing more is done to the machine or to Beacon from here on.
  const time = asRoot(`t=$(date -d '+75 seconds' +%H:%M); sed -i "s/^OnCalendar=.*/OnCalendar=*-*-* $t:00/" /etc/systemd/system/renew-certificate.timer; systemctl daemon-reload; systemctl restart renew-certificate.timer; echo $t`).trim()
  console.log('the certificate is renewed at', time)
  const alert = await until('the alert', async () => (await chen.call('GET', '/alerts?state=firing')).alerts?.[0], 300)
  console.log('down:', alert.id, alert.title)
  await until('the recovery', async () => (await chen.call('GET', '/alerts/' + alert.id)).alert.status === 'resolved', 900)
  console.log('resolved', new Date().toISOString())
  await until('the end of the agent', () => /run ended/.test(readFileSync(at('log/oncall.log'), 'utf8')), 600)
  await sleep(3000)
  await save(chen, alert.id)
}

async function save(chen, alert) {
  mkdirSync(at('takes'), { recursive: true })
  const dir = at('takes', String(readdirSync(at('takes')).length + 1))
  mkdirSync(dir)
  const keep = (name, v) => writeFileSync(join(dir, name), typeof v === 'string' ? v : JSON.stringify(v, null, 1))
  keep('alert.json', await chen.call('GET', '/alerts/' + alert))
  keep('monitor.json', await chen.call('GET', '/monitors/shop'))
  const { sessions } = await chen.call('GET', '/sessions?limit=100')
  keep('sessions.json', sessions)
  for (const s of sessions) {
    const get = what => chen.call('GET', `/sessions/${s.id}${what}`).catch(e => String(e))
    keep(s.id + '.json', { session: await get(''), commands: await get('/commands') })
    if (s.recording_available) keep(s.id + '.cast', await get('/recording'))
  }
  for (const f of readdirSync(at('log/agent'))) keep('agent.log', readFileSync(at('log/agent', f), 'utf8'))
  keep('chat.log', readFileSync(at('log/chat.log'), 'utf8'))
  mkdirSync(join(dir, 'data')) // Beacon as it stands, to look at on the console later (film.mjs show N)
  sh('sqlite3', [at('data/beacon.db'), `.backup '${join(dir, 'data/beacon.db')}'`])
  for (const f of ['master.key', 'recordings']) cpSync(at('data', f), join(dir, 'data', f), { recursive: true })
  keep('event.json', await event(chen, alert))
  console.log(dir)
}

// event is what the page tells of it, all of it from Beacon's records: the monitor's changes of state, the alert's own
// record (who was told, the agent called, the end), the shell the agent opened, its commands and the files it changed.
async function event(chen, alert) {
  const get = path => chen.call('GET', path), iso = t => new Date(t).toISOString()
  const byTime = (list, time) => [...list].sort((a, b) => Date.parse(a[time]) - Date.parse(b[time]))
  const { alert: { starts_at }, record, notifications } = await get('/alerts/' + alert)
  const when = kind => iso(record.find(e => e.kind === kind).at)
  const start = Date.parse(starts_at), end = Date.parse(when('resolved'))
  const changes = byTime((await get('/monitors/shop/events?limit=100')).events, 'at').filter(e => {
    const at = Date.parse(e.at)
    return at >= start - 5 * 60_000 && (e.status !== 'up' || at >= start && at <= end)
  })
  const shell = byTime((await get(`/sessions?alert=${alert}&kind=shell`)).sessions, 'started')[0]
  const commands = byTime((await get(`/commands?session=${shell.id}&limit=1000`)).commands, 'time')
  const told = notifications.find(n => n.event === 'firing')
  const files = []
  for (const f of byTime((await get(`/file-transfers?alert=${alert}&operation=upload&limit=1000`)).transfers, 'time')) {
    const { diff } = await get(`/file-transfers/${f.seq}/diff`)
    const lines = sign => diff.split('\n').filter(l => l.startsWith(sign) && !l.startsWith(sign.repeat(3))).length
    files.push({ at: iso(f.time), path: f.path, added: lines('+'), removed: lines('-') })
  }
  return {
    zone: beaconEnv.BEACON_TIMEZONE, machine: shell.machine, account: 'ops', actor: shell.agent,
    monitor: changes.map(e => ({ at: iso(e.at), state: e.status, ...(e.locations && { locations: e.locations }) })),
    told: { at: iso(told.at), channel: told.name }, called: { at: when('agent') },
    session: { at: iso(shell.started), id: shell.id },
    commands: commands.map(c => ({ at: iso(c.time), command: c.command, exit: c.exit })),
    files, resolved: { at: when('resolved') },
  }
}

// show starts Beacon alone on what a take left.
async function show(n) {
  down()
  rmSync(at('data'), { recursive: true, force: true })
  cpSync(at('takes', n, 'data'), at('data'), { recursive: true })
  await serve()
  console.log(url, 'chen', password)
}

// keep makes a take the page's film: docs/public/media/NAME.cast and NAME.json.
function keep(n, name = 'repair-web-1') {
  const e = JSON.parse(readFileSync(at('takes', n, 'event.json'), 'utf8')), to = join(here, '../../public/media', name)
  copyFileSync(at('takes', n, e.session.id + '.cast'), to + '.cast')
  writeFileSync(to + '.json', JSON.stringify(e, null, 2) + '\n')
  console.log(to + '.cast', to + '.json')
}

const steps = { build, up, take, show, keep, down: () => down() }
const step = steps[process.argv[2]]
if (!step) { console.error('film.mjs build | up | take | show N | keep N | down'); process.exit(2) }
Promise.resolve().then(() => step(...process.argv.slice(3))).catch(e => { console.error(e); process.exit(1) })
