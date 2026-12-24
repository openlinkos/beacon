import assert from 'node:assert/strict'
import test from 'node:test'
import { heard, idle } from './channel-use.ts'

const channel = over => ({ disabled: false, default: false, monitors: 0, ...over })

test('a channel that is on and that no monitor uses is told of nothing', () => {
  assert.equal(idle(channel()), true)
  assert.equal(heard(channel()), false)
  for (const used of [{ default: true }, { every_monitor: true }, { monitors: 1 }]) {
    assert.equal(idle(channel(used)), false)
    assert.equal(heard(channel(used)), true)
  }
})

test('a channel switched off is told of nothing, and is not said to be on', () => {
  assert.equal(heard(channel({ disabled: true, default: true })), false)
  assert.equal(idle(channel({ disabled: true })), false)
})

test('what the notification rules send with is told by them alone', () => {
  assert.equal(heard(channel({ rule: true })), true)
  assert.equal(heard(channel({ rule: true, unused: true })), false)
  assert.equal(idle(channel({ rule: true, unused: true })), false)
})
