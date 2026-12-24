import assert from 'node:assert/strict'
import test from 'node:test'
import { uptimeOf, uptimeTone } from './uptime.ts'

test('an uptime has the colour of its own worth', () => {
  assert.deepEqual([1, 0.9991, 0.999].map(uptimeOf), ['good', 'good', 'good'])
  assert.deepEqual([0.9989, 0.99].map(uptimeOf), ['fair', 'fair'])
  assert.deepEqual([0.9899, 0.5, 0].map(uptimeOf), ['poor', 'poor', 'poor'])
  assert.deepEqual([1, 0.995, 0.9869].map(uptimeTone), [undefined, 'warning', 'danger'])
})

test('an uptime nothing is known of has none', () => {
  for (const none of [undefined, null]) {
    assert.equal(uptimeOf(none), undefined)
    assert.equal(uptimeTone(none), undefined)
  }
})
