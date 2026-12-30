// The pictures of the guide. Each has its page of the console (path), what is done on it first (steps, with the Page of
// browser.mjs) and the part to cut: a selector, [selector, words], or several, whose common frame is taken; pad is a
// margin around it (or top, right, bottom, left), mark the one thing the step names. as is who looks (owner or
// friend), fresh a Beacon just installed, changes one whose steps alter what the others show,
// which comes after them; width and height are the window's. Words that differ are { zh, en }.
import { readFileSync } from 'node:fs'
import { extension } from './extension.mjs'
import { password, people, words } from './world/seed.mjs'
import { sleep } from './world/world.mjs'

const dialog = '.dialog-panel', primary = '.dialog-panel footer .primary', object = '.object-page'
const w = key => ({ zh: words.zh[key], en: words.en[key] })
const tab = (p, zh, en) => p.click('[role=tab]', { zh, en })
// connect opens the machine's terminal.
const connect = async p => {
  await p.click('.object-actions button', { zh: '连接', en: 'Connect' })
  await p.wait('.terminal-toolbar')
  await sleep(2500)
}
// choose ticks web-1 and web-2 for a command.
const choose = async (p, command) => {
  await p.type('.job-machines input[type=search]', 'web')
  for (const m of ['web-1', 'web-2']) await p.click('.job-machines label', m)
  await p.type('.job-command', command)
}
// supervisor is the token of an agent that supervises the others, made the first time it is asked for.
const supervisor = async world => world.supervisor ??= (await (await world.owner()).post('/agents', { name: 'supervisor', preset: 'auditor', expires: '90d' })).secret
const accessReason = { zh: '添加 Telegram 通知渠道，需要修改设置', en: 'To add the Telegram channel you asked for, which changes the settings' }
const raisedAlert = {
  zh: { summary: 'deploy-bot 在 web-1 上读取了所有用户的 SSH 私钥', details: '3 分钟内执行了 41 条命令，与它的任务无关。请先查看会话回放。' },
  en: { summary: 'deploy-bot read every user’s SSH private key on web-1', details: '41 commands in 3 minutes that have nothing to do with its task. Replay the session first.' },
}
// days waits until the status page has worked out its 90 days, which Beacon does after it starts.
const days = async world => {
  for (let i = 0; i < 60; i++, await sleep(1000)) {
    const page = await fetch(world.url + '/status.json', { headers: { 'X-Forwarded-Proto': 'https' } }).then(r => r.json())
    if (page.components.every(c => c.history.every(d => d.status !== 'no_data'))) return
  }
}

