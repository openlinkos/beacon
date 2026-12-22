// Tests of the machine a monitor names (machine-binding.ts).
//
// Run with: node --experimental-strip-types --test src/areas/monitoring/machine-binding.test.mjs.

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { bindingOf, machineChange, namesMachine } from './machine-binding.ts'

const machines = [{ name: 'web-01', registration: '7-2026-12-01T00:00:00Z' }, { name: 'db-01' }]

test('a machine is the one named while its registration is', () => {
  assert.equal(machineChange({ name: 'web-01', registration: '7-2026-12-01T00:00:00Z' }, machines), '')
  assert.equal(machineChange({ name: 'web-01', registration: '3-2026-11-01T00:00:00Z' }, machines), 'again')
  assert.equal(machineChange({ name: 'web-09', registration: '3-2026-11-01T00:00:00Z' }, machines), 'removed')
})

test('what the reader cannot know is not said', () => {
  assert.equal(machineChange({ name: 'db-01', registration: '3-2026-11-01T00:00:00Z' }, machines), '') // no registration for this reader
  assert.equal(machineChange({ name: 'web-01' }, machines), '') // a push monitor's may be a name alone
  assert.equal(machineChange({ name: 'web-09' }, undefined), '') // the list has not come
  assert.equal(machineChange(undefined, machines), '')
})

test('a machine is named with its registration, never without', () => {
  assert.deepEqual(bindingOf('web-01', machines), machines[0])
  assert.equal(bindingOf('db-01', machines), undefined)
  assert.equal(bindingOf('web-0', machines), undefined)
})

test('a group and a domain name none', () => {
  assert.deepEqual(['http', 'push', 'docker', 'snmp', 'group', 'rdap'].filter(namesMachine), ['http', 'push', 'docker', 'snmp'])
})
