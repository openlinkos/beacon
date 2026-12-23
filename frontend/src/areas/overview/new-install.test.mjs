// Tests of when the overview shows the first steps (new-install.ts).
//
// Run with: node --experimental-strip-types --test src/areas/overview/new-install.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { isNew } from './new-install.ts'

const now = Date.parse('2026-12-23T08:00:00Z')
const ago = days => ({ created: new Date(now - days * 86_400_000).toISOString() })

test('a first week shows them, whatever is there', () => {
  assert.equal(isNew([ago(0)], { monitors: 0, machines: 0 }, now), true)
  assert.equal(isNew([ago(6)], { monitors: 3, machines: 13 }, now), true)
})

test('after a week with a machine or a monitor they are gone', () => {
  assert.equal(isNew([ago(49)], { monitors: 3, machines: 13 }, now), false)
  assert.equal(isNew([ago(8)], { monitors: 0, machines: 1 }, now), false)
})

test('someone new among older accounts does not bring them back', () => {
  assert.equal(isNew([ago(1), ago(49)], { monitors: 1, machines: 0 }, now), false)
})

test('an installation nobody has put anything in keeps them', () => {
  assert.equal(isNew([ago(49)], { monitors: 0, machines: 0 }, now), true)
})
