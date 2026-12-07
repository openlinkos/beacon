// Tests of sorting the vault's list by its columns (sort.ts).
//
// Run with: node --experimental-strip-types --test src/areas/vault/sort.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { readSort, sortItems, writeSort } from './sort.ts'

const items = [
  { id: 'a', name: 'bank', place: 'My vault', updated_at: '2026-12-01T10:00:00Z' },
  { id: 'b', name: 'Alpha', place: 'Ops/Databases', updated_at: '2026-12-03T10:00:00Z' },
  { id: 'c', name: 'Web', place: 'Finance', updated_at: '2026-11-20T10:00:00Z' },
  { id: 'd', name: 'alpha', place: 'Finance', updated_at: '2026-12-03T10:00:00.000Z' },
]
const where = i => i.place
const ids = (s) => sortItems(items, s, where).map(i => i.id)

test('by name, either way, whatever the case, ties by id', () => {
  assert.deepEqual(ids({ key: 'name', dir: 'asc' }), ['b', 'd', 'a', 'c'])
  assert.deepEqual(ids({ key: 'name', dir: 'desc' }), ['c', 'a', 'd', 'b'])
})

test('by where it lives, ties by name', () => {
  assert.deepEqual(ids({ key: 'where', dir: 'asc' }), ['d', 'c', 'a', 'b'])
  assert.deepEqual(ids({ key: 'where', dir: 'desc' }), ['b', 'a', 'd', 'c'])
})

test('by when it was last edited, newest first, ties by name', () => {
  assert.deepEqual(ids({ key: 'edited', dir: 'desc' }), ['b', 'd', 'a', 'c'])
  assert.deepEqual(ids({ key: 'edited', dir: 'asc' }), ['c', 'a', 'b', 'd'])
})

test('the list it was given stays as it was', () => {
  const before = items.map(i => i.id)
  sortItems(items, { key: 'edited', dir: 'desc' }, where)
  assert.deepEqual(items.map(i => i.id), before)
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
