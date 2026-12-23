#!/usr/bin/env node
// The picture that chats and social sites show for a link to the home page, in both languages: the first screen as it
// is at the end of its movement, 1200 by 630. Build the site, then
//
//   node docs/social.mjs
//
// writes docs/public/media/social-en.png and social-zh.png from docs/.vitepress/dist, and the next build carries them.
// Nothing beyond Node 22 and a Chrome or Chromium (CHROME names its binary).
import { execFile } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, rmSync, statSync } from 'node:fs'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { dirname, extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'
import { promisify } from 'node:util'

const docs = dirname(fileURLToPath(import.meta.url))
const dist = join(docs, '.vitepress/dist')
if (!existsSync(join(dist, 'index.html'))) {
  console.error('build the site first')
  process.exit(2)
}
const chrome = process.env.CHROME || [
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/Applications/Chromium.app/Contents/MacOS/Chromium',
  '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome',
].find(existsSync)
if (!chrome) {
  console.error('no Chrome or Chromium found: set CHROME')
  process.exit(2)
}

// What only a page to be used needs is left out, and the headline is as large as the picture allows.
const style = `<style>
  .home nav, .home .home-actions, .home .start, .home h1 + p, .home .sheet button { display: none !important; }
  .home { --page: 1080px !important; }
  .home .night { --record: 462px !important; height: 630px !important; }
  .home .words { padding-top: 122px !important; }
  .home .words .home-kind { font-size: 19px !important; }
  .home .words h1 { font-size: 71px !important; }
  .home:lang(zh) .words h1 { font-size: 88px !important; }
  .home .bar { height: 84px !important; }
</style></head>`
const types = { '.css': 'text/css', '.js': 'text/javascript', '.woff2': 'font/woff2', '.webp': 'image/webp', '.png': 'image/png', '.svg': 'image/svg+xml' }
const server = createServer((request, response) => {
  const path = normalize(new URL(request.url, 'http://localhost').pathname)
  const file = join(dist, path.endsWith('/') ? path + 'index.html' : path)
  if (!existsSync(file) || !statSync(file).isFile()) return response.writeHead(404).end()
  if (extname(file) === '.html') return response.setHeader('Content-Type', 'text/html; charset=utf-8').end(readFileSync(file, 'utf8').replace('</head>', style))
  response.setHeader('Content-Type', types[extname(file)] ?? 'application/octet-stream').end(readFileSync(file))
})
await new Promise(r => server.listen(0, '127.0.0.1', r))

const profile = mkdtempSync(join(tmpdir(), 'beacon-social-'))
try {
  for (const [lang, path] of [['en', '/'], ['zh', '/zh/']]) {
    const out = join(docs, `public/media/social-${lang}.png`)
    await promisify(execFile)(chrome, [
      '--headless=new', `--user-data-dir=${profile}`, '--no-first-run', '--hide-scrollbars', '--force-prefers-reduced-motion',
      `--lang=${lang === 'zh' ? 'zh-CN' : 'en-GB'}`, '--window-size=1200,630', '--virtual-time-budget=3000', `--screenshot=${out}`,
      `http://127.0.0.1:${server.address().port}${path}`,
    ])
    console.log(`social-${lang}.png  ${Math.round(statSync(out).size / 1024)} KB`)
  }
} finally {
  server.close()
  rmSync(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 })
}
