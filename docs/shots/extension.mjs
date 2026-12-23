// The browser extension of contrib/browser-extension in a world's Chrome: connected to its Beacon, on a page to sign in to.
import { cpSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { Page } from './browser.mjs'
import { source, sleep } from './world/world.mjs'

export async function extension(browser, world, address) {
  // permitted to read every site from the start: there is nobody to answer Chrome's question
  const dir = world.path('extension'), manifest = join(dir, 'manifest.json')
  rmSync(dir, { recursive: true, force: true })
  cpSync(join(source, 'contrib/browser-extension/dist/chrome'), dir, { recursive: true })
  const { optional_host_permissions, ...m } = JSON.parse(readFileSync(manifest, 'utf8'))
  writeFileSync(manifest, JSON.stringify({ ...m, host_permissions: optional_host_permissions }))
  const { id } = await browser.send('Extensions.loadUnpacked', { path: dir })
  const target = async is => {
    for (let i = 0; i < 60; i++) {
      const t = (await browser.send('Target.getTargets')).targetInfos.find(is)
      if (t) return t.targetId
      await sleep(250)
    }
    throw new Error('the extension opens nothing')
  }
  const attach = async targetId => new Page(browser, world, (await browser.send('Target.attachToTarget', { targetId, flatten: true })).sessionId, targetId)

  const options = await Page.open(browser, world, { url: `chrome-extension://${id}/options.html` })
  await options.type('#address', 'https://beacon.example.com')
  await options.click('#connect')
  const ask = await attach(await target(t => t.url.includes('/connect-extension?')))
  await ask.click('button', { zh: '连接', en: 'Connect' })
  await sleep(2500)
  await options.close()

  const site = await Page.open(browser, world, { url: address })
  await browser.send('Target.activateTarget', { targetId: site.target })
  const worker = await attach(await target(t => t.type === 'service_worker' && t.url.includes(id)))
  await worker.js('chrome.action.openPopup()').catch(e => { throw new Error('the popup does not open: ' + e.message) })
  const popup = await attach(await target(t => t.url.endsWith('/popup.html')))
  await sleep(1500)
  return popup
}
