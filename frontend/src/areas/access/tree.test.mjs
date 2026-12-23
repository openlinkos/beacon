// Tests of what stands at the left of the machines' page, and of the notes worth a line of a list (tree.ts).
//
// Run with: node --experimental-strip-types --test src/areas/access/tree.test.mjs (pnpm check does).

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ALL, FAV, NONE, groupTree, leafOf, machineTree, tellingNotes } from './tree.ts'

const t = s => s
const machine = m => ({ name: 'web-01', groups: [], labels: {}, access: [{ account: 'ops' }], ...m })
const groups = [{ id: 'web', name: 'web' }, { id: 'eu', name: 'eu', parent: 'web' }, { id: 'spare', name: 'spare' }]
const machines = [machine({ name: 'web-02', groups: ['eu'] }), machine({ name: 'web-01', groups: ['web'], favourite: true }), machine({ name: 'nas' })]
const names = nodes => nodes.flatMap(n => [n.id, ...names(n.children ?? [])])
const all = nodes => nodes.flatMap(n => [n, ...all(n.children ?? [])])
const find = (nodes, id) => all(nodes).find(n => n.id === id)

test('beside the list are the groups alone, with how many machines each has', () => {
  const nodes = groupTree(t, groups, machines, { person: true, empty: true })
  assert.deepEqual(names(nodes), [FAV, ALL, 'spare', 'web', 'eu', NONE])
  assert.deepEqual([FAV, ALL, 'web', 'eu', NONE].map(id => find(nodes, id).count), [1, 3, 2, 1, 1])
})

test('without groups there is a tree beside the list only for favourites', () => {
  assert.deepEqual(names(groupTree(t, [], machines, { person: true, empty: true })), [FAV, ALL])
  assert.deepEqual(groupTree(t, [], machines, { person: false, empty: true }), [])
  assert.deepEqual(groupTree(t, [], machines.map(m => ({ ...m, favourite: false })), { person: true, empty: true }), [])
})

test('who does not look after the machines sees no empty group, and no tree of them alone', () => {
  assert.equal(find(groupTree(t, groups, machines, { person: true, empty: false }), 'spare'), undefined)
  assert.deepEqual(groupTree(t, [groups[2]], machines, { person: false, empty: false }), [])
})

test('beside a terminal are the machines, once under each group and under the favourites', () => {
  const nodes = machineTree(t, groups, machines, { person: true, live: new Set(['web-02']), onStar: () => undefined })
  assert.deepEqual(names(nodes).map(id => leafOf(id) ?? id), [FAV, 'web-01', ALL, 'web', 'eu', 'web-02', 'web-01', NONE, 'nas'])
  assert.equal(find(nodes, 'm:web-02:eu').icon, 'server-live')
  const plain = machineTree(t, [], machines, { person: false, live: new Set(), onStar: () => undefined })
  assert.deepEqual(names(plain).map(id => leafOf(id) ?? id), [ALL, 'nas', 'web-01', 'web-02'])
})

test('a note that at least half of the machines carry tells none of them apart', () => {
  const carrying = note => Array.from({ length: 13 }, () => ({ note }))
  const script = tellingNotes(carrying('Enrolled by a script'))
  assert.equal(script({ note: 'Enrolled by a script' }), undefined)
  const mixed = tellingNotes([...carrying('Enrolled by a script'), { note: 'The shop' }, { note: 'The shop' }, {}])
  assert.equal(mixed({ note: 'Enrolled by a script' }), undefined)
  assert.equal(mixed({ note: 'The shop' }), 'The shop')
  assert.equal(mixed({}), undefined)
})

test('a note of one or two machines is kept, however few there are', () => {
  assert.equal(tellingNotes([{ note: 'The shop' }])({ note: 'The shop' }), 'The shop')
  assert.equal(tellingNotes([{ note: 'The shop' }, { note: 'The shop' }])({ note: 'The shop' }), 'The shop')
})
