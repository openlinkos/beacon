// Tests of durations as the settings show and take them (duration.ts).
//
// Run with: node --experimental-strip-types --test src/lib/duration.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { durationMillis, goDuration, inDays } from './duration.ts'

test('a day or more shows in days', () => {
  assert.equal(inDays('4320h'), '180d')
  assert.equal(inDays('36h'), '1d12h')
  assert.equal(inDays('24h30m'), '1d30m')
  assert.equal(inDays('8784h'), '366d')
  assert.equal(inDays('12h'), '12h')
  assert.equal(inDays('1h30m'), '1h30m')
  assert.equal(inDays('5m'), '5m')
  assert.equal(inDays('soon'), 'soon')
  assert.equal(inDays(''), '')
})

test('days typed go as hours', () => {
  assert.equal(goDuration('180d'), '4320h')
  assert.equal(goDuration(' 1d12h '), '36h')
  assert.equal(goDuration('1.5d'), '36h')
  assert.equal(goDuration('2d30m'), '48h30m')
  assert.equal(goDuration('0d'), '0s')
  assert.equal(goDuration('90m'), '90m')
  assert.equal(goDuration('4320h'), '4320h')
  assert.equal(goDuration('7 days'), '7 days')
})

test('what is a duration', () => {
  assert.equal(durationMillis('1d'), 86400e3)
  assert.equal(durationMillis('1h30m'), 5400e3)
  assert.equal(durationMillis('250ms'), 250)
  assert.equal(durationMillis('h'), null)
  assert.equal(durationMillis('-1h'), null)
})
