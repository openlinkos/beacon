// Tests of fitting a terminal to its frame only while it is shown (terminal-fit.ts).
//
// Run with: node --experimental-strip-types --test src/ui/terminal-fit.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fitShown } from './terminal-fit.ts'

test('a terminal in a tab that is not shown keeps its size', () => {
  let fits = 0
  const addon = { fit: () => { fits++ } }
  assert.equal(fitShown(addon, { clientWidth: 0, clientHeight: 0 }), false)
  assert.equal(fitShown(addon, { clientWidth: 960, clientHeight: 0 }), false)
  assert.equal(fitShown(addon, null), false)
  assert.equal(fits, 0)
})

test('a terminal shown is fitted to its frame', () => {
  let fits = 0
  assert.equal(fitShown({ fit: () => { fits++ } }, { clientWidth: 960, clientHeight: 540 }), true)
  assert.equal(fits, 1)
  assert.equal(fitShown(null, { clientWidth: 960, clientHeight: 540 }), false)
  assert.equal(fitShown({ fit: () => { throw new Error('not laid out') } }, { clientWidth: 960, clientHeight: 540 }), false)
})
