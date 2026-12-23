import assert from 'node:assert/strict'
import test from 'node:test'
import { differing, follow, merged } from './draft.ts'

const person = (...names) => names.map(name => ({ kind: 'person', name }))

test('a form without changes of its own follows what others save', () => {
  const d = { base: { name: 'Web', subjects: person('bo', 'cy') }, version: 3, own: {} }
  const now = { name: 'Web', subjects: person('bo') }
  assert.deepEqual(follow(d, now, 4), { base: now, version: 4, own: {} })
})

test('a form with changes keeps the version it was made from once another changed what it shows', () => {
  const d = { base: { name: 'Web', subjects: person('bo', 'cy') }, version: 3, own: { name: 'Web servers' } }
  assert.equal(follow(d, { name: 'Web', subjects: person('bo') }, 4), d)
})

test('a change elsewhere, or of what the form does not show, is no conflict', () => {
  const d = { base: { name: 'Web' }, version: 3, own: { name: 'Web servers' } }
  assert.deepEqual(follow(d, { name: 'Web' }, 9), { ...d, version: 9 })
})

test('a typed secret is no change to follow over: the other one may have changed that secret', () => {
  const d = { base: { name: 'Web' }, version: 3, own: {} }
  assert.equal(follow(d, { name: 'Web' }, 4, true), d)
})

test('only what the person changed is sent', () => {
  assert.deepEqual(differing({ role: 'viewer', email: 'cy@example.com' }, { role: 'viewer', email: '' }), { email: 'cy@example.com' })
  assert.deepEqual(differing({ members: ['bo'] }, { members: ['bo'] }), {})
})

test('keeping a change to a list gives back nobody whom another took out', () => {
  assert.deepEqual(merged(person('bo', 'cy'), person('bo', 'cy', 'dee'), person('bo')), person('bo', 'dee'))
  assert.deepEqual(merged(['bo', 'cy'], ['cy'], ['bo', 'cy', 'eve']), ['cy', 'eve'])
  // cy's permission was raised here, and cy was taken out there
  assert.deepEqual(merged([{ kind: 'person', name: 'cy', permission: 'view' }], [{ kind: 'person', name: 'cy', permission: 'manage' }], []), [])
})

test('an item of a list that both changed has the changes of both', () => {
  assert.deepEqual(merged([{ name: 'app', note: '' }], [{ name: 'app', note: 'reads' }], [{ name: 'app', note: '', use: true }]), [{ name: 'app', note: 'reads', use: true }])
})

test('two labels with one key are two labels', () => {
  const label = value => ({ key: 'env', value })
  assert.deepEqual(merged({ labels: [label('prod')] }, { labels: [label('prod'), label('dev')] }, { all: true, labels: [] }), { all: true, labels: [label('dev')] })
})

test('a field that both changed keeps what was typed', () => {
  assert.equal(merged('a', 'mine', 'theirs'), 'mine')
  assert.equal(merged('a', 'a', 'theirs'), 'theirs')
})
