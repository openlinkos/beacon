// What the made-up company did in the weeks before the pictures: seed(world) lives through it, moving the world's
// clock from day to day. Everything goes the way people and agents go: the console's API, its terminal, MCP. Only the
// monitors' checks before the first day are written into the database (history.go).
//
// In Chinese the owner is liran and the colleague zhouning, in English ana and tom; the password of both is below.
import { execFileSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { locations, root, sleep } from './world.mjs'

export const password = 'winter-lantern-orchard-42'
export const people = { zh: { owner: 'liran', friend: 'zhouning' }, en: { owner: 'ana', friend: 'tom' } }

// The names people gave things, in the language of the page.
export const words = {
  zh: {
    owner: '李然', friend: '周宁', web: '网站', data: '数据', edge: '边缘节点', build: '构建',
    tokyo: '东京', frankfurt: '法兰克福',
    www: '官网', shop: '商城', pay: '支付接口', api: '开放接口', login: '登录', search: '搜索', img: '图片', docs: '帮助中心', admin: '管理后台', db: '主数据库', cache: '缓存', backup: '每晚备份',
    ops: '运维群', phone: '李然的手机', page: 'Example 服务状态', pageAbout: '商城和接口的运行情况。', site: '网站', dev: '接口',
    rulesOps: '网站维护', rulesDB: '数据库升级', opsGroup: '运维组',
    disk: '检查磁盘', restart: '重启商城', prune: '清理镜像', heal: '商城故障时重启', healAgent: '接口故障时通知 Claude Code',
    daily: '日常登录', release: '发布', readonly: '只读查询', app: '应用账号', cluster: '商城集群', shopDB: '订单库', reports: '报表库', cacheDB: '购物车缓存',
    team: '运维', office: '办公', domain: '域名注册商', cloud: '云控制台', shopAdmin: '商城管理后台', shopTest: '商城测试账号', sms: '短信服务', mailbox: '公司邮箱', deployKey: '发布密钥', wifi: '办公室 Wi-Fi', card: '公司信用卡', git: '代码仓库', bank: '网上银行', status: '状态页短信接口',
    ackNote: '我来看，搜索服务的索引在重建。', agentFound: '三个拨测节点都收到 502。api-1 的根目录写满，接口写不了日志，/var/log/api/debug.log 有 36 GB。', agentNote: '清空 debug.log 并重启后，接口恢复。日志轮转已改为每天一次，超过 1 GB 就切割。',
    publicNote: 'public: 接口服务器的磁盘写满，已清理并恢复。', reason: '开放接口无法访问，检查服务', reasonFix: '清空写满磁盘的日志，重启服务', reasonRotate: '改为每天轮转，避免再次写满', reasonPrune: '构建机磁盘用到 93%，清理旧镜像', reasonShop: '商城两次返回 502，查找原因',
    upgrade: '升级帮助中心', upgradeAbout: '期间页面可能打不开。', dbWork: '数据库版本升级',
    // only typed into forms, by pictures.mjs
    blog: '博客', blogWord: '最新文章', chat: '客服群', singapore: '新加坡', temporary: '临时查日志',
  },
  en: {
    owner: 'Ana', friend: 'Tom', web: 'Web', data: 'Data', edge: 'Edge', build: 'Build',
    tokyo: 'Tokyo', frankfurt: 'Frankfurt',
    www: 'Website', shop: 'Shop', pay: 'Payments', api: 'Public API', login: 'Sign-in', search: 'Search', img: 'Images', docs: 'Help centre', admin: 'Back office', db: 'Main database', cache: 'Cache', backup: 'Nightly backup',
    ops: 'Ops chat', phone: "Ana's phone", page: 'Example status', pageAbout: 'How the shop and the API are doing.', site: 'Website', dev: 'For developers',
    rulesOps: 'Web maintenance', rulesDB: 'Database upgrade', opsGroup: 'Operations',
    disk: 'Check disks', restart: 'Restart the shop', prune: 'Clean up images', heal: 'Restart the shop', healAgent: 'Call Claude Code',
    daily: 'Daily work', release: 'Releases', readonly: 'Read only', app: 'The application', cluster: 'The shop', shopDB: 'Orders', reports: 'Reports', cacheDB: 'Carts',
    team: 'Operations', office: 'Office', domain: 'Domain registrar', cloud: 'Cloud console', shopAdmin: 'Shop back office', shopTest: 'Shop test account', sms: 'Text messages', mailbox: 'Company mail', deployKey: 'Deploy key', wifi: 'Office Wi-Fi', card: 'Company card', git: 'Code hosting', bank: 'Online banking', status: 'Status text API',
    ackNote: 'On it. The search index is being rebuilt.', agentFound: 'All three locations get a 502. The disk of api-1 is full, so the API cannot write its log: /var/log/api/debug.log has grown to 36 GB.', agentNote: 'Emptied debug.log and restarted; the API is back. Logs now rotate daily, or at 1 GB.',
    publicNote: "public: The API server's disk was full. It has been cleared and the API is back.", reason: 'The public API is down, looking at the service', reasonFix: 'Empty the log that filled the disk and restart', reasonRotate: 'Rotate daily so the disk does not fill again', reasonPrune: 'The build machine is at 93%, removing old images', reasonShop: 'The shop answered 502 twice, finding out why',
    upgrade: 'Help centre upgrade', upgradeAbout: 'Pages may not open meanwhile.', dbWork: 'Database upgrade',
    blog: 'Blog', blogWord: 'Latest posts', chat: 'Support chat', singapore: 'Singapore', temporary: 'Reading logs for a day',
  },
}

// ---- how people and agents reach Beacon

export class Person {
  jar = {}
  constructor(world, name) { this.world = world; this.name = name }
  headers() { return { Origin: this.world.url, 'X-Forwarded-For': '198.51.100.24', 'X-Forwarded-Proto': 'https', Cookie: Object.entries(this.jar).map(([k, v]) => `${k}=${v}`).join('; '), 'User-Agent': 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36' } }
  async call(method, path, body) {
    const r = await fetch(this.world.url + '/api/v1' + path, { method, headers: { ...this.headers(), 'Content-Type': 'application/json', ...(this.csrf ? { 'X-CSRF-Token': this.csrf } : {}) }, body: body === undefined ? undefined : JSON.stringify(body) })
    for (const c of r.headers.getSetCookie()) { const [p] = c.split(';'), at = p.indexOf('='); this.jar[p.slice(0, at)] = p.slice(at + 1) }
    const text = await r.text()
    let out
    try { out = JSON.parse(text) } catch { out = text }
    if (!r.ok) throw new Error(`${this.name} ${method} ${path}: ${r.status} ${text.slice(0, 300)}`)
    if (out?.csrf) this.csrf = out.csrf
    return out
  }
  get(p) { return this.call('GET', p) }
  post(p, b = {}) { return this.call('POST', p, b) }
  put(p, b) { return this.call('PUT', p, b) }
  patch(p, b) { return this.call('PATCH', p, b) }
  async signIn() { this.jar = {}; this.csrf = undefined; await this.post('/sign-in', { username: this.name, password }); return this }

  // terminal opens the console's terminal on a machine and types the lines, each once the one before has ended.
  async terminal(machine, account, lines, { cols = 68, rows = 20 } = {}) {
    const q = new URLSearchParams({ csrf: this.csrf, account, cols, rows })
    const ws = new WebSocket(`${this.world.url.replace('http', 'ws')}/api/v1/machines/${machine}/terminal?${q}`, { headers: this.headers() })
    ws.binaryType = 'arraybuffer'
    let seen = '', over = false
    const utf8 = new TextDecoder()
    ws.onmessage = m => { if (typeof m.data !== 'string') seen += utf8.decode(m.data, { stream: true }); else if (JSON.parse(m.data).type === 'error') throw new Error(m.data) }
    ws.onclose = ws.onerror = () => { over = true }
    const prompt = async () => { for (let i = 0; i < 400 && !over && !/133;B;aid=beacon\x07$/.test(seen); i++) await sleep(25) }
    const send = s => ws.send(new TextEncoder().encode(s))
    await prompt()
    for (const l of lines) {
      await sleep(500 + 500 * Math.random())
      for (const c of l) { send(c); await sleep(25 + 55 * Math.random()) }
      await sleep(250)
      seen = ''
      send('\r')
      await prompt()
      await sleep(600 + 900 * Math.random())
    }
    ws.close()
  }
}

export async function agent(world, token, tool, args) {
  const r = await fetch(world.url + '/mcp', {
    method: 'POST', headers: { Authorization: 'Bearer ' + token, 'X-Forwarded-For': '198.51.100.31', 'X-Forwarded-Proto': 'https', 'Content-Type': 'application/json', Accept: 'application/json, text/event-stream' },
    body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: tool, arguments: args } }),
  })
  const text = await r.text(), out = JSON.parse(text.match(/^data: (.*)$/m)?.[1] ?? text)
  if (out.error || out.result?.isError) throw new Error(`${tool}: ${JSON.stringify(out).slice(0, 400)}`)
  return out.result
}

