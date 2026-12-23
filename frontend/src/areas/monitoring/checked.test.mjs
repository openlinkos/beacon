import assert from 'node:assert/strict'
import test from 'node:test'
import { checked } from './checked.ts'

const t = (s, v = {}) => s.replace(/\{(\w+)\}/g, (_, k) => v[k])
const say = (out, reverse) => checked(t, out, r => (r.http_status ? 'HTTP ' + r.http_status : r.reason), l => l.toUpperCase(), reverse)
const ok = location => ({ location, ok: true })
const bad = (location, reason, http_status) => ({ location, ok: false, reason, http_status })

test('a check that failed or was not made is no success', () => {
  assert.deepEqual(say({ results: [ok('a'), ok('b')], missing: [] }), ['Check passed', 'success'])
  assert.deepEqual(say({ results: [bad('a', 'http_status', 502)], missing: [] }), ['Check failed: HTTP 502', 'danger'])
  assert.deepEqual(say({ results: [bad('a', 'http_status', 502), bad('b', 'http_status', 502), ok('c')], missing: [] }), ['2 of 3 locations fail: HTTP 502', 'danger'])
  assert.deepEqual(say({ results: [ok('a')], missing: ['b'] }), ['No answer from B', 'danger'])
  assert.deepEqual(say({ results: [bad('a', 'connect')], missing: ['b'] }), ['Check failed: connect · No answer from B', 'danger'])
})

test('an upside-down monitor fails by the checks that pass', () => {
  assert.deepEqual(say({ results: [ok('a')], missing: [] }, true), ['Check failed: upside_down', 'danger'])
  assert.deepEqual(say({ results: [bad('a', 'connect')], missing: [] }, true), ['Check passed', 'success'])
})
