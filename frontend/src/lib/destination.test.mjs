// Tests of where a kept secret goes (destination.ts), the cases of internal/secrets/destination_test.go.
//
// Run with: node --experimental-strip-types --test src/lib/destination.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { sameDestination, sameMailServer } from './destination.ts'

test('a path, a query or the way an address is written leaves it the same destination', () => {
  for (const [was, now] of [
    ['https://hooks.example.com/a', 'https://hooks.example.com/b?c=d'], ['https://hooks.example.com', 'https://HOOKS.example.com:443/'],
    ['http://127.0.0.1:8428', 'http://127.0.0.1:8428/insert/0'], ['http://hooks.example.com:8443/a', 'https://hooks.example.com:8443/a'],
    ['https://hooks.example.com', ''], ['', ''], ['not an address', 'not an address'],
  ]) assert.equal(sameDestination(was, now), true, was + ' to ' + now)
})

test('the host, the port and TLS turned off make it another', () => {
  for (const [was, now] of [
    ['https://hooks.example.com/a', 'https://hooks.example.net/a'], ['https://hooks.example.com/a', 'https://hooks.example.com.example.net/a'],
    ['https://hooks.example.com/a', 'https://hooks.example.com@example.net/a'], ['https://hooks.example.com/a', 'https://hooks.example.com:8443/a'],
    ['https://hooks.example.com:8443/a', 'http://hooks.example.com:8443/a'], ['http://hooks.example.com/a', 'https://hooks.example.com/a'],
    ['', 'https://hooks.example.com/a'], ['https://hooks.example.com/a', 'hooks.example.com/a'],
  ]) assert.equal(sameDestination(was, now), false, was + ' to ' + now)
})

test('a mail server is another with another host or port, or without TLS', () => {
  const was = { host: 'smtp.example.com', port: '587', security: 'starttls' }
  for (const now of [was, { ...was, host: 'SMTP.example.com', security: 'tls' }, { ...was, host: '', security: 'none' }]) assert.equal(sameMailServer(was, now), true, JSON.stringify(now))
  for (const now of [{ ...was, host: 'smtp.example.net' }, { ...was, port: '25' }, { ...was, security: 'none' }]) assert.equal(sameMailServer(was, now), false, JSON.stringify(now))
  assert.equal(sameMailServer({ ...was, security: 'none' }, { ...was, security: 'none' }), true)
})
