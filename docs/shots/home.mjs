// The pictures of the home page (docs/public/media/console), told as in pictures.mjs; home stands for both themes, and
// phone is what changes for the one phones get.
import { words } from './world/seed.mjs'
import { sleep } from './world/world.mjs'

const shop = { home: true, path: '/monitors/shop' }
export const home = [
  // The heartbeat bar, the figures and the response time as each location sees it; then what each change was.
  { ...shop, name: 'monitor', cut: ['.object-head', '.object-page .card'], pad: 1, phone: { cut: ['.object-head', '.mon-health'] } },
  { ...shop, name: 'changes', cut: ['.mon-abreast > .card header, .mon-abreast > .card h2', '.mon-abreast > .card li:nth-child(5)'] },
  // Who may use what, as which account.
  { home: true, name: 'rules', path: '/access-rules', cut: '.data-table' },
  // An API credential of the vault, about to be lent to an agent that will not see it. Nothing is sent.
  { home: true, name: 'grant', path: '/vault', cut: ['.dialog-head', '.dialog .vault-item form'], pad: [0, 0, 12, 0], async steps(p) {
    await p.click('tbody tr', { zh: words.zh.sms, en: words.en.sms })
    await sleep(700)
    await p.click('.dialog .fold-head', { zh: '访问权限', en: 'Access' })
    await p.type('.vault-grant-form input', 'claude-code')
  } },
  // What the agent changed in the film of the home page, from the film's own Beacon.
  { home: true, film: true, name: 'diff', themes: ['dark'], path: '/file-transfers', cut: ['tbody tr:nth-child(1)', 'tbody tr:nth-child(2)'], async steps(p) { await p.click('tbody tr', 'claude-code'); await sleep(900) } },
  // People and an agent on one timeline; phones get the end of the colleague's part to the start of the owner's.
  { home: true, name: 'timeline', path: '/timeline?machine=web-1&kinds=command', cut: '.tl-events', async steps(p, { world, open, phone }) {
    let [from, to] = ['19:40', '20:00'].map(t => new Date(world.at(2, t)).toISOString())
    const page = '/timeline?machine=web-1&kinds=command&from='
    if (phone) {
      const all = (await p.api(`${page}${from}&to=${to}`)).events.map(e => e.at ?? e.time).sort()
      from = all[1]
      to = new Date(Date.parse(all[4]) + 900).toISOString()
    }
    await open(`${page}${from}&to=${to}`)
  } },
  // The switch.
  { home: true, name: 'pause', path: '/ssh-access', cut: ['.page-heading-copy', '.page-heading .page-actions'] },
]
