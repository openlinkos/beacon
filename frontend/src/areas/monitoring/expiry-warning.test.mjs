import assert from 'node:assert/strict'
import test from 'node:test'
import { seesExpiry, usualInterval, usualRetries, warnDays } from './expiry-warning.ts'

const kinds = [
  [{ type: 'rdap', target: 'example.com' }, 30, 30],
  [{ type: 'http', target: 'https://example.com' }, 14, 0],
  [{ type: 'http' }, 14, 0], // https:// is added to what is typed without it
  [{ type: 'http', target: 'http://example.com' }, 0, 0],
  [{ type: 'git', target: 'https://git.example.com/a.git' }, 14, 0],
  [{ type: 'registry', target: 'https://registry.example.com' }, 14, 0],
  [{ type: 'tcp', target: 'example.com:443', tcp: { tls: true } }, 14, 0],
  [{ type: 'grpc', target: 'example.com:443' }, 14, 0],
  [{ type: 'smtp', target: 'mail.example.com', smtp: { starttls: true } }, 14, 0],
]

test('a new monitor warns where its checks see an expiry, and one that has it empty goes on as it did', () => {
  for (const [m, fresh, kept] of kinds) {
    assert.ok(seesExpiry(m), JSON.stringify(m))
    assert.equal(warnDays(m, true), fresh, JSON.stringify(m))
    assert.equal(warnDays(m), kept, JSON.stringify(m))
  }
})

test('what is set stands, and 0 is off', () => {
  for (const days of [0, 45]) for (const [m] of kinds) assert.equal(warnDays({ ...m, cert_expiry_days: days }, true), days)
})

test('a check without TLS is not asked when to warn', () => {
  for (const m of [{ type: 'tcp', tcp: {} }, { type: 'grpc', grpc: { plaintext: true } }, { type: 'ping' }, { type: 'push' }, { type: 'group' }, { type: 'browser', browser: {} }, { type: 'redis' }, { type: 'docker', docker: { host: 'a' } }]) assert.ok(!seesExpiry(m), m.type)
  assert.ok(seesExpiry({ type: 'docker', docker: { host: 'a' } }, [{ name: 'a', tls: true }]))
})

test('a missed push is told at once', () => {
  assert.equal(usualRetries('push'), 0)
  assert.equal(usualRetries('http'), 1)
})

test('a domain is looked up every hour, a site every minute', () => {
  assert.equal(usualInterval('rdap'), 3600)
  assert.equal(usualInterval('http'), 60)
  assert.equal(usualInterval('push'), 300)
})
