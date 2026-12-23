// Tests of the order of the vault's list (sort.ts).
//
// Run with: node --experimental-strip-types --test src/areas/vault/sort.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readSort, sortOf, writeSort } from './sort.ts'

test('an address names a column, a minus before it turns the order round', () => {
  assert.deepEqual(sortOf('where'), { key: 'where', dir: 'asc' })
  assert.deepEqual(sortOf('-edited'), { key: 'edited', dir: 'desc' })
  assert.equal(sortOf('size'), null)
  assert.equal(sortOf(''), null)
})

test('the browser remembers the choice; anything else is by name', () => {
  const kept = new Map()
  const storage = { getItem: k => kept.get(k) ?? null, setItem: (k, v) => kept.set(k, v) }
  assert.deepEqual(readSort(storage), { key: 'name', dir: 'asc' })
  writeSort({ key: 'edited', dir: 'desc' }, storage)
  assert.deepEqual(readSort(storage), { key: 'edited', dir: 'desc' })
  kept.set('beacon.vault.sort', '{"key":"size","dir":"asc"}')
  assert.deepEqual(readSort(storage), { key: 'name', dir: 'asc' })
  kept.set('beacon.vault.sort', 'not json')
  assert.deepEqual(readSort(storage), { key: 'name', dir: 'asc' })
  assert.deepEqual(readSort(undefined), { key: 'name', dir: 'asc' })
})
