// Tests of the older addresses (moved.ts): each goes to the page that has its thing now, which exists.
//
// Run with: node --experimental-strip-types --test src/lib/moved.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { movedTarget } from './moved.ts'

const moved = path => {
  const url = new URL('https://beacon.example.com/workspace/' + path)
  return movedTarget(url.pathname.slice('/workspace/'.length), url)
}

const older = {
  hooks: '/workspace/self-healing',
  'settings#agent-hooks': '/workspace/self-healing',
  'settings#general': '/workspace/settings/general',
  'settings#notify': '/workspace/notifications',
  'settings#ssh': '/workspace/ssh-access',
  'settings#storage': '/workspace/settings/storage',
  'settings#security': '/workspace/settings/security',
  'settings#email': '/workspace/settings/email',
  'settings#probing': '/workspace/locations',
  'settings#drill': '/workspace/alerts',
  'settings?tab=routing': '/workspace/notification-rules',
  'config#modules': '/workspace/monitors',
  'config#locations': '/workspace/locations',
  'monitors?tab=targets': '/workspace/monitors',
  'silences#maintenance': '/workspace/maintenance',
  'ssh-keys': '/workspace/account#ssh-keys',
}

test('an older address goes to the page that has its thing now', () => {
  for (const [from, to] of Object.entries(older)) assert.equal(moved(from), to, from)
})

test('an address that did not move stays', () => {
  for (const path of ['settings', 'settings/general', 'monitors', 'alerts', 'account#ssh-keys', 'changes#versions']) assert.equal(moved(path), '', path)
})

test('the pages older addresses go to exist', () => {
  const routes = ['access', 'monitoring', 'platform', 'vault'].flatMap(area =>
    [...readFileSync(new URL(`../areas/${area}/index.tsx`, import.meta.url), 'utf8').matchAll(/(?:\bpath|\bfrom): '(\/[^']*)'/g)].map(m => m[1]))
  const known = path => routes.some(r => new RegExp('^' + r.replace(/:[a-z]+/g, '[^/]+') + '$').test(path))
  const source = readFileSync(new URL('./moved.ts', import.meta.url), 'utf8')
  for (const m of source.matchAll(/'\/workspace(\/[a-z/-]+)(#[a-z-]+)?[?']/g)) {
    if (m[1].endsWith('/')) continue // the start of an address that ends in a name
    assert.ok(known(m[1]), m[1] + ' is no page')
    assert.ok(!(m[1] === '/settings' && m[2]), 'settings have a page for each part: ' + m[0])
  }
})