const codeOf = link => new URL(link.match(/https?:\/\/[^\s"]+/)[0]).searchParams.get('code')

// join makes the account a one-time link is for.
export async function enrol(world, link, username, name, settled = true) {
  await new Person(world, username).post('/links/' + codeOf(link), { username, display_name: name, password, language: world.lang, timezone: world.zone })
  const p = await new Person(world, username).signIn()
  await p.put('/me/preferences', { language: world.lang, getting_started_hidden: settled })
  return p
}

// ---- the weeks

export async function seed(world) {
  const t = words[world.lang], who = people[world.lang], say = (...a) => console.log(new Date(world.now()).toLocaleString('en-GB', { timeZone: world.zone }), ...a)
  world.create(world.at(16, '10:02'))
  await world.up(false)
  const owner = await enrol(world, world.cli('setup'), who.owner, t.owner)
  const friend = await enrol(world, JSON.stringify(await owner.post('/invitations', { role: 'oncall', note: t.friend })), who.friend, t.friend)
  await owner.post('/groups', { name: 'ops', description: t.opsGroup, members: [who.owner, who.friend] })
  say('the accounts are made')

  // the machines, the cluster and the databases
  const group = {}
  for (const g of ['web', 'data', 'build', 'edge']) group[g] = (await owner.post('/machine-groups', { name: t[g] })).id
  for (const [name, g] of [['web-1', 'web'], ['web-2', 'web'], ['api-1', 'web'], ['db-1', 'data'], ['cache-1', 'data'], ['backup-1', 'data'], ['ci-1', 'build'], ['edge-tokyo', 'edge'], ['edge-frankfurt', 'edge']])
    await owner.post('/machines', { name, address: name + '.example.com', accounts: [{ name: 'beacon', note: t.daily }, { name: 'deploy', note: t.release }], groups: [group[g]] })
  await owner.post('/kubernetes/clusters', { name: 'shop', server: 'https://k8s.example.com:6443', ca: readFileSync(world.path('world/cluster.pem'), 'utf8'), token: 'made-up-cluster-token', note: t.cluster })
  for (const [name, engine, address, note, accounts] of [
    ['orders', 'postgres', 'db-1.example.com', t.shopDB, [['ro', t.readonly], ['app', t.app]]], ['reports', 'mysql', 'db-1.example.com', t.reports, [['ro', t.readonly]]], ['carts', 'redis', 'cache-1.example.com', t.cacheDB, [['default', t.app]]]]) {
    await owner.post('/databases', { name, engine, address, tls: 'off', note, ...(engine === 'redis' ? {} : { default_database: name === 'orders' ? 'shop' : 'reports' }), accounts: accounts.map(([name, note]) => ({ name, note })), groups: [group.data] })
    for (const [a] of accounts) await owner.put(`/databases/${name}/accounts/${a}/login`, { user: a, password: 'made-up-' + a })
  }
  for (const r of (await owner.get('/access-rules')).rules) await owner.call('DELETE', '/access-rules/' + r.id)
  await owner.post('/access-rules', { name: t.rulesOps, subjects: [{ kind: 'group', name: 'ops' }], machines: { groups: [group.web] }, accounts: ['beacon', 'deploy'], clusters: { names: ['shop'] }, enabled: true })
  await owner.post('/access-rules', { name: t.rulesDB, subjects: [{ kind: 'person', name: who.friend }], machines: { names: ['db-1'] }, accounts: ['beacon'], valid_until: new Date(world.at(-8, '18:00')).toISOString(), enabled: true })
  say('the machines are added')

  // where to check from, whom to tell, what to check
  for (const l of locations) {
    await owner.put('/config/locations/' + l, { name: t[l], region: 'overseas', network: 'BGP' })
    writeFileSync(world.path(l + '.token'), world.cli('enroll', 'probe', l))
  }
  const channels = []
  for (const c of [
    { name: t.ops, type: world.lang === 'zh' ? 'feishu' : 'slack', secrets: { webhook_url: 'https://hooks.example.com/made-up' }, default: true },
    { name: t.phone, type: 'ntfy', settings: { server_url: 'https://ntfy.example.com', topic: 'example-ops' }, severities: ['critical'] },
  ]) { const out = await owner.post('/notification-channels', c); channels.push(out.channel?.id ?? out.id) }
  world.probes()
  await sleep(4000)
  const web = (id, host, path, ms, more = {}) => ({ id, type: 'http', target: `https://${host}.example.com${path}`, interval: 60, retries: 1, retry_interval: 20, severity: 'critical', cert_expiry_days: 14, ms, ...more })
  const list = [
    web('www', 'www', '/', 84), web('shop', 'shop', '/', 34, { machine: 'web-1' }), web('pay', 'pay', '/healthz', 61), web('api', 'api', '/healthz', 38, { machine: 'api-1' }), web('login', 'login', '/', 47),
    web('search', 'search', '/healthz', 165, { machine: 'web-1' }), web('img', 'img', '/', 22, { severity: 'warning' }), web('docs', 'docs', '/', 55, { severity: 'warning' }), web('admin', 'admin', '/', 118, { severity: 'warning' }),
    { id: 'db', type: 'tcp', target: 'db-1.example.com:5432', interval: 60, retries: 1, severity: 'critical', ms: 1.4 }, { id: 'cache', type: 'tcp', target: 'cache-1.example.com:6379', interval: 60, retries: 1, severity: 'critical', ms: 0.9 },
    { id: 'backup', type: 'push', interval: 90000, retries: 0, severity: 'warning', ms: 0 },
  ]
  const registered = {}
  for (const m of (await owner.get('/machines')).machines) registered[m.name] = m.registration
  let push
  for (const { ms, machine, ...m } of list) {
    const out = await owner.post('/monitors', { ...m, name: t[m.id], channels, ...(machine ? { machine: { name: machine, registration: registered[machine] } } : {}) })
    push ??= out.push_token?.secret
  }
  await owner.put('/config/status_pages/status', {
    title: t.page, description: t.pageAbout, default: true, languages: [world.lang],
    components: ['www', 'shop', 'login', 'api', 'pay', 'docs'].map(id => ({ name: id, title: t[id], services: [id] })),
    groups: [{ title: t.site, components: ['www', 'shop', 'login'] }, { title: t.dev, components: ['api', 'pay', 'docs'] }],
    links: { home: 'https://www.example.com/' },
  })
  say('the monitors are added')

  // the vault
  const members = [{ kind: 'person', name: who.friend, permission: 'view' }]
  const team = await owner.post('/vault/collections', { name: t.team, members: [{ kind: 'group', name: 'ops', permission: 'edit' }, { kind: 'person', name: who.friend, permission: 'manage' }] })
  const office = await owner.post('/vault/collections', { name: t.office, members })
  const secret = async () => (await owner.post('/vault/generate', {})).value
  const login = async (name, username, host, collections, more = {}) => owner.post('/vault/items', { type: 'login', name, collection_ids: collections, login: { username, password: await secret(), uris: [{ uri: 'https://' + host }], ...more } })
  const teamID = [team.collection?.id ?? team.id], officeID = [office.collection?.id ?? office.id]
  await login(t.domain, 'ops@example.com', 'domains.example.net', teamID, { totp: 'JBSWY3DPEHPK3PXP' })
  const cloud = await login(t.cloud, 'ops@example.com', 'cloud.example.net', teamID, { totp: 'KRSXG5CTMVRXEZLU' })
  await owner.patch('/vault/items/' + cloud.id, { revision: cloud.revision, login: { password: await secret() } })
  await login(t.shopAdmin, who.owner + '@example.com', 'shop.example.com', teamID)
  await login(t.shopTest, 'tester@example.com', 'shop.example.com', teamID)
  await login(t.git, who.owner, 'git.example.org', [])
  await login(t.mailbox, who.owner + '@example.com', 'mail.example.net', [])
  await login(t.bank, '6200 0000 0000', 'bank.example.org', [])
  await owner.post('/vault/items', { type: 'ssh_key', name: t.deployKey, collection_ids: teamID, generate_key: true })
  await owner.post('/vault/items', { type: 'api', name: t.sms, collection_ids: teamID, api: { endpoint: 'https://sms.example.com/v1/messages', method: 'POST', secret: 'made-up-key-0000' } })
  await owner.post('/vault/items', { type: 'note', name: t.wifi, collection_ids: officeID, notes: 'example-office' })
  await owner.post('/vault/items', { type: 'card', name: t.card, collection_ids: officeID, card: { cardholder_name: 'EXAMPLE LTD', number: '4000 0000 0000 0002', exp_month: '08', exp_year: '2029', code: '000' } })
  say('the vault is filled')

  // the agents
  const token = {}
  for (const [name, by] of [['claude-code', owner], ['codex', friend]]) {
    await by.post('/agents', { name, preset: by === owner ? 'operator' : 'oncall', machine_access: 'named', machines: by === owner ? ['web-1', 'api-1', 'ci-1'] : ['web-1', 'web-2'] })
    token[name] = (await by.post(`/agents/${name}/tokens`, { expires: '90d' })).secret
  }
  writeFileSync(world.path('tokens.json'), JSON.stringify(token))

  // saved jobs and healing rules
  const names = Object.keys(registered)
  const disk = await owner.post('/job-schedules', { name: t.disk, command: 'df -h /', machines: names, account: 'beacon', cron: '0 9 * * *', time_zone: world.zone, enabled: true })
  const restart = await owner.post('/job-schedules', { name: t.restart, command: 'docker compose -f /srv/shop/compose.yaml restart web', machines: ['web-1', 'web-2'], account: 'deploy' })
  await owner.post('/job-schedules', { name: t.prune, command: 'docker system prune -f', machines: ['ci-1'], account: 'beacon', cron: '30 4 * * 0', time_zone: world.zone, enabled: true })
  void disk
  const { version } = await owner.get('/settings/alerting')
  await owner.patch('/settings/alerting', {
    if_version: version,
    settings: { agents: [
      { name: t.heal, kind: 'job', severities: ['critical'], service: 'shop', job: restart.schedule?.id ?? restart.id, machines: 'alert' },
      { name: t.healAgent, kind: 'webhook', severities: ['critical'], service: 'api', url: 'https://agent.example.com/beacon', reporter: 'agent:claude-code' },
    ] },
    secrets: { agent_secrets: { [t.healAgent]: { secret: 'made-up-callback-secret-0123456789' } } },
  })
  say('the jobs and the healing rules are saved')
  for (const m of names) await owner.post(`/machines/${m}/check`)
  await owner.post('/kubernetes/clusters/shop/check')
  for (const [d, a] of [['orders', 'ro'], ['orders', 'app'], ['reports', 'ro'], ['carts', 'default']]) await owner.post(`/databases/${d}/accounts/${a}/check`)

  const firing = async (service, gone) => {
    for (let i = 0; i < 100; i++) {
      const a = ((await owner.get('/alerts')).alerts ?? []).find(a => a.service === service && a.status === 'firing')
      if (gone ? !a : a) return a
      await sleep(2500)
    }
    throw new Error(`the alert of ${service} does not ${gone ? 'end' : 'come'}`)
  }
  const report = () => fetch(`http://127.0.0.1:${world.ports.gateway}/api/v1/push/${push}?status=up&msg=OK`)
  const days = async (from, to) => { // the nights and mornings between: the backup reports in, the disks are checked
    for (let d = from; d >= to; d--) {
      world.set(world.at(d, '03:31'))
      await report()
      world.set(world.at(d, '08:59') + 48e3)
      await sleep(24000)
    }
  }
  const back = async () => { await owner.signIn(); await friend.signIn() }
  const fails = async (site, day, time, first) => { // once every location has checked since the clock moved
    world.set(world.at(day, time) - 30e3)
    await back()
    await sleep(30000)
    if (first) { // one location sees it before the others do
      await world.site(site, 'down-' + first)
      for (let i = 0; (await owner.get('/monitors/' + site)).state.status !== 'degraded'; i++) { if (i > 100) throw new Error(site + ' is not degraded'); await sleep(1000) }
      await sleep(15000)
    }
    await world.site(site, first ? 'down-23' : 'down')
    return await firing(site)
  }
  const later = seconds => world.set(world.now() + seconds * 1000)

  await days(11, 9)
  await fails('shop', 8, '11:05', 3); say('the shop fails, and the healing rule restarts it')
  await firing('shop', true)
  await days(7, 5)

  // at night the API fails; Claude Code is told, finds the full disk and puts it right
  const a = await fails('api', 4, '02:14'); say('the API fails')
  let run
  for (let i = 0; i < 40 && !run; i++) { await sleep(1500); run = (await owner.get('/healing-rules')).rules.find(r => r.kind === 'webhook')?.runs?.find(r => r.status === 'ok') }
  const id = `${a.id}/${run.delivery}`, act = (tool, args) => agent(world, token['claude-code'], tool, { ...args, run: id })
  const reports = status => fetch(`${world.url}/api/v1/alerts/${a.id}/agent-runs/${run.delivery}`, { method: 'PUT', headers: { Authorization: 'Bearer ' + token['claude-code'], 'Content-Type': 'application/json' }, body: JSON.stringify({ status, ...(status === 'succeeded' ? { exit_code: 0 } : {}) }) })
  await reports('running')
  for (const [command, reason] of [['systemctl status api --no-pager', t.reason], ['journalctl -u api -n 4 --no-pager', t.reason], ['df -h /var/log', t.reason], ['sudo du -sh /var/log/api/debug.log', t.reason],
    ['sudo truncate -s 0 /var/log/api/debug.log', t.reasonFix], ['sudo systemctl restart api', t.reasonFix], ['curl -fsS https://api.example.com/healthz', t.reasonFix]]) { await act('run_command', { machine: 'api-1', command, reason }); await sleep(3000); later(20 + 25 * Math.random())
    if (command.includes(' du ')) { await act('add_note', { id: a.id, text: t.agentFound }); later(15) }
  }
  await act('read_file', { machine: 'api-1', path: '/etc/logrotate.d/api', reason: t.reasonRotate }); await sleep(2500)
  await act('edit_file', { machine: 'api-1', path: '/etc/logrotate.d/api', old_string: '    weekly\n    rotate 8', new_string: '    daily\n    maxsize 1G\n    rotate 14', reason: t.reasonRotate })
  await firing('api', true)
  await agent(world, token['claude-code'], 'add_note', { id: a.id, text: t.agentNote, run: id })
  await reports('succeeded')
  await owner.post(`/alerts/${a.id}/notes`, { text: t.publicNote })
  say('the API is back')
  await days(4, 3)

  await fails('shop', 2, '19:32', 2); say('the shop fails again')
  await firing('shop', true)
  // three of them find out why: it has too little memory
  world.set(world.at(2, '19:41')); await back()
  await friend.terminal('web-1', 'beacon', ['docker compose -f /srv/shop/compose.yaml ps', "grep -c ' 502 ' /var/log/nginx/access.log"])
  for (const [time, command] of [['19:46', "journalctl -k -g 'out of memory' -n 2 --no-pager"], ['19:47', 'docker stats --no-stream shop-web-1']]) {
    world.set(world.at(2, time) + 14e3)
    await agent(world, token['claude-code'], 'run_command', { machine: 'web-1', command, reason: t.reasonShop })
    await sleep(2500)
  }
  world.set(world.at(2, '19:52'))
  await owner.terminal('web-1', 'deploy', ["sed -i 's/512m/1g/' /srv/shop/compose.yaml", 'docker compose -f /srv/shop/compose.yaml up -d', 'curl -fsS https://shop.example.com/healthz'])
  await days(2, 2)

  // yesterday
  world.set(world.at(1, '03:31')); await report()
  world.set(world.at(1, '08:59') + 48e3); await sleep(24000)
  world.set(world.at(1, '10:12')); await back()
  await owner.terminal('db-1', 'beacon', ['uptime', 'free -h', "sudo -u postgres psql shop -c 'select count(*) from orders'"])
  world.set(world.at(1, '14:36'))
  for (const command of ['docker system df', 'docker system prune -f', 'df -h /']) { await agent(world, token['claude-code'], 'run_command', { machine: 'ci-1', command, reason: t.reasonPrune }); await sleep(2500) }
  world.set(world.at(1, '16:20'))
  await friend.terminal('web-2', 'beacon', ['docker compose -f /srv/shop/compose.yaml restart web', 'curl -fsS https://shop.example.com/healthz'])

  // today
  world.set(world.at(0, '03:31')); await report()
  world.set(world.at(0, '08:59') + 48e3); await sleep(24000)
  world.set(world.at(0, '10:18')); await back(); say('today')
  await owner.terminal('backup-1', 'beacon', ['systemctl is-active backup.timer', 'restic snapshots --latest 3 --compact', 'df -h /'])
  world.set(world.at(0, '11:05'))
  await owner.terminal('web-1', 'deploy', ['cd /srv/shop', 'git pull', 'docker compose pull', 'docker compose up -d', 'docker compose ps', 'curl -fsS https://shop.example.com/healthz'])
  await owner.post('/jobs', { command: 'systemctl is-active nginx docker', machines: ['web-1', 'web-2'], account: 'beacon' })
  world.set(world.at(0, '13:40'))
  for (const command of ['docker compose logs --tail 4 web', 'uptime']) { await agent(world, token.codex, 'run_command', { machine: 'web-2', command, reason: t.reason }).catch(e => say(e.message)); await sleep(1500) }
  world.set(world.at(0, '14:21'))
  await friend.terminal('web-1', 'beacon', ['uptime', 'docker compose -f /srv/shop/compose.yaml restart web', 'tail -3 /var/log/nginx/error.log'])
  await owner.post('/maintenance', { title: t.dbWork, services: ['db', 'shop'], starts_at: new Date(world.at(-3, '02:00')).toISOString(), ends_at: new Date(world.at(-3, '03:00')).toISOString() })

  // the weeks before the first day
  world.set(world.at(0, '15:06'))
  const plan = (id, ...o) => o.map(([d, time, minutes, reason, only]) => ({ At: new Date(world.at(d, time)).toISOString(), Minutes: minutes, Reason: reason, Only: only ?? '' }))
  const outages = {
    www: plan('www', [52, '09:20', 14, 'timeout']), shop: plan('shop', [23, '21:47', 17, 'http_status']), pay: plan('pay', [36, '16:02', 22, 'connect']), api: plan('api', [61, '04:40', 51, 'http_status'], [29, '02:12', 12, 'http_status']),
    login: [], search: plan('search', [58, '11:00', 26, 'timeout'], [33, '15:20', 41, 'timeout'], [19, '10:31', 18, 'timeout'], [6, '14:05', 23, 'timeout'], [1, '17:42', 12, 'timeout']), img: plan('img', [40, '03:15', 33, 'connect'], [5, '12:00', 900, 'timeout', 'tokyo']), docs: plan('docs', [27, '08:10', 64, 'connect']),
    admin: plan('admin', [47, '18:30', 120, 'http_status'], [14, '09:05', 35, 'timeout']), db: plan('db', [71, '20:08', 11, 'connect']), cache: [], backup: [],
  }
  writeFileSync(world.path('plan.json'), JSON.stringify(list.map(m => ({ id: m.id, type: m.type, severity: m.severity, ms: m.ms, days: 90, outages: outages[m.id] }))))
  world.down('beacon', ...locations.map(l => 'probe-' + l))
  const past = join(root, 'bin/world'), args = ['history', world.path('data/beacon.db'), 'http://127.0.0.1:' + world.ports.metrics, world.path('plan.json')]
  say(execFileSync(past, args, { env: world.env(), encoding: 'utf8' }).trim())
  await world.beacon(); world.probes(); await back()

  // now: the help centre is worked on, the back office is paused, Tokyo cannot reach the images, and the search fails
  await owner.post('/maintenance', { title: t.upgrade, description: t.upgradeAbout, services: ['docs'], starts_at: new Date(world.now()).toISOString(), ends_at: new Date(world.now() + 90 * 60e3).toISOString() })
  await owner.post('/monitors/admin/pause')
  await world.site('img', '2')
  await sleep(45000)
  await world.site('search', 'slow')
  const s = await firing('search'); say('the search fails')
  await sleep(20000)
  await friend.post(`/alerts/${s.id}/ack`, { note: t.ackNote })
  await sleep(60000)
  world.keep()
  say('kept')
}
