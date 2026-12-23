import assert from 'node:assert/strict'
import test from 'node:test'
import { answer } from './callback.ts'

test('a callback that failed says how it was answered, and what the receiver said', () => {
  assert.deepEqual(answer('400 Bad Request: Automation deploy-check is disabled'), { code: 400, said: 'Automation deploy-check is disabled' })
  assert.deepEqual(answer('502 Bad Gateway: '), { code: 502, said: '' })
  assert.deepEqual(answer('404 Not Found: no: such\nhook'), { code: 404, said: 'no: such\nhook' })
  assert.deepEqual(answer('no answer: dial tcp 192.0.2.1:443: connect: connection refused'), { code: 0, said: 'dial tcp 192.0.2.1:443: connect: connection refused' })
  assert.deepEqual(answer(), { code: 0, said: '' })
})
