// Tests of sizes as the console shows them (bytes.ts).
//
// Run with: node --experimental-strip-types --test src/lib/bytes.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { bytesText } from './bytes.ts'

test('sizes in binary units, one decimal', () => {
  assert.equal(bytesText(0), '0 B')
  assert.equal(bytesText(1023), '1023 B')
  assert.equal(bytesText(1024), '1.0 KiB')
  assert.equal(bytesText(1536), '1.5 KiB')
  assert.equal(bytesText(64 << 20), '64.0 MiB')
  assert.equal(bytesText(1 << 30), '1.0 GiB')
  assert.equal(bytesText(1.25 * 2 ** 30), '1.3 GiB')
  assert.equal(bytesText(2 ** 40), '1.0 TiB')
})

test('a size just under a unit shows as one of it', () => {
  assert.equal(bytesText((1 << 20) - 1), '1.0 MiB')
  assert.equal(bytesText((1 << 30) - 1), '1.0 GiB')
  assert.equal(bytesText(1023.9 * 1024), '1023.9 KiB')
})
