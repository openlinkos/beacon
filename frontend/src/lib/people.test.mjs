import assert from 'node:assert/strict'
import test from 'node:test'
import { bothAgentNames, bothNames, called, usernameOf } from './people.ts'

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

test('an agent goes by its display name, with its own where someone decides', () => {
  const names = { 'alice / ops-bot': 'Night watch' }
  assert.equal(called(names, 'alice / ops-bot'), 'alice / Night watch')
  assert.equal(called(names, 'alice / ops-bot', true), 'alice / Night watch (ops-bot)')
  assert.equal(bothAgentNames({ name: 'ops-bot', display_name: 'Night watch' }), 'ops-bot · Night watch')
  assert.equal(bothAgentNames({ name: 'ops-bot' }), 'ops-bot')
})

test('whoever has no display name to show stays as they are', () => {
  const names = { 'alice / ops-bot': 'Night watch' }
  for (const who of ['alice', 'bob / ops-bot', 'alice / other', 'ops-bot', 'constructor', '']) assert.equal(called(names, who, true), who)
  assert.equal(called(undefined, 'alice / ops-bot'), 'alice / ops-bot')
})
