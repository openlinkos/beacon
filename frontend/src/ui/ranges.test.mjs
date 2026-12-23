// Tests of the time a list of records covers (ranges.ts).
//
// Run with: node --experimental-strip-types --test src/ui/ranges.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { longerThan, rangeOf, spanOf } from './ranges.ts'

const now = Date.parse('2026-12-23T08:00:00Z')
const asked = a => ({ range: '', from: '', to: '', ...a })

test('a list covers the last 7 days, the length asked for, or its own time', () => {
  assert.deepEqual(spanOf(asked(), '7d', now), { from: '2026-12-16T08:00:00.000Z', to: '' })
  assert.deepEqual(spanOf(asked(), '', now), { from: '', to: '' })
  assert.deepEqual(spanOf(asked({ range: '30d' }), '7d', now), { from: '2026-11-23T08:00:00.000Z', to: '' })
  assert.deepEqual(spanOf(asked({ range: '24h', to: '2026-12-01T00:00:00Z' }), '7d', now), { from: '', to: '2026-12-01T00:00:00Z' })
  assert.deepEqual(spanOf(asked({ range: 'nonsense' }), '7d', now), spanOf(asked(), '7d', now))
})

test('the last 24 hours have the night before in them, by the name older links have too', () => {
  for (const range of ['24h', 'today']) assert.deepEqual(spanOf(asked({ range }), '7d', now), { from: '2026-12-22T08:00:00.000Z', to: '' })
  assert.equal(rangeOf(asked({ range: 'today' })), '24h')
})

test('after nothing was found a longer time is offered, up to a year', () => {
  const steps = []
  for (let a = asked({ range: '24h' }), next; (next = longerThan(a, '7d', now)); a = asked(next.change)) steps.push(next.days)
  assert.deepEqual(steps, [7, 30, 365])
  assert.deepEqual(longerThan(asked({ range: '24h' }), '7d', now).change, { range: null, from: null, to: null })
  assert.equal(longerThan(asked({ range: '24h' }), '', now).change.range, '7d')
  assert.equal(longerThan(asked(), '', now), undefined, 'any time is as far back as there is')
})

test('a time of its own is lengthened from now, whatever its end', () => {
  assert.equal(longerThan(asked({ from: '2026-12-22T22:00:00Z', to: '2026-12-23T02:00:00Z' }), '7d', now).days, 7)
  assert.equal(longerThan(asked({ from: '2026-12-01T00:00:00Z', to: '2026-12-02T00:00:00Z' }), '7d', now).days, 30)
  assert.equal(longerThan(asked({ from: '2025-01-01T00:00:00Z' }), '7d', now), undefined)
  assert.equal(longerThan(asked({ to: '2026-12-02T00:00:00Z' }), '7d', now), undefined)
})
