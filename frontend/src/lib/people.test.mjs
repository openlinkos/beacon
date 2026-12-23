import assert from 'node:assert/strict'
import test from 'node:test'
import { bothNames, usernameOf } from './people.ts'

const people = [
  { username: 'li.lei', display_name: 'Li Lei' }, { username: 'lilei2', display_name: 'li.lei' },
  { username: 'sam', display_name: 'Sam' }, { username: 'sam.w', display_name: 'Sam W' }, { username: 'sam.b', display_name: 'Sam W' },
]

test('a chosen person is their username', () => {
  assert.equal(usernameOf(people, 'Li Lei'), 'li.lei')
  assert.equal(usernameOf(people, ' li lei '), 'li.lei')
  assert.equal(usernameOf(people, 'SAM'), 'sam')
})

test('a username is taken before a display name', () => {
  assert.equal(usernameOf(people, 'li.lei'), 'li.lei')
})

test('a name of several people, or of none', () => {
  assert.equal(usernameOf(people, 'Sam W'), '')
  assert.equal(usernameOf(people, 'nobody'), undefined)
  assert.equal(usernameOf(people, ''), undefined)
})

test('a person to choose has both names, once', () => {
  assert.equal(bothNames({ username: 'li.lei', display_name: 'Li Lei' }), 'li.lei · Li Lei')
  assert.equal(bothNames({ username: 'sam', display_name: 'sam' }), 'sam')
  assert.equal(bothNames({ username: 'sam', display_name: '' }), 'sam')
  assert.equal(bothNames({ username: 'sam' }), 'sam')
})