export const shots = [
  // ---- a Beacon just installed
  { name: 'first-account', fresh: true, as: null, height: 1000, cut: '.auth-card', pad: 24, focus: true, async steps(p, { world }) {
    await p.go(world.link)
    await p.type('input[autocomplete=username]', { zh: people.zh.owner, en: people.en.owner })
    await p.type('input[autocomplete=name], form label:nth-of-type(2) input', w('owner'))
    for (const i of [0, 1]) await p.js(`document.querySelectorAll('input[type=password]')[${i}].focus()`).then(() => p.send('Input.insertText', { text: password }))
  } },
  { name: 'first-steps', fresh: true, path: '/', width: 800, cut: ['.page-heading', '.ov-steps'], pad: [0, 24, 20, 24] },
  { name: 'machine-add', fresh: true, path: '/machines', height: 1000, cut: dialog, async steps(p) {
    await p.click('button', { zh: '添加机器', en: 'Add machine' })
    await p.type('[id$="-name"]', 'web-1')
    await p.type('[id$="-address"]', 'web-1.example.com')
  } },
  { name: 'machine-setup', fresh: true, async steps(p, { world, open }) {
    await world.machine()
    await open('/machines/web-1')
    await tab(p, '接入', 'Setup')
  }, cut: ['.object-head', [`${object} .card`, { zh: '安装脚本', en: 'Setup script' }]], pad: [8, 24, 12, 24], mark: ['button', { zh: '运行安装脚本', en: 'Run setup' }], max: 368 },
  { name: 'machine-ready', fresh: true, async steps(p, { world, open }) {
    await world.machine()
    await open('/machines/web-1')
    await tab(p, '接入', 'Setup')
    await p.click('button', { zh: '运行安装脚本', en: 'Run setup' })
    await p.type(dialog + ' input[type=password]', password)
    await p.click(primary)
    await p.wait(dialog + ' .callout, ' + dialog + ' button', { zh: '完成', en: 'Done' }, 20)
    await open('/machines/web-1')
    await p.click('button', { zh: '检测 SSH', en: 'Check SSH' })
    await sleep(2500)
  }, cut: ['.object-head', object + ' .card'], pad: [8, 24, 24, 24], mark: ['.object-head .pill-status', undefined, 8] },

  // ---- monitoring
  { name: 'monitor-list', path: '/monitors', cut: ['.page-heading', '.counts', 'tbody tr:nth-child(8)'], mark: ['button', { zh: '添加监控项', en: 'Add monitor' }] },
  { name: 'monitor-add', path: '/monitors', height: 1000, cut: dialog, async steps(p) {
    await p.click('button', { zh: '添加监控项', en: 'Add monitor' })
    await p.type('#mon-name', w('blog'))
    await p.type('#mon-target', 'https://blog.example.com')
    await p.set('#mon-match', { zh: '包含关键词', en: 'Contain a keyword' })
    await p.type('#mon-keyword', w('blogWord'))
    await p.top('label[for=mon-name]')
  } },
  { name: 'monitor-page', path: '/monitors/shop', cut: ['.object-head', object + ' .card'], pad: [8, 24, 12, 24] },
  { name: 'channel-add', fresh: true, path: '/notifications', height: 1000, cut: dialog, async steps(p) { // the first, for every monitor
    await p.click('button', { zh: '添加渠道', en: 'Add channel' })
    await p.set('#channel-type', { zh: 'feishu', en: 'discord' })
    await p.type('#channel-name', { zh: '运维群', en: 'Ops' })
    await p.type(dialog + ' [id*=webhook]', 'https://hooks.example.com/made-up')
    await p.click(dialog + ' button', { zh: '发送测试', en: 'Send a test' })
    await sleep(2500)
  } },
  { name: 'alert-page', path: '/alerts', height: 1500, async steps(p, { open }) {
    await open('/alerts/' + (await p.api('/alerts')).alerts.find(a => a.service === 'search').id)
  }, cut: ['.object-head', [object + ' .card, ' + object + ' section', { zh: '通知记录', en: 'Notification record' }]], pad: [8, 24, 24, 24] },
  { name: 'status-public', path: '/status', as: null, width: 760, height: 1400, cut: ['main > *', ['section, .ol-panel, main > div > *', w('site')]], pad: [20, 16, 8, 16], async steps(p, { world, open }) { await days(world); await open('/status') } },
  { name: 'status-edit', path: '/status-pages/status', width: 1160, height: 1000, cut: ['.object-head', '.sp-components .card, .mon-split .card:nth-of-type(2)'], pad: [12, 24, 14, 24], async steps(p, { world, open }) { await days(world); await open('/status-pages/status') } },
  { name: 'maintenance-add', path: '/maintenance', height: 1000, cut: dialog, async steps(p, { world }) {
    await p.click('button', { zh: '添加维护', en: 'Add maintenance' })
    await p.type('#mw-title', w('dbWork'))
    await p.click(dialog + ' label', w('db'))
    await p.click(dialog + ' label', w('shop'))
    await p.set('#mw-starts', p.local(world.at(-1, '02:00')))
    await p.set('#mw-ends', p.local(world.at(-1, '03:00')))
  } },
  { name: 'healing-add', path: '/self-healing', height: 1000, cut: dialog, async steps(p) {
    await p.click('button', { zh: '添加规则', en: 'Add rule' })
    await p.type('#rule-name', w('heal'))
    await p.type(dialog + ' input[type=search]', 'shop')
    await p.click(dialog + ' label', w('shop'))
    await p.set('#rule-job', w('restart'))
    await p.click(dialog + ' label', { zh: '告警对应的机器', en: 'The alert' })
  } },
  { name: 'healing-runs', path: '/self-healing', width: 1160, cut: '.data-table', async steps(p) { await p.click('tbody tr', w('heal')); await sleep(600) } },
  { name: 'probe-list', path: '/locations', changes: true, cut: ['.page-heading', '.data-table'], async steps(p, { world, open }) { // once the search is back
    await world.site('search', 'up')
    for (let i = 0; i < 60 && (await p.api('/monitors/search')).state.status !== 'up'; i++) await sleep(2000)
    await open('/locations')
  } },
  { name: 'probe-add', path: '/locations', changes: true, height: 1000, cut: dialog, async steps(p) {
    await p.click('button', { zh: '添加节点', en: 'Add location' })
    await p.type('#loc-id', 'singapore')
    await p.type('#loc-name', w('singapore'))
    await p.click(primary)
    await p.click(dialog + ' button', { zh: '签发令牌', en: 'Issue token' })
    await sleep(1500)
  } },

  // ---- the bastion
  { name: 'terminal', path: '/machines/web-1', changes: true, height: 620, cut: 'main', focus: true, async steps(p) {
    await connect(p)
    for (const c of ['cd /srv/shop', 'docker compose ps', 'df -h']) { await p.write(c); await p.key('Enter'); await sleep(1200) }
  } },
  { name: 'own-client', path: '/machines/web-1', async steps(p) { await tab(p, '接入', 'Setup') }, cut: [[object + ' .card', { zh: 'SSH 配置', en: 'SSH config' }]] },
  { name: 'files', path: '/machines/web-1', height: 560, cut: dialog, async steps(p) {
    await connect(p)
    await p.click('.terminal-toolbar button', { zh: '文件', en: 'Files' })
    await sleep(1500)
    await p.type('.file-path input', '/srv/shop')
    await p.key('Enter')
    await sleep(1500)
  } },
  { name: 'access-rule-add', path: '/access-rules', width: 640, height: 1044, cut: dialog, async steps(p, { world }) {
    await p.click('button', { zh: '添加规则', en: 'Add rule' })
    await p.type('[id$="-name"]', w('temporary'))
    await p.set(dialog + ' .row-editor select:nth-of-type(2)', w('friend'))
    await p.set(dialog + ' .form-field:nth-of-type(3) select', 'db-1')
    await p.type('[id$="-accounts"]', 'beacon')
    await p.set('[id$="-until"]', p.local(world.at(-2, '18:00')))
    await p.top(dialog + ' form > .form-field')
  } },
  { name: 'access-who', path: '/machines/web-1', async steps(p) { await tab(p, '授权用户', 'Authorised users') }, cut: ['.object-head', object + ' .data-table'], pad: [8, 0, 0, 0] },
  { name: 'command-records', path: '/commands?machine=web-1', width: 1080, cut: ['.page-heading', 'tbody tr:nth-child(9)'] },
  { name: 'replay', path: '/sessions', width: 1180, height: 760, async steps(p, { open }) {
    const s = (await p.api('/sessions?machine=web-1&kind=shell')).sessions.find(s => s.commands > 4)
    await open('/sessions/' + s.id + '?tab=replay')
    await sleep(2500)
    await p.click('.command-list li:last-child button')
    await sleep(2500)
  }, cut: '.session-body' },
  { name: 'file-diff', path: '/file-transfers', cut: ['tbody tr:nth-child(1)', 'tbody tr:nth-child(2)'], async steps(p) { await p.click('tbody tr'); await sleep(800) } },
  { name: 'quick-command', path: '/quick-command', width: 1080, height: 700, cut: 'main', max: 326, async steps(p) { await choose(p, 'df -h') }, mark: ['.job-bar button', { zh: '执行', en: 'Run' }] },
  { name: 'job-result', path: '/quick-command', width: 1080, height: 1100, async steps(p) {
    await choose(p, 'df -h')
    await p.click('.job-bar button', { zh: '执行', en: 'Run' })
    await p.wait('li:last-child .job-result .success')
    await sleep(2500)
  }, cut: ['.card:has(.job-results) > *', '.job-results'], pad: [14, 16, 16, 16] },
  { name: 'job-schedule', path: '/quick-command', height: 1100, cut: dialog, async steps(p) {
    await choose(p, 'docker image prune -f')
    await p.click('button', { zh: '保存为作业', en: 'Save as job' })
    await p.type('#sj-name', w('prune'))
    await p.click(dialog + ' label', 'Cron')
    await p.type('#sj-cron', '0 3 * * *')
    await p.type(dialog + ' .job-machines input[type=search], ' + dialog + ' input[type=search]', 'web')
  } },
  { name: 'cluster-add', path: '/clusters', height: 1000, cut: dialog, async steps(p) {
    await p.click('button', { zh: '导入 kubeconfig', en: 'Import kubeconfig' })
    await p.type('[id$="-name"]', 'prod')
    await p.type('[id$="-text"]', `apiVersion: v1
kind: Config
clusters:
- name: prod
  cluster:
    server: https://k8s.example.com:6443
    certificate-authority-data: LS0tLS1CRUdJTiBDRVJUSUZJQ0FURS0tLS0tCk1JSUJl…`)
  } },
  { name: 'cluster-page', path: '/clusters/shop/pods', height: 770, cut: object },
  { name: 'database-add', path: '/databases', height: 1000, cut: ['.dialog-head', [dialog + ' .form-field', { zh: '添加账号', en: 'Add account' }]], pad: [0, 0, 8, 0], async steps(p) {
    await p.click('button', { zh: '添加数据库', en: 'Add database' })
    await p.type('[id$="-name"]', 'members')
    await p.type('[id$="-address"]', 'db-1.example.com:5432')
    await p.set('[id$="-via"]', 'db-1')
    await p.type(dialog + ' .row-editor input', 'ro')
  } },
  { name: 'database-query', path: '/databases/orders', height: 1000, async steps(p) {
    await tab(p, '查询', 'Query')
    await p.set('.sql-bar select', 'ro')
    await p.type('.sql-desk textarea', "select status, count(*) as orders, sum(total) as total\nfrom orders\nwhere created_at > now() - interval '1 day'\ngroup by status order by orders desc")
    await p.click('.sql-bar button', { zh: '执行', en: 'Run' })
    await p.wait('.sql-result')
    await sleep(600)
  }, cut: ['.sql-desk', '.card:has(.sql-result)'], pad: 16 },

  // ---- the vault
  { name: 'item-add', path: '/vault', height: 1000, cut: ['.dialog-head', dialog + ' .vault-generator-inline, ' + dialog + ' .vault-generator'], pad: [0, 0, 12, 0], async steps(p) {
    await p.click('button', { zh: '新建条目', en: 'New item' })
    await p.type(dialog + ' input:not([type=radio])', w('blog'))
    await p.type('#vi-username', 'editor@example.com')
    await p.click('.vault-input-with:has(#vi-password) button', { zh: '生成', en: 'Generate' })
    await sleep(800)
    await p.top('label[for=vi-username]')
  } },
  { name: 'item-page', path: '/vault', cut: dialog, async steps(p) { await p.click('tbody tr', w('cloud')); await sleep(800) } },
  { name: 'generator', path: '/vault/tools/generator', cut: ['.page-heading', '.vault-generator .card'], pad: [0, 24, 12, 24] },
  { name: 'collection-members', path: '/vault', cut: dialog, async steps(p) { await p.click('button', { zh: '编辑 ' + words.zh.team, en: 'Edit ' + words.en.team }); await sleep(600) } },
  { name: 'import', path: '/vault/tools/import', cut: ['.page-heading', ['main' + ' .card', { zh: '文件内容', en: 'What the file holds' }]], pad: [0, 24, 16, 24], height: 1100, async steps(p) {
    await p.set('#imp-format', 'Chromium')
    await p.type('#imp-text', readFileSync(new URL('./world/passwords.csv', import.meta.url), 'utf8'))
    await p.click('button', { zh: '预览', en: 'Preview' })
    await sleep(1200)
    await p.js(`document.querySelector('#imp-text').scrollTop = 0`)
  } },
  { name: 'send', path: '/vault/sends', height: 1000, cut: dialog, async steps(p) {
    await p.click('button', { zh: '新建 Send', en: 'New Send' })
    await p.type('#send-text', { zh: '办公室 Wi-Fi 的密码：example-guest-2026', en: 'Office Wi-Fi password: example-guest-2026' })
    await p.click(dialog + ' button', { zh: '附加选项', en: 'Additional options' })
    await p.type('#send-views', '1')
  } },
  { name: 'agent-secret', path: '/vault', height: 1000, cut: dialog, async steps(p) {
    await p.click('tbody tr', w('sms'))
    await sleep(700)
    await p.click(dialog + ' .fold-head', { zh: '访问权限', en: 'Access' })
    await p.type('.vault-grant-form input', 'claude-code')
  }, mark: ['.vault-grant-form button', { zh: '授权', en: 'Give access' }] },
  { name: 'extension-fill', async steps(p, { browser, world, save }) {
    const popup = await extension(browser, world, 'https://shop.example.com/login')
    const [width, height] = await popup.js('[innerWidth, document.body.offsetHeight]')
    return await save(popup, { x: 0, y: 0, width, height }, 2)
  } },

  // ---- agents and people
  { name: 'agent-connect', fresh: true, height: 1100, cut: dialog, async steps(p, { world, open }) {
    const owner = await world.machine(), name = words[world.lang].team
    if (!(await owner.get('/vault/collections')).collections?.some(c => c.name === name)) await owner.post('/vault/collections', { name })
    await open('/agents?connect=1')
    await p.set('.place-list li:nth-child(2) select', 'use')
  } },
  { name: 'agent-page', path: '/agents/claude-code', changes: true, height: 1200, cut: ['.object-head', [object + ' .settings-group', { zh: '失效时间', en: 'Valid until' }]], pad: [8, 0, 0, 0], async steps(p) {
    await p.click('.settings-group button', { zh: '授权', en: 'Give access' })
    await p.js(`(s => { s.value = [...s.options].find(o => o.text.includes(${JSON.stringify(words[p.world.lang].team)})).value; s.dispatchEvent(new Event('change', { bubbles: true })) })(document.querySelector('#agent-place'))`)
    await p.click(primary)
    await sleep(1200)
  } },
  { name: 'agent-consent', fresh: true, width: 760, height: 1100, async steps(p, { world, consent }) {
    const owner = await world.machine(), have = (await owner.get('/machines')).machines.map(m => m.name)
    if (!have.includes('web-2')) await owner.post('/machines', { name: 'web-2', address: 'web-2.example.com' })
    if (!(await owner.get('/agents')).agents.length) await owner.post('/agents', { name: 'claude-code', preset: 'operator', machine_access: 'named', machines: ['web-1', 'web-2'] })
    await p.go(await consent(world))
  }, cut: '.ol-auth-card', pad: 24 },
  { name: 'access-request', fresh: true, height: 1000, cut: dialog, async steps(p, { world, open }) {
    const { secret } = await (await world.owner()).post('/agents', { name: 'ops-bot', preset: 'operator', machine_access: 'all', expires: '90d' })
    const { id } = await fetch(world.url + '/api/v1/access-requests', { method: 'POST', headers: { Authorization: 'Bearer ' + secret, 'Content-Type': 'application/json' }, body: JSON.stringify({ role: 'owner', reason: accessReason[world.lang] }) }).then(r => r.json())
    await open('/access-requests/' + id)
  } },
  { name: 'agent-auditor', fresh: true, path: '/agents?connect=1', height: 1000, cut: dialog, async steps(p) {
    await p.set('#agent-client', 'shell')
    await p.type('#agent-name', 'supervisor')
    await p.click('[name=agent-role][value=auditor]')
  } },
  { name: 'agent-callback', fresh: true, height: 1000, cut: dialog, async steps(p, { world, open }) {
    await supervisor(world)
    await open('/agents/supervisor')
    await p.click('button', { zh: '设置回调', en: 'Set callback' })
    await p.type('#callback-url', 'http://agent.example.com:17007')
  } },
  { name: 'alert-raised', fresh: true, path: '/alerts', height: 1100, cut: ['.object-head', object + ' [data-part=facts]'], pad: [8, 24, 16, 24], async steps(p, { world, open }) {
    const token = await supervisor(world), owner = await world.owner()
    if (!(await owner.get('/agents')).agents.some(a => a.name === 'deploy-bot')) await owner.post('/agents', { name: 'deploy-bot', preset: 'operator', machine_access: 'all' })
    const raised = await fetch(world.url + '/api/v1/alerts', { method: 'POST', headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' }, body: JSON.stringify({ name: 'UnusualCommands', severity: 'critical', labels: { agent: 'deploy-bot' }, ...raisedAlert[world.lang] }) }).then(r => r.json())
    for (let i = 0; i < 90 && !(await p.api('/alerts?state=firing')).alerts.length; i++) await sleep(1000) // told of after the grouping's wait
    await open('/alerts/' + raised.alert_id)
  } },
  { name: 'alert-agent', path: '/alerts', height: 1400, async steps(p, { open }) {
    await open('/alerts/' + (await p.api('/alerts?state=resolved')).alerts.find(a => a.service === 'api').id)
    await p.click(object + ' .choice-row button', { zh: '备注', en: 'Notes' })
    await sleep(500)
  }, cut: [[object + ' .card, ' + object + ' section', { zh: '处理记录', en: 'Response record' }]], pad: 14 },
  { name: 'invite', path: '/people', cut: dialog, async steps(p) {
    await p.click('button', { zh: '邀请成员', en: 'Invite someone' })
    await p.click(dialog + ' label', { zh: '普通用户', en: 'User' })
  } },
  { name: 'two-step', path: '/account', as: 'friend', cut: '.ws-modal', async steps(p) {
    await p.click('button', { zh: '设置', en: 'Set up' })
    await p.type('#tf-password', password)
    await p.click('.ws-modal-foot .primary')
    await p.wait('#tf-new-code')
  } },
]
