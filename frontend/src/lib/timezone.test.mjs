// Tests of the time zones people type (timezone.ts).
//
// Run with: node --experimental-strip-types --test src/lib/timezone.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import test from 'node:test'
import { timeZoneNamed } from './timezone.ts'

test('a time zone is kept under its own name', () => {
  assert.equal(timeZoneNamed('Europe/London'), 'Europe/London')
  assert.equal(timeZoneNamed(' america/new_york '), 'America/New_York')
  assert.equal(timeZoneNamed('UTC'), 'UTC')
})

test('what is no time zone has no name', () => {
  for (const typed of ['', 'London', 'Mars/Olympus_Mons', '+01:00', '-0500']) assert.equal(timeZoneNamed(typed), '', typed)
})
