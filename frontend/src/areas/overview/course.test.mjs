// Tests of which course the overview opens on (course.ts).
//
// Run with: node --experimental-strip-types --test src/areas/overview/course.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { busiest } from './course.ts'

const kind = (key, series) => ({ key, figure: { value: series.reduce((n, x) => n + (x ?? 0), 0), series } })

test('one session and many commands open on the commands', () => {
  assert.equal(busiest([kind('sessions', [0, 0, 1, 0]), kind('commands', [4, 0, 9, 13]), kind('jobs', [0, 0, 0, 0])]).key, 'commands')
})

test('a course with more in it goes before a higher number at one moment', () => {
  assert.equal(busiest([kind('sessions', [2, 1, 3, 0]), kind('commands', [0, 0, 80, 0])]).key, 'sessions')
})

test('as many stretches: the higher number, and with nothing at all the first', () => {
  assert.equal(busiest([kind('sessions', [1, 0, 1]), kind('commands', [5, 0, 5])]).key, 'commands')
  assert.equal(busiest([kind('sessions', [0, null]), kind('commands', [0, 0])]).key, 'sessions')
})

test('the order the kinds stand in is left as it is', () => {
  const kinds = [kind('sessions', [0]), kind('commands', [3])]
  busiest(kinds)
  assert.deepEqual(kinds.map(k => k.key), ['sessions', 'commands'])
})
