// Tests of cron expressions in words (cron.ts).
//
// Run with: node --experimental-strip-types --test src/lib/cron.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { cronWords } from './cron.ts'

const t = (text, vars = {}) => text.replace(/\{(\w+)\}/g, (_, k) => String(vars[k]))
const words = expression => cronWords(t, expression)

test('the common ones are said in words', () => {
  assert.equal(words('0 9 * * *'), 'Every day at 09:00')
  assert.equal(words('*/5 * * * *'), 'Every 5 minutes')
  assert.equal(words('0 * * * *'), 'Every hour')
  assert.equal(words('0 */6 * * *'), 'Every 6 hours')
  assert.equal(words('30 2 * * 0'), 'Every Sun at 02:30')
  assert.equal(words('30 2 * * 7'), 'Every Sun at 02:30')
  assert.equal(words('0 9 * * 1,3'), 'Every Mon, Wed at 09:00')
  assert.equal(words('0 9 * * 1-5'), 'Mon to Fri at 09:00')
  assert.equal(words('0 3 1,15 * *'), 'On day 1, 15 at 03:00')
})

test('the rest are left as written', () => {
  for (const s of ['*/7 * * * *', '0 */5 * * *', '0 9 1 * 1', '0 9 * 6 *', '0 9 * * MON', '0,30 9 * * *', '5 * * * *', '61 9 * * *', '@daily', '']) assert.equal(words(s), null, s)
})
