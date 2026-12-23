// Tests of lengths of time as the console shows and takes them (duration.ts).
//
// Run with: node --experimental-strip-types --test src/lib/duration.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { durationMillis, goDuration, splitDuration } from './duration.ts'

test('a duration is a number of the largest unit that says it whole', () => {
  assert.deepEqual(splitDuration('4320h'), { n: '180', unit: 'd' })
  assert.deepEqual(splitDuration('36h'), { n: '36', unit: 'h' })
  assert.deepEqual(splitDuration('4h0m0s'), { n: '4', unit: 'h' })
  assert.deepEqual(splitDuration('1h30m'), { n: '90', unit: 'm' })
  assert.deepEqual(splitDuration('60m'), { n: '1', unit: 'h' })
  assert.deepEqual(splitDuration('1m30s'), { n: '90', unit: 's' })
  assert.deepEqual(splitDuration('0s'), { n: '0', unit: 'm' })
  assert.deepEqual(splitDuration(''), { n: '', unit: 'm' })
  assert.deepEqual(splitDuration('soon'), { n: '', unit: 'm' })
})

test('a number and its unit go as Beacon writes them, days as hours', () => {
  assert.equal(goDuration('180', 'd'), '4320h')
  assert.equal(goDuration('1.5', 'd'), '36h')
  assert.equal(goDuration('90', 'm'), '90m')
  assert.equal(goDuration('30', 's'), '30s')
  assert.equal(goDuration('', 'h'), '')
})

test('what is a duration', () => {
  assert.equal(durationMillis('1d'), 86400e3)
  assert.equal(durationMillis('1h30m'), 5400e3)
  assert.equal(durationMillis('250ms'), 250)
  assert.equal(durationMillis('0'), 0)
  assert.equal(durationMillis('h'), null)
  assert.equal(durationMillis('-1h'), null)
})
