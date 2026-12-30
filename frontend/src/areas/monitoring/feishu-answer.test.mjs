import assert from 'node:assert/strict'
import test from 'node:test'
import { lastAnswer } from './feishu-answer.ts'

const say = answer => lastAnswer(s => s, answer)

test('a creation that waits says what Feishu last answered', () => {
  assert.equal(say('pending'), 'Not confirmed in Feishu yet')
  assert.equal(say('slow_down'), 'Not confirmed in Feishu yet')
  assert.equal(say('unreachable'), 'No answer from Feishu')
  assert.equal(say('empty'), 'Empty answer from Feishu')
})

test('without an answer, or with one of a later Beacon, it says nothing', () => {
  assert.equal(say(undefined), '')
  assert.equal(say('another'), '')
})
